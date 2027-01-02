// Package cloud is the sync server. It keeps accounts and encrypted vaults,
// and it cannot read a vault or connect to a host.
package cloud

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"path/filepath"
	"sync"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/jsonfile"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

type account struct {
	wire.Account
	Check   []byte // hash of the sign-in key, which is already random-looking
	Admin   bool
	TOTP    []byte
	Step    int64 // newest one-time code used, so each works once
	Created int64
}

type device struct {
	ID, Owner, Name string
	Token           []byte // hash
	Seen            int64
	Brief           bool
}

func (v *device) expired() bool {
	life := deviceLife
	if v.Brief {
		life = 24 * time.Hour
	}
	return time.Since(time.Unix(v.Seen, 0)) > life
}

type data struct {
	Secret   []byte // makes believable answers about accounts that do not exist
	Accounts map[string]*account
	Devices  map[string]*device
	Vaults   map[string]*wire.Vault
	Invites  map[string]int64 // hash of the code, and when it expires
}

const (
	inviteLife = 7 * 24 * time.Hour
	deviceLife = 90 * 24 * time.Hour // without a single sync
	maxVault   = 8 << 20
	maxVaults  = 200 // per owner
)

type Store struct {
	file *jsonfile.File[data]

	mu      sync.Mutex
	changed chan struct{}    // closed at the next change
	visits  map[string]visit // by device, for the overview only, so not on disk
}

type visit struct {
	at   int64
	have map[string]int64
}

// change saves, then wakes the devices that wait for news.
func (s *Store) change(fn func(*data) error) error {
	err := s.file.Change(fn)
	if err == nil {
		s.mu.Lock()
		close(s.changed)
		s.changed = make(chan struct{})
		s.mu.Unlock()
	}
	return err
}

func Open(dir string) (*Store, error) {
	path := ""
	if dir != "" {
		path = filepath.Join(dir, "mashmellow-server.json")
	}
	f, err := jsonfile.Open(path, data{Accounts: map[string]*account{}, Devices: map[string]*device{}, Vaults: map[string]*wire.Vault{}, Invites: map[string]int64{}})
	if err != nil {
		return nil, err
	}
	s := &Store{file: f, changed: make(chan struct{}), visits: map[string]visit{}}
	return s, f.Change(func(d *data) error {
		if d.Secret == nil {
			d.Secret = crypt.Random(32)
		}
		return nil
	})
}

func hash(b []byte) []byte { h := sha256.Sum256(b); return h[:] }

func (s *Store) Empty() (none bool) {
	s.file.Read(func(d *data) error { none = len(d.Accounts) == 0; return nil })
	return none
}

// Salt answers for unknown names too, always with the same salt, so that it
// does not tell who has an account.
func (s *Store) Salt(name string) (salt []byte) {
	s.file.Read(func(d *data) error {
		if a := d.Accounts[name]; a != nil {
			salt = a.Salt
			return nil
		}
		h := hmac.New(sha256.New, d.Secret)
		h.Write([]byte(name))
		salt = h.Sum(nil)[:16]
		return nil
	})
	return salt
}

func checkAccount(a wire.Account, signIn []byte) error {
	if !wire.ValidName(a.Name) {
		return fault.New(400, "Use 1 to 32 lower-case letters, digits, dots or dashes for the name.")
	}
	if len(a.Salt) != 16 || len(a.Pub) != 32 || len(a.Priv) == 0 || len(a.Priv) > 200 || len(signIn) != 32 {
		return fault.New(400, "The account details are damaged.")
	}
	return nil
}

// Register needs the setup code for the first account and an invite after that.
func (s *Store) Register(in wire.Register, setupCode string) (string, error) {
	if err := checkAccount(in.Account, in.SignIn); err != nil {
		return "", err
	}
	token := ""
	err := s.change(func(d *data) error {
		first := len(d.Accounts) == 0
		if first {
			if subtle.ConstantTimeCompare(hash([]byte(in.Invite)), hash([]byte(setupCode))) != 1 {
				return fault.New(403, "That setup code is not right. It is printed in the server's log.")
			}
		} else {
			k := hex.EncodeToString(hash([]byte(in.Invite)))
			if d.Invites[k] < time.Now().Unix() {
				return fault.New(403, "That invite code is not right or has expired.")
			}
			delete(d.Invites, k)
		}
		if d.Accounts[in.Account.Name] != nil {
			return fault.New(409, "That name is taken.")
		}
		d.Accounts[in.Account.Name] = &account{Account: in.Account, Check: hash(in.SignIn), Admin: first, Created: time.Now().Unix()}
		token = addDevice(d, in.Account.Name, in.Device, in.Brief)
		return nil
	})
	return token, err
}

func addDevice(d *data, owner, name string, brief bool) string {
	for k, v := range d.Devices {
		if v.expired() {
			delete(d.Devices, k)
		}
	}
	if len(name) > 60 {
		name = name[:60]
	}
	if name == "" {
		name = "Unnamed device"
	}
	token := hex.EncodeToString(crypt.Random(32))
	id := crypt.NewID()
	d.Devices[id] = &device{id, owner, name, hash([]byte(token)), time.Now().Unix(), brief}
	return token
}

var errLogin = fault.New(401, "That name, password or code is not right.")

func (s *Store) Login(in wire.Login) (out wire.Session, err error) {
	err = s.change(func(d *data) error {
		a := d.Accounts[in.Name]
		if a == nil || subtle.ConstantTimeCompare(a.Check, hash(in.SignIn)) != 1 {
			return errLogin
		}
		if a.TOTP != nil {
			if in.Code == "" {
				return &fault.Error{Code: 401, Msg: "Enter the code from your authenticator app.", Extra: map[string]string{"need": "code"}}
			}
			if err := useCode(a, in.Code); err != nil {
				return err
			}
		}
		out = wire.Session{Token: addDevice(d, in.Name, in.Device, in.Brief), Account: a.Account}
		return nil
	})
	return out, err
}

func useCode(a *account, code string) error {
	step := matchStep(a.TOTP, code, time.Now())
	if step == 0 || step <= a.Step {
		return fault.New(401, "That code is not right or was already used.")
	}
	a.Step = step
	return nil
}

// who finds the device behind a token.
func (s *Store) who(token string) (*device, error) {
	var out *device
	want := hash([]byte(token))
	s.file.Read(func(d *data) error {
		for _, v := range d.Devices {
			if subtle.ConstantTimeCompare(v.Token, want) == 1 && !v.expired() {
				c := *v
				out = &c
			}
		}
		return nil
	})
	if out == nil {
		return nil, fault.New(401, "Sign in again.")
	}
	if time.Since(time.Unix(out.Seen, 0)) > time.Hour { // not a disk write for every sync
		return out, s.change(func(d *data) error {
			if v := d.Devices[out.ID]; v != nil {
				v.Seen = time.Now().Unix()
			}
			return nil
		})
	}
	return out, nil
}

func (s *Store) Me(dev *device) (me wire.Me, err error) {
	err = s.file.Read(func(d *data) error {
		a := d.Accounts[dev.Owner]
		if a == nil {
			return errLogin
		}
		me = wire.Me{Name: a.Name, Admin: a.Admin, TOTP: a.TOTP != nil, Devices: []wire.Device{}, People: map[string][]byte{}}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, v := range d.Devices {
			if v.Owner != a.Name || v.expired() {
				continue
			}
			w := wire.Device{ID: v.ID, Name: v.Name, Seen: v.Seen, Current: v.ID == dev.ID}
			if last, ok := s.visits[v.ID]; ok {
				w.Seen, w.Synced = last.at, "yes"
				if behind(d, v.Owner, last.have) {
					w.Synced = "no"
				}
			}
			me.Devices = append(me.Devices, w)
		}
		for n, p := range d.Accounts {
			me.People[n] = p.Pub
		}
		return nil
	})
	return me, err
}

func (s *Store) SetPassword(dev *device, in wire.NewPassword) error {
	return s.change(func(d *data) error {
		a := d.Accounts[dev.Owner]
		if a == nil || subtle.ConstantTimeCompare(a.Check, hash(in.Old)) != 1 {
			return fault.New(403, "Your current password is not right.")
		}
		next := a.Account
		next.Salt, next.Priv = in.Salt, in.Priv
		if err := checkAccount(next, in.SignIn); err != nil {
			return err
		}
		a.Account, a.Check = next, hash(in.SignIn)
		for k, v := range d.Devices {
			if v.Owner == a.Name && k != dev.ID {
				delete(d.Devices, k)
			}
		}
		return nil
	})
}

// SetTOTP turns two-step sign-in on with a new secret, or off with none. Both
// need a current code.
func (s *Store) SetTOTP(dev *device, secret []byte, code string) error {
	return s.change(func(d *data) error {
		a := d.Accounts[dev.Owner]
		if a == nil {
			return errLogin
		}
		if a.TOTP != nil {
			if secret != nil {
				return fault.New(409, "Two-step sign-in is already on.")
			}
			if err := useCode(a, code); err != nil {
				return fault.New(403, "That code is not right or was already used.")
			}
			a.TOTP = nil
			return nil
		}
		if len(secret) < 16 || len(secret) > 64 {
			return fault.New(400, "The secret is damaged.")
		}
		a.TOTP, a.Step = secret, 0
		if err := useCode(a, code); err != nil {
			return fault.New(403, "That code is not right. Check that your phone's clock is correct.")
		}
		return nil
	})
}

func (s *Store) DropDevice(dev *device, id string) error {
	return s.change(func(d *data) error {
		if v := d.Devices[id]; v == nil || v.Owner != dev.Owner {
			return fault.New(404, "That device is not signed in.")
		}
		delete(d.Devices, id)
		return nil
	})
}

func (s *Store) admin(d *data, dev *device) error {
	if a := d.Accounts[dev.Owner]; a == nil || !a.Admin {
		return fault.New(403, "Only the server admin can do that.")
	}
	return nil
}

func (s *Store) Invite(dev *device) (string, error) {
	code := hex.EncodeToString(crypt.Random(8))
	return code, s.change(func(d *data) error {
		if err := s.admin(d, dev); err != nil {
			return err
		}
		for k, t := range d.Invites {
			if t < time.Now().Unix() {
				delete(d.Invites, k)
			}
		}
		d.Invites[hex.EncodeToString(hash([]byte(code)))] = time.Now().Add(inviteLife).Unix()
		return nil
	})
}

func (s *Store) DropAccount(dev *device, name string) error {
	return s.change(func(d *data) error {
		if err := s.admin(d, dev); err != nil {
			return err
		}
		a := d.Accounts[name]
		if a == nil {
			return fault.New(404, "There is no one called %s.", name)
		}
		if a.Admin {
			return fault.New(409, "The admin account cannot be removed.")
		}
		shared := 0
		for vid, v := range d.Vaults {
			if _, ok := v.Members[name]; !ok {
				continue
			}
			delete(v.Members, name)
			if len(v.Members) == 0 {
				delete(d.Vaults, vid)
				continue
			}
			v.Rev++
			if !v.HasOwner() {
				shared++
			}
		}
		if shared > 0 {
			return fault.New(409, "%s is the only owner of %d shared vaults. They need to add another owner first.", name, shared)
		}
		for k, v := range d.Devices {
			if v.Owner == name {
				delete(d.Devices, k)
			}
		}
		delete(d.Accounts, name)
		return nil
	})
}
