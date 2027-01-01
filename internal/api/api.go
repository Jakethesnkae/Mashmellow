// Package api is what the interface talks to. In the apps it runs on the
// device itself, in the browser console inside the page.
package api

import (
	"crypto/subtle"
	"encoding/hex"
	"io/fs"
	"net/http"
	"sync"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/httpx"
	"github.com/Jakethesnkae/Mashmellow/internal/remote"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
	"github.com/Jakethesnkae/Mashmellow/internal/syncer"
)

const (
	cookieName = "mashmellow"
	small      = 1 << 20
)

type API struct {
	store  *store.Store
	sync   *syncer.Syncer
	remote *remote.Manager
	// console is the browser console: no SSH, and the page itself is the session.
	console bool

	login sync.Mutex // one sign-in at a time
	mu    sync.Mutex
	id    *crypt.Ident // unlocked account, nil while signed out
	token string       // what this device's own window must present
}

type route func(r *http.Request, id *crypt.Ident) (any, error)

func New(s *store.Store, y *syncer.Syncer, m *remote.Manager, console bool, web fs.FS) http.Handler {
	a := &API{store: s, sync: y, remote: m, console: console}
	y.Lost = m.End
	mux := http.NewServeMux()
	a.accountRoutes(mux)
	a.vaultRoutes(mux)
	if !console {
		a.hostRoutes(mux)
		a.fileRoutes(mux)
		mux.Handle("/", http.FileServerFS(web))
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { httpx.Error(w, fault.New(404, "No such address.")) })
	return httpx.Headers(http.NewCrossOriginProtection().Handler(mux))
}

func (a *API) who(r *http.Request) *crypt.Ident {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.id == nil || a.console {
		return a.id
	}
	// Other programs on this device can reach the port, so they need the token.
	c, err := r.Cookie(cookieName)
	if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(a.token)) != 1 {
		return nil
	}
	return a.id
}

func (a *API) start(w http.ResponseWriter, id *crypt.Ident) {
	token := hex.EncodeToString(crypt.Random(32))
	a.mu.Lock()
	a.id, a.token = id, token
	a.mu.Unlock()
	a.sync.Start(id)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

// lock signs out: the key leaves memory and everything open ends.
func (a *API) lock() {
	a.sync.Stop()
	a.remote.Shutdown()
	a.mu.Lock()
	a.id, a.token = nil, ""
	a.mu.Unlock()
}

func (a *API) auth(fn route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := a.who(r)
		if id == nil {
			httpx.Error(w, fault.New(401, "Sign in first."))
			return
		}
		out, err := fn(r, id)
		if err != nil {
			httpx.Error(w, err)
			return
		}
		httpx.JSON(w, 200, out)
	}
}

func body[T any](r *http.Request) (T, error) { return httpx.Body[T](nil, r, small) }
