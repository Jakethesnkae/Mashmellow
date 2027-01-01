package syncer

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

const (
	every   = 10 * time.Second
	slowest = time.Minute
)

// What Status.State can be.
const (
	Off     = "off"     // this device has no server
	OK      = "ok"      // everything is on the server
	Offline = "offline" // edits wait here until the server answers
	SignIn  = "signin"  // the server no longer knows this device
	Failed  = "error"
)

type Status struct {
	State string `json:"state"`
	Msg   string `json:"msg,omitempty"`
	At    int64  `json:"at,omitempty"`
}

type Syncer struct {
	Store  *store.Store
	Device string
	// Lost is called with each vault this person can no longer open.
	Lost func(vault string)

	one  sync.Mutex // one sync at a time
	kick chan struct{}

	mu     sync.Mutex
	status Status
	me     wire.Me
	stop   context.CancelFunc
}

func New(s *store.Store, device string) *Syncer {
	y := &Syncer{Store: s, Device: device, Lost: func(string) {}, kick: make(chan struct{}, 1), status: Status{State: Off}, stop: func() {}}
	s.Changed = y.Kick
	return y
}

// Kick asks for a sync soon.
func (y *Syncer) Kick() {
	select {
	case y.kick <- struct{}{}:
	default:
	}
}

func (y *Syncer) Status() (Status, wire.Me) {
	y.mu.Lock()
	defer y.mu.Unlock()
	return y.status, y.me
}

// Start syncs in the background until Stop.
func (y *Syncer) Start(id *crypt.Ident) {
	ctx, cancel := context.WithCancel(context.Background())
	y.mu.Lock()
	y.stop()
	y.stop = cancel
	y.mu.Unlock()
	go func() {
		wait := every
		for {
			if y.Sync(ctx, id) == nil {
				wait = every
			} else {
				wait = min(wait*2, slowest)
			}
			select {
			case <-ctx.Done():
				return
			case <-y.kick:
			case <-time.After(wait):
			}
		}
	}()
}

func (y *Syncer) Stop() {
	y.mu.Lock()
	defer y.mu.Unlock()
	y.stop()
	y.me = wire.Me{}
}

func code(err error) int {
	var f *fault.Error
	if errors.As(err, &f) {
		return f.Code
	}
	return 0
}

// Sync fetches, merges and sends until both sides agree.
func (y *Syncer) Sync(ctx context.Context, id *crypt.Ident) error {
	y.one.Lock()
	defer y.one.Unlock()
	server, token := y.Store.Link(id)
	var err error
	next := Status{State: Off}
	switch {
	case server == "":
	case token == "":
		next = Status{State: SignIn, Msg: "Sign in again to keep syncing."}
	default:
		next.State = OK
		if err = y.round(ctx, id, server, token); err != nil {
			var off offline
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case errors.As(err, &off):
				next = Status{State: Offline, Msg: "Your sync server cannot be reached. Changes are kept here and sent later."}
			case code(err) == 401:
				next = Status{State: SignIn, Msg: "Sign in again to keep syncing."}
				if _, now := y.Store.Link(id); now == token { // not when a new sign-in just replaced it
					y.Store.SetLink(id, server, "")
				}
			default:
				next = Status{State: Failed, Msg: err.Error()}
			}
		}
	}
	y.mu.Lock()
	defer y.mu.Unlock()
	next.At = y.status.At
	if next.State == OK {
		next.At = time.Now().Unix()
	}
	y.status = next
	return err
}

func (y *Syncer) round(ctx context.Context, id *crypt.Ident, server, token string) error {
	me, err := call[wire.Me](ctx, server, token, "GET", "/me", nil)
	if err != nil {
		return err
	}
	y.mu.Lock()
	y.me = me
	y.mu.Unlock()
	for range 5 { // again only when another device got in between
		news, err := call[wire.News](ctx, server, token, "POST", "/sync", wire.Have{Have: y.Store.Have()})
		if err != nil {
			return err
		}
		lost, err := y.Store.Receive(id, news)
		if err != nil {
			return err
		}
		for _, v := range lost {
			y.Lost(v)
		}
		stale := false
		for _, v := range y.Store.Outgoing() {
			out, err := call[wire.Vault](ctx, server, token, "PUT", "/vaults/"+v.ID, v)
			if c := code(err); c == 409 || c == 403 || c == 404 { // what changed arrives with the next round
				stale = true
				continue
			}
			if err != nil {
				return err
			}
			if err := y.Store.Sent(v, out.Rev); err != nil {
				return err
			}
		}
		if !stale {
			return nil
		}
	}
	return errors.New("other devices keep changing the same vault, trying again shortly")
}

// Login signs in at the server and makes this device ready for that account.
func (y *Syncer) Login(ctx context.Context, server, name, password, code string) (*crypt.Ident, error) {
	server, err := Address(server)
	if err != nil {
		return nil, err
	}
	s, err := call[struct{ Salt []byte }](ctx, server, "", "POST", "/salt", wire.Login{Name: name})
	if err != nil {
		return nil, err
	}
	unlock, signIn := crypt.Stretch(password, s.Salt)
	in, err := call[wire.Session](ctx, server, "", "POST", "/login", wire.Login{Name: name, SignIn: signIn, Code: code, Device: y.Device})
	if err != nil {
		return nil, err
	}
	id, err := crypt.Unlock(name, in.Account.Pub, in.Account.Priv, unlock)
	if err != nil || in.Account.Name != name {
		return nil, fault.New(502, "The server sent an account that your password does not open.")
	}
	if err := y.Store.Adopt(in.Account, server); err != nil {
		return nil, err
	}
	return id, y.Store.SetLink(id, server, in.Token)
}

func checkNew(name, password string) error {
	if !wire.ValidName(name) {
		return fault.New(400, "Use 1 to 32 lower-case letters, digits, dots or dashes for the name.")
	}
	if len(password) < 10 {
		return fault.New(400, "Use a password of at least 10 characters.")
	}
	return nil
}

// Create makes a new account on this device, and on the server if one is given.
func (y *Syncer) Create(ctx context.Context, server, invite, name, password string) (*crypt.Ident, error) {
	if err := checkNew(name, password); err != nil {
		return nil, err
	}
	if a, _ := y.Store.Account(); a != nil {
		return nil, fault.New(409, "This device is already set up.")
	}
	a := wire.Account{Name: name, Salt: crypt.Random(16)}
	unlock, signIn := crypt.Stretch(password, a.Salt)
	id, priv, err := crypt.NewIdent(name, unlock)
	if err != nil {
		return nil, err
	}
	a.Pub, a.Priv = id.Pub[:], priv
	token := ""
	if server != "" {
		if server, token, err = y.register(ctx, server, invite, a, signIn); err != nil {
			return nil, err
		}
	}
	if err := y.Store.Create(a, id); err != nil {
		return nil, err
	}
	return id, y.Store.SetLink(id, server, token)
}

func (y *Syncer) register(ctx context.Context, server, invite string, a wire.Account, signIn []byte) (string, string, error) {
	server, err := Address(server)
	if err != nil {
		return "", "", err
	}
	out, err := call[wire.Session](ctx, server, "", "POST", "/register", wire.Register{Account: a, SignIn: signIn, Invite: invite, Device: y.Device})
	return server, out.Token, err
}

// Connect adds a server to an account that so far lived on this device only.
func (y *Syncer) Connect(ctx context.Context, id *crypt.Ident, server, invite, password string) error {
	a, now := y.Store.Account()
	if now != "" {
		return fault.New(409, "This device already syncs with %s.", now)
	}
	unlock, signIn := crypt.Stretch(password, a.Salt)
	if _, err := y.Store.Unlock(unlock); err != nil {
		return fault.New(403, "That password is not right.")
	}
	server, token, err := y.register(ctx, server, invite, *a, signIn)
	if err != nil {
		return err
	}
	defer y.Kick()
	return y.Store.SetLink(id, server, token)
}

// SetPassword changes the server first, so that the two never disagree for long.
func (y *Syncer) SetPassword(ctx context.Context, id *crypt.Ident, old, password string) error {
	if err := checkNew(id.Name, password); err != nil {
		return err
	}
	a, server := y.Store.Account()
	unlock, signIn := crypt.Stretch(old, a.Salt)
	if _, err := y.Store.Unlock(unlock); err != nil {
		return fault.New(403, "Your current password is not right.")
	}
	salt := crypt.Random(16)
	unlock, next := crypt.Stretch(password, salt)
	priv := id.Lock(unlock)
	if server != "" {
		if err := y.Ask(ctx, id, "POST", "/password", wire.NewPassword{Old: signIn, Salt: salt, SignIn: next, Priv: priv}); err != nil {
			return err
		}
	}
	return y.Store.SetPassword(salt, priv)
}

// Ask sends one request to the server as this person, then syncs.
func (y *Syncer) Ask(ctx context.Context, id *crypt.Ident, method, path string, in any) error {
	_, err := Get[struct{}](ctx, y, id, method, path, in)
	return err
}

func Get[T any](ctx context.Context, y *Syncer, id *crypt.Ident, method, path string, in any) (out T, err error) {
	server, token := y.Store.Link(id)
	if server == "" {
		return out, fault.New(409, "Connect this device to a sync server first.")
	}
	if token == "" {
		return out, fault.New(409, "Sign in to your sync server again first.")
	}
	out, err = call[T](ctx, server, token, method, path, in)
	y.Sync(ctx, id) // the interface shows the result right away
	return out, err
}

// SetMember shares a vault, or changes someone's role in it.
func (y *Syncer) SetMember(ctx context.Context, id *crypt.Ident, vault, name, role string) error {
	if server, _ := y.Store.Link(id); server == "" {
		return fault.New(409, "Connect this device to a sync server to share vaults.")
	}
	if !y.Store.Synced(vault) {
		if err := y.Sync(ctx, id); err != nil {
			return err
		}
	}
	_, me := y.Status()
	pub, ok := me.People[name]
	if !ok {
		return fault.New(404, "There is no one called %s on this server.", name)
	}
	sealed, err := y.Store.SealFor(id, vault, pub)
	if err != nil {
		return err
	}
	return y.Ask(ctx, id, "PUT", "/vaults/"+url.PathEscape(vault)+"/members/"+url.PathEscape(name), wire.Member{Role: role, Key: sealed})
}

func (y *Syncer) DropMember(ctx context.Context, id *crypt.Ident, vault, name string) error {
	return y.Ask(ctx, id, "DELETE", "/vaults/"+url.PathEscape(vault)+"/members/"+url.PathEscape(name), nil)
}

func (y *Syncer) DropVault(ctx context.Context, id *crypt.Ident, vault string) error {
	items, err := y.Store.View(id, vault, wire.Owner)
	if err != nil || items == nil {
		return err
	}
	if y.Store.Synced(vault) {
		if err := y.Ask(ctx, id, "DELETE", "/vaults/"+url.PathEscape(vault), nil); err != nil {
			return err
		}
	}
	y.Lost(vault)
	return y.Store.DropVault(vault)
}
