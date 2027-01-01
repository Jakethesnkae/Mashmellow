// The Mashmellow sync server. It stores encrypted vaults that it cannot read.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/cloud"
	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/web"
)

func env(name, otherwise string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return otherwise
}

func main() {
	addr := env("MASHMELLOW_ADDR", ":8080")
	if len(os.Args) > 1 && os.Args[1] == "health" { // for Docker, whose image has no shell or curl
		_, port, _ := net.SplitHostPort(addr)
		res, err := http.Get("http://127.0.0.1:" + port + "/healthz")
		if err != nil || res.StatusCode != 200 {
			os.Exit(1)
		}
		return
	}
	s, err := cloud.Open(env("MASHMELLOW_DATA", "data"))
	if err != nil {
		log.Fatalf("cannot open the data folder: %v", err)
	}
	code := env("MASHMELLOW_SETUP_CODE", hex.EncodeToString(crypt.Random(8)))
	if s.Empty() {
		log.Printf("First start. Your setup code is %s", code)
	}
	srv := &http.Server{Addr: addr, Handler: cloud.Handler(s, code, web.Files(), web.Console()), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 5 * time.Minute, IdleTimeout: 2 * time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
	}()
	log.Printf("Mashmellow sync server is listening on %s", addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
