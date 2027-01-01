package e2e

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// solo is a device without a server, which is all SSH needs.
func solo(t *testing.T) (*device, string) {
	d := newDevice(t, t.TempDir())
	d.call("POST", "/api/create", M{"name": "jake", "password": pass}, 200)
	return d, d.path("Personal")
}

// connect goes through the first-connection fingerprint step.
func (d *device) connect(v, h string) {
	d.t.Helper()
	e := d.call("POST", v+"/hosts/"+h+"/connect", M{}, 409)["extra"].(M)
	if e["need"] != "trust" {
		d.t.Fatalf("expected a fingerprint to confirm, got %v", e)
	}
	d.call("POST", v+"/trust", M{"where": e["where"], "fingerprint": "SHA256:other"}, 409)
	d.call("POST", v+"/trust", M{"where": e["where"], "fingerprint": e["fingerprint"]}, 200)
	d.call("POST", v+"/hosts/"+h+"/connect", M{}, 200)
}

func TestFilesAndSnippets(t *testing.T) {
	d, v := solo(t)
	l := startSSHD(t, "127.0.0.1:0")
	d.call("PUT", v+"/items/h1", host(l.Addr(), M{"password": "pw"}), 200)
	d.connect(v, "h1")
	out := d.call("POST", v+"/run", M{"hosts": []string{"h1"}, "code": "false"}, 200)["raw"].(string)
	if !strings.Contains(out, `"ran false"`) || !strings.Contains(out, `"code":3`) {
		t.Fatalf("run: %s", out)
	}
	f := v + "/hosts/h1/file?path=" + url.QueryEscape("/a b.txt")
	big := bytes.Repeat([]byte("mallow"), 500_000)
	d.call("PUT", f, []byte("old"), 200)
	d.call("PUT", f, big, 200)
	if got := d.call("GET", f, nil, 200)["raw"]; got != string(big) {
		t.Fatal("download differs from upload")
	}
	ops := v + "/hosts/h1/files"
	d.call("POST", ops, M{"op": "mkdir", "path": "/sub"}, 200)
	d.call("POST", "/api/copy", M{"fromVault": v[12:], "from": "h1", "path": "/a b.txt", "toVault": v[12:], "to": "h1", "dir": "/sub"}, 200)
	d.call("POST", ops, M{"op": "rename", "path": "/a b.txt", "to": "/sub"}, 409)
	d.call("GET", v+"/hosts/h1/file?path=/sub/a+b.txt", nil, 200)
	if n := len(d.call("GET", ops+"?path=/", nil, 200)["files"].([]any)); n != 2 {
		t.Fatalf("expected a file and a folder, got %d entries", n)
	}
}

func TestChangedHostKeyIsRefused(t *testing.T) {
	d, v := solo(t)
	l := startSSHD(t, "127.0.0.1:0")
	d.call("PUT", v+"/items/h1", host(l.Addr(), M{"password": "pw"}), 200)
	d.connect(v, "h1")
	l.Close()
	d.call("PUT", v+"/items/h1", host(l.Addr(), nil), 200)
	time.Sleep(50 * time.Millisecond)
	startSSHD(t, l.Addr().String())
	if e := d.call("POST", v+"/hosts/h1/connect", M{}, 409); !has(e, "has changed") {
		t.Fatalf("a changed host key was not reported: %v", e)
	}
}

func TestKeysAndPasswordsOnRequest(t *testing.T) {
	d, v := solo(t)
	l := startSSHD(t, "127.0.0.1:0")
	d.call("POST", v+"/keys", M{"name": "laptop", "type": "ecdsa"}, 200)
	d.call("POST", v+"/keys", M{"name": "bad", "private": "nonsense"}, 400)
	key := ""
	for _, i := range d.vault("Personal")["items"].([]any) {
		if i := i.(M); i["kind"] == "key" {
			key = i["id"].(string)
			if has(i, "PRIVATE KEY") {
				t.Fatal("the interface gets the private key")
			}
		}
	}
	d.call("PUT", v+"/items/k", host(l.Addr(), M{"key": key, "agent": "1"}), 200)
	d.connect(v, "k")
	d.call("POST", v+"/hosts/k/terminals", M{"cols": 80, "rows": 24}, 200)
	d.call("DELETE", v+"/items/"+key, nil, 409) // in use

	d.call("PUT", v+"/items/p", host(l.Addr(), M{"name": "asks"}), 200)
	if e := d.call("POST", v+"/hosts/p/connect", M{}, 409); !has(e, "need:password") {
		t.Fatalf("no password was asked for: %v", e)
	}
	d.call("POST", v+"/hosts/p/connect", M{"password": "wrong"}, 409)
	d.call("POST", v+"/hosts/p/connect", M{"password": "pw"}, 200)
	if has(d.state(), "has_password") {
		t.Fatal("a one-time password was saved")
	}
}

func (d *device) open(id, origin string) (*websocket.Conn, error) {
	ctx, done := context.WithTimeout(d.t.Context(), 5*time.Second)
	defer done()
	ws, _, err := websocket.Dial(ctx, d.base+"/api/terminals/"+id+"/ws", &websocket.DialOptions{HTTPClient: d.http, HTTPHeader: http.Header{"Origin": {origin}}})
	return ws, err
}

func expect(t *testing.T, ws *websocket.Conn, want string) {
	t.Helper()
	ctx, done := context.WithTimeout(t.Context(), 5*time.Second)
	defer done()
	for got := ""; !strings.Contains(got, want); {
		_, b, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for %q after %q: %v", want, got, err)
		}
		got += string(b)
	}
}

func TestTerminal(t *testing.T) {
	d, v := solo(t)
	l := startSSHD(t, "127.0.0.1:0")
	d.call("PUT", v+"/items/h1", host(l.Addr(), M{"password": "pw", "record": "1"}), 200)
	d.connect(v, "h1")
	id := d.call("POST", v+"/hosts/h1/terminals", M{"cols": 80, "rows": 24}, 200)["id"].(string)
	if _, err := d.open(id, "https://evil.example"); err == nil {
		t.Fatal("a website could open a terminal")
	}
	ws, err := d.open(id, d.base)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, ws, "welcome")
	ws.Write(t.Context(), websocket.MessageText, []byte(`{"cols":100,"rows":30}`))
	ws.Write(t.Context(), websocket.MessageBinary, []byte("echo me"))
	expect(t, ws, "echo me")
	ws.CloseNow()
	if ws, err = d.open(id, d.base); err != nil { // the window was closed and opened again
		t.Fatal(err)
	}
	expect(t, ws, "echo me")

	l.drop() // the network goes away
	eventually(t, "the terminal ends when the connection is lost", func() bool { return len(d.state()["terminals"].([]any)) == 0 })
	eventually(t, "the session log is saved", func() bool { return has(d.state()["local"], "recording:1") })
	if rec := d.call("GET", "/api/recordings/"+id, nil, 200)["raw"].(string); !strings.Contains(rec, `"data":`) {
		t.Fatalf("the recording is empty: %s", rec)
	}
	d.call("POST", v+"/hosts/h1/terminals", M{"cols": 80, "rows": 24}, 200) // and comes back
	d.call("POST", "/api/logout", nil, 200)
	if n := len(d.m.Terminals()); n != 0 {
		t.Fatalf("%d terminals are still open after signing out", n)
	}
}

func TestForwarding(t *testing.T) {
	d, v := solo(t)
	jump, inner := startSSHD(t, "127.0.0.1:0"), startSSHD(t, "127.0.0.1:0")
	d.call("PUT", v+"/items/jump", host(jump.Addr(), M{"name": "jump", "password": "pw"}), 200)
	d.call("PUT", v+"/items/in", host(inner.Addr(), M{"name": "inner", "password": "pw", "via": "jump"}), 200)
	d.call("PUT", v+"/items/in", host(inner.Addr(), M{"via": "nope"}), 400)
	d.connect(v, "jump")
	d.connect(v, "in")
	d.call("DELETE", v+"/items/jump", nil, 409) // still used

	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "inside") }))
	defer web.Close()
	target := strings.TrimPrefix(web.URL, "http://")
	port := func() string {
		l, _ := net.Listen("tcp", "127.0.0.1:0")
		defer l.Close()
		_, p, _ := net.SplitHostPort(l.Addr().String())
		return p
	}
	get := func(proxy *url.URL, u string) {
		t.Helper()
		c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
		if proxy != nil {
			c.Transport.(*http.Transport).Proxy = http.ProxyURL(proxy)
		}
		res, err := c.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if b, _ := io.ReadAll(res.Body); string(b) != "inside" {
			t.Fatalf("got %q", b)
		}
	}
	ports := map[string]string{"local": port(), "remote": port(), "dynamic": port()}
	for kind, p := range ports {
		d.call("PUT", v+"/items/"+kind, M{"kind": "rule", "data": M{"name": kind, "type": kind, "host": "in", "bind": p, "target": target}}, 200)
		d.call("POST", v+"/forwards/"+kind, nil, 200)
		d.call("POST", v+"/forwards/"+kind, nil, 409)
	}
	get(nil, "http://127.0.0.1:"+ports["local"])
	get(nil, "http://127.0.0.1:"+ports["remote"])
	get(&url.URL{Scheme: "socks5", Host: "127.0.0.1:" + ports["dynamic"]}, web.URL)
	d.call("DELETE", v+"/forwards/local", nil, 200)
	if _, err := net.DialTimeout("tcp", "127.0.0.1:"+ports["local"], time.Second); err == nil {
		t.Fatal("the port is still open after the rule was stopped")
	}
	jump.drop()
	eventually(t, "rules turn off when the jump host is lost", func() bool { return len(d.state()["forwards"].([]any)) == 0 })
}
