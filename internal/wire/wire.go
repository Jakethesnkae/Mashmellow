// Package wire is what devices and the sync server say to each other. The
// server sees names, sizes and who shares with whom, never what is in a vault.
package wire

import "regexp"

// Account is public apart from Priv, which is locked with the password.
type Account struct {
	Name string `json:"name"`
	Salt []byte `json:"salt"`
	Pub  []byte `json:"pub"`
	Priv []byte `json:"priv"`
}

type Member struct {
	Role string `json:"role"`
	Key  []byte `json:"key"` // the vault's key, sealed to this person
}

// Vault is one encrypted vault. Rev changes with every change on the server.
type Vault struct {
	ID      string            `json:"id"`
	Rev     int64             `json:"rev"`
	Members map[string]Member `json:"members"`
	Blob    []byte            `json:"blob"`
}

const (
	View  = "view"
	Edit  = "edit"
	Owner = "owner"
)

var rank = map[string]int{View: 1, Edit: 2, Owner: 3}

func ValidRole(r string) bool       { return rank[r] > 0 }
func Allows(have, need string) bool { return rank[have] >= rank[need] }

func (v Vault) HasOwner() bool {
	for _, m := range v.Members {
		if m.Role == Owner {
			return true
		}
	}
	return false
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

func ValidName(n string) bool { return nameRe.MatchString(n) }

type Register struct {
	Account Account `json:"account"`
	SignIn  []byte  `json:"signIn"`
	Invite  string  `json:"invite"`
	Device  string  `json:"device"`
	Brief   bool    `json:"brief,omitempty"`
}

type Login struct {
	Name   string `json:"name"`
	SignIn []byte `json:"signIn"`
	Code   string `json:"code"`
	Device string `json:"device"`
	Brief  bool   `json:"brief,omitempty"` // a browser page, which does not stay signed in
}

type Session struct {
	Token   string  `json:"token"`
	Account Account `json:"account"`
}

type Device struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Seen    int64  `json:"seen"`
	Current bool   `json:"current"`
	// Synced is "yes", "no", or empty when the device has not been back since
	// the server started.
	Synced string `json:"synced"`
}

// Me is what a signed-in person may know about the server.
type Me struct {
	Name    string            `json:"name"`
	Admin   bool              `json:"admin"`
	TOTP    bool              `json:"totp"`
	Devices []Device          `json:"devices"`
	People  map[string][]byte `json:"people"` // everyone's public key
}

// Have says which revision of each vault the device holds.
type Have struct {
	Have map[string]int64 `json:"have"`
}

// News is every vault the person can open, in full where theirs is out of date.
type News struct {
	IDs    []string `json:"ids"`
	Vaults []Vault  `json:"vaults"`
}

type NewPassword struct {
	Old    []byte `json:"old"`
	Salt   []byte `json:"salt"`
	SignIn []byte `json:"signIn"`
	Priv   []byte `json:"priv"`
}
