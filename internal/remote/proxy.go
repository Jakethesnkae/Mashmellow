package remote

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
)

type dialer func(ctx context.Context, network, addr string) (net.Conn, error)

// throughProxy reaches an address through a proxy written as
// socks5://name:password@address:port, or http://. The proxy looks up names.
func throughProxy(dial dialer, proxy string) dialer {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		u, err := url.Parse(proxy)
		if err != nil {
			return nil, errors.New("the proxy address is not valid")
		}
		c, err := dial(ctx, network, u.Host)
		if err != nil {
			return nil, fmt.Errorf("the proxy does not answer: %w", err)
		}
		stop := context.AfterFunc(ctx, func() { c.Close() }) // a tunnel through a jump host knows no deadlines
		shake := socksClient
		if u.Scheme == "http" {
			shake = connectClient
		}
		out, err := shake(c, u.User, addr)
		if !stop() && err == nil {
			err = ctx.Err()
		}
		if err != nil {
			c.Close()
			return nil, fmt.Errorf("the proxy refused: %w", err)
		}
		return out, nil
	}
}

type readConn struct {
	net.Conn
	r io.Reader
}

func (c readConn) Read(b []byte) (int, error) { return c.r.Read(b) }

func connectClient(c net.Conn, user *url.Userinfo, addr string) (net.Conn, error) {
	req := &http.Request{Method: "CONNECT", URL: &url.URL{Opaque: addr}, Host: addr, Header: http.Header{}}
	if user != nil {
		pass, _ := user.Password()
		req.SetBasicAuth(user.Username(), pass)
		req.Header["Proxy-Authorization"] = req.Header["Authorization"]
		req.Header.Del("Authorization")
	}
	if err := req.Write(c); err != nil {
		return nil, err
	}
	r := bufio.NewReader(c)
	res, err := http.ReadResponse(r, req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		return nil, errors.New(res.Status)
	}
	return readConn{c, r}, nil // the host's first words may be in r already
}

// socksClient speaks SOCKS5, RFC 1928 and 1929.
func socksClient(c net.Conn, user *url.Userinfo, addr string) (net.Conn, error) {
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(p, 10, 16)
	if err != nil || len(host) > 255 {
		return nil, errors.New("that address is not valid")
	}
	const none, password = 0, 2
	hello := []byte{5, 1, none}
	if user != nil {
		hello = []byte{5, 2, none, password}
	}
	if _, err := c.Write(hello); err != nil {
		return nil, err
	}
	b := make([]byte, 262)
	if _, err := io.ReadFull(c, b[:2]); err != nil {
		return nil, err
	}
	switch {
	case b[0] != 5:
		return nil, errors.New("it is not a SOCKS5 proxy")
	case b[1] == password && user != nil:
		name := user.Username()
		pass, _ := user.Password()
		if len(name) > 255 || len(pass) > 255 {
			return nil, errors.New("the name or password is too long")
		}
		auth := append(append([]byte{1, byte(len(name))}, name...), byte(len(pass)))
		if _, err := c.Write(append(auth, pass...)); err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(c, b[:2]); err != nil {
			return nil, err
		}
		if b[1] != 0 {
			return nil, errors.New("wrong name or password")
		}
	case b[1] != none:
		return nil, errors.New("it wants a name and password")
	}
	req := []byte{5, 1, 0}
	if ip := net.ParseIP(host); ip.To4() != nil {
		req = append(append(req, 1), ip.To4()...)
	} else if ip != nil {
		req = append(append(req, 4), ip...)
	} else {
		req = append(append(req, 3, byte(len(host))), host...)
	}
	if _, err := c.Write(binary.BigEndian.AppendUint16(req, uint16(port))); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(c, b[:5]); err != nil {
		return nil, err
	}
	if b[1] != 0 {
		return nil, fmt.Errorf("it could not reach the host (code %d)", b[1])
	}
	rest := map[byte]int{1: 4, 4: 16, 3: 1 + int(b[4])}[b[3]] + 2 - 1 // the address it used, which nobody needs
	if rest < 2 {
		return nil, errors.New("it gave an answer that makes no sense")
	}
	_, err = io.ReadFull(c, b[:rest])
	return c, err
}
