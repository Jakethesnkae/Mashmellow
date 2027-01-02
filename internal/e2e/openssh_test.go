package e2e

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// openSSH starts the real sshd for the current user, if this system has it.
func openSSH(t *testing.T) (addr net.Addr, dir, me string) {
	t.Helper()
	bin := "/usr/sbin/sshd"
	u, err := user.Current()
	if _, serr := os.Stat(bin); serr != nil || err != nil {
		t.Skip("no sshd here")
	}
	if u.Uid == "0" {
		os.MkdirAll("/run/sshd", 0o755) // sshd insists on it as root
	}
	dir = t.TempDir()
	for _, k := range []string{"host", "ca"} {
		if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, k)).CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen: %v %s", err, out)
		}
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr = l.Addr()
	l.Close()
	conf := fmt.Sprintf("Port %d\nListenAddress 127.0.0.1\nHostKey %[2]s/host\nAuthorizedKeysFile %[2]s/authorized\nTrustedUserCAKeys %[2]s/ca.pub\nPidFile none\nStrictModes no\nUsePAM no\nPasswordAuthentication no\nPermitRootLogin yes\nAcceptEnv MALLOW_*\nSubsystem sftp internal-sftp\n", addr.(*net.TCPAddr).Port, dir)
	os.WriteFile(filepath.Join(dir, "conf"), []byte(conf), 0o600)
	var log bytes.Buffer
	c := exec.Command(bin, "-D", "-e", "-f", filepath.Join(dir, "conf"))
	c.Stderr = &log
	if err := c.Start(); err != nil {
		t.Skip("sshd does not start here:", err)
	}
	t.Cleanup(func() {
		c.Process.Kill()
		c.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	})
	eventually(t, "sshd answers", func() bool {
		c, err := net.Dial("tcp", addr.String())
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	return addr, dir, u.Username
}

func (d *device) key(name string) M {
	d.t.Helper()
	for _, i := range d.vault("Personal")["items"].([]any) {
		if i := i.(M); i["kind"] == "key" && i["data"].(M)["name"] == name {
			return i
		}
	}
	d.t.Fatalf("no key called %s", name)
	return nil
}

func TestRealOpenSSH(t *testing.T) {
	addr, dir, me := openSSH(t)
	d, v := solo(t)
	var authorized string
	for _, k := range []string{"ed25519", "ecdsa", "rsa"} {
		d.call("POST", v+"/keys", M{"name": k, "type": k}, 200)
		authorized += d.key(k)["data"].(M)["public"].(string) + "\n"
	}
	os.WriteFile(filepath.Join(dir, "authorized"), []byte(authorized), 0o600)
	for i, k := range []string{"ed25519", "ecdsa", "rsa"} {
		d.call("PUT", v+"/items/"+k, host(addr, M{"name": k, "user": me, "key": d.key(k)["id"], "agent": "1", "env": "MALLOW_A=sweet"}), 200)
		if i == 0 {
			d.connect(v, k)
		}
		out := d.call("POST", v+"/run", M{"hosts": []string{k}, "code": "echo $((6*7)); exit 5"}, 200)["raw"].(string)
		if !strings.Contains(out, `"output":"42\n"`) || !strings.Contains(out, `"code":5`) {
			t.Fatalf("%s: %s", k, out)
		}
	}

	// an encrypted key made by ssh-keygen, with a certificate
	file := filepath.Join(dir, "imported")
	exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "secret phrase", "-f", file).Run()
	if out, err := exec.Command("ssh-keygen", "-q", "-s", filepath.Join(dir, "ca"), "-I", "test", "-n", me, file+".pub").CombinedOutput(); err != nil {
		t.Fatalf("signing: %v %s", err, out)
	}
	private, _ := os.ReadFile(file)
	cert, _ := os.ReadFile(file + "-cert.pub")
	d.call("POST", v+"/keys", M{"name": "imported", "private": string(private)}, 400)
	d.call("POST", v+"/keys", M{"name": "imported", "private": string(private), "passphrase": "wrong"}, 400)
	again := M{"name": "imported", "private": string(private), "passphrase": "secret phrase", "cert": string(cert)}
	if a, b := d.call("POST", v+"/keys", again, 200), d.call("POST", v+"/keys", again, 200); a["id"] == "" || a["id"] != b["id"] {
		t.Fatal("the same key was added twice", a, b)
	}
	d.call("PUT", v+"/items/cert", host(addr, M{"name": "cert", "user": me, "key": d.key("imported")["id"]}), 200)
	d.call("POST", v+"/hosts/cert/connect", M{}, 200)

	// files, only inside this test's own folder
	f := func(name string) string { return "?path=" + url.QueryEscape(filepath.Join(dir, name)) }
	big := bytes.Repeat([]byte("mallow\n"), 1_000_000)
	d.call("PUT", v+"/hosts/ed25519/file"+f("big ü.txt"), big, 200)
	d.call("POST", v+"/hosts/ed25519/files", M{"op": "chmod", "path": filepath.Join(dir, "big ü.txt"), "to": "600"}, 200)
	d.call("PUT", v+"/hosts/ed25519/file"+f("big ü.txt"), big[:7_000], 200)
	if i, err := os.Stat(filepath.Join(dir, "big ü.txt")); err != nil || i.Size() != 7_000 || i.Mode().Perm() != 0o600 {
		t.Fatalf("after replacing: %v %v", i, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.part-*")); len(left) != 0 {
		t.Fatalf("upload leftovers: %v", left)
	}
	d.call("PUT", v+"/hosts/ed25519/file"+f("missing/x"), []byte("x"), 404)

	// OpenSSH allows 10 sessions on a connection, people may want more
	var many []string
	for range 13 {
		many = append(many, d.call("POST", v+"/hosts/ecdsa/terminals", M{"cols": 80, "rows": 24}, 200)["id"].(string))
	}
	d.call("GET", v+"/hosts/ecdsa/files"+f("."), nil, 200)
	for _, id := range many {
		d.call("DELETE", "/api/terminals/"+id, nil, 200)
	}

	// a terminal: size, environment, agent, then far more output than a slow
	// window can take, and Ctrl+C in the middle of endless output
	id := d.call("POST", v+"/hosts/ed25519/terminals", M{"cols": 80, "rows": 24}, 200)["id"].(string)
	ws, err := d.open(id, d.base)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	typed := func(s string) { ws.Write(t.Context(), websocket.MessageBinary, []byte(s)) }
	ws.Write(t.Context(), websocket.MessageText, []byte(`{"cols":133,"rows":41}`))
	typed("stty size; echo \"<$MALLOW_A>\"; ssh-add -l | wc -l; echo re''ady\n")
	got := readUntil(t, ws, "ready\r\n")
	for _, want := range []string{"41 133", "<sweet>"} {
		if !strings.Contains(got, want) {
			t.Errorf("the terminal lacks %q: %s", want, got)
		}
	}
	if _, err := exec.LookPath("ssh-add"); err == nil && !regexp.MustCompile(`(?m)^ *1\r?$`).MatchString(got) {
		t.Errorf("the key was not forwarded: %s", got)
	}
	typed("head -c 20000000 /dev/zero | tr '\\0' x; echo; echo al''l\n")
	if n := len(readUntil(t, ws, "all\r\n")); n < 20_000_000 {
		t.Errorf("only %d of 20000000 bytes arrived", n)
	}
	typed("yes\n")
	readUntil(t, ws, "y\r\ny\r\n")
	begin := time.Now()
	typed("\x03echo stop''ped\n")
	readUntil(t, ws, "stopped\r\n")
	if d := time.Since(begin); d > 3*time.Second {
		t.Errorf("Ctrl+C took %v to show", d)
	}
}

// readUntil reads like the window does, and says how much it has drawn.
func readUntil(t *testing.T, ws *websocket.Conn, want string) string {
	t.Helper()
	ctx, done := context.WithTimeout(t.Context(), 30*time.Second)
	defer done()
	var all []byte
	for from := 0; !bytes.Contains(all[from:], []byte(want)); {
		_, b, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for %q after %d bytes: %v\n%q", want, len(all), err, all[max(0, len(all)-600):])
		}
		from = max(0, len(all)-len(want))
		all = append(all, b...)
		ws.Write(ctx, websocket.MessageText, fmt.Appendf(nil, `{"drawn":%d}`, len(b)))
	}
	return string(all)
}
