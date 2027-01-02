package cloud

import (
	"context"
	"encoding/json"
	"maps"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

// News answers a device that says which revisions it has.
func (s *Store) News(dev *device, have map[string]int64) (wire.News, error) {
	s.visit(dev, have)
	n := wire.News{IDs: []string{}, Vaults: []wire.Vault{}}
	err := s.file.Read(func(d *data) error {
		for id, v := range d.Vaults {
			if _, ok := v.Members[dev.Owner]; !ok {
				continue
			}
			n.IDs = append(n.IDs, id)
			if have[id] != v.Rev {
				c := *v
				c.Members = map[string]wire.Member{}
				for name, m := range v.Members {
					if name != dev.Owner {
						m.Key = nil // of no use to anyone else
					}
					c.Members[name] = m
				}
				n.Vaults = append(n.Vaults, c)
			}
		}
		return nil
	})
	return n, err
}

func (s *Store) visit(dev *device, have map[string]int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.visits[dev.ID] = visit{time.Now().Unix(), have}
}

// behind says whether a device with these revisions has something to fetch.
func behind(d *data, owner string, have map[string]int64) bool {
	n := 0
	for id, v := range d.Vaults {
		if _, ok := v.Members[owner]; ok {
			n++
			if have[id] != v.Rev {
				return true
			}
		}
	}
	return n != len(have)
}

// Wait returns true once there is something new for a device, or false after a
// while without news. Proxies cut connections that are silent for much longer.
func (s *Store) Wait(ctx context.Context, dev *device, have map[string]int64) (bool, error) {
	s.visit(dev, have)
	timeout := time.NewTimer(25 * time.Second)
	defer timeout.Stop()
	for {
		s.mu.Lock()
		changed := s.changed
		s.mu.Unlock()
		news := false
		err := s.file.Read(func(d *data) error {
			if d.Devices[dev.ID] == nil {
				return fault.New(401, "Sign in again.")
			}
			news = behind(d, dev.Owner, have)
			return nil
		})
		if err != nil || news {
			return news, err
		}
		select {
		case <-changed:
		case <-timeout.C:
			return false, nil
		case <-ctx.Done():
			return false, nil // it went away, so nobody reads this
		}
	}
}

var errStale = fault.New(409, "Another device changed this vault first.")

// Put stores a new version if the device had seen the latest one. Members of
// an existing vault are left as they are.
func (s *Store) Put(dev *device, in wire.Vault) (rev int64, err error) {
	if len(in.Blob) == 0 || len(in.Blob) > maxVault {
		return 0, fault.New(413, "That vault is too large.")
	}
	err = s.change(func(d *data) error {
		v := d.Vaults[in.ID]
		if v == nil {
			if in.Rev != 0 {
				return fault.New(404, "That vault was deleted.")
			}
			owned := 0
			for _, o := range d.Vaults {
				if o.Members[dev.Owner].Role == wire.Owner {
					owned++
				}
			}
			m, ok := in.Members[dev.Owner]
			if len(in.ID) != 24 || len(in.Members) != 1 || !ok || m.Role != wire.Owner || len(m.Key) == 0 || len(m.Key) > 200 || owned >= maxVaults {
				return fault.New(400, "That vault cannot be added.")
			}
			rev = 1
			d.Vaults[in.ID] = &wire.Vault{ID: in.ID, Rev: rev, Members: in.Members, Blob: in.Blob}
			return nil
		}
		if err := may(v, dev, wire.Edit); err != nil {
			return err
		}
		if v.Rev != in.Rev {
			return errStale
		}
		v.Blob = in.Blob
		v.Rev++
		rev = v.Rev
		return nil
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if last, ok := s.visits[dev.ID]; ok && err == nil {
		last.have = maps.Clone(last.have)
		if last.have == nil {
			last.have = map[string]int64{}
		}
		last.have[in.ID] = rev
		s.visits[dev.ID] = last
	}
	return rev, err
}

func may(v *wire.Vault, dev *device, need string) error {
	if v == nil || v.Members[dev.Owner].Role == "" {
		return fault.New(404, "That vault is gone or is no longer shared with you.")
	}
	if !wire.Allows(v.Members[dev.Owner].Role, need) {
		return fault.New(403, "Your role in this vault does not allow that.")
	}
	return nil
}

func (s *Store) DropVault(dev *device, vid string) error {
	return s.change(func(d *data) error {
		if err := may(d.Vaults[vid], dev, wire.Owner); err != nil {
			return err
		}
		delete(d.Vaults, vid)
		return nil
	})
}

func (s *Store) SetMember(dev *device, vid, name string, m wire.Member) error {
	return s.change(func(d *data) error {
		v := d.Vaults[vid]
		if err := may(v, dev, wire.Owner); err != nil {
			return err
		}
		if d.Accounts[name] == nil {
			return fault.New(404, "There is no one called %s on this server.", name)
		}
		if !wire.ValidRole(m.Role) || len(m.Key) == 0 || len(m.Key) > 200 {
			return fault.New(400, "That role is not known.")
		}
		v.Members[name] = m
		v.Rev++
		if !v.HasOwner() {
			return fault.New(409, "A vault needs at least one owner.")
		}
		return nil
	})
}

func (s *Store) DropMember(dev *device, vid, name string) error {
	return s.change(func(d *data) error {
		v, need := d.Vaults[vid], wire.Owner
		if name == dev.Owner {
			need = wire.View // anyone may leave
		}
		if err := may(v, dev, need); err != nil {
			return err
		}
		delete(v.Members, name)
		v.Rev++
		if !v.HasOwner() {
			return fault.New(409, "A vault needs at least one owner.")
		}
		return nil
	})
}

// Backup is the whole data file. Vaults in it are still encrypted.
func (s *Store) Backup(dev *device) (out []byte, err error) {
	err = s.file.Read(func(d *data) error {
		if err := s.admin(d, dev); err != nil {
			return err
		}
		out, err = json.Marshal(d)
		return err
	})
	return out, err
}
