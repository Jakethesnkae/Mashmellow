package e2e

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
)

// signIn gets a server token the way a modified app could.
func signIn(t *testing.T, s *server, name, password string, salt []byte) string {
	t.Helper()
	_, key := crypt.Stretch(password, salt)
	code, out := request(t, http.DefaultClient, "POST", s.url+"/v1/login", "", M{"name": name, "signIn": key})
	var v struct{ Token string }
	if json.Unmarshal(out, &v); code != 200 || v.Token == "" {
		t.Fatalf("sign-in: %d %s", code, out)
	}
	return v.Token
}
