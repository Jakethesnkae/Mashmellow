package remote

import (
	"errors"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
)

const (
	runTimeout = time.Minute
	runOutput  = 64 << 10
)

type RunResult struct {
	Host   string `json:"host"`
	Output string `json:"output"`
	Code   int    `json:"code"`
	Error  string `json:"error,omitempty"`
}

type cappedBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := runOutput - len(c.b); room > 0 {
		c.b = append(c.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

// Run sends one script to many hosts at once.
func (m *Manager) Run(id *crypt.Ident, vault string, hosts []string, code string) ([]RunResult, error) {
	if code == "" || len(hosts) == 0 || len(hosts) > 200 {
		return nil, fault.New(400, "Pick a script and 1 to 200 hosts.")
	}
	out := make([]RunResult, len(hosts))
	var wg sync.WaitGroup
	for i, h := range hosts {
		wg.Go(func() { out[i] = m.runOne(id, vault, h, code) })
	}
	wg.Wait()
	return out, nil
}

func (m *Manager) runOne(id *crypt.Ident, vault, host, code string) RunResult {
	r := RunResult{Host: host}
	c, err := m.Connect(id, vault, host, "")
	if err != nil {
		r.Error = err.Error()
		return r
	}
	defer m.hold(c)()
	s, err := c.NewSession()
	if err != nil {
		r.Error = err.Error()
		return r
	}
	defer s.Close()
	var buf cappedBuffer
	s.Stdout, s.Stderr = &buf, &buf
	done := make(chan error, 1)
	go func() { done <- s.Run(code) }()
	select {
	case err = <-done:
	case <-time.After(runTimeout):
		r.Error = "Still running after a minute, so it was disconnected."
	}
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		r.Code = exit.ExitStatus()
	} else if err != nil {
		r.Error = err.Error()
	}
	buf.mu.Lock()
	r.Output = string(buf.b)
	buf.mu.Unlock()
	return r
}
