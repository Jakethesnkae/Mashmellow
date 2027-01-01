package remote

import (
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

const scrollback = 256 * 1024

// Terminal keeps running while nothing shows it, so closing a window or
// switching apps does not end it.
type Terminal struct {
	ID, Vault, Host, Name string
	Started               time.Time

	in     io.Writer
	resize func(cols, rows int)
	close  func()
	rec    *recorder

	mu    sync.Mutex
	buf   []byte
	subs  map[chan []byte]struct{}
	ended bool
}

type TerminalView struct {
	ID      string `json:"id"`
	Vault   string `json:"vault"`
	Host    string `json:"host"`
	Name    string `json:"name"`
	Started string `json:"started"`
}

func (t *Terminal) Input(b []byte) error  { _, err := t.in.Write(b); return err }
func (t *Terminal) Resize(cols, rows int) { t.resize(clamp(cols), clamp(rows)) }
func clamp(n int) int                     { return max(2, min(n, 1000)) }

// Attach returns what is on screen so far and a stream of what follows. The
// channel closes when the terminal ends or this reader falls too far behind.
func (t *Terminal) Attach() (past []byte, next chan []byte, detach func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	next = make(chan []byte, 256)
	if t.ended {
		close(next)
	} else {
		t.subs[next] = struct{}{}
	}
	return append([]byte(nil), t.buf...), next, func() {
		t.mu.Lock()
		delete(t.subs, next)
		t.mu.Unlock()
	}
}

func (t *Terminal) Ended() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ended
}

func (t *Terminal) Write(p []byte) (int, error) {
	b := append([]byte(nil), p...)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if n := len(t.buf) - scrollback; n > 0 {
		t.buf = append([]byte(nil), t.buf[n:]...)
	}
	for ch := range t.subs {
		select {
		case ch <- b:
		default:
			delete(t.subs, ch)
			close(ch)
		}
	}
	t.rec.write(b)
	return len(p), nil
}

func (m *Manager) OpenTerminal(id *crypt.Ident, vault, host string, cols, rows int) (string, error) {
	items, err := m.Store.View(id, vault, wire.View)
	if err != nil {
		return "", err
	}
	h := items[host]
	if h.Kind != "host" {
		return "", fault.New(404, "That host no longer exists.")
	}
	t := &Terminal{ID: crypt.NewID(), Vault: vault, Host: host, Name: h.Data["name"], Started: time.Now(), subs: map[chan []byte]struct{}{}}
	if h.Data["record"] == "1" {
		if t.rec, err = newRecorder(m.Store.RecordingPath(t.ID), t.ID, id.LocalKey()); err != nil {
			return "", err
		}
	}
	var wait func()
	if h.Data["proto"] == "telnet" {
		wait, err = m.startTelnet(id, t, items, h, clamp(cols), clamp(rows))
	} else {
		wait, err = m.startShell(id, t, items, h, clamp(cols), clamp(rows))
	}
	if err != nil {
		t.rec.discard()
		return "", err
	}
	m.mu.Lock()
	m.terms[t.ID] = t
	m.mu.Unlock()
	go func() {
		wait()
		t.mu.Lock()
		t.ended = true
		for ch := range t.subs {
			close(ch)
		}
		t.subs = nil
		t.mu.Unlock()
		t.rec.finish()
		m.log(id, t)
		m.mu.Lock()
		delete(m.terms, t.ID)
		m.mu.Unlock()
	}()
	return t.ID, nil
}

func (m *Manager) startShell(id *crypt.Ident, t *Terminal, items store.Items, h store.Item, cols, rows int) (func(), error) {
	c, err := m.Connect(id, t.Vault, t.Host, "")
	if err != nil {
		return nil, err
	}
	s, err := c.NewSession()
	if err != nil {
		return nil, fault.New(502, "%s refused another terminal: %v", t.Name, err)
	}
	for _, line := range strings.Split(h.Data["env"], "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			s.Setenv(k, v) // most servers only accept the names in their AcceptEnv
		}
	}
	if k := items[h.Data["key"]]; h.Data["agent"] == "1" && k.Kind == "key" {
		if err := forwardAgent(c, s, k); err != nil {
			t.Write([]byte("Agent forwarding is off: " + err.Error() + "\r\n"))
		}
	}
	s.Stdout, s.Stderr = t, t
	in, err := s.StdinPipe()
	if err == nil {
		err = s.RequestPty("xterm-256color", rows, cols, ssh.TerminalModes{ssh.ECHO: 1})
	}
	if err == nil {
		err = s.Shell()
	}
	if err != nil {
		s.Close()
		return nil, fault.New(502, "%s would not open a terminal: %v", t.Name, err)
	}
	release := m.hold(c)
	t.in, t.close = in, func() { s.Close() }
	t.resize = func(cols, rows int) { s.WindowChange(rows, cols) }
	if code := h.Data["startup"]; code != "" {
		io.WriteString(in, strings.TrimRight(code, "\n")+"\n")
	}
	return func() { s.Wait(); s.Close(); release() }, nil
}

func (m *Manager) log(id *crypt.Ident, t *Terminal) {
	err := m.Store.EditLocal(id, func(items store.Items) error {
		d := map[string]string{"name": t.Name, "started": t.Started.UTC().Format(time.RFC3339), "ended": time.Now().UTC().Format(time.RFC3339)}
		if t.rec != nil {
			d["recording"] = "1"
		}
		items[t.ID] = store.Item{ID: t.ID, Kind: "log", Data: d}
		return nil
	})
	if err != nil {
		log.Printf("could not save a session log: %v", err)
	}
}

func (m *Manager) Terminals() []TerminalView {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []TerminalView{}
	for _, t := range m.terms {
		if !t.Ended() {
			out = append(out, TerminalView{t.ID, t.Vault, t.Host, t.Name, t.Started.UTC().Format(time.RFC3339Nano)})
		}
	}
	return out
}

func (m *Manager) Terminal(tid string) (*Terminal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.terms[tid]; t != nil {
		return t, nil
	}
	return nil, fault.New(404, "That terminal has ended.")
}

func (m *Manager) CloseTerminal(tid string) error {
	t, err := m.Terminal(tid)
	if err == nil {
		t.close()
	}
	return err
}
