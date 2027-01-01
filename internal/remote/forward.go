package remote

import (
	"encoding/binary"
	"io"
	"maps"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

type forward struct {
	vault string
	stop  func()
}

func (m *Manager) StartForward(id *crypt.Ident, vault, rid string) error {
	items, err := m.Store.View(id, vault, wire.View)
	if err != nil {
		return err
	}
	r := items[rid]
	if r.Kind != "rule" {
		return fault.New(404, "That rule no longer exists.")
	}
	port, err := strconv.Atoi(r.Data["bind"])
	if err != nil || port < 1024 || port > 65535 {
		return fault.New(400, "Use a port from 1024 to 65535.")
	}
	target := r.Data["target"]
	if _, _, err := net.SplitHostPort(target); err != nil && r.Data["type"] != "dynamic" {
		return fault.New(400, "Write the destination as address:port.")
	}
	m.mu.Lock()
	running := m.rules[rid] != nil
	m.mu.Unlock()
	if running {
		return fault.New(409, "That rule is already running.")
	}
	c, err := m.Connect(id, vault, r.Data["host"], "")
	if err != nil {
		return err
	}

	var l net.Listener
	var handle func(net.Conn)
	switch r.Data["type"] {
	case "local":
		l, err = net.Listen("tcp", net.JoinHostPort("127.0.0.1", r.Data["bind"]))
		handle = func(in net.Conn) {
			if out, err := c.Dial("tcp", target); err == nil {
				pipe(in, out)
			}
		}
	case "remote":
		l, err = c.Listen("tcp", net.JoinHostPort("127.0.0.1", r.Data["bind"]))
		handle = func(in net.Conn) {
			if out, err := net.DialTimeout("tcp", target, dialTimeout); err == nil {
				pipe(in, out)
			}
		}
	case "dynamic":
		l, err = net.Listen("tcp", net.JoinHostPort("127.0.0.1", r.Data["bind"]))
		handle = func(in net.Conn) { socks(in, c.Dial) }
	default:
		return fault.New(400, "Unknown kind of rule.")
	}
	if err != nil {
		return fault.New(409, "Could not open port %s: %v", r.Data["bind"], err)
	}
	release := m.hold(c)
	var f *forward
	f = &forward{vault: vault, stop: sync.OnceFunc(func() {
		l.Close()
		release()
		m.mu.Lock()
		if m.rules[rid] == f {
			delete(m.rules, rid)
		}
		m.mu.Unlock()
	})}
	m.mu.Lock()
	if m.rules[rid] != nil {
		m.mu.Unlock()
		l.Close()
		release()
		return fault.New(409, "That rule is already running.")
	}
	m.rules[rid] = f
	m.mu.Unlock()
	go func() { c.Wait(); f.stop() }() // shortcut: a dropped connection turns the rule off, add reconnecting if that bites
	go func() {
		defer f.stop()
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer in.Close(); handle(in) }()
		}
	}()
	return nil
}

func (m *Manager) StopForward(rid string) {
	m.mu.Lock()
	f := m.rules[rid]
	m.mu.Unlock()
	if f != nil {
		f.stop()
	}
}

func (m *Manager) Forwards() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.AppendSeq([]string{}, maps.Keys(m.rules)) // never null in JSON
}

func pipe(a, b net.Conn) {
	defer b.Close()
	var wg sync.WaitGroup
	one := func(dst, src net.Conn) {
		io.Copy(dst, src)
		if w, ok := dst.(interface{ CloseWrite() error }); ok {
			w.CloseWrite()
		} else {
			dst.Close()
		}
	}
	wg.Go(func() { one(a, b) })
	wg.Go(func() { one(b, a) })
	wg.Wait()
}

// socks answers one SOCKS5 CONNECT without a password (RFC 1928).
func socks(in net.Conn, dial func(network, addr string) (net.Conn, error)) {
	in.SetDeadline(time.Now().Add(dialTimeout))
	b := make([]byte, 256)
	read := func(n int) bool { _, err := io.ReadFull(in, b[:n]); return err == nil }
	if !read(2) || b[0] != 5 || !read(int(b[1])) {
		return
	}
	in.Write([]byte{5, 0})
	if !read(4) {
		return
	}
	answer := func(code byte) { in.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0}) }
	if b[1] != 1 {
		answer(7)
		return
	}
	var host string
	switch b[3] {
	case 1, 4:
		n := 4
		if b[3] == 4 {
			n = 16
		}
		if !read(n) {
			return
		}
		host = net.IP(b[:n]).String()
	case 3:
		if !read(1) {
			return
		}
		n := int(b[0])
		if !read(n) {
			return
		}
		host = string(b[:n])
	default:
		answer(8)
		return
	}
	if !read(2) {
		return
	}
	out, err := dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(b)))))
	if err != nil {
		answer(5)
		return
	}
	answer(0)
	in.SetDeadline(time.Time{})
	pipe(in, out)
}
