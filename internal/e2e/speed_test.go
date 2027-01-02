package e2e

import (
	"bytes"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// slowly puts a network delay in front of an address, each way, without
// limiting how much fits on the line.
func slowly(t testing.TB, to string, delay time.Duration) net.Addr {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	type packet struct {
		at time.Time
		b  []byte
	}
	pass := func(dst, src net.Conn) {
		line := make(chan packet, 10_000)
		go func() {
			defer dst.Close()
			for p := range line {
				time.Sleep(time.Until(p.at))
				dst.Write(p.b)
			}
		}()
		defer close(line)
		for {
			b := make([]byte, 64<<10)
			n, err := src.Read(b)
			if err != nil {
				return
			}
			line <- packet{time.Now().Add(delay), b[:n]}
		}
	}
	go func() {
		for {
			a, err := l.Accept()
			if err != nil {
				return
			}
			b, err := net.Dial("tcp", to)
			if err != nil {
				a.Close()
				continue
			}
			go pass(a, b)
			go pass(b, a)
		}
	}()
	return l.Addr()
}

// TestSpeed prints how long everyday things take: go test -run Speed -v ./internal/e2e
// The limits are generous, and catch only work that became many times slower.
func TestSpeed(t *testing.T) {
	addr, dir, me := openSSH(t)
	d, v := solo(t)
	took := func(what string, limit time.Duration, fn func()) {
		t.Helper()
		begin := time.Now()
		fn()
		n := time.Since(begin)
		t.Logf("%-34s %v", what, n.Round(time.Millisecond))
		if n > limit {
			t.Errorf("%s took %v, more than %v", what, n, limit)
		}
	}
	d.call("POST", v+"/keys", M{"name": "k", "type": "ed25519"}, 200)
	os.WriteFile(filepath.Join(dir, "authorized"), []byte(d.key("k")["data"].(M)["public"].(string)+"\n"), 0o600)
	d.call("PUT", v+"/items/h", host(slowly(t, addr.String(), 20*time.Millisecond), M{"user": me, "key": d.key("k")["id"]}), 200)
	d.connect(v, "h")
	links := filepath.Join(dir, "links")
	os.Mkdir(links, 0o755)
	for i := range 300 {
		os.Symlink(dir, filepath.Join(links, fmt.Sprint(i)))
	}
	at := func(name string) string { return "?path=" + url.QueryEscape(filepath.Join(dir, name)) }
	files := v + "/hosts/h/files"
	took("open a small folder", 2*time.Second, func() { d.call("GET", files+at("to"), nil, 404) })
	took("open a folder with 300 links", 2*time.Second, func() { d.call("GET", files+at("links"), nil, 200) })
	big := bytes.Repeat([]byte("mallow! "), 2<<20)
	took("upload 16 MB", 8*time.Second, func() { d.call("PUT", v+"/hosts/h/file"+at("big"), big, 200) })
	took("download 16 MB", 8*time.Second, func() { d.call("GET", v+"/hosts/h/file"+at("big"), nil, 200) })
	took("copy 16 MB from host to host", 10*time.Second, func() {
		os.Mkdir(filepath.Join(dir, "to"), 0o755)
		d.call("POST", "/api/copy", M{"fromVault": v[12:], "from": "h", "path": filepath.Join(dir, "big"), "toVault": v[12:], "to": "h", "dir": filepath.Join(dir, "to")}, 200)
	})
	if got, _ := os.ReadFile(filepath.Join(dir, "to", "big")); !bytes.Equal(got, big) {
		t.Error("the copy differs")
	}
	took("add 200 hosts one by one", 60*time.Second, func() {
		for i := range 200 {
			d.call("PUT", fmt.Sprintf("%s/items/x%d", v, i), host(addr, M{"name": fmt.Sprintf("host-%d", i), "user": me}), 200)
		}
	})
	took("read everything 20 times", 20*time.Second, func() {
		for range 20 {
			d.state()
		}
	})
}
