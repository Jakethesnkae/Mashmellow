package remote

import (
	"bytes"
	"errors"
	"io"
	"net"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/mosh"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
)

// Homebrew's folder is missing from the path of commands on a Mac. Mosh needs
// UTF-8, which systems know by one of two names.
const startMoshServer = `PATH="$PATH:/usr/local/bin:/opt/homebrew/bin:/opt/local/bin"; mosh-server new -s -c 256 -l LANG=C.UTF-8 || mosh-server new -s -c 256 -l LANG=en_US.UTF-8`

var moshConnect = regexp.MustCompile(`MOSH CONNECT (\d+) (\S{22})`)

// startMosh signs in over SSH and goes on over UDP, which survives a changed
// network and a device that slept.
func (m *Manager) startMosh(t *Terminal, _ store.Items, h store.Item, cols, rows int) (func(), error) {
	s, c, err := on(m, t.Vault, t.Host, func(c *conn) (*ssh.Session, error) { return c.NewSession() })
	if err != nil {
		return nil, err
	}
	release := m.hold(c)
	out, err := s.CombinedOutput(startMoshServer)
	release()
	found := moshConnect.FindSubmatch(out)
	if found == nil {
		out = bytes.TrimSpace(out)
		if err == nil || len(out) == 0 {
			err = errors.New("no answer")
		}
		return nil, fault.New(502, "Mosh did not start on %s. Install the package mosh there. It said: %s", t.Name, append(out[:min(len(out), 300)], (" ("+err.Error()+")")...))
	}
	addr, _, _ := net.SplitHostPort(address(h))
	if h.Data["via"] == "" && h.Data["proxy"] == "" {
		addr, _, _ = net.SplitHostPort(c.RemoteAddr().String()) // a name can have several addresses
	}
	x, err := mosh.Dial(net.JoinHostPort(addr, string(found[1])), string(found[2]), cols, rows, t)
	if errors.Is(err, mosh.ErrSilent) {
		return nil, fault.New(502, "Mosh runs on %s, but UDP port %s does not get through. Open UDP 60000 to 61000 in its firewall.", t.Name, found[1])
	}
	if err != nil {
		return nil, fault.New(502, "Mosh could not connect to %s: %v", t.Name, err)
	}
	t.in, t.close, t.resize = x, x.Close, x.Resize
	if code := h.Data["startup"]; code != "" {
		io.WriteString(x, strings.TrimRight(code, "\n")+"\n")
	}
	return x.Wait, nil
}
