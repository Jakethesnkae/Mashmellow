// Package syncer keeps a device and the sync server in step.
package syncer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/fault"
)

// Address checks and tidies what someone typed as their server.
func Address(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		if i := strings.IndexAny(s, ":/"); private(s) || i > 0 && private(s[:i]) {
			s = "http://" + s
		} else {
			s = "https://" + s
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" {
		return "", fault.New(400, "That is not a server address. It looks like https://sync.example.com.")
	}
	if u.Scheme == "http" && !private(u.Hostname()) {
		return "", fault.New(400, "Use https for a server outside your own network.")
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/"), nil
}

func private(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		_, tailscale, _ := net.ParseCIDR("100.64.0.0/10")
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || tailscale.Contains(ip)
	}
	for _, end := range []string{".local", ".lan", ".home", ".internal", ".home.arpa"} {
		if strings.HasSuffix(host, end) {
			return true
		}
	}
	return host != "" && !strings.Contains(host, ".")
}

var httpClient = &http.Client{
	Timeout: 30 * time.Second,
	// The token must not follow a redirect to somewhere else.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// offline wraps failures to reach the server at all.
type offline struct{ error }

func (o offline) Unwrap() error { return fault.New(502, "Your sync server cannot be reached.") }

func call[T any](ctx context.Context, server, token, method, path string, in any) (out T, err error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return out, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, server+"/v1"+path, body)
	if err != nil {
		return out, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return out, offline{err}
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 256<<20))
	if err != nil {
		return out, offline{err}
	}
	if res.StatusCode != 200 {
		f := &fault.Error{}
		if json.Unmarshal(b, f) != nil || f.Msg == "" {
			return out, offline{fmt.Errorf("the address answered %d, which is not a Mashmellow server", res.StatusCode)}
		}
		f.Code = res.StatusCode
		return out, f
	}
	if json.Unmarshal(b, &out) != nil {
		return out, offline{fmt.Errorf("the address is not a Mashmellow server")}
	}
	return out, nil
}
