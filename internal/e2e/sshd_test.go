// Package e2e tests the apps and the sync server together, as people use them.
package e2e

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sshd is a tiny SSH server for user "deploy" with password "pw" or any key: an
// echoing shell, exec that only prints the command, forwarding, and SFTP on an
// in-memory disk, so tests never touch real files.
type sshd struct {
	net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

// drop cuts every open connection, as a network failure would.
func (s *sshd) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
	s.conns = nil
}

func startSSHD(t *testing.T, addr string) *sshd {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	hostKey, _ := ssh.NewSignerFromKey(priv)
	cfg := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if c.User() == "deploy" && string(p) == "pw" {
			return nil, nil
		}
		return nil, io.EOF
	}, PublicKeyCallback: func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if c.User() == "deploy" {
			return nil, nil
		}
		return nil, io.EOF
	}}
	cfg.AddHostKey(hostKey)
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := &sshd{Listener: l}
	t.Cleanup(func() { l.Close(); srv.drop() })
	disk := sftp.InMemHandler()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			srv.mu.Lock()
			srv.conns = append(srv.conns, c)
			srv.mu.Unlock()
			go serveSSH(c, cfg, disk)
		}
	}()
	return srv
}

// remoteForward opens the port a client asked for and sends visitors back to it.
func remoteForward(conn *ssh.ServerConn, reqs <-chan *ssh.Request) {
	for r := range reqs {
		if r.Type != "tcpip-forward" {
			if r.WantReply {
				r.Reply(r.Type == "keepalive@openssh.com", nil)
			}
			continue
		}
		var in struct {
			Host string
			Port uint32
		}
		ssh.Unmarshal(r.Payload, &in)
		l, err := net.Listen("tcp", net.JoinHostPort(in.Host, strconv.Itoa(int(in.Port))))
		r.Reply(err == nil, nil)
		if err != nil {
			continue
		}
		go func() { conn.Wait(); l.Close() }()
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				ch, rs, err := conn.OpenChannel("forwarded-tcpip", ssh.Marshal(struct {
					Host  string
					Port  uint32
					From  string
					FPort uint32
				}{in.Host, in.Port, "127.0.0.1", 1}))
				if err != nil {
					c.Close()
					continue
				}
				go ssh.DiscardRequests(rs)
				go func() { io.Copy(ch, c); ch.CloseWrite() }()
				go func() { io.Copy(c, ch); c.Close() }()
			}
		}()
	}
}

func serveSSH(c net.Conn, cfg *ssh.ServerConfig, disk sftp.Handlers) {
	conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	defer conn.Close()
	go remoteForward(conn, reqs)
	for nc := range chans {
		if nc.ChannelType() == "direct-tcpip" {
			var d struct {
				Host  string
				Port  uint32
				From  string
				FPort uint32
			}
			ssh.Unmarshal(nc.ExtraData(), &d)
			out, err := net.Dial("tcp", net.JoinHostPort(d.Host, strconv.Itoa(int(d.Port))))
			if err != nil {
				nc.Reject(ssh.ConnectionFailed, err.Error())
				continue
			}
			ch, r, _ := nc.Accept()
			go ssh.DiscardRequests(r)
			go func() { io.Copy(ch, out); ch.Close() }()
			go func() { io.Copy(out, ch); out.Close() }()
			continue
		}
		ch, r, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for req := range r {
				req.Reply(req.Type != "env", nil)
				switch req.Type {
				case "exec":
					cmd := string(req.Payload[4:])
					io.WriteString(ch, "ran "+cmd)
					code := uint32(0)
					if strings.Contains(cmd, "false") {
						code = 3
					}
					ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, code))
					ch.Close()
				case "subsystem":
					s := sftp.NewRequestServer(ch, disk)
					go func() { s.Serve(); ch.Close() }()
				case "shell":
					go func() { io.WriteString(ch, "welcome\r\n"); io.Copy(ch, ch); ch.Close() }()
				}
			}
		}()
	}
}
