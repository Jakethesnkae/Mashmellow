//go:build !js

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/httpx"
)

type size struct{ Cols, Rows int }

func (a *API) hostRoutes(mux *http.ServeMux) {
	const host = "/api/vaults/{v}/hosts/{h}"
	mux.HandleFunc("POST "+host+"/connect", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[struct{ Password string }](r)
		if err != nil {
			return nil, err
		}
		_, err = a.remote.Connect(id, r.PathValue("v"), r.PathValue("h"), in.Password)
		return nil, err
	}))
	mux.HandleFunc("POST "+host+"/terminals", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[size](r)
		if err != nil {
			return nil, err
		}
		t, err := a.remote.OpenTerminal(id, r.PathValue("v"), r.PathValue("h"), in.Cols, in.Rows)
		return map[string]string{"id": t}, err
	}))
	mux.HandleFunc("POST /api/vaults/{v}/trust", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[struct{ Where, Fingerprint string }](r)
		if err != nil {
			return nil, err
		}
		return nil, a.remote.Trust(id, r.PathValue("v"), in.Where, in.Fingerprint)
	}))
	mux.HandleFunc("POST /api/vaults/{v}/run", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[struct {
			Hosts []string
			Code  string
		}](r)
		if err != nil {
			return nil, err
		}
		return a.remote.Run(id, r.PathValue("v"), in.Hosts, in.Code)
	}))
	mux.HandleFunc("POST /api/vaults/{v}/forwards/{id}", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		return nil, a.remote.StartForward(id, r.PathValue("v"), r.PathValue("id"))
	}))
	mux.HandleFunc("DELETE /api/vaults/{v}/forwards/{id}", a.auth(func(r *http.Request, _ *crypt.Ident) (any, error) {
		a.remote.StopForward(r.PathValue("id"))
		return nil, nil
	}))
	mux.HandleFunc("DELETE /api/terminals/{id}", a.auth(func(r *http.Request, _ *crypt.Ident) (any, error) {
		return nil, a.remote.CloseTerminal(r.PathValue("id"))
	}))
	mux.HandleFunc("GET /api/recordings/{id}", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		return a.remote.Recording(id, r.PathValue("id"))
	}))
	mux.HandleFunc("GET /api/terminals/{id}/ws", a.socket)
}

// socket carries a terminal: binary messages are its bytes in both directions,
// text messages from the browser are resizes.
func (a *API) socket(w http.ResponseWriter, r *http.Request) {
	if a.who(r) == nil {
		httpx.Error(w, fault.New(401, "Sign in first."))
		return
	}
	t, err := a.remote.Terminal(r.PathValue("id"))
	if err != nil {
		httpx.Error(w, err)
		return
	}
	c, err := websocket.Accept(w, r, nil) // refuses other sites' pages by their Origin
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	past, next, detach := t.Attach()
	defer detach()

	go func() {
		defer cancel()
		for {
			kind, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			if a.who(r) == nil {
				return // signed out meanwhile
			}
			if kind == websocket.MessageBinary {
				if t.Input(b) != nil {
					return
				}
				continue
			}
			var z size
			if json.Unmarshal(b, &z) == nil && z.Cols > 0 && z.Rows > 0 {
				t.Resize(z.Cols, z.Rows)
			}
		}
	}()

	send := func(b []byte) error {
		ctx, done := context.WithTimeout(ctx, 20*time.Second)
		defer done()
		return c.Write(ctx, websocket.MessageBinary, b)
	}
	if send(past) != nil {
		return
	}
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			if a.who(r) == nil || c.Ping(ctx) != nil {
				return
			}
		case b, ok := <-next:
			if !ok {
				if t.Ended() {
					c.Close(4000, "ended")
				} else {
					c.Close(4001, "too slow")
				}
				return
			}
			if send(b) != nil {
				return
			}
		}
	}
}
