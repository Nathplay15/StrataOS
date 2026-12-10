package tvapps

// A small OpenPGP verifier (RFC 4880 / RFC 9580) for the detached
// signature of the published catalog: version 4 Ed25519 keys and
// signatures (public key algorithm 22 with the Ed25519 curve, or 27), as
// the StrataOS archive key (packaging/keys/strataos-archive.gpg, made by
// "gpg --quick-gen-key … ed25519") signs them. Nothing else is accepted:
// the catalog is signed by that key or refused. No external program, no
// new dependency.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha1" //nolint:gosec // the v4 key fingerprint is defined with SHA-1
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash"
	"strings"
)

// PubKey is an Ed25519 signing key of a keyring.
type PubKey struct {
	Fingerprint [20]byte
	Key         ed25519.PublicKey
}

// KeyID is the last 8 bytes of the fingerprint.
func (k PubKey) KeyID() []byte { return k.Fingerprint[12:] }

var ed25519OID = []byte{0x2B, 0x06, 0x01, 0x04, 0x01, 0xDA, 0x47, 0x0F, 0x01}

var errSig = errors.New("the signature is not valid")

// dearmor returns the binary data of an ASCII-armored block (or b itself
// when it is not armored).
func dearmor(b []byte, kind string) ([]byte, error) {
	s := string(bytes.TrimSpace(b))
	begin := "-----BEGIN PGP " + kind + "-----"
	if !strings.HasPrefix(s, begin) {
		if len(b) > 0 && b[0]&0x80 == 0 {
			return nil, errors.New("not OpenPGP data")
		}
		return b, nil
	}
	lines := strings.Split(strings.ReplaceAll(s, "\r", ""), "\n")[1:]
	// Headers (Version:, Comment:…) end with an empty line.
	i := 0
	for i < len(lines) && strings.Contains(lines[i], ":") && strings.TrimSpace(lines[i]) != "" {
		i++
	}
	var body strings.Builder
	end := false
	for ; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "-----END PGP "+kind+"-----") {
			end = true
			break
		}
		if strings.HasPrefix(l, "=") && len(l) == 5 {
			continue // the CRC-24 line
		}
		body.WriteString(l)
	}
	if !end {
		return nil, errors.New("incomplete armored block")
	}
	return base64.StdEncoding.DecodeString(body.String())
}

// packet is one OpenPGP packet.
type packet struct {
	tag  int
	body []byte
}

// packets splits data into packets (no partial lengths: keys and
// signatures never use them).
func packets(b []byte) ([]packet, error) {
	var out []packet
	bad := errors.New("damaged OpenPGP data")
	for len(b) > 0 {
		h := b[0]
		if h&0x80 == 0 {
			return nil, bad
		}
		var tag, n, hl int
		if h&0x40 != 0 { // new format
			tag = int(h & 0x3F)
			if len(b) < 2 {
				return nil, bad
			}
			switch l := b[1]; {
			case l < 192:
				n, hl = int(l), 2
			case l < 224:
				if len(b) < 3 {
					return nil, bad
				}
				n, hl = (int(l)-192)<<8+int(b[2])+192, 3
			case l == 255:
				if len(b) < 6 {
					return nil, bad
				}
				n, hl = int(binary.BigEndian.Uint32(b[2:6])), 6
			default:
				return nil, bad // partial body length
			}
		} else { // old format
			tag = int(h>>2) & 0x0F
			switch h & 3 {
			case 0:
				if len(b) < 2 {
					return nil, bad
				}
				n, hl = int(b[1]), 2
			case 1:
				if len(b) < 3 {
					return nil, bad
				}
				n, hl = int(binary.BigEndian.Uint16(b[1:3])), 3
			case 2:
				if len(b) < 5 {
					return nil, bad
				}
				n, hl = int(binary.BigEndian.Uint32(b[1:5])), 5
			default:
				return nil, bad
			}
		}
		if n < 0 || hl+n > len(b) {
			return nil, bad
		}
		out = append(out, packet{tag: tag, body: b[hl : hl+n]})
		b = b[hl+n:]
	}
	return out, nil
}

// mpi reads a multiprecision integer (bit count, then the bytes).
func mpi(b []byte) (v, rest []byte, ok bool) {
	if len(b) < 2 {
		return nil, nil, false
	}
	n := (int(binary.BigEndian.Uint16(b)) + 7) / 8
	if len(b) < 2+n {
		return nil, nil, false
	}
	return b[2 : 2+n], b[2+n:], true
}

// ReadKeyring reads the Ed25519 keys (primary keys and subkeys) of a
// keyring, binary like /usr/share/keyrings/*.gpg or armored. Other keys
// are skipped.
func ReadKeyring(b []byte) ([]PubKey, error) {
	raw, err := dearmor(b, "PUBLIC KEY BLOCK")
	if err != nil {
		return nil, err
	}
	ps, err := packets(raw)
	if err != nil {
		return nil, err
	}
	var keys []PubKey
	for _, p := range ps {
		if p.tag != 6 && p.tag != 14 {
			continue
		}
		k := p.body
		if len(k) < 6 || k[0] != 4 {
			continue
		}
		var pub []byte
		switch k[5] {
		case 22: // EdDSA (legacy): curve OID, then 0x40 || point
			r := k[6:]
			if len(r) < 1 || len(r) < 1+int(r[0]) || !bytes.Equal(r[1:1+int(r[0])], ed25519OID) {
				continue
			}
			v, _, ok := mpi(r[1+int(r[0]):])
			if !ok || len(v) != 33 || v[0] != 0x40 {
				continue
			}
			pub = v[1:]
		case 27: // Ed25519 (RFC 9580): the 32 bytes
			if len(k) < 6+32 {
				continue
			}
			pub = k[6 : 6+32]
		default:
			continue
		}
		h := sha1.New() //nolint:gosec
		h.Write([]byte{0x99, byte(len(k) >> 8), byte(len(k))})
		h.Write(k)
		var pk PubKey
		copy(pk.Fingerprint[:], h.Sum(nil))
		pk.Key = ed25519.PublicKey(bytes.Clone(pub))
		keys = append(keys, pk)
	}
	if len(keys) == 0 {
		return nil, errors.New("no Ed25519 key in the keyring")
	}
	return keys, nil
}

// Verify checks a detached signature (binary or armored) of data with one
// of keys and returns the key that made it.
func Verify(sig, data []byte, keys []PubKey) (*PubKey, error) {
	raw, err := dearmor(sig, "SIGNATURE")
	if err != nil {
		return nil, errSig
	}
	ps, err := packets(raw)
	if err != nil || len(ps) != 1 || ps[0].tag != 2 {
		return nil, errSig
	}
	s := ps[0].body
	// version 4, type 0 (binary document), algorithm 22 or 27, hash.
	if len(s) < 6 || s[0] != 4 || s[1] != 0 || (s[2] != 22 && s[2] != 27) {
		return nil, errSig
	}
	var h hash.Hash
	switch s[3] {
	case 8:
		h = sha256.New()
	case 10:
		h = sha512.New()
	default:
		return nil, errSig
	}
	hl := int(binary.BigEndian.Uint16(s[4:6]))
	if len(s) < 6+hl+2 {
		return nil, errSig
	}
	hashed := s[:6+hl]
	ul := int(binary.BigEndian.Uint16(s[6+hl : 8+hl]))
	if len(s) < 8+hl+ul+2 {
		return nil, errSig
	}
	issuer := subpacketIssuer(s[6:6+hl], s[8+hl:8+hl+ul])
	rest := s[8+hl+ul:]
	left := rest[:2]
	rest = rest[2:]
	var sigBytes []byte
	if s[2] == 22 {
		r, rest2, ok := mpi(rest)
		if !ok || len(r) > 32 {
			return nil, errSig
		}
		sv, _, ok := mpi(rest2)
		if !ok || len(sv) > 32 {
			return nil, errSig
		}
		sigBytes = make([]byte, 64)
		copy(sigBytes[32-len(r):32], r)
		copy(sigBytes[64-len(sv):], sv)
	} else {
		if len(rest) < 64 {
			return nil, errSig
		}
		sigBytes = rest[:64]
	}
	h.Write(data)
	h.Write(hashed)
	var trailer [6]byte
	trailer[0], trailer[1] = 4, 0xFF
	binary.BigEndian.PutUint32(trailer[2:], uint32(len(hashed)))
	h.Write(trailer[:])
	digest := h.Sum(nil)
	if !bytes.Equal(digest[:2], left) {
		return nil, errSig
	}
	for i := range keys {
		k := &keys[i]
		if issuer != nil && !bytes.HasSuffix(k.Fingerprint[:], issuer) {
			continue
		}
		if ed25519.Verify(k.Key, digest, sigBytes) {
			return k, nil
		}
	}
	return nil, errSig
}

// subpacketIssuer returns the issuer named by a signature: its
// fingerprint (subpacket 33) or key id (16), nil if neither.
func subpacketIssuer(areas ...[]byte) []byte {
	for _, b := range areas {
		for len(b) > 0 {
			var n, hl int
			switch l := b[0]; {
			case l < 192:
				n, hl = int(l), 1
			case l < 255:
				if len(b) < 2 {
					return nil
				}
				n, hl = (int(l)-192)<<8+int(b[1])+192, 2
			default:
				if len(b) < 5 {
					return nil
				}
				n, hl = int(binary.BigEndian.Uint32(b[1:5])), 5
			}
			if n < 1 || hl+n > len(b) {
				return nil
			}
			sp := b[hl : hl+n]
			switch sp[0] & 0x7F {
			case 33:
				if len(sp) == 22 && sp[1] == 4 {
					return bytes.Clone(sp[2:])
				}
			case 16:
				if len(sp) == 9 {
					return bytes.Clone(sp[1:])
				}
			}
			b = b[hl+n:]
		}
	}
	return nil
}
