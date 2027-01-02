//go:build !js

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/Jakethesnkae/Mashmellow/internal/httpx"
	"github.com/Jakethesnkae/Mashmellow/internal/remote"
)

type size struct{ Cols, Rows int }

// ahead is how much output may be on its way to a window that has not said it
// has drawn it. The terminal library loses data if it is flooded.
const ahead = 512 << 10

func (a *API) hostRoutes(mux *http.ServeMux) {
	const host = "/api/vaults/{v}/hosts/{h}"
	mux.HandleFunc("POST "+host+"/connect", a.auth(func(r *http.Request) (any, error) {
		in, err := body[struct{ Password string }](r)
		if err != nil {
			return nil, err
		}
		_, err = a.remote.Connect(r.PathValue("v"), r.PathValue("h"), in.Password)
		return nil, err
	}))
	mux.HandleFunc("POST "+host+"/terminals", a.auth(func(r *http.Request) (any, error) {
		in, err := body[size](r)
		if err != nil {
			return nil, err
		}
		t, err := a.remote.OpenTerminal(r.PathValue("v"), r.PathValue("h"), in.Cols, in.Rows)
		return map[string]string{"id": t}, err
	}))
	mux.HandleFunc("POST /api/vaults/{v}/trust", a.auth(func(r *http.Request) (any, error) {
		in, err := body[struct{ Where, Fingerprint string }](r)
		if err != nil {
			return nil, err
		}
		return nil, a.remote.Trust(r.PathValue("v"), in.Where, in.Fingerprint)
	}))
	mux.HandleFunc("POST /api/vaults/{v}/run", a.auth(func(r *http.Request) (any, error) {
		in, err := body[struct {
			Hosts []string
			Code  string
		}](r)
		if err != nil {
			return nil, err
		}
		return a.remote.Run(r.PathValue("v"), in.Hosts, in.Code)
	}))
	mux.HandleFunc("POST /api/vaults/{v}/forwards/{id}", a.auth(func(r *http.Request) (any, error) {
		return nil, a.remote.StartForward(r.PathValue("v"), r.PathValue("id"))
	}))
	mux.HandleFunc("DELETE /api/vaults/{v}/forwards/{id}", a.auth(func(r *http.Request) (any, error) {
		a.remote.StopForward(r.PathValue("id"))
		return nil, nil
	}))
	mux.HandleFunc("POST /api/terminals", a.auth(func(r *http.Request) (any, error) {
		in, err := body[size](r)
		if err != nil {
			return nil, err
		}
		t, err := a.remote.OpenLocal(in.Cols, in.Rows)
		return map[string]string{"id": t}, err
	}))
	mux.HandleFunc("GET /api/serial", a.auth(func(*http.Request) (any, error) { return remote.SerialPorts() }))
	mux.HandleFunc("DELETE /api/terminals/{id}", a.auth(func(r *http.Request) (any, error) {
		return nil, a.remote.CloseTerminal(r.PathValue("id"))
	}))
	mux.HandleFunc("GET /api/recordings/{id}", a.auth(func(r *http.Request) (any, error) {
		return a.remote.Recording(r.PathValue("id"))
	}))
	mux.HandleFunc("GET /api/terminals/{id}/ws", a.socket)
}

// socket carries a terminal: binary messages are its bytes in both directions,
// text messages from the window are its size and how many bytes it has drawn.
func (a *API) socket(w http.ResponseWriter, r *http.Request) {
	if !a.mine(r) {
		httpx.Error(w, errClosed)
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
	past, view, detach := t.Attach()
	defer detach()

	drawn := make(chan int, 16)
	go func() {
		defer cancel()
		for {
			kind, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			if kind == websocket.MessageBinary {
				if t.Input(b) != nil {
					return
				}
				continue
			}
			var in struct {
				size
				Drawn int
			}
			if json.Unmarshal(b, &in) != nil {
				return
			}
			if in.Cols > 0 && in.Rows > 0 {
				t.Resize(in.Cols, in.Rows)
			}
			if in.Drawn > 0 {
				select {
				case drawn <- in.Drawn:
				case <-ctx.Done():
				}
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
	waiting := len(past)
	for {
		next := view.Next
		if waiting > ahead {
			next = nil // let the window catch up first
		}
		select {
		case n := <-drawn:
			waiting -= n
		case <-ctx.Done():
			return
		case <-ping.C:
			if c.Ping(ctx) != nil {
				return
			}
		case b, ok := <-next:
			if !ok {
				if t.Ended() {
					c.Close(4000, "ended")
				} else {
					c.Close(4001, "stopped reading")
				}
				return
			}
			if send(b) != nil {
				return
			}
			waiting += len(b)
		}
	}
}
