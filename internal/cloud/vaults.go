package cloud

import (
	"encoding/json"

	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

// News answers a device that says which revisions it has.
func (s *Store) News(dev *device, have map[string]int64) (wire.News, error) {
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

var errStale = fault.New(409, "Another device changed this vault first.")

// Put stores a new version if the device had seen the latest one. Members of
// an existing vault are left as they are.
func (s *Store) Put(dev *device, in wire.Vault) (rev int64, err error) {
	if len(in.Blob) == 0 || len(in.Blob) > maxVault {
		return 0, fault.New(413, "That vault is too large.")
	}
	return rev, s.file.Change(func(d *data) error {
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
	return s.file.Change(func(d *data) error {
		if err := may(d.Vaults[vid], dev, wire.Owner); err != nil {
			return err
		}
		delete(d.Vaults, vid)
		return nil
	})
}

func (s *Store) SetMember(dev *device, vid, name string, m wire.Member) error {
	return s.file.Change(func(d *data) error {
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
	return s.file.Change(func(d *data) error {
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
