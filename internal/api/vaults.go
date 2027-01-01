package api

import (
	"net/http"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/remote"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
)

func (a *API) vaultRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/vaults", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[struct{ Name string }](r)
		if err != nil {
			return nil, err
		}
		return nil, a.store.AddVault(id, in.Name)
	}))
	mux.HandleFunc("DELETE /api/vaults/{v}", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		return nil, a.sync.DropVault(r.Context(), id, r.PathValue("v"))
	}))
	mux.HandleFunc("PUT /api/vaults/{v}/members/{name}", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[struct{ Role string }](r)
		if err != nil {
			return nil, err
		}
		return nil, a.sync.SetMember(r.Context(), id, r.PathValue("v"), r.PathValue("name"), in.Role)
	}))
	mux.HandleFunc("DELETE /api/vaults/{v}/members/{name}", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		return nil, a.sync.DropMember(r.Context(), id, r.PathValue("v"), r.PathValue("name"))
	}))
	mux.HandleFunc("PUT /api/vaults/{v}/items/{id}", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[store.Item](r)
		if err != nil {
			return nil, err
		}
		v := r.PathValue("v")
		err = a.store.PutItem(id, v, r.PathValue("id"), in)
		if err == nil && in.Kind == "host" {
			a.remote.Refresh(v)
		}
		return nil, err
	}))
	mux.HandleFunc("DELETE /api/vaults/{v}/items/{id}", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		v, iid := r.PathValue("v"), r.PathValue("id")
		err := a.store.DropItem(id, v, iid)
		if err == nil {
			a.remote.StopForward(iid)
			a.remote.Refresh(v)
		}
		return nil, err
	}))
	mux.HandleFunc("POST /api/vaults/{v}/keys", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		in, err := body[remote.NewKey](r)
		if err != nil {
			return nil, err
		}
		return nil, a.remote.AddKey(id, r.PathValue("v"), in)
	}))
	mux.HandleFunc("DELETE /api/local/{id}", a.auth(func(r *http.Request, id *crypt.Ident) (any, error) {
		return nil, a.store.EditLocal(id, func(items store.Items) error { delete(items, r.PathValue("id")); return nil })
	}))
}
