package cloud

import (
	"encoding/hex"
	"io/fs"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/httpx"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

const small = 64 << 10

type Server struct {
	store     *Store
	setupCode string

	mu    sync.Mutex
	fails map[string][]time.Time
}

// route handles a request from a signed-in device.
type route func(w http.ResponseWriter, r *http.Request, dev *device) (any, error)

// Handler serves the sync API under /v1/ and the browser console on the rest.
func Handler(s *Store, setupCode string, pages ...fs.FS) http.Handler {
	a := &Server{store: s, setupCode: setupCode, fails: map[string][]time.Time{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /v1/hello", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, 200, map[string]any{"mashmellow": 1, "setup": s.Empty()})
	})
	mux.HandleFunc("POST /v1/salt", a.open(func(w http.ResponseWriter, r *http.Request) (any, error) {
		in, err := httpx.Body[wire.Login](w, r, small)
		return map[string][]byte{"salt": s.Salt(in.Name)}, err
	}))
	mux.HandleFunc("POST /v1/register", a.open(func(w http.ResponseWriter, r *http.Request) (any, error) {
		in, err := httpx.Body[wire.Register](w, r, small)
		if err != nil {
			return nil, err
		}
		return a.guard(r, " register", func() (any, error) {
			token, err := s.Register(in, setupCode)
			return wire.Session{Token: token, Account: in.Account}, err
		})
	}))
	mux.HandleFunc("POST /v1/login", a.open(func(w http.ResponseWriter, r *http.Request) (any, error) {
		in, err := httpx.Body[wire.Login](w, r, small)
		if err != nil {
			return nil, err
		}
		return a.guard(r, in.Name, func() (any, error) { return s.Login(in) })
	}))

	mux.HandleFunc("GET /v1/me", a.auth(func(_ http.ResponseWriter, _ *http.Request, dev *device) (any, error) { return s.Me(dev) }))
	mux.HandleFunc("POST /v1/sync", a.auth(func(w http.ResponseWriter, r *http.Request, dev *device) (any, error) {
		in, err := httpx.Body[wire.Have](w, r, small)
		if err != nil {
			return nil, err
		}
		return s.News(dev, in.Have)
	}))
	mux.HandleFunc("POST /v1/wait", a.auth(func(w http.ResponseWriter, r *http.Request, dev *device) (any, error) {
		in, err := httpx.Body[wire.Have](w, r, small)
		if err != nil {
			return nil, err
		}
		news, err := s.Wait(r.Context(), dev, in.Have)
		return map[string]bool{"news": news}, err
	}))
	mux.HandleFunc("PUT /v1/vaults/{v}", a.auth(func(w http.ResponseWriter, r *http.Request, dev *device) (any, error) {
		in, err := httpx.Body[wire.Vault](w, r, maxVault*3/2)
		if err != nil {
			return nil, err
		}
		in.ID = r.PathValue("v")
		rev, err := s.Put(dev, in)
		return wire.Vault{ID: in.ID, Rev: rev}, err
	}))
	mux.HandleFunc("DELETE /v1/vaults/{v}", a.auth(func(_ http.ResponseWriter, r *http.Request, dev *device) (any, error) {
		return nil, s.DropVault(dev, r.PathValue("v"))
	}))
	mux.HandleFunc("PUT /v1/vaults/{v}/members/{name}", a.auth(func(w http.ResponseWriter, r *http.Request, dev *device) (any, error) {
		in, err := httpx.Body[wire.Member](w, r, small)
		if err != nil {
			return nil, err
		}
		return nil, s.SetMember(dev, r.PathValue("v"), r.PathValue("name"), in)
	}))
	mux.HandleFunc("DELETE /v1/vaults/{v}/members/{name}", a.auth(func(_ http.ResponseWriter, r *http.Request, dev *device) (any, error) {
		return nil, s.DropMember(dev, r.PathValue("v"), r.PathValue("name"))
	}))
	mux.HandleFunc("POST /v1/password", a.auth(func(w http.ResponseWriter, r *http.Request, dev *device) (any, error) {
		in, err := httpx.Body[wire.NewPassword](w, r, small)
		if err != nil {
			return nil, err
		}
		return a.guard(r, dev.Owner, func() (any, error) { return nil, s.SetPassword(dev, in) })
	}))
	mux.HandleFunc("POST /v1/totp", a.auth(func(w http.ResponseWriter, r *http.Request, dev *device) (any, error) {
		in, err := httpx.Body[struct {
			Secret []byte
			Code   string
		}](w, r, small)
		if err != nil {
			return nil, err
		}
		return a.guard(r, dev.Owner, func() (any, error) { return nil, s.SetTOTP(dev, in.Secret, in.Code) })
	}))
	mux.HandleFunc("DELETE /v1/devices/{id}", a.auth(func(_ http.ResponseWriter, r *http.Request, dev *device) (any, error) {
		id := r.PathValue("id")
		if id == "current" {
			id = dev.ID
		}
		return nil, s.DropDevice(dev, id)
	}))
	mux.HandleFunc("POST /v1/invites", a.auth(func(_ http.ResponseWriter, _ *http.Request, dev *device) (any, error) {
		code, err := s.Invite(dev)
		return map[string]string{"code": code}, err
	}))
	mux.HandleFunc("DELETE /v1/accounts/{name}", a.auth(func(_ http.ResponseWriter, r *http.Request, dev *device) (any, error) {
		return nil, s.DropAccount(dev, r.PathValue("name"))
	}))
	mux.HandleFunc("GET /v1/backup", a.auth(func(w http.ResponseWriter, _ *http.Request, dev *device) (any, error) {
		b, err := s.Backup(dev)
		return raw(b), err
	}))
	missing := func(w http.ResponseWriter, _ *http.Request) {
		httpx.Error(w, fault.New(404, "No such address."))
	}
	mux.HandleFunc("/v1/", missing)
	// The console's own API runs inside the page. This tells the page so.
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, _ *http.Request) { httpx.JSON(w, 200, map[string]bool{"console": true}) })
	mux.HandleFunc("/api/", missing)
	mux.Handle("/", files(pages))
	return httpx.Headers(mux)
}

type raw []byte

func (b raw) MarshalJSON() ([]byte, error) { return b, nil }

// files looks a page up in each folder in turn. The tags let a browser keep
// the console's program, which is large, until it really changes.
func files(from []fs.FS) http.Handler {
	tags := map[string]string{}
	for _, f := range slices.Backward(from) {
		fs.WalkDir(f, ".", func(name string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				if b, err := fs.ReadFile(f, name); err == nil {
					tags[name] = `"` + hex.EncodeToString(hash(b)[:16]) + `"`
				}
			}
			return nil
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		for _, f := range from {
			if i, err := fs.Stat(f, name); err == nil && !i.IsDir() {
				w.Header().Set("ETag", tags[name])
				http.FileServerFS(f).ServeHTTP(w, r)
				return
			}
		}
		http.NotFound(w, r)
	})
}

func (a *Server) open(fn func(http.ResponseWriter, *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := fn(w, r)
		if err != nil {
			httpx.Error(w, err)
			return
		}
		httpx.JSON(w, 200, out)
	}
}

func (a *Server) auth(fn route) http.HandlerFunc {
	return a.open(func(w http.ResponseWriter, r *http.Request) (any, error) {
		// A header rather than a cookie, so no other site can make a browser send it.
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			return nil, fault.New(401, "Sign in again.")
		}
		dev, err := a.store.who(token)
		if err != nil {
			return nil, err
		}
		return fn(w, r, dev)
	})
}

// guard slows down guessing: ten wrong tries in five minutes, counted for each
// name from each address. Behind a reverse proxy all addresses look the same,
// which only makes it stricter.
func (a *Server) guard(r *http.Request, name string, fn func() (any, error)) (any, error) {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	key := ip + "|" + name
	a.mu.Lock()
	if len(a.fails) > 10_000 {
		clear(a.fails)
	}
	var recent []time.Time
	for _, t := range a.fails[key] {
		if time.Since(t) < 5*time.Minute {
			recent = append(recent, t)
		}
	}
	a.fails[key] = recent
	if len(recent) == 0 {
		delete(a.fails, key)
	}
	a.mu.Unlock()
	if len(recent) >= 10 {
		return nil, fault.New(429, "Too many wrong tries. Wait five minutes.")
	}
	out, err := fn()
	if f, ok := err.(*fault.Error); ok && (f.Code == 401 || f.Code == 403) && f.Extra["need"] == "" {
		a.mu.Lock()
		a.fails[key] = append(a.fails[key], time.Now())
		a.mu.Unlock()
	}
	return out, err
}
