package store

import (
	"encoding/json"
	"maps"
	"reflect"
	"strings"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

// Item is one host, key, snippet and so on. At is when it last changed. An
// item without a Kind was deleted, and stays behind so that other devices
// learn of it.
type Item struct {
	ID   string            `json:"id"`
	Kind string            `json:"kind"`
	Data map[string]string `json:"data,omitempty"`
	At   int64             `json:"at,omitempty"`
}

type Items map[string]Item

type contents struct {
	Name  string `json:"name"`
	Items Items  `json:"items"`
}

func read(v *vault, key []byte) (contents, error) {
	c := contents{}
	b, err := crypt.Open(key, "vault:"+v.ID, v.Blob)
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if c.Items == nil {
		c.Items = Items{}
	}
	return c, err
}

func write(v *vault, key []byte, c contents) error {
	b, err := json.Marshal(c)
	if err == nil {
		v.Blob = crypt.Seal(key, "vault:"+v.ID, b)
	}
	return err
}

func addVault(d *data, id *crypt.Ident, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 60 {
		return fault.New(400, "Give the vault a name of up to 60 characters.")
	}
	key := crypt.Random(32)
	sealed, err := crypt.SealTo(id.Pub[:], key)
	if err != nil {
		return err
	}
	v := &vault{Vault: wire.Vault{ID: crypt.NewID(), Members: map[string]wire.Member{id.Name: {Role: wire.Owner, Key: sealed}}}, Dirty: true}
	d.Vaults[v.ID] = v
	return write(v, key, contents{Name: name, Items: Items{}})
}

func (s *Store) unlock(d *data, vid, need string) (*vault, []byte, error) {
	id, err := s.ident(d)
	if err != nil {
		return nil, nil, err
	}
	v := d.Vaults[vid]
	if v == nil {
		return nil, nil, fault.New(404, "That vault is gone or is no longer shared with you.")
	}
	m := v.Members[id.Name]
	if !wire.Allows(m.Role, need) {
		return nil, nil, fault.New(403, "Your role in this vault does not allow that.")
	}
	key, err := id.OpenSealed(m.Key)
	return v, key, err
}

// View returns a vault's items with their secrets, for use on this device.
func (s *Store) View(vid, need string) (out Items, err error) {
	err = s.file.Read(func(d *data) error {
		v, key, err := s.unlock(d, vid, need)
		if err != nil {
			return err
		}
		c, err := read(v, key)
		out = live(c.Items)
		return err
	})
	return out, err
}

func live(all Items) Items {
	out := Items{}
	for k, i := range all {
		if i.Kind != "" {
			out[k] = i
		}
	}
	return out
}

// Edit changes items. Whatever fn changes or removes is stamped for syncing.
func (s *Store) Edit(vid, need string, fn func(Items) error) error {
	err := s.file.Change(func(d *data) error {
		v, key, err := s.unlock(d, vid, need)
		if err != nil {
			return err
		}
		c, err := read(v, key)
		if err != nil {
			return err
		}
		now := live(c.Items)
		if err := fn(now); err != nil {
			return err
		}
		stamp(c.Items, now)
		v.Dirty = true
		return write(v, key, c)
	})
	if err == nil {
		s.Changed()
	}
	return err
}

func stamp(all, now Items) {
	for k, old := range all {
		if _, kept := now[k]; !kept && old.Kind != "" {
			all[k] = Item{ID: k, At: later(old.At)}
		}
	}
	for k, i := range now {
		if old, had := all[k]; !had || old.Kind != i.Kind || !maps.Equal(old.Data, i.Data) {
			i.At = later(old.At)
			all[k] = i
		}
	}
}

// later always moves forward, even if this device's clock is behind.
func later(than int64) int64 { return max(time.Now().UnixMilli(), than+1) }

// merge keeps the newest version of every item. Both sides reach the same
// result in any order, because ties are settled by content.
func merge(a, b Items) Items {
	out := maps.Clone(a)
	for k, i := range b {
		if old, had := out[k]; !had || newer(i, old) {
			out[k] = i
		}
	}
	return out
}

func newer(a, b Item) bool {
	if a.At != b.At {
		return a.At > b.At
	}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) > string(y)
}

func (s *Store) AddVault(name string) error {
	err := s.file.Change(func(d *data) error {
		id, err := s.ident(d)
		if err != nil {
			return err
		}
		return addVault(d, id, name)
	})
	if err == nil {
		s.Changed()
	}
	return err
}

// DropVault removes a vault from this device. Callers remove it from the
// server first when it is there.
func (s *Store) DropVault(vid string) error {
	return s.file.Change(func(d *data) error { delete(d.Vaults, vid); return nil })
}

// SealFor seals a vault's key to another person.
func (s *Store) SealFor(vid string, pub []byte) (sealed []byte, err error) {
	err = s.file.Read(func(d *data) error {
		_, key, err := s.unlock(d, vid, wire.Owner)
		if err == nil {
			sealed, err = crypt.SealTo(pub, key)
		}
		return err
	})
	return sealed, err
}

// Synced says whether a vault has reached the server.
func (s *Store) Synced(vid string) (ok bool) {
	s.file.Read(func(d *data) error { v := d.Vaults[vid]; ok = v != nil && v.Rev != 0; return nil })
	return ok
}

// Have is the server revision this device holds of each vault.
func (s *Store) Have() map[string]int64 {
	out := map[string]int64{}
	s.file.Read(func(d *data) error {
		for k, v := range d.Vaults {
			if v.Rev != 0 {
				out[k] = v.Rev
			}
		}
		return nil
	})
	return out
}

// Receive merges what the server sent. It returns the vaults this person lost,
// and those whose hosts or keys are now different.
func (s *Store) Receive(n wire.News) (lost, changed []string, err error) {
	here := map[string]bool{}
	for _, i := range n.IDs {
		here[i] = true
	}
	quiet := len(n.Vaults) == 0
	s.file.Read(func(d *data) error {
		for k, v := range d.Vaults {
			quiet = quiet && (v.Rev == 0 || here[k])
		}
		return nil
	})
	if quiet {
		return nil, nil, nil // most syncs, and worth no disk write
	}
	err = s.file.Change(func(d *data) error {
		id, err := s.ident(d)
		if err != nil {
			return err
		}
		lost, changed = nil, nil
		for k, v := range d.Vaults {
			if v.Rev != 0 && !here[k] {
				delete(d.Vaults, k)
				lost = append(lost, k)
			}
		}
		for _, r := range n.Vaults {
			in := &vault{Vault: r}
			key, err := id.OpenSealed(r.Members[id.Name].Key)
			if err != nil {
				continue // one broken vault must not stop the others
			}
			theirs, err := read(in, key)
			if err != nil {
				continue
			}
			// Merged even when nothing here is unsent, in case the server was
			// put back to an older backup.
			if old := d.Vaults[r.ID]; old != nil {
				oldKey, err := id.OpenSealed(old.Members[id.Name].Key)
				if err != nil {
					return err
				}
				mine, err := read(old, oldKey)
				if err != nil {
					return err
				}
				m := merge(theirs.Items, mine.Items)
				if !maps.EqualFunc(connecting(mine.Items), connecting(m), func(a, b Item) bool { return maps.Equal(a.Data, b.Data) }) {
					changed = append(changed, r.ID)
				}
				in.Dirty = !reflect.DeepEqual(m, theirs.Items) && wire.Allows(r.Members[id.Name].Role, wire.Edit)
				if in.Dirty {
					theirs.Items = m
					if err := write(in, key, theirs); err != nil {
						return err
					}
				}
			}
			d.Vaults[r.ID] = in
		}
		return nil
	})
	return lost, changed, err
}

// connecting is what open connections were made with.
func connecting(all Items) Items {
	out := Items{}
	for k, i := range all {
		if i.Kind == "host" || i.Kind == "key" {
			out[k] = i
		}
	}
	return out
}

// Outgoing lists the vaults with changes the server lacks.
func (s *Store) Outgoing() (out []wire.Vault) {
	s.file.Read(func(d *data) error {
		for _, v := range d.Vaults {
			if v.Dirty {
				c := v.Vault
				c.Members = maps.Clone(v.Members)
				out = append(out, c)
			}
		}
		return nil
	})
	return out
}

// Sent records that the server took a version. Changes made meanwhile stay
// marked as unsent.
func (s *Store) Sent(was wire.Vault, rev int64) error {
	return s.file.Change(func(d *data) error {
		if v := d.Vaults[was.ID]; v != nil {
			v.Rev = rev
			v.Dirty = string(v.Blob) != string(was.Blob)
		}
		return nil
	})
}

type VaultView struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Role    string            `json:"role"`
	Synced  bool              `json:"synced"`
	Members map[string]string `json:"members"`
	Items   []Item            `json:"items"`
}

// Listing is what the interface gets: secrets are replaced by a has_ flag.
func (s *Store) Listing() ([]VaultView, error) {
	out := []VaultView{}
	err := s.file.Read(func(d *data) error {
		for vid, v := range d.Vaults {
			_, key, err := s.unlock(d, vid, wire.View)
			if err != nil {
				return err
			}
			c, err := read(v, key)
			if err != nil {
				return err
			}
			w := VaultView{ID: vid, Name: c.Name, Role: v.Members[d.Name].Role, Synced: !v.Dirty, Members: map[string]string{}, Items: []Item{}}
			for n, m := range v.Members {
				w.Members[n] = m.Role
			}
			for _, i := range live(c.Items) {
				w.Items = append(w.Items, redact(i))
			}
			out = append(out, w)
		}
		return nil
	})
	return out, err
}
