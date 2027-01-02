package e2e

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// serve accepts connections until the test ends.
func serve(t *testing.T, network, addr string, fn func(net.Conn)) net.Listener {
	t.Helper()
	l, err := net.Listen(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); fn(c) }()
		}
	}()
	return l
}

func join2(a, b net.Conn) {
	go func() { io.Copy(a, b); a.Close() }()
	io.Copy(b, a)
	b.Close()
}

// Both proxies know one person, ann with the password "p:w".
func httpProxy(t *testing.T, used *atomic.Int32) net.Listener {
	return serve(t, "tcp", "127.0.0.1:0", func(c net.Conn) {
		r, err := http.ReadRequest(bufio.NewReader(c))
		if err != nil {
			return
		}
		if r.Method != "CONNECT" || r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("ann:p:w")) {
			io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n")
			return
		}
		out, err := net.Dial("tcp", r.Host)
		if err != nil {
			return
		}
		used.Add(1)
		first := make([]byte, 64)
		n, _ := out.Read(first) // the host's greeting comes in one piece with the answer
		c.Write(append([]byte("HTTP/1.1 200 OK\r\nVia: test\r\n\r\n"), first[:n]...))
		join2(c, out)
	})
}

func socksProxy(t *testing.T, used *atomic.Int32) net.Listener {
	return serve(t, "tcp", "127.0.0.1:0", func(c net.Conn) {
		b := make([]byte, 300)
		io.ReadFull(c, b[:4])
		if string(b[:4]) != "\x05\x02\x00\x02" {
			c.Write([]byte{5, 255})
			return
		}
		c.Write([]byte{5, 2})
		io.ReadFull(c, b[:9])
		if string(b[:9]) != "\x01\x03ann\x03p:w" {
			c.Write([]byte{1, 1})
			return
		}
		c.Write([]byte{1, 0})
		io.ReadFull(c, b[:5])
		if b[3] != 3 { // the name must arrive as a name
			c.Write([]byte{5, 8, 0, 1, 0, 0, 0, 0, 0, 0})
			return
		}
		name := make([]byte, int(b[4])+2)
		io.ReadFull(c, name)
		port := int(name[len(name)-2])<<8 | int(name[len(name)-1])
		out, err := net.Dial("tcp", net.JoinHostPort(string(name[:len(name)-2]), strconv.Itoa(port)))
		if err != nil {
			c.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0})
			return
		}
		used.Add(1)
		c.Write([]byte("\x05\x00\x00\x03\x04home\x00\x01"))
		join2(c, out)
	})
}

func TestProxiesAndGroups(t *testing.T) {
	d, v := solo(t)
	l := startSSHD(t, "127.0.0.1:0")
	_, port, _ := net.SplitHostPort(l.Addr().String())
	var used atomic.Int32
	for kind, p := range map[string]net.Listener{"http": httpProxy(t, &used), "socks5": socksProxy(t, &used)} {
		at := p.Addr().String()
		h := M{"kind": "host", "data": M{"name": kind, "addr": "localhost", "port": port, "user": "deploy", "password": "pw", "proxy": kind + "://ann:wrong@" + at}}
		d.call("PUT", v+"/items/"+kind, h, 200)
		if e := d.call("POST", v+"/hosts/"+kind+"/connect", M{}, 502); !has(e, "proxy refused") {
			t.Fatalf("%s with a wrong password: %v", kind, e)
		}
		h["data"].(M)["proxy"] = kind + "://ann:p%3Aw@" + at
		d.call("PUT", v+"/items/"+kind, h, 200)
		used.Store(0)
		if len(d.names("Personal")) == 1 { // the same host for both, so it is confirmed once
			d.connect(v, kind)
		}
		if out := d.call("POST", v+"/run", M{"hosts": []string{kind}, "code": "hi"}, 200)["raw"].(string); !strings.Contains(out, "ran hi") || used.Load() == 0 {
			t.Fatalf("%s: %s", kind, out)
		}
	}
	for _, bad := range []string{"ftp://a:1", "socks5://a", "a:1", "http://:80"} {
		d.call("PUT", v+"/items/bad", host(l.Addr(), M{"proxy": bad}), 400)
	}

	// The inner group has the user, the outer one the rest. The host's own port wins.
	group := func(id, name string, data M) M {
		data["name"] = name
		return M{"kind": "group", "data": data}
	}
	d.call("PUT", v+"/items/g1", group("g1", "Work", M{"user": "nobody", "password": "pw", "port": "1"}), 200)
	d.call("PUT", v+"/items/g2", group("g2", "Work/Web", M{"user": "deploy"}), 200)
	d.call("PUT", v+"/items/g3", group("g3", "Work", M{}), 409)
	if has(d.state(), "password:pw") {
		t.Fatal("the interface gets a group's password")
	}
	d.call("PUT", v+"/items/in", M{"kind": "host", "data": M{"name": "in", "addr": "localhost", "port": port, "group": "Work/Web"}}, 200)
	d.call("POST", v+"/hosts/in/connect", M{}, 200)
	// A jump host in the group that goes through it must not go through itself.
	d.call("PUT", v+"/items/g1", group("g1", "Work", M{"password": "pw", "via": "in"}), 200)
	d.call("POST", v+"/hosts/in/connect", M{}, 200)
	d.call("DELETE", v+"/items/in", nil, 409)
}

// touchKey is an agent with one hardware key, as far as a host can tell.
type touchKey struct {
	agent.Agent
	priv ed25519.PrivateKey
	blob []byte
}

const skType, skApp = "sk-ssh-ed25519@openssh.com", "ssh:"

func (k touchKey) List() ([]*agent.Key, error) {
	return []*agent.Key{{Format: skType, Blob: k.blob, Comment: "yubikey"}}, nil
}

func (k touchKey) Sign(_ ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	app, msg := sha256.Sum256([]byte(skApp)), sha256.Sum256(data)
	touched := []byte{1, 0, 0, 0, 7} // a finger was on it, and its counter
	signed := append(append(app[:], touched...), msg[:]...)
	return &ssh.Signature{Format: skType, Blob: ed25519.Sign(k.priv, signed), Rest: touched}, nil
}

func (k touchKey) SignWithFlags(p ssh.PublicKey, data []byte, _ agent.SignatureFlags) (*ssh.Signature, error) {
	return k.Sign(p, data)
}

func (touchKey) Extension(string, []byte) ([]byte, error) { return nil, errors.ErrUnsupported }

func TestHardwareKey(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there the agent is at one fixed place")
	}
	addr, dir, me := openSSH(t)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	k := touchKey{priv: priv, blob: ssh.Marshal(struct {
		Type string
		Pub  []byte
		App  string
	}{skType, pub, skApp})}
	os.WriteFile(filepath.Join(dir, "authorized"), []byte(skType+" "+base64.StdEncoding.EncodeToString(k.blob)+"\n"), 0o600)
	d, v := solo(t)
	d.call("PUT", v+"/items/hw", host(addr, M{"user": me, "key": "agent"}), 200)
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(t.TempDir(), "none"))
	if e := d.call("POST", v+"/hosts/hw/connect", M{}, 409); !has(e, "No SSH agent") {
		t.Fatalf("without an agent: %v", e)
	}
	short, _ := os.MkdirTemp("", "m") // these addresses may not be long
	defer os.RemoveAll(short)
	serve(t, "unix", short+"/a", func(c net.Conn) { agent.ServeAgent(k, c) })
	t.Setenv("SSH_AUTH_SOCK", short+"/a")
	d.connect(v, "hw")
	if out := d.call("POST", v+"/run", M{"hosts": []string{"hw"}, "code": "echo $((6*7))"}, 200)["raw"].(string); !strings.Contains(out, "42") {
		t.Fatal(out)
	}
}
