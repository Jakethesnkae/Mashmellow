package e2e

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Jakethesnkae/Mashmellow/internal/store"
)

func TestTwoDevicesEditAtOnce(t *testing.T) {
	s, a := first(t)
	v := a.path("Personal")
	a.call("PUT", v+"/items/shared", snippet("shared", "one"), 200)
	a.syncNow("ok")
	b := s.device("jake", pass)
	if !b.names("Personal")["shared"] {
		t.Fatal("the second device did not get the first one's snippet")
	}

	var wg sync.WaitGroup
	for i, d := range []*device{a, b} {
		wg.Go(func() {
			for n := range 15 {
				d.call("PUT", fmt.Sprintf("%s/items/d%d-%d", v, i, n), snippet(fmt.Sprintf("s%d-%d", i, n), "x"), 200)
				d.call("POST", "/api/sync", nil, 200)
			}
		})
	}
	wg.Wait()
	a.call("PUT", v+"/items/shared", snippet("shared", "old"), 200)
	time.Sleep(5 * time.Millisecond)
	b.call("PUT", v+"/items/shared", snippet("shared", "newest"), 200)
	b.call("DELETE", v+"/items/d0-0", nil, 200)
	for range 3 {
		a.call("POST", "/api/sync", nil, 200)
		b.call("POST", "/api/sync", nil, 200)
	}
	for _, d := range []*device{a, b} {
		if n := len(d.names("Personal")); n != 30 {
			t.Errorf("a device has %d snippets, want 30", n)
		}
		if !has(d.vault("Personal"), "newest") {
			t.Error("the newest edit did not win everywhere")
		}
	}
}

func TestWorksOfflineAndCatchesUp(t *testing.T) {
	s, a := first(t)
	b := s.device("jake", pass)
	v := a.path("Personal")
	s.down.Store(true)
	a.call("PUT", v+"/items/x", snippet("made offline", "x"), 200)
	a.syncNow("offline")
	a = newDevice(t, copyDir(t, a.dir)) // the app restarts while still offline
	if !a.names("Personal")["made offline"] {
		t.Fatal("an offline edit was lost over a restart")
	}
	s.down.Store(false)
	a.syncNow("ok")
	b.syncNow("ok")
	if !b.names("Personal")["made offline"] {
		t.Fatal("an offline edit did not reach the other device")
	}
}

func copyDir(t *testing.T, from string) string {
	to := t.TempDir()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	return to
}

func TestRestoringAnOldServerBackupLosesNothing(t *testing.T) {
	s, a := first(t)
	v := a.path("Personal")
	a.call("PUT", v+"/items/1", snippet("before", "x"), 200)
	a.syncNow("ok")
	old, _ := os.ReadFile(filepath.Join(s.dir, "mashmellow-server.json"))
	a.call("PUT", v+"/items/2", snippet("after", "x"), 200)
	a.syncNow("ok")
	os.WriteFile(filepath.Join(s.dir, "mashmellow-server.json"), old, 0o600)
	s.restart()
	a.syncNow("ok")
	b := s.device("jake", pass)
	if n := b.names("Personal"); !n["before"] || !n["after"] {
		t.Fatalf("after a restore the server has %v", n)
	}
}

func TestServerCannotReadVaults(t *testing.T) {
	s, a := first(t)
	v := a.path("Personal")
	a.call("PUT", v+"/items/h", M{"kind": "host", "data": M{"name": "secret-name", "addr": "10.9.8.7", "user": "root", "password": "hunter2hunter2"}}, 200)
	a.syncNow("ok")
	for _, f := range []string{filepath.Join(s.dir, "mashmellow-server.json"), filepath.Join(a.dir, "mashmellow.json")} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range []string{"secret-name", "10.9.8.7", "hunter2", "Personal", pass} {
			if bytes.Contains(b, []byte(w)) {
				t.Errorf("%s contains %q", filepath.Base(f), w)
			}
		}
	}
	if st := a.state(); has(st, "hunter2") || !has(st, "has_password:1") {
		t.Error("the interface gets the password back")
	}
}

func TestPasswordChangeReachesOtherDevices(t *testing.T) {
	s, a := first(t)
	b := s.device("jake", pass)
	a.call("POST", "/api/password", M{"old": "wrong wrong", "new": "another password"}, 403)
	a.call("POST", "/api/password", M{"old": pass, "new": "another password"}, 200)
	a.syncNow("ok")
	b.syncNow("signin")
	b.path("Personal") // still works, it only stopped syncing
	b.call("POST", "/api/login", M{"server": s.url, "name": "someone", "password": pass}, 409)
	b.call("POST", "/api/login", M{"server": s.url, "name": "jake", "password": "another password"}, 200)
	b.syncNow("ok")
	newDevice(t, t.TempDir()).call("POST", "/api/login", M{"server": s.url, "name": "jake", "password": pass}, 401)
}

func TestSharingAndRoles(t *testing.T) {
	s, jake := first(t)
	dana := s.join(jake, "dana")
	jake.call("POST", "/api/vaults", M{"name": "Team"}, 200)
	team := jake.path("Team")
	jake.call("PUT", team+"/items/1", snippet("deploy", "x"), 200)
	jake.call("PUT", team+"/members/nobody", M{"role": "view"}, 404)
	jake.call("PUT", team+"/members/dana", M{"role": "view"}, 200)
	dana.syncNow("ok")
	if !dana.names("Team")["deploy"] {
		t.Fatal("dana did not get the shared vault")
	}
	dana.call("PUT", team+"/items/2", snippet("no", "x"), 403)
	dana.call("DELETE", team+"/items/1", nil, 403)
	dana.call("PUT", team+"/members/dana", M{"role": "owner"}, 403)
	dana.call("DELETE", team, nil, 403)
	dana.call("POST", "/api/invites", nil, 403)
	dana.call("GET", "/api/backup", nil, 403)
	dana.call("DELETE", "/api/accounts/jake", nil, 403)

	// the server itself refuses too, whatever the app allows
	_, out := request(t, http.DefaultClient, "POST", s.url+"/v1/salt", "", M{"name": "dana"})
	var salt struct{ Salt []byte }
	json.Unmarshal(out, &salt)
	token := signIn(t, s, "dana", "dana's password", salt.Salt)
	id := team[len("/api/vaults/"):]
	for _, c := range []struct {
		method, path string
		in           any
	}{{"PUT", "/v1/vaults/" + id, M{"rev": 2, "blob": []byte("x")}}, {"DELETE", "/v1/vaults/" + id, nil}, {"DELETE", "/v1/vaults/" + id + "/members/jake", nil}, {"GET", "/v1/backup", nil}} {
		if code, out := request(t, http.DefaultClient, c.method, s.url+c.path, token, c.in); code != 403 {
			t.Errorf("%s %s: got %d, want 403: %s", c.method, c.path, code, out)
		}
	}

	jake.call("PUT", team+"/members/dana", M{"role": "edit"}, 200)
	dana.syncNow("ok")
	dana.call("PUT", team+"/items/2", snippet("from dana", "x"), 200)
	dana.syncNow("ok")
	jake.syncNow("ok")
	if !jake.names("Team")["from dana"] {
		t.Fatal("jake did not get dana's edit")
	}
	jake.call("DELETE", team+"/members/jake", nil, 409) // last owner
	jake.call("DELETE", team+"/members/dana", nil, 200)
	dana.syncNow("ok")
	if dana.vault("Team") != nil {
		t.Fatal("dana still has the vault after being removed")
	}
	jake.call("DELETE", "/api/accounts/dana", nil, 200)
	dana.syncNow("signin")
}

func TestRevokedAndForgottenDevices(t *testing.T) {
	s, a := first(t)
	b := s.device("jake", pass)
	a.syncNow("ok")
	for _, d := range a.state()["devices"].([]any) {
		if d := d.(M); d["current"] == false {
			a.call("DELETE", "/api/devices/"+d["id"].(string), nil, 200)
		}
	}
	b.syncNow("signin")
	b.call("POST", "/api/login", M{"server": s.url, "name": "jake", "password": pass}, 200)
	b.syncNow("ok")
}

func TestSyncIsOptional(t *testing.T) {
	a := newDevice(t, t.TempDir())
	v := a.path("Personal") // there from the first start, without any account
	a.call("PUT", v+"/items/1", snippet("local", "x"), 200)
	a.syncNow("off")
	a.call("PUT", v+"/members/dana", M{"role": "view"}, 409)
	again := newDevice(t, a.dir)
	if !again.names("Personal")["local"] {
		t.Fatal("a snippet was lost over a restart")
	}

	s := newServer(t)
	a.call("POST", "/api/register", M{"server": "http://example.com", "invite": "code", "name": "jake", "password": pass}, 400) // not encrypted
	a.call("POST", "/api/register", M{"server": s.url, "invite": "code", "name": "jake", "password": "short"}, 400)
	a.call("POST", "/api/register", M{"server": s.url, "invite": "code", "name": "jake", "password": pass}, 200)
	a.syncNow("ok")
	if a.path("Personal") != v {
		t.Error("turning on sync gave the vault a new ID, which ends its terminals")
	}

	// a second device that already had something of its own keeps it
	b := newDevice(t, t.TempDir())
	b.call("PUT", b.path("Personal")+"/items/2", snippet("from b", "x"), 200)
	b.call("POST", "/api/login", M{"server": s.url, "name": "jake", "password": pass}, 200)
	if !b.names("Personal")["local"] || !b.names("From this device")["from b"] {
		t.Fatalf("vaults after signing in: %v", b.state()["vaults"])
	}
	a.syncNow("ok")
	if !a.names("From this device")["from b"] {
		t.Fatal("what the second device had did not reach the first")
	}

	// leaving keeps the vaults, and coming back does not double them
	b.call("POST", "/api/leave", nil, 200)
	b.syncNow("off")
	b.call("PUT", b.path("Personal")+"/items/3", snippet("made alone", "x"), 200)
	b.call("POST", "/api/login", M{"server": s.url, "name": "jake", "password": pass}, 200)
	b.syncNow("ok")
	a.syncNow("ok")
	if n := len(a.state()["vaults"].([]any)); n != 2 || !a.names("Personal")["made alone"] {
		t.Fatalf("%d vaults after coming back: %v", n, a.state()["vaults"])
	}

	// or with somebody else's account on the same server
	code := a.call("POST", "/api/invites", nil, 200)["code"]
	b.call("POST", "/api/leave", nil, 200)
	b.call("POST", "/api/register", M{"server": s.url, "invite": code, "name": "dana", "password": pass}, 200)
	b.syncNow("ok")
	if !b.names("Personal")["made alone"] || len(b.state()["vaults"].([]any)) != 2 {
		t.Fatal("the vaults did not move to the new account")
	}
	a.call("PUT", a.path("Personal")+"/items/4", snippet("private", "x"), 200)
	a.syncNow("ok")
	b.syncNow("ok")
	if b.names("Personal")["private"] {
		t.Fatal("two accounts ended up in one vault")
	}
}

func TestLeavingDropsOtherPeoplesVaults(t *testing.T) {
	s, jake := first(t)
	dana := s.join(jake, "dana")
	jake.call("POST", "/api/vaults", M{"name": "Team"}, 200)
	jake.call("PUT", jake.path("Team")+"/members/dana", M{"role": "view"}, 200)
	dana.syncNow("ok")
	dana.path("Team")
	s.down.Store(true)
	dana.call("POST", "/api/leave", nil, 409) // unsent changes could be lost
	s.down.Store(false)
	dana.call("POST", "/api/leave", nil, 200)
	if dana.vault("Team") != nil || dana.vault("Personal") == nil {
		t.Fatalf("after leaving: %v", dana.state()["vaults"])
	}
}

func TestDeviceKey(t *testing.T) {
	s, a := first(t)
	dir := copyDir(t, a.dir) // the files turn up on another computer, without the key
	os.Remove(filepath.Join(dir, "device.key"))
	b := newDevice(t, dir)
	if st := b.state(); st["locked"] != true || has(st, "vaults") {
		t.Fatalf("vaults open without the key: %v", st)
	}
	b.call("POST", "/api/vaults", M{"name": "x"}, 403)
	b.call("POST", "/api/unlock", M{"password": "wrong wrong"}, 403)
	b.call("POST", "/api/unlock", M{"password": pass}, 200)
	b.path("Personal")
	b.syncNow("signin")
	b.call("POST", "/api/login", M{"server": s.url, "name": "jake", "password": pass}, 200)
	b.syncNow("ok")

	dir = copyDir(t, newDevice(t, t.TempDir()).dir)
	os.Remove(filepath.Join(dir, "device.key"))
	if _, err := store.Open(dir); err == nil {
		t.Fatal("vaults that cannot be opened were silently replaced")
	}
}

func TestTwoProgramsShareAFolder(t *testing.T) {
	a := newDevice(t, t.TempDir())
	b := newDevice(t, a.dir)
	v := a.path("Personal")
	for i := range 10 {
		a.call("PUT", fmt.Sprintf("%s/items/a%d", v, i), snippet(fmt.Sprintf("a%d", i), "x"), 200)
		b.call("PUT", fmt.Sprintf("%s/items/b%d", v, i), snippet(fmt.Sprintf("b%d", i), "x"), 200)
	}
	if n := len(a.names("Personal")); n != 20 {
		t.Fatalf("%d of 20 snippets are left", n)
	}
}

func TestTwoStepSignIn(t *testing.T) {
	s, a := first(t)
	secret := a.call("POST", "/api/totp", M{}, 200)["secret"].(string)
	a.call("POST", "/api/totp", M{"secret": secret, "code": "000000"}, 403)
	a.call("POST", "/api/totp", M{"secret": secret, "code": codeAt(t, secret, -30)}, 200)
	b := newDevice(t, t.TempDir())
	in := M{"server": s.url, "name": "jake", "password": pass}
	if e := b.call("POST", "/api/login", in, 401); !has(e, "need:code") {
		t.Fatalf("no code was asked for: %v", e)
	}
	in["code"] = codeAt(t, secret, -30)
	b.call("POST", "/api/login", in, 401) // used already
	in["code"] = codeAt(t, secret, 0)
	b.call("POST", "/api/login", in, 200)
	a.call("POST", "/api/totp", M{"code": codeAt(t, secret, 30)}, 200)
	s.device("jake", pass)
}

func codeAt(t *testing.T, secret string, offset int64) string {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	h := hmac.New(sha1.New, key)
	binary.Write(h, binary.BigEndian, (time.Now().Unix()+offset)/30)
	sum := h.Sum(nil)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[sum[19]&15:])&0x7fffffff%1e6)
}

func TestGuessingIsSlowedDown(t *testing.T) {
	s, _ := first(t)
	code := 0
	for range 11 {
		code, _ = request(t, http.DefaultClient, "POST", s.url+"/v1/login", "", M{"name": "jake", "signIn": []byte("nope")})
	}
	if code != 429 {
		t.Fatalf("the eleventh guess got %d", code)
	}
	// unknown names look just like known ones
	_, x := request(t, http.DefaultClient, "POST", s.url+"/v1/salt", "", M{"name": "ghost"})
	_, y := request(t, http.DefaultClient, "POST", s.url+"/v1/salt", "", M{"name": "ghost"})
	if string(x) != string(y) || len(x) < 20 {
		t.Fatalf("salt for an unknown name: %s then %s", x, y)
	}
}

// devices maps what the overview says about each device, by name.
func (d *device) devices() map[string]string {
	d.t.Helper()
	d.syncNow("ok")
	out := map[string]string{}
	for _, v := range d.state()["devices"].([]any) {
		name := "other"
		if v.(M)["current"] == true {
			name = "this"
		}
		out[name] = v.(M)["synced"].(string)
	}
	return out
}

func TestChangesArriveAtOnceAndTheOverviewKnows(t *testing.T) {
	s, a := first(t)
	b := s.device("jake", pass)
	v := a.path("Personal")
	a.call("PUT", v+"/items/1", snippet("one", "x"), 200)
	if got := a.devices(); got["this"] != "yes" || got["other"] != "no" {
		t.Fatalf("while the other device lacks a change: %v", got)
	}
	a.y.Start()
	b.y.Start()
	eventually(t, "the other device catches up", func() bool { return b.names("Personal")["one"] && a.devices()["other"] == "yes" })
	time.Sleep(200 * time.Millisecond) // both are waiting for news now
	begin := time.Now()
	a.call("PUT", v+"/items/2", snippet("two", "x"), 200)
	for !b.names("Personal")["two"] {
		if time.Since(begin) > 3*time.Second {
			t.Fatal("a change took more than 3 seconds to arrive")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("a change reached the other device after %v", time.Since(begin).Round(time.Millisecond))
	s.restart()
	a.syncNow("ok")
	if got := a.state()["devices"]; !has(got, "synced:yes") {
		t.Fatalf("after a server restart: %v", got)
	}
}

func TestBadPortsAreRefused(t *testing.T) {
	d, v := solo(t)
	for _, p := range []string{"0", "65536", "ssh", "-1"} {
		d.call("PUT", v+"/items/h", M{"kind": "host", "data": M{"name": "h", "addr": "x", "port": p}}, 400)
	}
	d.call("PUT", v+"/items/h", M{"kind": "host", "data": M{"name": "h", "addr": " x ", "port": " 22 "}}, 200)
}
