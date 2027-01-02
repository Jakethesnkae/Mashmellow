// Package mosh is a client for mosh-server. Both sides number the states they
// reach (the keys typed so far, the screen so far) and send what leads from
// one state to the next, again and again until the other side has it. So lost
// packets, a sleeping device or another network do not end a session.
//
// shortcut: typed letters appear when the host echoes them, add Mosh's local
// guessing for connections slower than about 200 ms.
package mosh

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

const (
	version   = 2
	toClient  = 1 << 63 // in the packet number, says who sent it
	lastState = ^uint64(0)
	piece     = 1000 // bytes of a message in one packet, which fits every network

	again     = 400 * time.Millisecond // without an answer, send once more
	heartbeat = 3 * time.Second
	ackAfter  = 20 * time.Millisecond
	hopAfter  = 10 * time.Second // of silence, then try from a new port
	patience  = 10 * time.Second // for the very first answer
)

var ErrSilent = errors.New("the host does not answer over UDP")

type typed struct {
	state uint64
	data  []byte
}

type Client struct {
	addr string
	box  *ocb
	out  io.Writer

	input   chan []byte
	packets chan []byte
	closing chan struct{}
	done    chan struct{}
	heard   chan struct{} // closed at the first answer
	shut    sync.Once

	// only the loop uses these
	conn        net.Conn
	seq, seen   uint64 // packet numbers
	message     uint64
	sent, acked uint64 // states of what was typed
	screen      uint64 // the state the window shows
	keys        []typed
	theirs      uint16 // their clock, to send back
	theirsAt    time.Time
	lastSent    time.Time
	lastHeard   time.Time
	lastHop     time.Time
	ackDue      bool
	parts       map[uint16][]byte
	partsOf     uint64
	partsWanted int
}

// Dial joins the session that mosh-server announced. Its screen goes to out.
func Dial(addr, key string, cols, rows int, out io.Writer) (*Client, error) {
	raw, err := base64.RawStdEncoding.DecodeString(key)
	if err != nil {
		return nil, err
	}
	c := &Client{addr: addr, out: out, input: make(chan []byte, 64), packets: make(chan []byte, 256), closing: make(chan struct{}), done: make(chan struct{}), heard: make(chan struct{})}
	if c.box, err = newOCB(raw); err != nil {
		return nil, err
	}
	if err = c.hop(); err != nil {
		return nil, err
	}
	go c.loop()
	c.Resize(cols, rows)
	select {
	case <-c.heard:
		return c, nil
	case <-c.done:
	case <-time.After(patience):
		c.Close()
	}
	return nil, ErrSilent
}

// Write types something.
func (c *Client) Write(p []byte) (int, error) {
	const keystroke, keys = 2, 4
	for rest := p; len(rest) > 0; {
		n := min(len(rest), 4096)
		if err := c.queue(field(nil, keystroke, field(nil, keys, rest[:n]))); err != nil {
			return 0, err
		}
		rest = rest[n:]
	}
	return len(p), nil
}

func (c *Client) Resize(cols, rows int) {
	const resize, width, height = 3, 5, 6
	c.queue(field(nil, resize, number(number(nil, width, uint64(cols)), height, uint64(rows))))
}

func (c *Client) queue(instruction []byte) error {
	select {
	case <-c.done:
		return io.ErrClosedPipe
	default:
	}
	select {
	case c.input <- field(nil, 1, instruction):
		return nil
	case <-c.done:
		return io.ErrClosedPipe
	}
}

// Close ends the session on the host too. Wait returns once that is done, or
// after a moment when the host is out of reach.
func (c *Client) Close() { c.shut.Do(func() { close(c.closing) }) }
func (c *Client) Wait()  { <-c.done }

func (c *Client) hop() error {
	conn, err := net.Dial("udp", c.addr)
	if err != nil {
		return err
	}
	if c.conn != nil {
		c.conn.Close()
	}
	c.conn, c.lastHop = conn, time.Now()
	go func() {
		b := make([]byte, 64<<10)
		for {
			n, err := conn.Read(b)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil { // such as "port unreachable", which may pass
				time.Sleep(50 * time.Millisecond)
				continue
			}
			select {
			case c.packets <- bytes.Clone(b[:n]):
			case <-c.done:
				return
			}
		}
	}()
	return nil
}

func (c *Client) loop() {
	defer func() { c.conn.Close(); close(c.done) }()
	tick := time.NewTicker(ackAfter)
	defer tick.Stop()
	c.lastHeard = time.Now()
	closing := c.closing
	var end <-chan time.Time
	for {
		select {
		case k := <-c.input:
			for more := true; more; {
				c.sent++
				c.keys = append(c.keys, typed{c.sent, k})
				select {
				case k = <-c.input:
				default:
					more = false
				}
			}
			c.send()
		case p := <-c.packets:
			if c.receive(p) {
				for range 3 { // nobody is left to ask again
					c.send()
				}
				return
			}
		case <-closing:
			closing = nil
			c.sent = lastState
			c.send()
			end = time.After(2 * time.Second)
		case <-end:
			return
		case <-tick.C:
			quiet := time.Since(c.lastSent)
			if now := time.Now(); now.Sub(c.lastHeard) > hopAfter && now.Sub(c.lastHop) > hopAfter {
				c.hop() // keeps the old one if there is no network at all
				c.lastHop = now
			}
			if c.ackDue || quiet > heartbeat || c.sent != c.acked && quiet > again {
				c.send()
			}
		}
	}
}

// send gives the host everything typed that it has not confirmed, and says
// which screen we have.
func (c *Client) send() {
	var diff []byte
	for _, k := range c.keys {
		diff = append(diff, k.data...)
	}
	m := number(nil, 1, version)
	m = number(m, 2, c.acked)
	m = number(m, 3, c.sent)
	m = number(m, 4, c.screen)
	m = number(m, 5, c.acked)
	m = field(m, 6, diff)
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(m)
	w.Close()

	c.message++
	for i, rest := uint16(0), z.Bytes(); ; i++ {
		n := min(len(rest), piece)
		head := i
		if n == len(rest) {
			head |= 1 << 15 // the last one
		}
		reply := uint16(0xffff)
		if wait := time.Since(c.theirsAt); !c.theirsAt.IsZero() && wait < time.Second {
			reply, c.theirsAt = c.theirs+uint16(wait.Milliseconds()), time.Time{}
		}
		p := binary.BigEndian.AppendUint16(nil, uint16(time.Now().UnixMilli()))
		p = binary.BigEndian.AppendUint16(p, reply)
		p = binary.BigEndian.AppendUint64(p, c.message)
		p = binary.BigEndian.AppendUint16(p, head)
		c.conn.Write(c.seal(append(p, rest[:n]...))) // if it fails now, it is sent again
		if rest = rest[n:]; len(rest) == 0 {
			break
		}
	}
	c.lastSent, c.ackDue = time.Now(), false
}

func (c *Client) seal(p []byte) []byte {
	var nonce [12]byte
	binary.BigEndian.PutUint64(nonce[4:], c.seq) // never used twice, also not after a hop
	c.seq++
	return append(bytes.Clone(nonce[4:]), c.box.seal(nonce, p)...)
}

// receive handles a packet, and says whether the session is over.
func (c *Client) receive(p []byte) bool {
	if len(p) < 8 {
		return false
	}
	var nonce [12]byte
	copy(nonce[4:], p)
	n := binary.BigEndian.Uint64(p)
	b, err := c.box.open(nonce, p[8:])
	if err != nil || n&toClient == 0 || len(b) < 14 {
		return false
	}
	now := time.Now()
	if c.seen == 0 {
		close(c.heard)
	}
	if n > c.seen {
		c.seen, c.theirs, c.theirsAt, c.lastHeard = n, binary.BigEndian.Uint16(b), now, now
	}
	id, head := binary.BigEndian.Uint64(b[4:]), binary.BigEndian.Uint16(b[12:])
	if c.parts == nil || id != c.partsOf {
		c.parts, c.partsOf, c.partsWanted = map[uint16][]byte{}, id, 0
	}
	c.parts[head&0x7fff] = b[14:]
	if head>>15 == 1 {
		c.partsWanted = int(head&0x7fff) + 1
	}
	if len(c.parts) != c.partsWanted {
		return false
	}
	var whole []byte
	for i := range c.partsWanted {
		whole = append(whole, c.parts[uint16(i)]...)
	}
	c.parts = nil
	z, err := zlib.NewReader(bytes.NewReader(whole))
	if err != nil {
		return false
	}
	m, err := io.ReadAll(io.LimitReader(z, 16<<20))
	if err != nil {
		return false
	}
	return c.instruction(m)
}

func (c *Client) instruction(m []byte) bool {
	var from, to, ack uint64
	var diff []byte
	fields(m, func(n int, v uint64, b []byte) {
		switch n {
		case 2:
			from = v
		case 3:
			to = v
		case 4:
			ack = v
		case 6:
			diff = b
		}
	})
	if ack > c.acked && ack <= c.sent {
		c.acked = ack
		for len(c.keys) > 0 && c.keys[0].state <= ack {
			c.keys = c.keys[1:]
		}
	}
	if to > c.screen && from == c.screen { // otherwise wait for one that fits what we show
		c.show(diff)
		c.screen = to
	}
	c.ackDue = true
	if to == lastState {
		c.screen = lastState
	}
	return to == lastState || c.acked == lastState
}

func (c *Client) show(diff []byte) {
	const hostBytes, text = 2, 4
	fields(diff, func(n int, _ uint64, instruction []byte) {
		fields(instruction, func(n int, _ uint64, b []byte) {
			if n != hostBytes {
				return // its size, and which keys it has echoed
			}
			fields(b, func(n int, _ uint64, b []byte) {
				if n == text {
					c.out.Write(b)
				}
			})
		})
	})
}

// What Mosh needs of protocol buffers: numbers, and bytes that can be a message.
func number(b []byte, n int, v uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(b, uint64(n)<<3), v)
}

func field(b []byte, n int, v []byte) []byte {
	return append(binary.AppendUvarint(binary.AppendUvarint(b, uint64(n)<<3|2), uint64(len(v))), v...)
}

// fields calls fn for every field of a message, up to the first damaged one.
func fields(b []byte, fn func(n int, v uint64, data []byte)) {
	for len(b) > 0 {
		tag, k := binary.Uvarint(b)
		if k <= 0 {
			return
		}
		v, l := binary.Uvarint(b[k:])
		if l <= 0 {
			return
		}
		b = b[k+l:]
		switch tag & 7 {
		case 0:
			fn(int(tag>>3), v, nil)
		case 2:
			if v > uint64(len(b)) {
				return
			}
			fn(int(tag>>3), 0, b[:v])
			b = b[v:]
		default:
			return
		}
	}
}
