// The browser console. It is the same vault code as in the apps, compiled for
// the page, so that passwords and keys are never sent to the server. It keeps
// everything in memory: closing or reloading the page signs out.
package main

import (
	"bytes"
	"net/http"
	"strings"
	"syscall/js"

	"github.com/Jakethesnkae/Mashmellow/internal/api"
	"github.com/Jakethesnkae/Mashmellow/internal/remote"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
	"github.com/Jakethesnkae/Mashmellow/internal/syncer"
)

type answer struct {
	head http.Header
	code int
	body bytes.Buffer
}

func (a *answer) Header() http.Header         { return a.head }
func (a *answer) WriteHeader(code int)        { a.code = code }
func (a *answer) Write(b []byte) (int, error) { return a.body.Write(b) }

func main() {
	s, err := store.Open("")
	if err != nil {
		panic(err)
	}
	y := syncer.New(s, "Browser")
	y.Brief = true
	h := api.New(s, y, remote.New(s), "", nil)
	y.Start()
	// mashmellow(method, path, body) resolves to [status, text]
	js.Global().Set("mashmellow", js.FuncOf(func(_ js.Value, args []js.Value) any {
		method, path, body := args[0].String(), args[1].String(), args[2].String()
		var start js.Func
		start = js.FuncOf(func(_ js.Value, done []js.Value) any {
			resolve := done[0]
			go func() {
				defer start.Release()
				r, err := http.NewRequest(method, path, strings.NewReader(body))
				if err != nil {
					resolve.Invoke([]any{400, "{}"})
					return
				}
				a := &answer{head: http.Header{}, code: 200}
				h.ServeHTTP(a, r)
				resolve.Invoke([]any{a.code, a.body.String()})
			}()
			return nil
		})
		return js.Global().Get("Promise").New(start)
	}))
	js.Global().Call("mashmellowReady")
	select {}
}
