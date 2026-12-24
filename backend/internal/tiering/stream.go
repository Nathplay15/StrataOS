package tiering

// Client-side encryption of the objects. Nothing leaves the NAS readable:
// the cloud sees random object names and encrypted bytes.
//
// Object format (version 1):
//
//	"STRTIER1"            8 bytes, magic
//	salt                  32 random bytes; the object key is
//	                      HKDF-SHA256(master key, salt, "strata-tier v1")
//	metaLen               4 bytes big endian
//	meta                  AES-256-GCM(JSON Header), nonce counter 0
//	chunks                AES-256-GCM of 64 KiB of the file each, nonce
//	                      counters 1, 2, …; the last chunk (maybe short,
//	                      maybe empty) has the last byte of its nonce at 1
//
// The 12-byte nonce is an 11-byte big-endian counter followed by the
// "last" flag, as in the STREAM construction: chunks cannot be reordered,
// dropped or cut off without the decryption failing. The header carries the
// file's path and attributes, so a bucket can be read back even without the
// NAS (with the master key, kept in the configuration backup).

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
)

const (
	magic     = "STRTIER1"
	saltLen   = 32
	chunkSize = 64 << 10
	tagLen    = 16
	maxMeta   = 64 << 10
)

// Header is what an object says about its file (encrypted).
type Header struct {
	Path   string `json:"path"`   // relative to the folder of the rule
	Folder string `json:"folder"` // the folder of the rule
	Size   int64  `json:"size"`
	MTime  int64  `json:"mtime"` // nanoseconds
	Mode   uint32 `json:"mode"`
	UID    uint32 `json:"uid"`
	GID    uint32 `json:"gid"`
}

// ErrCorrupt is answered when an object does not decrypt: wrong key,
// damaged or tampered with.
var ErrCorrupt = errors.New("the cloud copy is damaged or was not made with this NAS's key")

func objectKey(master, salt []byte) (cipher.AEAD, error) {
	k, err := hkdf.Key(sha256.New, master, salt, "strata-tier v1", 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func nonce(counter uint64, last bool) []byte {
	n := make([]byte, 12)
	binary.BigEndian.PutUint64(n[3:11], counter)
	if last {
		n[11] = 1
	}
	return n
}

// EncryptedSize is the size of the object of a file of size n with a meta
// block of metaLen encrypted bytes.
func EncryptedSize(n int64, metaCT int) int64 {
	chunks := (n + chunkSize - 1) / chunkSize
	if chunks == 0 {
		chunks = 1
	}
	return int64(len(magic)+saltLen+4+metaCT) + chunks*tagLen + n
}

// Encrypter is a reader of the encrypted object of a plain reader.
type Encrypter struct {
	src     io.Reader
	aead    cipher.AEAD
	pending []byte // encrypted bytes not yet read
	plain   []byte
	next    []byte // one byte read ahead, to know the last chunk
	hasNext bool
	counter uint64
	done    bool
	hash    io.Writer
	sum     func() []byte
	metaLen int
	// Plain counts the bytes of the file read so far.
	Plain int64
}

func newHasher() hash.Hash { return sha256.New() }

// NewEncrypter encrypts src (the file) with the master key. Sum answers
// the SHA-256 of the plain bytes once everything was read.
func NewEncrypter(master []byte, h Header, src io.Reader) (*Encrypter, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	aead, err := objectKey(master, salt)
	if err != nil {
		return nil, err
	}
	meta, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	ct := aead.Seal(nil, nonce(0, false), meta, nil)
	head := make([]byte, 0, len(magic)+saltLen+4+len(ct))
	head = append(head, magic...)
	head = append(head, salt...)
	head = binary.BigEndian.AppendUint32(head, uint32(len(ct)))
	head = append(head, ct...)
	sh := sha256.New()
	e := &Encrypter{src: src, aead: aead, pending: head, plain: make([]byte, chunkSize+1), counter: 1, hash: sh, metaLen: len(ct)}
	e.sum = func() []byte { return sh.Sum(nil) }
	return e, nil
}

// Sum is the SHA-256 of the plain bytes (valid after the last Read).
func (e *Encrypter) Sum() []byte { return e.sum() }

func (e *Encrypter) Read(p []byte) (int, error) {
	for len(e.pending) == 0 {
		if e.done {
			return 0, io.EOF
		}
		if err := e.fill(); err != nil {
			return 0, err
		}
	}
	n := copy(p, e.pending)
	e.pending = e.pending[n:]
	return n, nil
}

// fill encrypts the next chunk. It reads one byte more than a chunk to
// know whether this chunk is the last one.
func (e *Encrypter) fill() error {
	buf := e.plain[:0]
	if e.hasNext {
		buf = append(buf, e.next[0])
		e.hasNext = false
	}
	n, err := io.ReadFull(e.src, e.plain[len(buf):chunkSize+1])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	buf = e.plain[:len(buf)+n]
	last := len(buf) <= chunkSize
	if !last {
		e.next = []byte{buf[chunkSize]}
		e.hasNext = true
		buf = buf[:chunkSize]
	}
	e.hash.Write(buf)
	e.Plain += int64(len(buf))
	e.pending = e.aead.Seal(nil, nonce(e.counter, last), buf, nil)
	e.counter++
	e.done = last
	return nil
}

// Decrypter reads the plain bytes of an object.
type Decrypter struct {
	src     io.Reader
	aead    cipher.AEAD
	Header  Header
	ct      []byte
	plain   []byte
	counter uint64
	done    bool
	next    []byte
	hasNext bool
}

// NewDecrypter reads the header of an object (and checks it).
func NewDecrypter(master []byte, src io.Reader) (*Decrypter, error) {
	head := make([]byte, len(magic)+saltLen+4)
	if _, err := io.ReadFull(src, head); err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrCorrupt, err)
	}
	if string(head[:len(magic)]) != magic {
		return nil, ErrCorrupt
	}
	aead, err := objectKey(master, head[len(magic):len(magic)+saltLen])
	if err != nil {
		return nil, err
	}
	ml := binary.BigEndian.Uint32(head[len(magic)+saltLen:])
	if ml > maxMeta || ml < tagLen {
		return nil, ErrCorrupt
	}
	ct := make([]byte, ml)
	if _, err := io.ReadFull(src, ct); err != nil {
		return nil, ErrCorrupt
	}
	meta, err := aead.Open(nil, nonce(0, false), ct, nil)
	if err != nil {
		return nil, ErrCorrupt
	}
	d := &Decrypter{src: src, aead: aead, ct: make([]byte, chunkSize+tagLen+1), counter: 1}
	if err := json.Unmarshal(meta, &d.Header); err != nil {
		return nil, ErrCorrupt
	}
	return d, nil
}

func (d *Decrypter) Read(p []byte) (int, error) {
	for len(d.plain) == 0 {
		if d.done {
			return 0, io.EOF
		}
		if err := d.fill(); err != nil {
			return 0, err
		}
	}
	n := copy(p, d.plain)
	d.plain = d.plain[n:]
	return n, nil
}

func (d *Decrypter) fill() error {
	full := chunkSize + tagLen
	buf := d.ct[:0]
	if d.hasNext {
		buf = append(buf, d.next[0])
		d.hasNext = false
	}
	n, err := io.ReadFull(d.src, d.ct[len(buf):full+1])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	buf = d.ct[:len(buf)+n]
	last := len(buf) <= full
	if !last {
		d.next = []byte{buf[full]}
		d.hasNext = true
		buf = buf[:full]
	}
	out, err := d.aead.Open(nil, nonce(d.counter, last), buf, nil)
	if err != nil {
		return ErrCorrupt
	}
	d.counter++
	d.plain = out
	d.done = last
	return nil
}
