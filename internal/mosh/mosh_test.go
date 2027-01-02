package mosh

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// From RFC 7253, those without associated data.
func TestOCB(t *testing.T) {
	unhex := func(s string) []byte { b, _ := hex.DecodeString(s); return b }
	o, _ := newOCB(unhex("000102030405060708090A0B0C0D0E0F"))
	for nonce, want := range map[string]string{
		"BBAA99887766554433221100": "785407BFFFC8AD9EDCC5520AC9111EE6",
		"BBAA99887766554433221103": "45DD69F8F5AAE72414054CD1F35D82760B2CD00D2F99BFA9",
		"BBAA99887766554433221106": "5CE88EC2E0692706A915C00AEB8B2396F40E1C743F52436BDF06D8FA1ECA343D",
		"BBAA99887766554433221109": "221BD0DE7FA6FE993ECCD769460A0AF2D6CDED0C395B1C3CE725F32494B9F914D85C0B1EB38357FF",
	} {
		n := [12]byte(unhex(nonce))
		plain := make([]byte, len(want)/2-16)
		for i := range plain {
			plain[i] = byte(i)
		}
		got := o.seal(n, plain)
		if !strings.EqualFold(hex.EncodeToString(got), want) {
			t.Errorf("%s: got %x", nonce, got)
		}
		if back, err := o.open(n, got); err != nil || !bytes.Equal(back, plain) {
			t.Errorf("%s: opening gives %x, %v", nonce, back, err)
		}
		got[0] ^= 1
		if _, err := o.open(n, got); err == nil {
			t.Errorf("%s: a changed packet was accepted", nonce)
		}
	}
}

type window struct {
	mu sync.Mutex
	b  []byte
}

func (w *window) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.b = append(w.b, p...)
	return len(p), nil
}

func (w *window) waitFor(t *testing.T, want string) {
	t.Helper()
	for range 300 {
		w.mu.Lock()
		ok := strings.Contains(string(w.b), want)
		w.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("waiting for %q, the screen is %q", want, w.b[max(0, len(w.b)-1500):])
}

// badNetwork loses every third packet each way, and can stop altogether.
func badNetwork(t *testing.T, to string, off *atomic.Bool) string {
	l, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, _ := net.ResolveUDPAddr("udp", to)
	out, err := net.DialUDP("udp", nil, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close(); out.Close() })
	var back atomic.Value
	go func() {
		b := make([]byte, 64<<10)
		for i := 1; ; i++ {
			n, from, err := l.ReadFrom(b)
			if err != nil {
				return
			}
			back.Store(from)
			if i%3 != 0 && !off.Load() {
				out.Write(b[:n])
			}
		}
	}()
	go func() {
		b := make([]byte, 64<<10)
		for i := 1; ; i++ {
			n, err := out.Read(b)
			if err != nil {
				return
			}
			if i%3 != 0 && !off.Load() {
				l.WriteTo(b[:n], back.Load().(net.Addr))
			}
		}
	}()
	return l.LocalAddr().String()
}

func TestRealServer(t *testing.T) {
	bin, err := exec.LookPath("mosh-server")
	if err != nil {
		t.Skip("no mosh-server here")
	}
	out, err := exec.Command(bin, "new", "-i", "127.0.0.1", "-c", "256", "-l", "LANG=C.UTF-8", "--", "/bin/sh").CombinedOutput()
	m := regexp.MustCompile(`MOSH CONNECT (\d+) (\S{22})`).FindStringSubmatch(string(out))
	if m == nil {
		t.Fatalf("mosh-server: %v %s", err, out)
	}
	var off atomic.Bool
	w := &window{}
	c, err := Dial(badNetwork(t, "127.0.0.1:"+m[1], &off), m[2], 100, 30, w)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(c, "stty size; echo r''eady ü\n")
	w.waitFor(t, "30 100")
	w.waitFor(t, "ready ü")
	c.Resize(90, 25)
	fmt.Fprint(c, "stty size\n")
	w.waitFor(t, "25 90")
	// far more than fits in one packet, both ways
	fmt.Fprintf(c, "stty -echo; cat > /dev/null <<'X'\n%s\nX\nstty echo; echo past''ed\n", strings.Repeat(strings.Repeat("mallow ", 100)+"\n", 30))
	w.waitFor(t, "pasted")
	fmt.Fprint(c, "seq 1 20000; echo count''ed\n")
	w.waitFor(t, "counted")
	// no network for longer than a phone needs to change from wifi
	off.Store(true)
	fmt.Fprint(c, "echo late''r\n")
	time.Sleep(hopAfter + 2*time.Second)
	off.Store(false)
	w.waitFor(t, "later")
	fmt.Fprint(c, "exit\n")
	ended := make(chan bool)
	go func() { c.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the session goes on after the shell has ended")
	}
	if _, err := c.Write([]byte("x")); err == nil {
		t.Fatal("typing after the end reports nothing")
	}
}
