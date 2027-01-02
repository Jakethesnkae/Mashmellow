package syncer

import (
	"context"
	"errors"
	"maps"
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
	settled = 30 * time.Second // the server tells us about changes, this is only to be sure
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
	Brief  bool // for the browser console, whose sign-ins should not pile up
	// Lost is called with each vault this person can no longer open.
	Lost func(vault string)
	// Changed is called with each vault whose hosts or keys changed elsewhere.
	Changed func(vault string)

	one  sync.Mutex // one sync at a time
	kick chan struct{}

	mu     sync.Mutex
	status Status
	me     wire.Me
	stop   context.CancelFunc
}

func New(s *store.Store, device string) *Syncer {
	y := &Syncer{Store: s, Device: device, Lost: func(string) {}, Changed: func(string) {}, kick: make(chan struct{}, 1), status: Status{State: Off}, stop: func() {}}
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
func (y *Syncer) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	y.mu.Lock()
	y.stop()
	y.stop = cancel
	y.mu.Unlock()
	go y.listen(ctx)
	go func() {
		wait := every
		for {
			if y.Sync(ctx) == nil {
				wait = settled
			} else {
				wait = min(max(wait, every)*2, slowest)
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

// listen syncs the moment the server has something new. The server answers
// when that happens, or after a while without news.
func (y *Syncer) listen(ctx context.Context) {
	for ctx.Err() == nil {
		server, token := y.Store.Link()
		quiet := false // whether asking again right away makes sense
		if token != "" {
			have := y.Store.Have()
			out, err := call[struct{ News bool }](ctx, server, token, "POST", "/wait", wire.Have{Have: have})
			if err == nil && out.News {
				err = y.Sync(ctx)
				quiet = err == nil && !maps.Equal(have, y.Store.Have())
			} else {
				quiet = err == nil
			}
		}
		if !quiet {
			select {
			case <-ctx.Done():
			case <-time.After(every):
			}
		}
	}
}

// Stop returns once a sync that was under way has ended.
func (y *Syncer) Stop() {
	y.mu.Lock()
	y.stop()
	y.mu.Unlock()
	y.one.Lock()
	y.one.Unlock()
}

func code(err error) int {
	var f *fault.Error
	if errors.As(err, &f) {
		return f.Code
	}
	return 0
}

// Sync fetches, merges and sends until both sides agree.
func (y *Syncer) Sync(ctx context.Context) error {
	y.one.Lock()
	defer y.one.Unlock()
	server, token := y.Store.Link()
	var err error
	next := Status{State: Off}
	switch {
	case server == "":
		y.mu.Lock()
		y.me, y.status.At = wire.Me{}, 0
		y.mu.Unlock()
	case token == "":
		next = Status{State: SignIn, Msg: "Sign in again to keep syncing."}
	default:
		next.State = OK
		if err = y.round(ctx, server, token); err != nil {
			var off offline
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case errors.As(err, &off):
				next = Status{State: Offline, Msg: "Your sync server cannot be reached. Changes are kept here and sent later."}
			case code(err) == 401:
				next = Status{State: SignIn, Msg: "Sign in again to keep syncing."}
				if _, now := y.Store.Link(); now == token { // not when a new sign-in just replaced it
					y.Store.DropToken()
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

func (y *Syncer) round(ctx context.Context, server, token string) error {
	if err := y.exchange(ctx, server, token); err != nil {
		return err
	}
	me, err := call[wire.Me](ctx, server, token, "GET", "/me", nil) // last, so it knows about this sync
	if err != nil {
		return err
	}
	y.mu.Lock()
	y.me = me
	y.mu.Unlock()
	return nil
}

func (y *Syncer) exchange(ctx context.Context, server, token string) error {
	for range 5 { // again only when another device got in between
		news, err := call[wire.News](ctx, server, token, "POST", "/sync", wire.Have{Have: y.Store.Have()})
		if err != nil {
			return err
		}
		lost, changed, err := y.Store.Receive(news)
		if err != nil {
			return err
		}
		for _, v := range lost {
			y.Lost(v)
		}
		for _, v := range changed {
			y.Changed(v)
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

// Login signs in at the server and makes this device part of that account.
func (y *Syncer) Login(ctx context.Context, server, name, password, code string) error {
	server, err := Address(server)
	if err != nil {
		return err
	}
	if err := y.free(server, name); err != nil {
		return err
	}
	s, err := call[struct{ Salt []byte }](ctx, server, "", "POST", "/salt", wire.Login{Name: name})
	if err != nil {
		return err
	}
	unlock, signIn := crypt.Stretch(password, s.Salt)
	in, err := call[wire.Session](ctx, server, "", "POST", "/login", wire.Login{Name: name, SignIn: signIn, Code: code, Device: y.Device, Brief: y.Brief})
	if err != nil {
		return err
	}
	id, err := crypt.Unlock(name, in.Account.Pub, in.Account.Priv, unlock)
	if err != nil || in.Account.Name != name {
		return fault.New(502, "The server sent an account that your password does not open.")
	}
	return y.join(ctx, in.Account, id, server, in.Token, false)
}

// free checks that this device does not already sync with something else.
func (y *Syncer) free(server, name string) error {
	if a, now, _ := y.Store.Account(); now != "" && (now != server || a.Name != name) {
		return fault.New(409, "This device already syncs with %s. Disconnect it first.", now)
	}
	return nil
}

func (y *Syncer) join(ctx context.Context, a wire.Account, id *crypt.Ident, server, token string, isNew bool) error {
	y.one.Lock()
	gone, err := y.Store.Join(a, id, server, token, isNew)
	y.one.Unlock()
	if err != nil {
		return err
	}
	for _, v := range gone {
		y.Lost(v)
	}
	// A short first sync, so the vaults are there when the window redraws.
	ctx, done := context.WithTimeout(ctx, 10*time.Second)
	defer done()
	if y.Sync(ctx) != nil {
		y.Kick()
	}
	return nil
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

// Register makes a new account on a server for this device.
func (y *Syncer) Register(ctx context.Context, server, invite, name, password string) error {
	server, err := Address(server)
	if err != nil {
		return err
	}
	if err := checkNew(name, password); err != nil {
		return err
	}
	if _, now, _ := y.Store.Account(); now != "" {
		return fault.New(409, "This device already syncs with %s. Disconnect it first.", now)
	}
	id, err := crypt.NewIdent(name)
	if err != nil {
		return err
	}
	salt := crypt.Random(16)
	unlock, signIn := crypt.Stretch(password, salt)
	a := wire.Account{Name: name, Salt: salt, Pub: id.Pub[:], Priv: id.Lock(unlock)}
	out, err := call[wire.Session](ctx, server, "", "POST", "/register", wire.Register{Account: a, SignIn: signIn, Invite: invite, Device: y.Device, Brief: y.Brief})
	if err != nil {
		return err
	}
	return y.join(ctx, a, id, server, out.Token, true)
}

// Leave stops syncing and keeps this person's own vaults on the device.
func (y *Syncer) Leave(ctx context.Context) error {
	if _, token := y.Store.Link(); token != "" {
		if err := y.Sync(ctx); err != nil && code(err) != 401 {
			return fault.New(409, "The server cannot be reached, so changes made here could be lost. Try again when it is back.")
		}
		y.Ask(ctx, "DELETE", "/devices/current", nil) // if this fails, the sign-in runs out by itself
	}
	y.one.Lock()
	gone, err := y.Store.Leave()
	y.one.Unlock()
	if err != nil {
		return err
	}
	for _, v := range gone {
		y.Lost(v)
	}
	return y.Sync(ctx)
}

// SetPassword changes the server first, so that the two never disagree for long.
func (y *Syncer) SetPassword(ctx context.Context, old, password string) error {
	a, _, _ := y.Store.Account()
	if a == nil {
		return fault.New(409, "This device has no account.")
	}
	if err := checkNew(a.Name, password); err != nil {
		return err
	}
	id, err := y.Store.Ident()
	if err != nil {
		return err
	}
	_, signIn := crypt.Stretch(old, a.Salt)
	salt := crypt.Random(16)
	unlock, next := crypt.Stretch(password, salt)
	priv := id.Lock(unlock)
	if err := y.Ask(ctx, "POST", "/password", wire.NewPassword{Old: signIn, Salt: salt, SignIn: next, Priv: priv}); err != nil {
		return err
	}
	return y.Store.SetPassword(salt, priv)
}

// Ask sends one request to the server as this person, then syncs.
func (y *Syncer) Ask(ctx context.Context, method, path string, in any) error {
	_, err := Get[struct{}](ctx, y, method, path, in)
	return err
}

func Get[T any](ctx context.Context, y *Syncer, method, path string, in any) (out T, err error) {
	server, token := y.Store.Link()
	if server == "" {
		return out, fault.New(409, "Connect this device to a sync server first.")
	}
	if token == "" {
		return out, fault.New(409, "Sign in to your sync server again first.")
	}
	out, err = call[T](ctx, server, token, method, path, in)
	y.Sync(ctx) // the interface shows the result right away
	return out, err
}

// SetMember shares a vault, or changes someone's role in it.
func (y *Syncer) SetMember(ctx context.Context, vault, name, role string) error {
	if server, _ := y.Store.Link(); server == "" {
		return fault.New(409, "Connect this device to a sync server to share vaults.")
	}
	if !y.Store.Synced(vault) {
		if err := y.Sync(ctx); err != nil {
			return err
		}
	}
	_, me := y.Status()
	pub, ok := me.People[name]
	if !ok {
		return fault.New(404, "There is no one called %s on this server.", name)
	}
	sealed, err := y.Store.SealFor(vault, pub)
	if err != nil {
		return err
	}
	return y.Ask(ctx, "PUT", "/vaults/"+url.PathEscape(vault)+"/members/"+url.PathEscape(name), wire.Member{Role: role, Key: sealed})
}

func (y *Syncer) DropMember(ctx context.Context, vault, name string) error {
	return y.Ask(ctx, "DELETE", "/vaults/"+url.PathEscape(vault)+"/members/"+url.PathEscape(name), nil)
}

func (y *Syncer) DropVault(ctx context.Context, vault string) error {
	items, err := y.Store.View(vault, wire.Owner)
	if err != nil || items == nil {
		return err
	}
	if y.Store.Synced(vault) {
		if err := y.Ask(ctx, "DELETE", "/vaults/"+url.PathEscape(vault), nil); err != nil {
			return err
		}
	}
	y.Lost(vault)
	return y.Store.DropVault(vault)
}
