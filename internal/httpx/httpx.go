// Package httpx has the few HTTP helpers that the app and the server share.
package httpx

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/Jakethesnkae/Mashmellow/internal/fault"
)

const csp = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Headers locks the pages down to their own files. Styles may be inline
// because the terminal sets them from its script.
func Headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

func Body[T any](w http.ResponseWriter, r *http.Request, limit int64) (T, error) {
	var v T
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(&v)
	if err != nil {
		err = fault.New(400, "The request could not be read.")
	}
	return v, err
}

func JSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if v == nil {
		v = struct{}{}
	}
	json.NewEncoder(w).Encode(v)
}

func Error(w http.ResponseWriter, err error) {
	var f *fault.Error
	if !errors.As(err, &f) {
		log.Printf("internal error: %v", err)
		f = &fault.Error{Code: 500, Msg: "Something went wrong. The log has the details."}
	}
	JSON(w, f.Code, f)
}
