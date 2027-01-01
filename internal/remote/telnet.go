package remote

import (
	"bytes"
	"io"
	"net"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
)

// Telnet commands from RFC 854, plus the two options worth accepting.
const (
	iac, dont, do, wont, will, sb, se = 255, 254, 253, 252, 251, 250, 240
	optEcho, optSGA                   = 1, 3
)

// telnetFilter strips telnet commands from the output and answers them.
type telnetFilter struct {
	out   io.Writer
	reply io.Writer
	state byte
	cmd   byte
}

func (f *telnetFilter) Write(p []byte) (int, error) {
	text := make([]byte, 0, len(p))
	for _, b := range p {
		switch f.state {
		case 0:
			if b == iac {
				f.state = iac
			} else {
				text = append(text, b)
			}
		case iac:
			f.state = 0
			switch b {
			case iac:
				text = append(text, iac)
			case do, dont, will, wont:
				f.cmd, f.state = b, will
			case sb:
				f.state = sb
			}
		case will: // the option that follows do, dont, will or wont
			f.state = 0
			switch {
			case f.cmd == will && (b == optEcho || b == optSGA):
				f.reply.Write([]byte{iac, do, b})
			case f.cmd == will:
				f.reply.Write([]byte{iac, dont, b})
			case f.cmd == do:
				f.reply.Write([]byte{iac, wont, b})
			}
		case sb: // skip a sub-negotiation up to IAC SE
			if b == iac {
				f.state = se
			}
		case se:
			f.state = sb
			if b == se {
				f.state = 0
			}
		}
	}
	_, err := f.out.Write(text)
	return len(p), err
}

type telnetInput struct{ c net.Conn }

func (t telnetInput) Write(p []byte) (int, error) {
	_, err := t.c.Write(bytes.ReplaceAll(p, []byte{iac}, []byte{iac, iac}))
	return len(p), err
}

func (m *Manager) startTelnet(id *crypt.Ident, t *Terminal, items store.Items, h store.Item, _, _ int) (func(), error) {
	c, release, err := m.dial(id, t.Vault, items, h, 0)
	if err != nil {
		return nil, err
	}
	t.in, t.close, t.resize = telnetInput{c}, func() { c.Close() }, func(int, int) {}
	return func() {
		io.Copy(&telnetFilter{out: t, reply: c}, c)
		c.Close()
		release()
	}, nil
}
