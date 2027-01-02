package e2e

import (
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func TestLocalTerminal(t *testing.T) {
	d, _ := solo(t)
	id := d.call("POST", "/api/terminals", M{"cols": 80, "rows": 24}, 200)["id"].(string)
	ws, err := d.open(id, d.base)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	typed := func(s string) { ws.Write(t.Context(), websocket.MessageBinary, []byte(s)) }
	ws.Write(t.Context(), websocket.MessageText, []byte(`{"cols":123,"rows":33}`))
	enter := "\n"
	if runtime.GOOS == "windows" {
		enter = "\r"
		typed("echo \"wide $($Host.UI.RawUI.WindowSize.Width)\"" + enter)
		readUntil(t, ws, "wide 123")
	} else {
		typed("stty size" + enter)
		readUntil(t, ws, "33 123")
	}
	typed("exit" + enter)
	eventually(t, "the terminal ends with its shell", func() bool { return len(d.state()["terminals"].([]any)) == 0 })
	d.call("POST", "/api/terminals", M{"cols": 80, "rows": 24}, 200)
	d.m.Shutdown()
	if n := len(d.m.Terminals()); n != 0 {
		t.Fatal("a shell is left running")
	}
}

func TestMoshOverSSH(t *testing.T) {
	if _, err := exec.LookPath("mosh-server"); err != nil {
		t.Skip("no mosh-server here")
	}
	addr, dir, me := openSSH(t)
	d, v := solo(t)
	d.call("POST", v+"/keys", M{"name": "k", "type": "ed25519"}, 200)
	os.WriteFile(dir+"/authorized", []byte(d.key("k")["data"].(M)["public"].(string)+"\n"), 0o600)
	d.call("PUT", v+"/items/m", host(addr, M{"user": me, "key": d.key("k")["id"], "proto": "mosh", "startup": "echo start''ed"}), 200)
	d.connect(v, "m")
	id := d.call("POST", v+"/hosts/m/terminals", M{"cols": 80, "rows": 24}, 200)["id"].(string)
	ws, err := d.open(id, d.base)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	readUntil(t, ws, "started")
	ws.Write(t.Context(), websocket.MessageBinary, []byte("echo \"over $TERM\"; exit\n"))
	if got := readUntil(t, ws, "over xterm-256color"); strings.Contains(got, "MOSH CONNECT") {
		t.Fatal(got)
	}
	eventually(t, "the terminal ends with its shell", func() bool { return len(d.state()["terminals"].([]any)) == 0 })
}

// serialPair gives the two ends of a line, like two computers with a cable.
func serialPair(t *testing.T) (ours io.ReadWriter, theirs string) {
	if runtime.GOOS == "darwin" {
		t.Skip("its pseudo terminals cannot play a serial port")
	}
	m, s, err := openPTY()
	if err != nil {
		t.Skip("no pseudo terminals here:", err)
	}
	t.Cleanup(func() { m.Close(); s.Close() })
	return m, s.Name()
}

func TestSerial(t *testing.T) {
	ours, port := serialPair(t)
	d, v := solo(t)
	d.call("PUT", v+"/items/s", M{"kind": "host", "data": M{"name": "switch", "addr": port, "proto": "serial", "speed": "9600"}}, 200)
	d.call("POST", v+"/hosts/s/connect", M{}, 400)
	id := d.call("POST", v+"/hosts/s/terminals", M{"cols": 80, "rows": 24}, 200)["id"].(string)
	ws, err := d.open(id, d.base)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	io.WriteString(ours, "login: ")
	expect(t, ws, "login: ")
	ws.Write(t.Context(), websocket.MessageBinary, []byte("admin"))
	b := make([]byte, 5)
	if io.ReadFull(ours, b); string(b) != "admin" {
		t.Fatalf("the switch got %q", b)
	}
	d.call("DELETE", "/api/terminals/"+id, nil, 200)
	eventually(t, "the port is let go", func() bool { return len(d.state()["terminals"].([]any)) == 0 })
}
