package saasbackup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Secrets are what lets the NAS read an account: never stored in clear.
// Sealed with AES-256-GCM under a random key of this NAS (Dir/key, root
// only, outside the configuration backup; the configuration backup carries
// the secrets in its passphrase-encrypted part). The account id is bound
// to the data: secrets copied to another account do not open.
type Secrets struct {
	// Refresh: the OAuth refresh token (mode user).
	Refresh string `json:"refresh,omitempty"`
	// ClientSecret: the secret of the owner's app (Microsoft org mode; the
	// Google desktop-app secret, which Google itself says is not secret).
	ClientSecret string `json:"clientSecret,omitempty"`
	// ServiceKey: the private key (PEM) of a Google service account, and
	// its id.
	ServiceKey   string `json:"serviceKey,omitempty"`
	ServiceKeyID string `json:"serviceKeyId,omitempty"`
}

// Dir holds the key and the working files of SaaS backups.
var Dir = "/var/lib/strata/saas"

const (
	keySize   = 32
	sealMagic = "strataos-saas/1/"
)

var errSealed = errors.New("the secrets of this account cannot be read (made on another NAS?): connect the account again")

func loadKey() ([]byte, error) {
	p := filepath.Join(Dir, "key")
	k, err := os.ReadFile(p)
	if err == nil {
		if len(k) != keySize {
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
	k = make([]byte, keySize)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return loadKey()
		}
		return nil, err
	}
	if _, err := f.Write(k); err != nil {
		f.Close()
		os.Remove(p)
		return nil, err
	}
	return k, f.Close()
}

func gcm() (cipher.AEAD, error) {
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

// Seal encrypts the secrets of account id (base64 text for the state file).
func Seal(id string, s Secrets) (string, error) {
	plain, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	a, err := gcm()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, a.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := a.Seal(nonce, nonce, plain, []byte(sealMagic+id))
	return base64.StdEncoding.EncodeToString(out), nil
}

// Open decrypts the secrets of account id ("" gives empty secrets).
func Open(id, sealed string) (Secrets, error) {
	var s Secrets
	if sealed == "" {
		return s, nil
	}
	b, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return s, errSealed
	}
	a, err := gcm()
	if err != nil {
		return s, err
	}
	if len(b) < a.NonceSize() {
		return s, errSealed
	}
	plain, err := a.Open(nil, b[:a.NonceSize()], b[a.NonceSize():], []byte(sealMagic+id))
	if err != nil {
		return s, errSealed
	}
	if err := json.Unmarshal(plain, &s); err != nil {
		return s, errSealed
	}
	return s, nil
}
