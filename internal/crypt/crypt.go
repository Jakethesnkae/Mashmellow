// Package crypt is every cryptographic step in one place. It runs on devices
// and in the browser console. The sync server never holds a key.
//
// A password becomes two independent keys. One unlocks the person's private
// key and never leaves the device. The other proves who they are to the
// server. Each vault has its own random key, sealed to every member.
package crypt

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/nacl/box"
)

// Ident is a person whose private key is unlocked.
type Ident struct {
	Name      string
	Pub, Priv *[32]byte
}

func NewID() string { return hex.EncodeToString(Random(12)) }

func Random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b) // never returns an error since Go 1.24
	return b
}

var kdf sync.Mutex // one at a time keeps memory use flat on phones

// Stretch derives the unlocking key and the sign-in key from a password.
func Stretch(password string, salt []byte) (unlock, signIn []byte) {
	kdf.Lock()
	master := argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
	kdf.Unlock()
	return derive(master, "mashmellow unlock"), derive(master, "mashmellow sign-in")
}

func derive(key []byte, label string) []byte {
	k, err := hkdf.Key(sha256.New, key, nil, label, 32)
	if err != nil {
		panic(err) // only for impossible lengths
	}
	return k
}

// LocalKey encrypts what stays on this device.
func (id *Ident) LocalKey() []byte { return derive(id.Priv[:], "mashmellow device") }

// NewIdent makes a person's key pair, and its private half locked with unlock.
func NewIdent(name string, unlock []byte) (*Ident, []byte, error) {
	pub, priv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	id := &Ident{name, pub, priv}
	return id, id.Lock(unlock), nil
}

func (id *Ident) Lock(unlock []byte) []byte { return Seal(unlock, "priv:"+id.Name, id.Priv[:]) }

func Unlock(name string, pub, locked, unlock []byte) (*Ident, error) {
	priv, err := Open(unlock, "priv:"+name, locked)
	if err != nil {
		return nil, err
	}
	if len(priv) != 32 || len(pub) != 32 {
		return nil, errors.New("damaged account key")
	}
	// The public half comes from the server, so check that it is really theirs.
	own, err := curve25519.X25519(priv, curve25519.Basepoint)
	if err != nil || !bytes.Equal(own, pub) {
		return nil, errors.New("the account key does not match")
	}
	return &Ident{name, (*[32]byte)(pub), (*[32]byte)(priv)}, nil
}

// SealTo encrypts a vault key so that only one person can open it.
func SealTo(pub, key []byte) ([]byte, error) {
	if len(pub) != 32 {
		return nil, errors.New("damaged public key")
	}
	return box.SealAnonymous(nil, key, (*[32]byte)(pub), rand.Reader)
}

func (id *Ident) OpenSealed(sealed []byte) ([]byte, error) {
	k, ok := box.OpenAnonymous(nil, sealed, id.Pub, id.Priv)
	if !ok || len(k) != 32 {
		return nil, errors.New("could not unlock the vault key")
	}
	return k, nil
}

func gcm(key []byte) cipher.AEAD {
	b, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	g, err := cipher.NewGCM(b)
	if err != nil {
		panic(err)
	}
	return g
}

// Seal encrypts. The label ties the result to its place, so that encrypted
// pieces cannot be swapped for one another.
func Seal(key []byte, label string, plain []byte) []byte {
	g := gcm(key)
	n := Random(g.NonceSize())
	return g.Seal(n, n, plain, []byte(label))
}

func Open(key []byte, label string, data []byte) ([]byte, error) {
	g := gcm(key)
	if len(data) < g.NonceSize() {
		return nil, errors.New("encrypted data is too short")
	}
	return g.Open(nil, data[:g.NonceSize()], data[g.NonceSize():], []byte(label))
}
