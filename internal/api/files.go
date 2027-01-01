//go:build !js

package api

import (
	"log"
	"mime"
	"net/http"
	"path"
	"strconv"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/httpx"
)

func (a *API) fileRoutes(mux *http.ServeMux) {
	const host = "/api/vaults/{v}/hosts/{h}"
	mux.HandleFunc("GET "+host+"/files", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		dir, files, err := a.remote.List(id, r.PathValue("v"), r.PathValue("h"), r.FormValue("path"))
		return map[string]any{"path": dir, "files": files}, err
	}))
	mux.HandleFunc("POST "+host+"/files", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[struct{ Op, Path, To string }](r)
		if err != nil {
			return nil, err
		}
		return nil, a.remote.FileOp(id, r.PathValue("v"), r.PathValue("h"), in.Op, in.Path, in.To)
	}))
	mux.HandleFunc("PUT "+host+"/file", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		p := r.FormValue("path")
		if p == "" {
			return nil, fault.New(400, "Say where the file should go.")
		}
		return nil, a.remote.Upload(id, r.PathValue("v"), r.PathValue("h"), p, r.Body)
	}))
	mux.HandleFunc("GET "+host+"/file", a.download)
	mux.HandleFunc("POST /api/copy", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[struct{ FromVault, From, Path, ToVault, To, Dir string }](r)
		if err != nil {
			return nil, err
		}
		return nil, a.remote.Copy(id, in.FromVault, in.From, in.Path, in.ToVault, in.To, in.Dir)
	}))
}

func (a *API) download(w http.ResponseWriter, r *http.Request) {
	id := a.who(r)
	if id == nil {
		httpx.Error(w, fault.New(401, "Sign in first."))
		return
	}
	p, started := r.FormValue("path"), false
	err := a.remote.Download(id, r.PathValue("v"), r.PathValue("h"), p, w, func(size int64) {
		started = true
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(p)}))
		if size > 0 { // files under /proc say 0 and still have contents
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		}
	})
	if err == nil {
		return
	}
	if !started {
		httpx.Error(w, err)
		return
	}
	log.Printf("download cut short: %v", err)
	panic(http.ErrAbortHandler) // so the browser does not take half a file for a whole one
}
