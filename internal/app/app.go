// Package app starts Mashmellow on a device. The desktop and phone apps are
// windows onto the address it returns.
package app

import (
	"errors"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/api"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/httpx"
	"github.com/Jakethesnkae/Mashmellow/internal/remote"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
	"github.com/Jakethesnkae/Mashmellow/internal/syncer"
	"github.com/Jakethesnkae/Mashmellow/web"
)

// port is tried first, so that the window keeps its settings between starts.
const port = "47615"

// Start returns the address to show, and a function that saves and stops.
func Start(dir, device string) (url string, stop func(), err error) {
	s, err := store.Open(dir)
	if err != nil {
		return "", nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		if l, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return "", nil, err
		}
	}
	m, y := remote.New(s), syncer.New(s, device)
	addr := l.Addr().String()
	srv := &http.Server{Handler: onlyHost(addr, api.New(s, y, m, false, web.Files())), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		for {
			if l != nil && errors.Is(srv.Serve(l), http.ErrServerClosed) {
				return
			}
			// iPhones close listening ports of apps in the background
			time.Sleep(time.Second)
			if l, err = net.Listen("tcp", addr); err != nil {
				log.Printf("cannot listen again yet: %v", err)
				l = nil
			}
		}
	}()
	return "http://" + addr, func() {
		y.Stop()
		m.Shutdown()
		srv.Close()
	}, nil
}

// onlyHost refuses websites that point their own name at this device.
func onlyHost(addr string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != addr {
			httpx.Error(w, fault.New(403, "Open Mashmellow from its app."))
			return
		}
		next.ServeHTTP(w, r)
	})
}
