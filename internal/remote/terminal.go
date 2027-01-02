package remote

import (
	"errors"
	"io"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

const (
	scrollback = 256 * 1024
	patience   = 15 * time.Second // for a window that stopped reading
)

// Terminal keeps running while nothing shows it, so closing a window or
// switching apps does not end it.
type Terminal struct {
	ID, Vault, Host, Name string
	Started               time.Time

	in     io.Writer
	resize func(cols, rows int)
	close  func()
	rec    *recorder

	writing sync.Mutex // keeps output in order, held while viewers catch up
	mu      sync.Mutex
	buf     []byte
	subs    map[*Viewer]struct{}
	ended   bool
}

// Viewer is one window on a terminal. Next closes when the terminal ends or
// this window has stopped reading.
type Viewer struct {
	Next chan []byte
	gone chan struct{}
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

// Attach returns what is on screen so far and a view of what follows.
func (t *Terminal) Attach() (past []byte, v *Viewer, detach func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v = &Viewer{make(chan []byte, 64), make(chan struct{})}
	if t.ended {
		close(v.Next)
	} else {
		t.subs[v] = struct{}{}
	}
	return append([]byte(nil), t.buf...), v, sync.OnceFunc(func() {
		close(v.gone)
		t.mu.Lock()
		delete(t.subs, v)
		t.mu.Unlock()
	})
}

func (t *Terminal) Ended() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ended
}

// Write waits for slow windows, which makes the host wait too. So endless
// output neither fills the memory nor delays Ctrl+C.
func (t *Terminal) Write(p []byte) (int, error) {
	t.writing.Lock()
	defer t.writing.Unlock()
	b := append([]byte(nil), p...)
	t.mu.Lock()
	t.buf = append(t.buf, b...)
	if n := len(t.buf) - scrollback; n > 0 {
		t.buf = append([]byte(nil), t.buf[n:]...)
	}
	t.rec.write(b)
	viewers := slices.Collect(maps.Keys(t.subs))
	t.mu.Unlock()
	for _, v := range viewers {
		select {
		case v.Next <- b:
			continue
		default:
		}
		stuck := time.NewTimer(patience)
		select {
		case v.Next <- b:
		case <-v.gone:
		case <-stuck.C:
			t.mu.Lock()
			delete(t.subs, v)
			t.mu.Unlock()
			close(v.Next)
		}
		stuck.Stop()
	}
	return len(p), nil
}

func (m *Manager) OpenTerminal(vault, host string, cols, rows int) (string, error) {
	items, err := m.Store.View(vault, wire.View)
	if err != nil {
		return "", err
	}
	h := items.Host(host)
	if h.Kind != "host" {
		return "", fault.New(404, "That host no longer exists.")
	}
	t := newTerminal(vault, host, h.Data["name"])
	if h.Data["record"] == "1" {
		if t.rec, err = newRecorder(m.Store.RecordingPath(t.ID), t.ID, m.Store.Key()); err != nil {
			return "", err
		}
	}
	cols, rows = clamp(cols), clamp(rows)
	return m.begin(t, func() (func(), error) {
		switch h.Data["proto"] {
		case "telnet":
			return m.startTelnet(t, items, h)
		case "serial":
			return startSerial(t, h)
		case "mosh":
			return m.startMosh(t, items, h, cols, rows)
		}
		return m.startShell(t, items, h, cols, rows)
	})
}

// OpenLocal opens a shell on this computer itself.
func (m *Manager) OpenLocal(cols, rows int) (string, error) {
	t := newTerminal("", "", "This computer")
	return m.begin(t, func() (func(), error) { return startLocal(t, clamp(cols), clamp(rows)) })
}

func newTerminal(vault, host, name string) *Terminal {
	return &Terminal{ID: crypt.NewID(), Vault: vault, Host: host, Name: name, Started: time.Now(), subs: map[*Viewer]struct{}{}}
}

func (m *Manager) begin(t *Terminal, start func() (wait func(), err error)) (string, error) {
	wait, err := start()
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
		for v := range t.subs {
			close(v.Next)
		}
		t.subs = nil
		t.mu.Unlock()
		t.rec.finish()
		m.log(t)
		m.mu.Lock()
		delete(m.terms, t.ID)
		m.mu.Unlock()
	}()
	return t.ID, nil
}

func (m *Manager) startShell(t *Terminal, items store.Items, h store.Item, cols, rows int) (func(), error) {
	s, c, err := on(m, t.Vault, t.Host, func(c *conn) (*ssh.Session, error) { return c.NewSession() })
	var f *fault.Error
	if errors.As(err, &f) {
		return nil, err
	}
	if err != nil {
		return nil, fault.New(502, "%s refused another terminal: %v", t.Name, err)
	}
	for _, line := range strings.Split(h.Data["env"], "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			s.Setenv(k, v) // most servers only accept the names in their AcceptEnv
		}
	}
	if k := items[h.Data["key"]]; h.Data["agent"] == "1" && (k.Kind == "key" || h.Data["key"] == store.SystemAgent) {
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

func (m *Manager) log(t *Terminal) {
	err := m.Store.EditLocal(func(items store.Items) error {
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
