// Package store is what one device keeps: its vaults and its session logs.
//
// A device works by itself from the first start, with a random key of its own
// in device.key. Syncing is an extra: then the device takes on the identity of
// an account, and the same vaults open on the person's other devices.
package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/jsonfile"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

type vault struct {
	wire.Vault
	Dirty bool `json:"dirty,omitempty"` // has changes the server lacks
	Been  bool `json:"been,omitempty"`  // was on a server once, so its ID may be taken there
}

type data struct {
	Name      string // who this device is in its vaults
	Pub, Priv []byte // Priv is locked with the device's key

	Account *wire.Account // only while syncing, as are the next two
	Server  string
	Token   []byte

	Vaults map[string]*vault
	Local  []byte // logs, and host keys trusted by someone who may not edit
}

type Store struct {
	dir  string
	key  []byte // this device's own
	file *jsonfile.File[data]
	// Changed is called after every change a person made.
	Changed func()
}

// Open uses a folder, or only memory when dir is empty.
func Open(dir string) (*Store, error) {
	s := &Store{dir: dir, key: crypt.Random(32), Changed: func() {}}
	path := ""
	if dir != "" {
		path = filepath.Join(dir, "mashmellow.json")
		if err := os.MkdirAll(filepath.Join(dir, "recordings"), 0o700); err != nil {
			return nil, err
		}
		if err := s.loadKey(filepath.Join(dir, "device.key")); err != nil {
			return nil, err
		}
	}
	var err error
	if s.file, err = jsonfile.Open(path, data{Vaults: map[string]*vault{}}); err != nil {
		return nil, err
	}
	return s, s.begin()
}

// shortcut: the key is a file next to the vaults, as safe as the keys in
// ~/.ssh. Move it to the system's keychain to protect it from other programs.
func (s *Store) loadKey(path string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return jsonfile.Write(path, s.key)
	}
	if err == nil && len(b) != 32 {
		err = fmt.Errorf("%s is damaged", path)
	}
	s.key = b
	return err
}

// begin gives a new device its identity and its first vault.
func (s *Store) begin() error {
	fresh := false
	err := s.file.Read(func(d *data) error {
		fresh = d.Priv == nil && d.Account == nil
		if _, err := s.ident(d); err != nil && !fresh && d.Account == nil {
			return errors.New("device.key does not belong to the vaults next to it. Put the right one back")
		}
		return nil
	})
	if err != nil || !fresh {
		return err
	}
	id, err := crypt.NewIdent("me")
	if err != nil {
		return err
	}
	return s.file.Change(func(d *data) error {
		s.become(d, id)
		return addVault(d, id, "Personal")
	})
}

func (s *Store) become(d *data, id *crypt.Ident) {
	d.Name, d.Pub, d.Priv = id.Name, id.Pub[:], id.Lock(s.key)
}

var ErrLocked = fault.New(403, "Enter your password to open your vaults on this device.")

func (s *Store) ident(d *data) (*crypt.Ident, error) {
	id, err := crypt.Unlock(d.Name, d.Pub, d.Priv, s.key)
	if err != nil {
		return nil, ErrLocked
	}
	return id, nil
}

// Key encrypts what never leaves this device.
func (s *Store) Key() []byte { return s.key }

func (s *Store) RecordingPath(id string) string {
	return filepath.Join(s.dir, "recordings", filepath.Base(id))
}

// Account is nil while this device does not sync. It is locked when its files
// came from another device without the key, and then needs the password once.
func (s *Store) Account() (a *wire.Account, server string, locked bool) {
	s.file.Read(func(d *data) error {
		if d.Account != nil {
			c := *d.Account
			a = &c
		}
		server = d.Server
		_, err := s.ident(d)
		locked = err != nil
		return nil
	})
	return a, server, locked
}

func (s *Store) Ident() (id *crypt.Ident, err error) {
	err = s.file.Read(func(d *data) error { id, err = s.ident(d); return err })
	return id, err
}

// Unlock opens the account's vaults with the password instead of device.key.
func (s *Store) Unlock(unlock []byte) error {
	return s.file.Change(func(d *data) error {
		if d.Account == nil {
			return fault.New(409, "This device has no account.")
		}
		id, err := crypt.Unlock(d.Account.Name, d.Account.Pub, d.Account.Priv, unlock)
		if err != nil {
			return fault.New(403, "That password is not right.")
		}
		s.become(d, id)
		if _, err := s.readLocal(d); err != nil {
			d.Local = nil // logs of the other device, which only that one can read
		}
		if d.Server == "" {
			d.Account = nil
		}
		return nil
	})
}

// Join makes this device part of an account. Vaults that were only here come
// along, and are sent with the next sync. It returns the vaults whose ID changed.
func (s *Store) Join(a wire.Account, id *crypt.Ident, server, token string, isNew bool) (gone []string, err error) {
	err = s.file.Change(func(d *data) error {
		gone = nil
		old, err := s.ident(d)
		if err != nil {
			return err
		}
		if !bytes.Equal(old.Pub[:], id.Pub[:]) {
			if gone, err = rehome(d, old, id, isNew); err != nil {
				return err
			}
		}
		s.become(d, id)
		d.Account, d.Server, d.Token = &a, server, crypt.Seal(s.key, "token", []byte(token))
		return nil
	})
	return gone, err
}

func rehome(d *data, old, id *crypt.Ident, isNew bool) (gone []string, err error) {
	for k, v := range d.Vaults {
		key, err := old.OpenSealed(v.Members[old.Name].Key)
		if err != nil {
			return nil, err
		}
		c, err := read(v, key)
		if err != nil {
			return nil, err
		}
		if !isNew && len(live(c.Items)) == 0 {
			delete(d.Vaults, k) // the account has vaults already
			continue
		}
		if !isNew && c.Name == "Personal" {
			c.Name = "From this device"
		}
		if v.Been {
			delete(d.Vaults, k)
			gone = append(gone, k)
			v.ID = crypt.NewID()
			d.Vaults[v.ID] = v
		}
		sealed, err := crypt.SealTo(id.Pub[:], key)
		if err != nil {
			return nil, err
		}
		v.Members = map[string]wire.Member{id.Name: {Role: wire.Owner, Key: sealed}}
		v.Rev, v.Dirty, v.Been = 0, true, false
		if err := write(v, key, c); err != nil {
			return nil, err
		}
	}
	return gone, nil
}

// Leave stops syncing. This person's own vaults stay on the device, vaults
// that others share with them go.
func (s *Store) Leave() (gone []string, err error) {
	err = s.file.Change(func(d *data) error {
		gone = nil
		for k, v := range d.Vaults {
			me := v.Members[d.Name]
			if me.Role != wire.Owner {
				delete(d.Vaults, k)
				gone = append(gone, k)
				continue
			}
			v.Members = map[string]wire.Member{d.Name: me}
			v.Been, v.Rev, v.Dirty = v.Been || v.Rev != 0, 0, true
		}
		d.Account, d.Server, d.Token = nil, "", nil
		if len(d.Vaults) > 0 {
			return nil
		}
		id, err := s.ident(d)
		if err != nil {
			return err
		}
		return addVault(d, id, "Personal")
	})
	return gone, err
}

// Link is the server and this device's token. Without a token the person has
// to sign in again.
func (s *Store) Link() (server, token string) {
	s.file.Read(func(d *data) error {
		server = d.Server
		if b, err := crypt.Open(s.key, "token", d.Token); err == nil {
			token = string(b)
		}
		return nil
	})
	return server, token
}

func (s *Store) DropToken() error {
	return s.file.Change(func(d *data) error { d.Token = nil; return nil })
}

func (s *Store) SetPassword(salt, priv []byte) error {
	return s.file.Change(func(d *data) error {
		if d.Account != nil {
			d.Account.Salt, d.Account.Priv = salt, priv
		}
		return nil
	})
}
