// Package tvappstest signs TV app catalogs for the tests, like the Pages
// workflow does with the archive key (a v4 Ed25519 OpenPGP key made by
// gpg): a throwaway key, never a real one.
package tvappstest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // the v4 fingerprint is defined with SHA-1
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
)

var ed25519OID = []byte{0x2B, 0x06, 0x01, 0x04, 0x01, 0xDA, 0x47, 0x0F, 0x01}

// Key is a throwaway signing key.
type Key struct {
	priv ed25519.PrivateKey
	body []byte // the public key packet's body
}

// NewKey makes a key (v4, EdDSA with Ed25519, as gpg makes them).
func NewKey() *Key {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	body := []byte{4, 0x68, 0x00, 0x00, 0x00, 22, byte(len(ed25519OID))}
	body = append(body, ed25519OID...)
	body = append(body, 0x01, 0x07, 0x40) // 263 bits: 0x40 || point
	body = append(body, pub...)
	return &Key{priv: priv, body: body}
}

func pkt(tag int, body []byte) []byte {
	// Old format, two-byte length (as gpg writes keys).
	return append([]byte{0x80 | byte(tag)<<2 | 1, byte(len(body) >> 8), byte(len(body))}, body...)
}

// Keyring is the binary public keyring (key packet and a user id), like
// /usr/share/keyrings/strataos-archive.gpg.
func (k *Key) Keyring() []byte {
	return append(pkt(6, k.body), pkt(13, []byte("Test <test@example.invalid>"))...)
}

// Fingerprint is the v4 fingerprint.
func (k *Key) Fingerprint() []byte {
	h := sha1.New() //nolint:gosec
	h.Write([]byte{0x99, byte(len(k.body) >> 8), byte(len(k.body))})
	h.Write(k.body)
	return h.Sum(nil)
}

// Sign makes a detached signature of data (binary document, SHA-512),
// ASCII-armored when armor is set (as "gpg --armor --detach-sign").
func (k *Key) Sign(data []byte, armor bool) []byte {
	fp := k.Fingerprint()
	hashedSub := append([]byte{22, 33, 4}, fp...)
	hashedSub = append(hashedSub, 5, 2, 0x68, 0, 0, 0)
	hashed := []byte{4, 0, 22, 10, 0, byte(len(hashedSub))}
	hashed = append(hashed, hashedSub...)
	h := sha512.New()
	h.Write(data)
	h.Write(hashed)
	var tr [6]byte
	tr[0], tr[1] = 4, 0xFF
	binary.BigEndian.PutUint32(tr[2:], uint32(len(hashed)))
	h.Write(tr[:])
	digest := h.Sum(nil)
	sig := ed25519.Sign(k.priv, digest)
	body := append(bytes.Clone(hashed), 0, 10, 9, 16)
	body = append(body, fp[12:]...)
	body = append(body, digest[:2]...)
	body = append(body, 0x01, 0x00)
	body = append(body, sig[:32]...)
	body = append(body, 0x01, 0x00)
	body = append(body, sig[32:]...)
	raw := pkt(2, body)
	if !armor {
		return raw
	}
	return []byte("-----BEGIN PGP SIGNATURE-----\n\n" + base64.StdEncoding.EncodeToString(raw) + "\n=abcd\n-----END PGP SIGNATURE-----\n")
}
