package emergency

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Encryption at rest: AES-256-GCM, as the encrypted part of the
// configuration backup (confbackup.Seal), with a random key made once per
// NAS instead of a passphrase (the NAS must open a vault by itself when a
// delay runs out). The key file stays out of the configuration backup; the
// vaults travel there in its passphrase-encrypted part only. The owner's
// name is bound to each file (additional data): a vault file copied under
// another account's name does not open.

const (
	keyFile   = "key"
	keySize   = 32
	fileMagic = "strataos-emergency/1"
)

// sealed is a vault file.
type sealed struct {
	Format string `json:"format"`
	Cipher string `json:"cipher"` // aes-256-gcm
	Nonce  []byte `json:"nonce"`
	Data   []byte `json:"data"`
}

var errCorrupt = errors.New("emergency vault file damaged or encrypted with another key")

// loadKey reads the key of dir, making it the first time.
func loadKey(dir string) ([]byte, error) {
	p := filepath.Join(dir, keyFile)
	k, err := os.ReadFile(p)
	if err == nil {
		if len(k) != keySize {
			return nil, fmt.Errorf("emergency vault key %s: wrong size", p)
		}
		return k, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	k = make([]byte, keySize)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(k); err != nil {
		f.Close()
		os.Remove(p)
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return k, nil
}

func aead(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func aad(owner string) []byte { return []byte(fileMagic + "/" + owner) }

// seal encrypts v for owner.
func seal(key []byte, owner string, v any) ([]byte, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	a, err := aead(key)
	if err != nil {
		return nil, err
	}
	s := sealed{Format: fileMagic, Cipher: "aes-256-gcm", Nonce: make([]byte, a.NonceSize())}
	if _, err := rand.Read(s.Nonce); err != nil {
		return nil, err
	}
	s.Data = a.Seal(nil, s.Nonce, plain, aad(owner))
	clear(plain)
	return json.Marshal(s)
}

// unseal decrypts a vault file of owner into v.
func unseal(key []byte, owner string, b []byte, v any) error {
	var s sealed
	if err := json.Unmarshal(b, &s); err != nil || s.Format != fileMagic || s.Cipher != "aes-256-gcm" {
		return errCorrupt
	}
	a, err := aead(key)
	if err != nil {
		return err
	}
	if len(s.Nonce) != a.NonceSize() {
		return errCorrupt
	}
	plain, err := a.Open(nil, s.Nonce, s.Data, aad(owner))
	if err != nil {
		return errCorrupt
	}
	defer clear(plain)
	return json.Unmarshal(plain, v)
}
