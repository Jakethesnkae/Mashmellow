// Package api is what the interface talks to. In the apps it runs on the
// device itself, in the browser console inside the page.
package api

import (
	"crypto/subtle"
	"io/fs"
	"net/http"
	"runtime"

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
	// key lets this device's own window in, and keeps other programs out. The
	// browser console has none: there, all of this runs inside the page.
	key string
}

type route func(r *http.Request) (any, error)

func New(s *store.Store, y *syncer.Syncer, m *remote.Manager, key string, web fs.FS) http.Handler {
	a := &API{store: s, sync: y, remote: m, key: key}
	y.Lost, y.Changed = m.End, m.Refresh
	mux := http.NewServeMux()
	a.accountRoutes(mux)
	a.vaultRoutes(mux)
	if !a.console() {
		a.hostRoutes(mux)
		a.fileRoutes(mux)
		pages := http.FileServerFS(web)
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if given := r.URL.Query().Get("key"); given != "" && a.isKey(given) {
				// Browsers count this device's own address as secure, apart from the iPhone's.
				http.SetCookie(w, &http.Cookie{Name: cookieName, Value: key, Path: "/", HttpOnly: true, Secure: runtime.GOOS != "ios", SameSite: http.SameSiteStrictMode})
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			pages.ServeHTTP(w, r)
		})
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { httpx.Error(w, fault.New(404, "No such address.")) })
	return httpx.Headers(http.NewCrossOriginProtection().Handler(mux))
}

func (a *API) console() bool { return a.key == "" }

func (a *API) isKey(s string) bool { return subtle.ConstantTimeCompare([]byte(s), []byte(a.key)) == 1 }

// mine says whether a request comes from this device's own window.
func (a *API) mine(r *http.Request) bool {
	if a.console() {
		return true
	}
	c, err := r.Cookie(cookieName)
	return err == nil && a.isKey(c.Value)
}

var errClosed = &fault.Error{Code: 401, Msg: "Open Mashmellow from its app.", Extra: map[string]string{"closed": "1"}}

func (a *API) auth(fn route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.mine(r) {
			httpx.Error(w, errClosed)
			return
		}
		out, err := fn(r)
		if err != nil {
			httpx.Error(w, err)
			return
		}
		httpx.JSON(w, 200, out)
	}
}

func body[T any](r *http.Request) (T, error) { return httpx.Body[T](nil, r, small) }
