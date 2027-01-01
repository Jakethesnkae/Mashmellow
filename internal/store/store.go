// Package store is what one device keeps: one person's account, their vaults
// and this device's session logs. Everything that matters is encrypted with
// keys that need the person's password.
package store

import (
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
}

type data struct {
	Account *wire.Account
	Vaults  map[string]*vault
	Local   []byte // logs, and host keys trusted by someone who may not edit
	Server  string
	Token   []byte
}

type Store struct {
	dir  string
	file *jsonfile.File[data]
	// Changed is called after every change a person made.
	Changed func()
}

// Open uses a folder, or only memory when dir is empty.
func Open(dir string) (*Store, error) {
	path := ""
	if dir != "" {
		path = filepath.Join(dir, "mashmellow.json")
		if err := os.MkdirAll(filepath.Join(dir, "recordings"), 0o700); err != nil {
			return nil, err
		}
	}
	f, err := jsonfile.Open(path, data{Vaults: map[string]*vault{}})
	return &Store{dir: dir, file: f, Changed: func() {}}, err
}

func (s *Store) RecordingPath(id string) string {
	return filepath.Join(s.dir, "recordings", filepath.Base(id))
}

// Account is nil until the device is set up.
func (s *Store) Account() (a *wire.Account, server string) {
	s.file.Read(func(d *data) error {
		if d.Account != nil {
			c := *d.Account
			a = &c
		}
		server = d.Server
		return nil
	})
	return a, server
}

// Create starts a new account on this device, with one vault.
func (s *Store) Create(a wire.Account, id *crypt.Ident) error {
	return s.file.Change(func(d *data) error {
		if d.Account != nil {
			return fault.New(409, "This device is already set up.")
		}
		d.Account = &a
		return addVault(d, id, "Personal")
	})
}

// Adopt takes over an account from the server. Vaults follow with the next sync.
func (s *Store) Adopt(a wire.Account, server string) error {
	return s.file.Change(func(d *data) error {
		if d.Account != nil && (d.Account.Name != a.Name || string(d.Account.Pub) != string(a.Pub)) {
			return fault.New(409, "This device belongs to another account, %s. Remove it from this device first.", d.Account.Name)
		}
		d.Account, d.Server = &a, server
		return nil
	})
}

var ErrPassword = fault.New(401, "That password is not right.")

func (s *Store) Unlock(unlock []byte) (*crypt.Ident, error) {
	a, _ := s.Account()
	if a == nil {
		return nil, fault.New(409, "This device is not set up yet.")
	}
	id, err := crypt.Unlock(a.Name, a.Pub, a.Priv, unlock)
	if err != nil {
		return nil, ErrPassword
	}
	return id, nil
}

// SetLink remembers the server and this device's token. An empty token means
// the person has to sign in again.
func (s *Store) SetLink(id *crypt.Ident, server, token string) error {
	return s.file.Change(func(d *data) error {
		d.Server, d.Token = server, nil
		if token != "" {
			d.Token = crypt.Seal(id.LocalKey(), "token", []byte(token))
		}
		return nil
	})
}

func (s *Store) Link(id *crypt.Ident) (server, token string) {
	s.file.Read(func(d *data) error {
		server = d.Server
		if b, err := crypt.Open(id.LocalKey(), "token", d.Token); err == nil {
			token = string(b)
		}
		return nil
	})
	return server, token
}

func (s *Store) SetPassword(salt, priv []byte) error {
	return s.file.Change(func(d *data) error {
		if d.Account == nil {
			return ErrPassword
		}
		d.Account.Salt, d.Account.Priv = salt, priv
		return nil
	})
}

// Wipe removes the account and its recordings from this device only.
func (s *Store) Wipe() error {
	if err := s.file.Change(func(d *data) error { *d = data{Vaults: map[string]*vault{}}; return nil }); err != nil || s.dir == "" {
		return err
	}
	old, err := os.ReadDir(filepath.Join(s.dir, "recordings"))
	if err != nil {
		return err
	}
	for _, f := range old {
		os.Remove(s.RecordingPath(f.Name()))
	}
	return nil
}
