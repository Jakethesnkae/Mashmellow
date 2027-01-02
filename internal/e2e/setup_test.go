package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/api"
	"github.com/Jakethesnkae/Mashmellow/internal/cloud"
	"github.com/Jakethesnkae/Mashmellow/internal/remote"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
	"github.com/Jakethesnkae/Mashmellow/internal/syncer"
)

type M = map[string]any

const pass = "correct horse"

// server is a sync server whose network can be switched off.
type server struct {
	t    *testing.T
	dir  string
	url  string
	down atomic.Bool
	h    atomic.Value
}

func newServer(t *testing.T) *server {
	s := &server{t: t, dir: t.TempDir()}
	s.restart()
	l := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.down.Load() {
			panic(http.ErrAbortHandler)
		}
		s.h.Load().(http.HandlerFunc)(w, r)
	}))
	t.Cleanup(l.Close)
	s.url = l.URL
	return s
}

// restart loads the server again from its folder.
func (s *server) restart() {
	s.t.Helper()
	c, err := cloud.Open(s.dir)
	if err != nil {
		s.t.Fatal(err)
	}
	s.h.Store(http.HandlerFunc(cloud.Handler(c, "code").ServeHTTP))
}

// device is one installed app.
type device struct {
	t    *testing.T
	dir  string
	base string
	http *http.Client
	m    *remote.Manager
	y    *syncer.Syncer
}

// windowJar sends Secure cookies to this device's own address, as browsers do
// and Go's own jar does not.
type windowJar struct{ cookies []*http.Cookie }

func (j *windowJar) SetCookies(_ *url.URL, c []*http.Cookie) { j.cookies = append(j.cookies, c...) }
func (j *windowJar) Cookies(*url.URL) []*http.Cookie         { return j.cookies }

func newDevice(t *testing.T, dir string) *device {
	t.Helper()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, y := remote.New(s), syncer.New(s, "test device")
	h := httptest.NewServer(api.New(s, y, m, "window", fstest.MapFS{"index.html": {Data: []byte("hi")}}))
	t.Cleanup(func() { y.Stop(); m.Shutdown(); h.Close() })
	d := &device{t, dir, h.URL, &http.Client{Jar: &windowJar{}}, m, y}
	if s := d.state(); s["closed"] != true || has(s, "vaults") {
		t.Fatalf("another program on the device gets in: %v", s)
	}
	d.call("GET", "/?key=wrong", nil, 200)
	d.call("POST", "/api/vaults", M{"name": "x"}, 401)
	d.call("GET", "/?key=window", nil, 200)
	if c := d.http.Jar.Cookies(nil); len(c) != 1 || !c[0].Secure || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("the window's cookie is not locked down: %v", c)
	}
	return d
}

func (d *device) call(method, path string, in any, want int) M {
	d.t.Helper()
	code, out := request(d.t, d.http, method, d.base+path, "", in)
	if code != want {
		d.t.Fatalf("%s %s: got %d, want %d: %s", method, path, code, want, out)
	}
	m := M{}
	if json.Unmarshal(out, &m) != nil {
		m["raw"] = string(out)
	}
	return m
}

func request(t *testing.T, c *http.Client, method, url, token string, in any) (int, []byte) {
	t.Helper()
	b, _ := json.Marshal(in)
	if raw, ok := in.([]byte); ok {
		b = raw
	}
	req, _ := http.NewRequest(method, url, bytes.NewReader(b))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func (d *device) state() M { d.t.Helper(); return d.call("GET", "/api/state", nil, 200) }

func (d *device) syncNow(want string) {
	d.t.Helper()
	if s := d.call("POST", "/api/sync", nil, 200); s["state"] != want {
		d.t.Fatalf("sync is %v, want %s", s, want)
	}
}

func (d *device) vault(name string) M {
	d.t.Helper()
	for _, v := range d.state()["vaults"].([]any) {
		if v := v.(M); v["name"] == name {
			return v
		}
	}
	return nil
}

func (d *device) path(vault string) string {
	d.t.Helper()
	v := d.vault(vault)
	if v == nil {
		d.t.Fatalf("no vault called %s", vault)
	}
	return "/api/vaults/" + v["id"].(string)
}

// names lists the names of a vault's items, sorted by nothing in particular.
func (d *device) names(vault string) map[string]bool {
	d.t.Helper()
	out := map[string]bool{}
	for _, i := range d.vault(vault)["items"].([]any) {
		out[i.(M)["data"].(M)["name"].(string)] = true
	}
	return out
}

func snippet(name, code string) M {
	return M{"kind": "snippet", "data": M{"name": name, "code": code}}
}

func host(addr net.Addr, data M) M {
	h, p, _ := net.SplitHostPort(addr.String())
	d := M{"name": "web", "addr": h, "port": p, "user": "deploy"}
	for k, v := range data {
		d[k] = v
	}
	return M{"kind": "host", "data": d}
}

// first sets up a server, its admin jake, and his first device.
func first(t *testing.T) (*server, *device) {
	s, d := newServer(t), newDevice(t, t.TempDir())
	d.call("POST", "/api/register", M{"server": s.url, "invite": "wrong", "name": "jake", "password": pass}, 403)
	d.call("POST", "/api/register", M{"server": s.url, "invite": "code", "name": "jake", "password": pass}, 200)
	d.syncNow("ok")
	return s, d
}

func (s *server) device(name, password string) *device {
	s.t.Helper()
	d := newDevice(s.t, s.t.TempDir())
	d.call("POST", "/api/login", M{"server": s.url, "name": name, "password": password}, 200)
	return d
}

// join adds a second person through an invite.
func (s *server) join(admin *device, name string) *device {
	s.t.Helper()
	code := admin.call("POST", "/api/invites", nil, 200)["code"]
	d := newDevice(s.t, s.t.TempDir())
	d.call("POST", "/api/register", M{"server": s.url, "invite": code, "name": name, "password": name + "'s password"}, 200)
	e := newDevice(s.t, s.t.TempDir())
	e.call("POST", "/api/register", M{"server": s.url, "invite": code, "name": "other", "password": pass}, 403) // works once
	admin.syncNow("ok")
	return d
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("never happened: %s", what)
}

func has(v any, text string) bool { return strings.Contains(fmt.Sprint(v), text) }
