package store

import (
	"encoding/json"
	"maps"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

func redact(it Item) Item {
	d := maps.Clone(it.Data)
	for _, k := range []string{"password", "private"} {
		if d[k] != "" {
			d["has_"+k] = "1"
		}
		delete(d, k)
	}
	it.Data = d
	return it
}

// SystemAgent stands in for a key: use the ones in this computer's SSH agent.
const SystemAgent = "agent"

// What a host without a value of its own takes from its group.
var inherited = []string{"port", "user", "key", "via", "proxy", "agent", "record", "startup", "env", "password"}

// Host is a host with the settings of its group filled in. In "Work/Web",
// those of "Work/Web" come before those of "Work".
func (i Items) Host(id string) Item {
	h := i[id]
	if h.Kind != "host" {
		return Item{}
	}
	h.Data = maps.Clone(h.Data)
	for name := h.Data["group"]; name != ""; name = name[:max(0, strings.LastIndex(name, "/"))] {
		for _, g := range i {
			if g.Kind != "group" || g.Data["name"] != name {
				continue
			}
			for _, f := range inherited {
				if h.Data[f] == "" && g.Data[f] != "" && g.Data[f] != id { // a jump host may be in the group it serves
					h.Data[f] = g.Data[f]
				}
			}
		}
	}
	return h
}

// What the interface may write, by kind. Keys and known hosts have their own routes.
var writable = map[string][]string{
	"host":    append([]string{"name", "addr", "group", "tags", "proto", "speed"}, inherited...),
	"group":   append([]string{"name"}, inherited...),
	"snippet": {"name", "code"},
	"rule":    {"name", "type", "host", "bind", "target"},
}

func (s *Store) PutItem(vid, iid string, in Item) error {
	fields, ok := writable[in.Kind]
	if !ok || len(iid) > 64 || iid == "" {
		return fault.New(400, "That cannot be saved.")
	}
	if strings.TrimSpace(in.Data["name"]) == "" {
		return fault.New(400, "Give it a name.")
	}
	return s.Edit(vid, wire.Edit, func(items Items) error {
		old := items[iid]
		if old.ID != "" && old.Kind != in.Kind {
			return fault.New(409, "That item is of another kind.")
		}
		d := map[string]string{}
		for _, f := range fields {
			if v := in.Data[f]; v != "" {
				d[f] = v
			}
		}
		if in.Kind == "group" {
			for _, o := range items {
				if o.Kind == "group" && o.ID != iid && o.Data["name"] == d["name"] {
					return fault.New(409, "That group has settings already.")
				}
			}
		}
		if in.Kind == "host" || in.Kind == "group" {
			for _, f := range []string{"addr", "user", "port"} {
				if d[f] = strings.TrimSpace(d[f]); d[f] == "" {
					delete(d, f)
				}
			}
			if n, err := strconv.Atoi(d["port"]); d["port"] != "" && (err != nil || n < 1 || n > 65535) {
				return fault.New(400, "The port is a number from 1 to 65535.")
			}
			if d["password"] == "" && in.Data["forget"] != "1" && old.Data["password"] != "" {
				d["password"] = old.Data["password"]
			}
			for _, ref := range []string{"key", "via"} {
				if d[ref] != "" && items[d[ref]].ID == "" && !(ref == "key" && d[ref] == SystemAgent) {
					return fault.New(400, "The chosen key or jump host is not in this vault.")
				}
			}
			if d["via"] == iid {
				return fault.New(400, "A host cannot be its own jump host.")
			}
			if u, err := url.Parse(d["proxy"]); d["proxy"] != "" && (err != nil || u.Scheme != "socks5" && u.Scheme != "http" || u.Hostname() == "" || u.Port() == "") {
				return fault.New(400, "Write the proxy as socks5://address:port or http://address:port.")
			}
			if in.Kind == "host" && d["addr"] == "" {
				return fault.New(400, "Give the host an address.")
			}
		}
		items[iid] = Item{ID: iid, Kind: in.Kind, Data: d}
		return nil
	})
}

func (s *Store) DropItem(vid, iid string) error {
	return s.Edit(vid, wire.Edit, func(items Items) error {
		for _, o := range items {
			if o.Data["key"] == iid || o.Data["via"] == iid || o.Kind == "rule" && o.Data["host"] == iid {
				return fault.New(409, "%s still uses this.", o.Data["name"])
			}
		}
		delete(items, iid)
		return nil
	})
}

const keepLogs = 500

// Local items stay on this device: session logs, and host keys accepted by
// someone who may not edit the vault.
func (s *Store) Local() (out Items, err error) {
	err = s.file.Read(func(d *data) error { out, err = s.readLocal(d); return err })
	return out, err
}

func (s *Store) readLocal(d *data) (Items, error) {
	out := Items{}
	if d.Local == nil {
		return out, nil
	}
	b, err := crypt.Open(s.key, "local", d.Local)
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(b, &out)
}

func (s *Store) EditLocal(fn func(Items) error) error {
	var old []string
	err := s.file.Change(func(d *data) error {
		items, err := s.readLocal(d)
		if err != nil {
			return err
		}
		had := maps.Clone(items)
		if err := fn(items); err != nil {
			return err
		}
		var logs []Item
		for _, i := range items {
			if i.Kind == "log" {
				logs = append(logs, i)
			}
		}
		sort.Slice(logs, func(a, b int) bool { return logs[a].Data["started"] > logs[b].Data["started"] })
		for _, l := range logs[min(len(logs), keepLogs):] {
			delete(items, l.ID)
		}
		old = nil
		for k, i := range had {
			if _, kept := items[k]; !kept && i.Kind == "log" {
				old = append(old, k)
			}
		}
		b, err := json.Marshal(items)
		if err == nil {
			d.Local = crypt.Seal(s.key, "local", b)
		}
		return err
	})
	if err == nil {
		for _, k := range old {
			os.Remove(s.RecordingPath(k))
		}
	}
	return err
}
