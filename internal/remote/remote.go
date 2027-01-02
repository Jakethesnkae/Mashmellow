// Package remote talks to the saved hosts: connections, terminals, files,
// port forwarding and snippets.
package remote

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

const (
	dialTimeout = 20 * time.Second
	idleLimit   = 10 * time.Minute
	maxHops     = 5
)

type connID struct{ vault, host string }

// conn is one SSH connection, shared by this device's terminals, files and rules.
type conn struct {
	*ssh.Client
	sftpMu sync.Mutex
	sftp   *sftp.Client // opened on first use, nil again when the host closes it

	busy  int // open terminals, rules, transfers and hosts reached through this one
	used  time.Time
	stale bool // settings changed, so close once the last user of it is done
}

type Manager struct {
	Store *store.Store

	mu      sync.Mutex
	conns   map[connID]*conn
	pending map[string]ssh.PublicKey // host keys seen but not yet trusted
	terms   map[string]*Terminal
	rules   map[string]*forward
}

func New(s *store.Store) *Manager {
	m := &Manager{Store: s, conns: map[connID]*conn{}, pending: map[string]ssh.PublicKey{}, terms: map[string]*Terminal{}, rules: map[string]*forward{}}
	go func() {
		for range time.Tick(time.Minute) {
			m.closeIdle(idleLimit)
		}
	}()
	return m
}

func (m *Manager) closeIdle(limit time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, c := range m.conns {
		if c.busy == 0 && time.Since(c.used) > limit {
			delete(m.conns, k)
			go c.Close()
		}
	}
}

// Refresh drops a vault's connections after its settings changed. What is
// already open keeps running.
func (m *Manager) Refresh(vault string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, c := range m.conns {
		if k.vault == vault {
			delete(m.conns, k)
			c.stale = true
			if c.busy == 0 {
				go c.Close()
			}
		}
	}
}

// End stops everything open for a vault, or for all of them when it is empty.
func (m *Manager) End(vault string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.terms {
		if vault == "" || t.Vault == vault {
			go t.close()
		}
	}
	for _, f := range m.rules {
		if vault == "" || f.vault == vault {
			go f.stop()
		}
	}
	for k, c := range m.conns {
		if vault == "" || k.vault == vault {
			delete(m.conns, k)
			go c.Close()
		}
	}
}

// on opens something on the connection to a host. Hosts allow only so many
// sessions on one connection (10 for OpenSSH), then it goes on with a new one.
func on[T any](m *Manager, vault, host string, open func(*conn) (T, error)) (T, *conn, error) {
	c, err := m.Connect(vault, host, "")
	if err != nil {
		return *new(T), nil, err
	}
	v, err := open(c)
	var full *ssh.OpenChannelError
	if !errors.As(err, &full) {
		return v, c, err
	}
	m.mu.Lock()
	inUse := c.busy > 0
	if k := (connID{vault, host}); inUse && m.conns[k] == c {
		delete(m.conns, k)
		c.stale = true
	}
	m.mu.Unlock()
	if !inUse {
		return v, c, err // the host refuses this altogether
	}
	if c, err = m.Connect(vault, host, ""); err != nil {
		return v, nil, err
	}
	v, err = open(c)
	return v, c, err
}

func (m *Manager) hold(c *conn) (release func()) {
	m.mu.Lock()
	c.busy++
	m.mu.Unlock()
	return sync.OnceFunc(func() {
		m.mu.Lock()
		c.busy--
		c.used = time.Now()
		if c.stale && c.busy == 0 {
			go c.Close()
		}
		m.mu.Unlock()
	})
}

// Shutdown ends everything and waits until recordings and logs are saved.
func (m *Manager) Shutdown() {
	m.End("")
	for range 30 {
		time.Sleep(100 * time.Millisecond)
		m.mu.Lock()
		n := len(m.terms)
		m.mu.Unlock()
		if n == 0 {
			return
		}
	}
}

// Connect returns the open connection to a host, making it if needed. The
// password is only used for hosts that have none saved.
func (m *Manager) Connect(vault, host, password string) (*conn, error) {
	return m.connect(vault, host, password, 0)
}

func (m *Manager) connect(vault, host, password string, hops int) (*conn, error) {
	if hops > maxHops {
		return nil, fault.New(400, "Too many jump hosts in a row.")
	}
	items, err := m.Store.View(vault, wire.View) // checked every time, so lost access counts at once
	if err != nil {
		return nil, err
	}
	h := items.Host(host)
	if h.Kind != "host" {
		return nil, fault.New(404, "That host no longer exists.")
	}
	if p := h.Data["proto"]; p == "telnet" || p == "serial" {
		return nil, fault.New(400, "%s does not use SSH, so it only has a terminal.", h.Data["name"])
	}
	k := connID{vault, host}
	m.mu.Lock()
	if c := m.conns[k]; c != nil {
		c.used = time.Now()
		m.mu.Unlock()
		return c, nil
	}
	m.mu.Unlock()

	cfg, err := m.clientConfig(vault, items, h, password)
	if err != nil {
		return nil, err
	}
	nc, release, err := m.dial(vault, items, h, hops)
	if err != nil {
		cfg.done()
		return nil, err
	}
	limit := dialTimeout
	if h.Data["key"] == store.SystemAgent {
		limit = time.Minute // to find the hardware key and touch it
	}
	timer := time.AfterFunc(limit, func() { nc.Close() })
	sc, chans, reqs, err := ssh.NewClientConn(nc, address(h), cfg.ClientConfig)
	timer.Stop()
	cfg.done()
	if err != nil {
		nc.Close()
		release()
		if cfg.hostErr != nil {
			return nil, cfg.hostErr
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, &fault.Error{Code: 409, Msg: h.Data["name"] + " did not accept the sign-in.", Extra: map[string]string{"need": "password", "host": host}}
		}
		return nil, fault.New(502, "Could not connect to %s: %v", h.Data["name"], err)
	}
	c := &conn{Client: ssh.NewClient(sc, chans, reqs), used: time.Now()}
	m.mu.Lock()
	if old := m.conns[k]; old != nil { // someone else won the race
		m.mu.Unlock()
		c.Close()
		release()
		return old, nil
	}
	m.conns[k] = c
	m.mu.Unlock()
	done := make(chan struct{})
	go func() {
		c.Wait()
		close(done)
		release()
		m.mu.Lock()
		if m.conns[k] == c {
			delete(m.conns, k)
		}
		m.mu.Unlock()
	}()
	go keepAlive(c.Client, done)
	return c, nil
}

func keepAlive(c *ssh.Client, done <-chan struct{}) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
		}
		dead := time.AfterFunc(dialTimeout, func() { c.Close() })
		_, _, err := c.SendRequest("keepalive@openssh.com", true, nil)
		dead.Stop()
		if err != nil {
			c.Close()
			return
		}
	}
}

func address(h store.Item) string {
	port := h.Data["port"]
	if port == "" {
		port = "22"
		if h.Data["proto"] == "telnet" {
			port = "23"
		}
	}
	return net.JoinHostPort(strings.Trim(h.Data["addr"], "[] "), port)
}

// dial opens the plain connection, straight or through the jump host.
func (m *Manager) dial(vault string, items store.Items, h store.Item, hops int) (net.Conn, func(), error) {
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()
	release := func() {}
	dial := dialer((&net.Dialer{}).DialContext)
	if via := h.Data["via"]; via != "" {
		j, err := m.connect(vault, via, "", hops+1)
		if err != nil {
			return nil, nil, err
		}
		release = m.hold(j)
		dial = j.DialContext
	}
	if proxy := h.Data["proxy"]; proxy != "" {
		dial = throughProxy(dial, proxy)
	}
	c, err := dial(ctx, "tcp", address(h))
	if err != nil {
		release()
		return nil, nil, fault.New(502, "Could not reach %s: %v", h.Data["name"], err)
	}
	return c, release, nil
}

type hostConfig struct {
	*ssh.ClientConfig
	hostErr error
	done    func() // lets go of the agent
}

func (m *Manager) clientConfig(vault string, items store.Items, h store.Item, password string) (*hostConfig, error) {
	d := h.Data
	if d["user"] == "" {
		return nil, fault.New(400, "Give %s a username first.", d["name"])
	}
	c := &hostConfig{ClientConfig: &ssh.ClientConfig{User: d["user"]}, done: func() {}}
	if d["key"] == store.SystemAgent {
		a, conn, err := systemAgent()
		if err != nil {
			return nil, err
		}
		c.done = func() { conn.Close() }
		c.Auth = append(c.Auth, ssh.PublicKeysCallback(a.Signers))
	} else if k := items[d["key"]]; k.Kind == "key" {
		s, err := signer(k)
		if err != nil {
			return nil, err
		}
		c.Auth = append(c.Auth, ssh.PublicKeys(s))
	}
	if password == "" {
		password = d["password"]
	}
	if password != "" {
		c.Auth = append(c.Auth, ssh.Password(password), ssh.KeyboardInteractive(func(_, _ string, qs []string, echo []bool) ([]string, error) {
			out := make([]string, len(qs))
			for i := range qs {
				if echo[i] {
					return nil, errors.New("the host asked something other than a password")
				}
				out[i] = password
			}
			return out, nil
		}))
	}

	where := trustName(items, h)
	local, err := m.Store.Local()
	if err != nil {
		c.done()
		return nil, err
	}
	var known []ssh.PublicKey
	for _, it := range slices.Concat(slices.Collect(maps.Values(items)), slices.Collect(maps.Values(local))) {
		if it.Kind == "known" && it.Data["where"] == where && (it.Data["vault"] == "" || it.Data["vault"] == vault) {
			if raw, err := base64.StdEncoding.DecodeString(it.Data["blob"]); err == nil {
				if pk, err := ssh.ParsePublicKey(raw); err == nil {
					known = append(known, pk)
				}
			}
		}
	}
	for _, pk := range known { // ask for the kind of key we already know
		if pk.Type() == ssh.KeyAlgoRSA {
			c.HostKeyAlgorithms = append(c.HostKeyAlgorithms, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256)
		} else {
			c.HostKeyAlgorithms = append(c.HostKeyAlgorithms, pk.Type())
		}
	}
	c.HostKeyCallback = func(_ string, _ net.Addr, got ssh.PublicKey) error {
		for _, pk := range known {
			if bytes.Equal(pk.Marshal(), got.Marshal()) {
				return nil
			}
		}
		fp := ssh.FingerprintSHA256(got)
		if len(known) > 0 {
			c.hostErr = fault.New(409, "The key of %s has changed to %s. Someone may be intercepting the connection. If you reinstalled the host, delete its entry under Known hosts and connect again.", where, fp)
			return c.hostErr
		}
		m.mu.Lock()
		if len(m.pending) > 1000 {
			clear(m.pending)
		}
		m.pending[vault+"|"+where+"|"+fp] = got
		m.mu.Unlock()
		c.hostErr = &fault.Error{Code: 409, Msg: "First connection to " + where + ".", Extra: map[string]string{"need": "trust", "where": where, "fingerprint": fp}}
		return c.hostErr
	}
	return c, nil
}

// trustName tells hosts with the same private address apart by their jump host.
func trustName(items store.Items, h store.Item) string {
	where := address(h)
	if v := items.Host(h.Data["via"]); v.Kind == "host" {
		where += " via " + address(v)
	}
	return where
}

// Trust saves a host key that this server itself saw moments ago.
func (m *Manager) Trust(vault, where, fp string) error {
	k := vault + "|" + where + "|" + fp
	m.mu.Lock()
	pk := m.pending[k]
	m.mu.Unlock()
	if pk == nil {
		return fault.New(409, "Connect again, then confirm the fingerprint.")
	}
	add := func(items store.Items) error {
		for _, it := range items {
			if it.Kind == "known" && it.Data["where"] == where && (it.Data["vault"] == "" || it.Data["vault"] == vault) {
				return fault.New(409, "A key is already saved for %s.", where)
			}
		}
		iid := crypt.NewID()
		items[iid] = store.Item{ID: iid, Kind: "known", Data: map[string]string{"name": where, "where": where, "type": pk.Type(), "fingerprint": fp, "blob": base64.StdEncoding.EncodeToString(pk.Marshal()), "seen": time.Now().UTC().Format(time.RFC3339)}}
		return nil
	}
	if _, err := m.Store.View(vault, wire.Edit); err == nil {
		return m.Store.Edit(vault, wire.Edit, add)
	}
	return m.Store.EditLocal(func(items store.Items) error { // may not edit the vault, so only for this device
		if err := add(items); err != nil {
			return err
		}
		for _, it := range items {
			if it.Kind == "known" && it.Data["where"] == where && it.Data["vault"] == "" {
				it.Data["vault"] = vault
			}
		}
		return nil
	})
}

// forwardAgent lets the remote host use this host's own key, and no other. For
// keys that stay in the computer's agent, that means all that the agent has.
func forwardAgent(c *conn, s *ssh.Session, key store.Item) error {
	if key.Kind == "" {
		a, conn, err := systemAgent()
		if err != nil {
			return err
		}
		go func() { c.Wait(); conn.Close() }()
		if err := agent.ForwardToAgent(c.Client, a); err != nil && !strings.Contains(err.Error(), "already have handler") {
			return err
		}
		return agent.RequestAgentForwarding(s)
	}
	raw, err := ssh.ParseRawPrivateKey([]byte(key.Data["private"]))
	if err != nil {
		return err
	}
	ring := agent.NewKeyring()
	if err := ring.Add(agent.AddedKey{PrivateKey: raw}); err != nil {
		return err
	}
	if err := agent.ForwardToAgent(c.Client, ring); err != nil && !strings.Contains(err.Error(), "already have handler") {
		return err
	}
	return agent.RequestAgentForwarding(s)
}
