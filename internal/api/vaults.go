package api

import (
	"net/http"

	"github.com/Jakethesnkae/Mashmellow/internal/remote"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
)

func (a *API) vaultRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/vaults", a.auth(func(r *http.Request) (any, error) {
		in, err := body[struct{ Name string }](r)
		if err != nil {
			return nil, err
		}
		return nil, a.store.AddVault(in.Name)
	}))
	mux.HandleFunc("DELETE /api/vaults/{v}", a.auth(func(r *http.Request) (any, error) {
		return nil, a.sync.DropVault(r.Context(), r.PathValue("v"))
	}))
	mux.HandleFunc("PUT /api/vaults/{v}/members/{name}", a.auth(func(r *http.Request) (any, error) {
		in, err := body[struct{ Role string }](r)
		if err != nil {
			return nil, err
		}
		return nil, a.sync.SetMember(r.Context(), r.PathValue("v"), r.PathValue("name"), in.Role)
	}))
	mux.HandleFunc("DELETE /api/vaults/{v}/members/{name}", a.auth(func(r *http.Request) (any, error) {
		return nil, a.sync.DropMember(r.Context(), r.PathValue("v"), r.PathValue("name"))
	}))
	mux.HandleFunc("PUT /api/vaults/{v}/items/{id}", a.auth(func(r *http.Request) (any, error) {
		in, err := body[store.Item](r)
		if err != nil {
			return nil, err
		}
		v := r.PathValue("v")
		err = a.store.PutItem(v, r.PathValue("id"), in)
		if err == nil && in.Kind == "host" {
			a.remote.Refresh(v)
		}
		return nil, err
	}))
	mux.HandleFunc("DELETE /api/vaults/{v}/items/{id}", a.auth(func(r *http.Request) (any, error) {
		v, iid := r.PathValue("v"), r.PathValue("id")
		err := a.store.DropItem(v, iid)
		if err == nil {
			a.remote.StopForward(iid)
			a.remote.Refresh(v)
		}
		return nil, err
	}))
	mux.HandleFunc("POST /api/vaults/{v}/keys", a.auth(func(r *http.Request) (any, error) {
		in, err := body[remote.NewKey](r)
		if err != nil {
			return nil, err
		}
		kid, err := a.remote.AddKey(r.PathValue("v"), in)
		return map[string]string{"id": kid}, err
	}))
	mux.HandleFunc("DELETE /api/local/{id}", a.auth(func(r *http.Request) (any, error) {
		return nil, a.store.EditLocal(func(items store.Items) error { delete(items, r.PathValue("id")); return nil })
	}))
}
