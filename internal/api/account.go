package api

import (
	"encoding/base32"
	"net/http"
	"net/url"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/httpx"
	"github.com/Jakethesnkae/Mashmellow/internal/remote"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
	"github.com/Jakethesnkae/Mashmellow/internal/syncer"
)

type signIn struct{ Server, Invite, Name, Password, Code string }

func (a *API) accountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/state", a.state)
	mux.HandleFunc("POST /api/login", a.auth(func(r *http.Request) (any, error) {
		in, err := body[signIn](r)
		if err != nil {
			return nil, err
		}
		return nil, a.sync.Login(r.Context(), in.Server, in.Name, in.Password, in.Code)
	}))
	mux.HandleFunc("POST /api/register", a.auth(func(r *http.Request) (any, error) {
		in, err := body[signIn](r)
		if err != nil {
			return nil, err
		}
		return nil, a.sync.Register(r.Context(), in.Server, in.Invite, in.Name, in.Password)
	}))
	mux.HandleFunc("POST /api/leave", a.auth(func(r *http.Request) (any, error) { return nil, a.sync.Leave(r.Context()) }))
	mux.HandleFunc("POST /api/unlock", a.auth(func(r *http.Request) (any, error) {
		in, err := body[signIn](r)
		if err != nil {
			return nil, err
		}
		acc, _, _ := a.store.Account()
		if acc == nil {
			return nil, fault.New(409, "This device has no account.")
		}
		unlock, _ := crypt.Stretch(in.Password, acc.Salt)
		return nil, a.store.Unlock(unlock)
	}))
	mux.HandleFunc("POST /api/sync", a.auth(func(r *http.Request) (any, error) {
		a.sync.Sync(r.Context())
		s, _ := a.sync.Status()
		return s, nil
	}))
	mux.HandleFunc("POST /api/password", a.auth(func(r *http.Request) (any, error) {
		in, err := body[struct{ Old, New string }](r)
		if err != nil {
			return nil, err
		}
		return nil, a.sync.SetPassword(r.Context(), in.Old, in.New)
	}))
	mux.HandleFunc("POST /api/totp", a.auth(a.totp))
	mux.HandleFunc("POST /api/invites", a.auth(func(r *http.Request) (any, error) {
		return syncer.Get[map[string]string](r.Context(), a.sync, "POST", "/invites", nil)
	}))
	mux.HandleFunc("DELETE /api/accounts/{name}", a.auth(func(r *http.Request) (any, error) {
		return nil, a.sync.Ask(r.Context(), "DELETE", "/accounts/"+url.PathEscape(r.PathValue("name")), nil)
	}))
	mux.HandleFunc("DELETE /api/devices/{id}", a.auth(func(r *http.Request) (any, error) {
		return nil, a.sync.Ask(r.Context(), "DELETE", "/devices/"+url.PathEscape(r.PathValue("id")), nil)
	}))
	mux.HandleFunc("GET /api/backup", func(w http.ResponseWriter, r *http.Request) {
		a.auth(func(r *http.Request) (any, error) {
			out, err := syncer.Get[map[string]any](r.Context(), a.sync, "GET", "/backup", nil)
			if err == nil {
				w.Header().Set("Content-Disposition", `attachment; filename="mashmellow-server.json"`)
			}
			return out, err
		})(w, r)
	})
}

func (a *API) state(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"ssh": !a.console(), "computer": remote.Computer}
	defer func() { httpx.JSON(w, 200, out) }()
	if !a.mine(r) {
		out["closed"] = true
		return
	}
	acc, server, locked := a.store.Account()
	out["server"] = server
	if acc != nil {
		out["user"] = acc.Name
	}
	if locked {
		out["locked"] = true
		return
	}
	vaults, err := a.store.Listing()
	var local store.Items
	if err == nil {
		local, err = a.store.Local()
	}
	if err != nil {
		out["error"] = err.Error()
		return
	}
	mine := []store.Item{}
	for _, i := range local {
		mine = append(mine, i)
	}
	status, me := a.sync.Status()
	names := []string{}
	for n := range me.People {
		names = append(names, n)
	}
	out["vaults"], out["local"], out["sync"] = vaults, mine, status
	out["admin"], out["totp"], out["devices"], out["people"] = me.Admin, me.TOTP, me.Devices, names
	out["terminals"], out["forwards"] = a.remote.Terminals(), a.remote.Forwards()
}

var base32Code = base32.StdEncoding.WithPadding(base32.NoPadding)

// totp hands out a secret when asked without a code, and otherwise turns
// two-step sign-in on (with that secret) or off (without one).
func (a *API) totp(r *http.Request) (any, error) {
	in, err := body[struct{ Secret, Code string }](r)
	if err != nil {
		return nil, err
	}
	acc, _, _ := a.store.Account()
	if acc == nil {
		return nil, fault.New(409, "This device has no account.")
	}
	if in.Code == "" && in.Secret == "" {
		s := base32Code.EncodeToString(crypt.Random(20))
		return map[string]string{"secret": s, "uri": "otpauth://totp/Mashmellow:" + url.PathEscape(acc.Name) + "?secret=" + s + "&issuer=Mashmellow"}, nil
	}
	var secret []byte
	if in.Secret != "" {
		if secret, err = base32Code.DecodeString(in.Secret); err != nil {
			return nil, fault.New(400, "The secret is damaged.")
		}
	}
	return nil, a.sync.Ask(r.Context(), "POST", "/totp", struct {
		Secret []byte
		Code   string
	}{secret, in.Code})
}
