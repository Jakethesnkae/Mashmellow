package api

import (
	"context"
	"encoding/base32"
	"net/http"
	"net/url"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/httpx"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
	"github.com/Jakethesnkae/Mashmellow/internal/syncer"
)

type signIn struct{ Server, Invite, Name, Password, Code string }

func (a *API) accountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/state", a.state)
	mux.HandleFunc("POST /api/create", a.enter(func(r *http.Request, in signIn) (*crypt.Ident, error) {
		return a.sync.Create(r.Context(), in.Server, in.Invite, in.Name, in.Password)
	}))
	mux.HandleFunc("POST /api/login", a.enter(a.signIn))
	mux.HandleFunc("POST /api/logout", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		a.lock()
		return nil, nil
	}))
	mux.HandleFunc("POST /api/forget", a.forget)
	mux.HandleFunc("POST /api/connect", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[signIn](r)
		if err != nil {
			return nil, err
		}
		if err := a.sync.Connect(r.Context(), id, in.Server, in.Invite, in.Password); err != nil {
			return nil, err
		}
		return nil, a.sync.Sync(r.Context(), id)
	}))
	mux.HandleFunc("POST /api/sync", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		a.sync.Sync(r.Context(), id)
		s, _ := a.sync.Status()
		return s, nil
	}))
	mux.HandleFunc("POST /api/password", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[struct{ Old, New string }](r)
		if err != nil {
			return nil, err
		}
		return nil, a.sync.SetPassword(r.Context(), id, in.Old, in.New)
	}))
	mux.HandleFunc("POST /api/totp", a.auth(a.totp))
	mux.HandleFunc("POST /api/invites", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		return syncer.Get[map[string]string](r.Context(), a.sync, id, "POST", "/invites", nil)
	}))
	mux.HandleFunc("DELETE /api/accounts/{name}", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		return nil, a.sync.Ask(r.Context(), id, "DELETE", "/accounts/"+url.PathEscape(r.PathValue("name")), nil)
	}))
	mux.HandleFunc("DELETE /api/devices/{id}", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		return nil, a.sync.Ask(r.Context(), id, "DELETE", "/devices/"+url.PathEscape(r.PathValue("id")), nil)
	}))
	mux.HandleFunc("GET /api/backup", func(w http.ResponseWriter, r *http.Request) {
		a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
			out, err := syncer.Get[map[string]any](r.Context(), a.sync, id, "GET", "/backup", nil)
			if err == nil {
				w.Header().Set("Content-Disposition", `attachment; filename="mashmellow-server.json"`)
			}
			return out, err
		})(w, r)
	})
}

func (a *API) state(w http.ResponseWriter, r *http.Request) {
	acc, server := a.store.Account()
	out := map[string]any{"ssh": !a.console, "server": server, "setup": acc == nil}
	if acc != nil {
		out["name"] = acc.Name
	}
	id := a.who(r)
	if id == nil {
		httpx.JSON(w, 200, out)
		return
	}
	vaults, err := a.store.Listing(id)
	if err != nil {
		httpx.Error(w, err)
		return
	}
	local, err := a.store.Local(id)
	if err != nil {
		httpx.Error(w, err)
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
	out["user"], out["vaults"], out["local"], out["sync"] = id.Name, vaults, mine, status
	out["admin"], out["totp"], out["devices"], out["people"] = me.Admin, me.TOTP, me.Devices, names
	out["terminals"], out["forwards"] = a.remote.Terminals(), a.remote.Forwards()
	httpx.JSON(w, 200, out)
}

func (a *API) enter(fn func(*http.Request, signIn) (*crypt.Ident, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		in, err := body[signIn](r)
		var id *crypt.Ident
		if err == nil {
			a.login.Lock()
			defer a.login.Unlock()
			if in.Server == "" && a.console {
				err = fault.New(400, "Enter your server's address.")
			} else {
				id, err = fn(r, in)
			}
		}
		if err != nil {
			httpx.Error(w, err)
			return
		}
		// A short first sync, so the vaults are there. Offline must not hold this up.
		ctx, done := context.WithTimeout(r.Context(), 6*time.Second)
		a.sync.Sync(ctx, id)
		done()
		a.start(w, id)
		httpx.JSON(w, 200, nil)
	}
}

// signIn unlocks what is on the device, which works offline. It asks the
// server when the device is new, when the server wants a fresh sign-in, or
// when the password was changed on another device.
func (a *API) signIn(r *http.Request, in signIn) (*crypt.Ident, error) {
	acc, server := a.store.Account()
	if acc == nil {
		return a.sync.Login(r.Context(), in.Server, in.Name, in.Password, in.Code)
	}
	unlock, _ := crypt.Stretch(in.Password, acc.Salt)
	id, err := a.store.Unlock(unlock)
	if server == "" {
		return id, err
	}
	if err == nil {
		if _, token := a.store.Link(id); token != "" {
			return id, nil
		}
	}
	online, oerr := a.sync.Login(r.Context(), server, acc.Name, in.Password, in.Code)
	if oerr == nil {
		return online, nil
	}
	if f, ok := oerr.(*fault.Error); ok && f.Extra["need"] != "" {
		return nil, oerr
	}
	if err == nil {
		return id, nil // the server is away or wants another password: carry on offline, and say so
	}
	return nil, err
}

// forget removes the account from this device. What is on the server stays.
func (a *API) forget(w http.ResponseWriter, r *http.Request) {
	in, err := body[signIn](r)
	acc, server := a.store.Account()
	if err == nil && (acc == nil || in.Name != acc.Name) {
		err = fault.New(400, "Type the account's name to confirm.")
	}
	if err == nil {
		if id := a.who(r); id != nil && server != "" {
			a.sync.Ask(r.Context(), id, "DELETE", "/devices/current", nil) // fine if offline, it expires by itself
		}
		a.lock()
		err = a.store.Wipe()
	}
	if err != nil {
		httpx.Error(w, err)
		return
	}
	httpx.JSON(w, 200, nil)
}

var base32Code = base32.StdEncoding.WithPadding(base32.NoPadding)

// totp hands out a secret when asked without a code, and otherwise turns
// two-step sign-in on (with that secret) or off (without one).
func (a *API) totp(r *http.Request, id *crypt.Ident) (any, error) {
	in, err := body[struct{ Secret, Code string }](r)
	if err != nil {
		return nil, err
	}
	if in.Code == "" && in.Secret == "" {
		s := base32Code.EncodeToString(crypt.Random(20))
		return map[string]string{"secret": s, "uri": "otpauth://totp/Mashmellow:" + url.PathEscape(id.Name) + "?secret=" + s + "&issuer=Mashmellow"}, nil
	}
	var secret []byte
	if in.Secret != "" {
		if secret, err = base32Code.DecodeString(in.Secret); err != nil {
			return nil, fault.New(400, "The secret is damaged.")
		}
	}
	return nil, a.sync.Ask(r.Context(), id, "POST", "/totp", struct {
		Secret []byte
		Code   string
	}{secret, in.Code})
}
