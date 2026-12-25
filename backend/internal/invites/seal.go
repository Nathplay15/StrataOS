package invites

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Dir holds the key that seals the passwords of pending applications
// (root only; not in the state file nor in the configuration backup).
var Dir = "/var/lib/strata/invites"

const sealMagic = "strataos-invite/1/"

var errSealed = errors.New("the password of this application cannot be read: ask the person to apply again")

func loadKey() ([]byte, error) {
	p := filepath.Join(Dir, "key")
	k, err := os.ReadFile(p)
	if err == nil {
		if len(k) != 32 {
			return nil, fmt.Errorf("%s: wrong size", p)
		}
		return k, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(Dir, 0o700); err != nil {
		return nil, err
	}
	k = make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, k, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, p); err != nil {
		return nil, err
	}
	return k, nil
}

func aead() (cipher.AEAD, error) {
	k, err := loadKey()
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// Seal encrypts the password of application id (bound to it: a sealed
// password moved to another application does not open).
func Seal(id, password string) (string, error) {
	g, err := aead()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := g.Seal(nonce, nonce, []byte(password), []byte(sealMagic+id))
	return sealMagic + base64.RawStdEncoding.EncodeToString(out), nil
}

// Open decrypts a sealed password of application id.
func Open(id, sealed string) (string, error) {
	raw, ok := strings.CutPrefix(sealed, sealMagic)
	if !ok {
		return "", errSealed
	}
	b, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil {
		return "", errSealed
	}
	g, err := aead()
	if err != nil {
		return "", err
	}
	if len(b) < g.NonceSize() {
		return "", errSealed
	}
	pt, err := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], []byte(sealMagic+id))
	if err != nil {
		return "", errSealed
	}
	return string(pt), nil
}
