package remote

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
	"github.com/Jakethesnkae/Mashmellow/internal/wire"
)

func signer(k store.Item) (ssh.Signer, error) {
	s, err := ssh.ParsePrivateKey([]byte(k.Data["private"]))
	if err != nil {
		return nil, fault.New(400, "The key %s cannot be read.", k.Data["name"])
	}
	if k.Data["cert"] == "" {
		return s, nil
	}
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(k.Data["cert"]))
	if err != nil {
		return nil, fault.New(400, "The certificate of %s cannot be read.", k.Data["name"])
	}
	cert, ok := pk.(*ssh.Certificate)
	if !ok {
		return nil, fault.New(400, "%s has a public key where its certificate should be.", k.Data["name"])
	}
	cs, err := ssh.NewCertSigner(cert, s)
	if err != nil {
		return nil, fault.New(400, "The certificate does not belong to the key %s.", k.Data["name"])
	}
	return cs, nil
}

type NewKey struct {
	Name, Type, Private, Passphrase, Cert string
}

// AddKey generates a key, or imports one when Private is set, and returns its
// ID. A key that is in the vault already is not added twice.
func (m *Manager) AddKey(vault string, in NewKey) (string, error) {
	if strings.TrimSpace(in.Name) == "" {
		return "", fault.New(400, "Give the key a name.")
	}
	var raw any
	var err error
	if in.Private != "" {
		// some phones drop the last line break when pasting
		text := []byte(strings.TrimSpace(strings.ReplaceAll(in.Private, "\r", "")) + "\n")
		if in.Passphrase != "" {
			raw, err = ssh.ParseRawPrivateKeyWithPassphrase(text, []byte(in.Passphrase))
		} else {
			raw, err = ssh.ParseRawPrivateKey(text)
		}
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			return "", fault.New(400, "That key is protected. Enter its passphrase too.")
		}
		if err != nil {
			return "", fault.New(400, "That is not a private key Mashmellow can read, or the passphrase is wrong.")
		}
	} else {
		switch in.Type {
		case "ed25519":
			_, raw, err = ed25519.GenerateKey(rand.Reader)
		case "ecdsa":
			raw, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		case "rsa":
			raw, err = rsa.GenerateKey(rand.Reader, 4096)
		default:
			return "", fault.New(400, "Unknown key type.")
		}
		if err != nil {
			return "", err
		}
	}
	if p, ok := raw.(*ed25519.PrivateKey); ok {
		raw = *p
	}
	block, err := ssh.MarshalPrivateKey(crypto.PrivateKey(raw), in.Name)
	if err != nil {
		return "", fault.New(400, "That kind of key is not supported.")
	}
	s, err := ssh.NewSignerFromKey(raw)
	if err != nil {
		return "", err
	}
	item := store.Item{ID: crypt.NewID(), Kind: "key", Data: map[string]string{
		"name": in.Name, "type": s.PublicKey().Type(), "private": string(pem.EncodeToMemory(block)),
		"public": string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(s.PublicKey()))), "fingerprint": ssh.FingerprintSHA256(s.PublicKey()),
	}}
	if c := strings.TrimSpace(in.Cert); c != "" {
		item.Data["cert"] = c
		if _, err := signer(item); err != nil {
			return "", err
		}
	}
	id := item.ID
	err = m.Store.Edit(vault, wire.Edit, func(items store.Items) error {
		for _, old := range items {
			if old.Kind == "key" && old.Data["fingerprint"] == item.Data["fingerprint"] && old.Data["cert"] == item.Data["cert"] {
				id = old.ID
				return nil
			}
		}
		items[item.ID] = item
		return nil
	})
	return id, err
}
