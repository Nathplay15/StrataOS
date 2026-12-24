package rescue

// The system backup carried by the rescue stick (0.21): the newest system
// backup (manifest.json, manifest.sig, system.tar.*) encrypted with a
// passphrase chosen by the administrator, written on the stick after the
// installer image. The image itself is not changed by a single byte (its
// read-back check against the signed checksum stays as it was): the
// payload starts at the first MiB boundary after it, outside every
// partition of the image, where nothing reads it but `strata rescue-open`,
// run by the installer's "Restore a StrataOS system backup" entry.
//
// Layout at the payload offset:
//
//	header block (4096 bytes): magic, big-endian uint32 length, JSON header
//	chunks: AES-256-GCM of 1 MiB of the files, one after the other
//
// The key comes from the passphrase by Argon2id (the parameters and the salt
// are in the header). Each chunk's nonce is its number; its additional data
// is the SHA-256 of the header block, the number and a "last chunk" flag, so
// a chunk cannot be moved, dropped, or the stream cut short, and the header
// cannot be changed, without the decryption failing. The restored manifest
// is then checked like one found on a data disk (signature, checksum).

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"strataos/internal/sysdisk"
)

const (
	payloadMagic = "STRATAOS-RESCUE\x01"
	headerSize   = 4096
	chunkSize    = 1 << 20
	// PayloadAlign is where the payload may start: a MiB boundary.
	PayloadAlign = 1 << 20
	// MinPassphrase: the stick holds every secret of the NAS.
	MinPassphrase = 12
	// Argon2id cost: 64 MiB and 3 passes (the installer has the memory).
	kdfTime    = 3
	kdfMemory  = 64 * 1024
	kdfThreads = 4
)

// ErrPassphrase is a wrong passphrase (or a damaged header).
var ErrPassphrase = errors.New("wrong passphrase")

// ErrNoPayload: the stick carries no system backup.
var ErrNoPayload = errors.New("this stick carries no system backup")

// PayloadFile is one file of the payload.
type PayloadFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// Header describes the payload (stored in clear, authenticated by every chunk).
type Header struct {
	Format  int           `json:"format"` // 1
	KDF     string        `json:"kdf"`    // argon2id
	Time    uint32        `json:"time"`
	Memory  uint32        `json:"memory"` // KiB
	Threads uint8         `json:"threads"`
	Salt    []byte        `json:"salt"`
	Check   []byte        `json:"check"` // HMAC of the key: a wrong passphrase is told at once
	Chunk   int           `json:"chunk"`
	Created time.Time     `json:"created"`
	Files   []PayloadFile `json:"files"`
}

// Total is the size of the files.
func (h Header) Total() int64 {
	var n int64
	for _, f := range h.Files {
		n += f.Size
	}
	return n
}

func (h Header) chunks() int64 {
	t := h.Total()
	if t == 0 {
		return 1
	}
	return (t + int64(h.Chunk) - 1) / int64(h.Chunk)
}

// PayloadSize is the size the payload takes on the stick for files of
// that total size.
func PayloadSize(total int64) int64 {
	n := (total + chunkSize - 1) / chunkSize
	if n == 0 {
		n = 1
	}
	return headerSize + total + n*16
}

// PayloadOffset is where the payload goes after an image of that size.
func PayloadOffset(isoSize int64) int64 {
	return (isoSize + PayloadAlign - 1) / PayloadAlign * PayloadAlign
}

// The names a payload may hold: nothing else is ever written.
var archiveName = regexp.MustCompile(`^system\.tar\.(zst|gz)$`)

func allowedName(n string) bool {
	return n == "manifest.json" || n == "manifest.sig" || archiveName.MatchString(n)
}

func deriveKeys(pass []byte, h Header) (enc, check []byte) {
	k := argon2.IDKey(pass, h.Salt, h.Time, h.Memory, h.Threads, 64)
	m := hmac.New(sha256.New, k[32:])
	m.Write([]byte("strataos rescue passphrase check"))
	return k[:32], m.Sum(nil)[:16]
}

func chunkAAD(hsum []byte, i int64, last bool) []byte {
	a := make([]byte, 0, len(hsum)+9)
	a = append(a, hsum...)
	a = binary.BigEndian.AppendUint64(a, uint64(i))
	if last {
		return append(a, 1)
	}
	return append(a, 0)
}

func chunkNonce(i int64) []byte {
	n := make([]byte, 12)
	binary.BigEndian.PutUint64(n[4:], uint64(i))
	return n
}

func newGCM(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// SealFiles writes the encrypted payload of the files (paths, in order)
// to w and returns its size. sum receives the SHA-256 of each file, for the
// caller to compare with the manifest.
func SealFiles(ctx context.Context, w io.Writer, paths []string, pass string, progress func(done, total int64)) (int64, map[string]string, error) {
	if len(pass) < MinPassphrase {
		return 0, nil, fmt.Errorf("the passphrase must be at least %d characters", MinPassphrase)
	}
	h := Header{Format: 1, KDF: "argon2id", Time: kdfTime, Memory: kdfMemory, Threads: kdfThreads, Salt: make([]byte, 16), Chunk: chunkSize, Created: time.Now().UTC()}
	if _, err := rand.Read(h.Salt); err != nil {
		return 0, nil, err
	}
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return 0, nil, err
		}
		if !fi.Mode().IsRegular() || !allowedName(filepath.Base(p)) {
			return 0, nil, fmt.Errorf("%s cannot go on the stick", p)
		}
		h.Files = append(h.Files, PayloadFile{Name: filepath.Base(p), Size: fi.Size()})
	}
	key, check := deriveKeys([]byte(pass), h)
	h.Check = check
	block, err := encodeHeader(h)
	if err != nil {
		return 0, nil, err
	}
	hs := sha256.Sum256(block)
	a, err := newGCM(key)
	if err != nil {
		return 0, nil, err
	}
	if _, err := w.Write(block); err != nil {
		return 0, nil, err
	}
	written := int64(len(block))
	total := h.Total()
	sums := map[string]string{}
	buf := make([]byte, 0, chunkSize)
	out := make([]byte, 0, chunkSize+16)
	var idx, done int64
	n := h.chunks()
	flush := func() error {
		last := idx == n-1
		out = a.Seal(out[:0], chunkNonce(idx), buf, chunkAAD(hs[:], idx, last))
		if _, err := w.Write(out); err != nil {
			return err
		}
		written += int64(len(out))
		idx++
		buf = buf[:0]
		return nil
	}
	for i, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			return written, nil, err
		}
		fh := sha256.New()
		r := io.TeeReader(io.LimitReader(f, h.Files[i].Size), fh)
		var got int64
		for {
			if err := ctx.Err(); err != nil {
				f.Close()
				return written, nil, err
			}
			m, rerr := r.Read(buf[len(buf):cap(buf)])
			buf = buf[:len(buf)+m]
			got += int64(m)
			done += int64(m)
			if len(buf) == cap(buf) && done < total {
				if err := flush(); err != nil {
					f.Close()
					return written, nil, err
				}
				if progress != nil {
					progress(done, total)
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				f.Close()
				return written, nil, rerr
			}
		}
		f.Close()
		if got != h.Files[i].Size {
			return written, nil, fmt.Errorf("%s changed while it was copied", p)
		}
		sums[h.Files[i].Name] = hex.EncodeToString(fh.Sum(nil))
	}
	if err := flush(); err != nil {
		return written, nil, err
	}
	if progress != nil {
		progress(total, total)
	}
	if idx != n {
		return written, nil, errors.New("internal error: chunk count")
	}
	return written, sums, nil
}

func encodeHeader(h Header) ([]byte, error) {
	j, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	if len(j) > headerSize-len(payloadMagic)-4 {
		return nil, errors.New("payload header too large")
	}
	b := make([]byte, headerSize)
	copy(b, payloadMagic)
	binary.BigEndian.PutUint32(b[len(payloadMagic):], uint32(len(j)))
	copy(b[len(payloadMagic)+4:], j)
	return b, nil
}

// ReadHeader reads the header block at off.
func ReadHeader(r io.ReaderAt, off int64) (Header, []byte, error) {
	var h Header
	block := make([]byte, headerSize)
	if _, err := r.ReadAt(block, off); err != nil {
		return h, nil, ErrNoPayload
	}
	if !bytes.HasPrefix(block, []byte(payloadMagic)) {
		return h, nil, ErrNoPayload
	}
	n := binary.BigEndian.Uint32(block[len(payloadMagic):])
	if n == 0 || int(n) > headerSize-len(payloadMagic)-4 {
		return h, nil, errors.New("damaged header on the stick")
	}
	if err := json.Unmarshal(block[len(payloadMagic)+4:len(payloadMagic)+4+int(n)], &h); err != nil {
		return h, nil, errors.New("damaged header on the stick")
	}
	// Everything comes from the stick: bound it (memory, names, sizes).
	if h.Format != 1 || h.KDF != "argon2id" || h.Time < 1 || h.Time > 16 || h.Memory < 8*1024 || h.Memory > 512*1024 ||
		h.Threads < 1 || h.Threads > 16 || len(h.Salt) < 16 || len(h.Check) != 16 || h.Chunk != chunkSize || len(h.Files) == 0 || len(h.Files) > 8 {
		return h, nil, errors.New("unknown format of the system backup on the stick")
	}
	seen := map[string]bool{}
	for _, f := range h.Files {
		if !allowedName(f.Name) || seen[f.Name] || f.Size < 0 || f.Size > 1<<42 {
			return h, nil, errors.New("unexpected file in the system backup on the stick")
		}
		seen[f.Name] = true
	}
	return h, block, nil
}

// Find looks for the payload after the image on a device: at the MiB
// boundaries from the end of the ISO 9660 volume (or from the start when it
// cannot be read) over the next GiB. It returns the offset.
func Find(r io.ReaderAt, size int64) (int64, Header, error) {
	start := int64(0)
	pvd := make([]byte, 2048)
	if _, err := r.ReadAt(pvd, 16*2048); err == nil && pvd[0] == 1 && string(pvd[1:6]) == "CD001" {
		blocks := int64(binary.LittleEndian.Uint32(pvd[80:84]))
		bs := int64(binary.LittleEndian.Uint16(pvd[128:130]))
		if bs == 2048 {
			start = blocks * bs / PayloadAlign * PayloadAlign
		}
	}
	end := start + 1<<30
	if size > 0 && end > size {
		end = size
	}
	for off := start; off+headerSize <= end; off += PayloadAlign {
		if off == 0 {
			continue
		}
		h, _, err := ReadHeader(r, off)
		if err == nil {
			return off, h, nil
		}
		if !errors.Is(err, ErrNoPayload) {
			return off, h, err
		}
	}
	return 0, Header{}, ErrNoPayload
}

// CheckPassphrase tells whether pass opens the payload (quick: no data read).
func CheckPassphrase(h Header, pass string) error {
	_, check := deriveKeys([]byte(pass), h)
	if !hmac.Equal(check, h.Check) {
		return ErrPassphrase
	}
	return nil
}

// Open decrypts the payload at off into dir (new files, 0600); with
// dir == "" it checks the whole payload without writing anything.
func Open(ctx context.Context, r io.ReaderAt, off int64, pass string, dir string, progress func(done, total int64)) (Header, error) {
	h, block, err := ReadHeader(r, off)
	if err != nil {
		return h, err
	}
	key, check := deriveKeys([]byte(pass), h)
	if !hmac.Equal(check, h.Check) {
		return h, ErrPassphrase
	}
	a, err := newGCM(key)
	if err != nil {
		return h, err
	}
	hs := sha256.Sum256(block)
	n := h.chunks()
	total := h.Total()
	pos := off + headerSize
	ct := make([]byte, chunkSize+16)
	var plain []byte
	var done int64
	fileIdx := 0
	var cur *os.File
	var left int64
	closeCur := func() error {
		if cur == nil {
			return nil
		}
		err := cur.Sync()
		if cerr := cur.Close(); err == nil {
			err = cerr
		}
		cur = nil
		return err
	}
	defer func() {
		if cur != nil {
			cur.Close()
		}
	}()
	next := func() error {
		if err := closeCur(); err != nil {
			return err
		}
		for fileIdx < len(h.Files) {
			f := h.Files[fileIdx]
			fileIdx++
			left = f.Size
			if dir != "" {
				fp, err := os.OpenFile(filepath.Join(dir, f.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
				if err != nil {
					return err
				}
				cur = fp
			}
			if left > 0 || dir == "" {
				return nil
			}
			if err := closeCur(); err != nil {
				return err
			}
		}
		left = -1
		return nil
	}
	if err := next(); err != nil {
		return h, err
	}
	for i := int64(0); i < n; i++ {
		if err := ctx.Err(); err != nil {
			return h, err
		}
		size := int64(chunkSize)
		if rest := total - i*chunkSize; rest < size {
			size = rest
		}
		c := ct[:size+16]
		if _, err := r.ReadAt(c, pos); err != nil {
			return h, fmt.Errorf("the stick cannot be read: %v", err)
		}
		pos += int64(len(c))
		plain, err = a.Open(plain[:0], chunkNonce(i), c, chunkAAD(hs[:], i, i == n-1))
		if err != nil {
			return h, errors.New("the system backup on the stick is damaged")
		}
		p := plain
		for len(p) > 0 {
			if left <= 0 {
				if err := next(); err != nil {
					return h, err
				}
				if left < 0 {
					return h, errors.New("the system backup on the stick is damaged")
				}
				continue
			}
			k := min(int64(len(p)), left)
			if cur != nil {
				if _, err := cur.Write(p[:k]); err != nil {
					return h, err
				}
			}
			p = p[k:]
			left -= k
			done += k
		}
		if progress != nil {
			progress(done, total)
		}
	}
	if err := closeCur(); err != nil {
		return h, err
	}
	if done != total {
		return h, errors.New("the system backup on the stick is incomplete")
	}
	// Files of size 0 after the last data (manifest.sig never is, but stay exact).
	for fileIdx < len(h.Files) {
		if err := next(); err != nil {
			return h, err
		}
		if err := closeCur(); err != nil {
			return h, err
		}
	}
	return h, nil
}

// HumanSize is a short size for the logs.
func HumanSize(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", f), ".0") + " " + units[i]
}

// BackupFiles checks a system backup folder (signed manifest, archive
// name) and returns the files that go on the stick, in order, and the
// manifest.
func BackupFiles(dir string) ([]string, sysdisk.Manifest, error) {
	mb, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, sysdisk.Manifest{}, fmt.Errorf("system backup %s: %v", dir, err)
	}
	sig, err := os.ReadFile(filepath.Join(dir, "manifest.sig"))
	if err != nil {
		return nil, sysdisk.Manifest{}, fmt.Errorf("the system backup %s is not signed", dir)
	}
	m, err := sysdisk.VerifyManifest(mb, sig)
	if err != nil {
		return nil, m, fmt.Errorf("system backup %s: %v", dir, err)
	}
	if !archiveName.MatchString(m.Archive) {
		return nil, m, errors.New("invalid archive name in the manifest")
	}
	return []string{filepath.Join(dir, "manifest.json"), filepath.Join(dir, "manifest.sig"), filepath.Join(dir, m.Archive)}, m, nil
}

// WriteBackup puts the system backup of dir, encrypted with pass, on the
// stick after the image (isoSize bytes, already written and checked),
// then reads it all back and decrypts it to prove the installer will.
func WriteBackup(ctx context.Context, device string, isoSize int64, dir, pass string, logf func(string, ...any), progress func(done, total int64)) error {
	files, m, err := BackupFiles(dir)
	if err != nil {
		return err
	}
	off := PayloadOffset(isoSize)
	out, err := os.OpenFile(device, os.O_WRONLY|os.O_EXCL, 0)
	if err != nil {
		return fmt.Errorf("the USB disk cannot be opened (still in use?): %v", err)
	}
	logf("Writing the system backup of %s (%s, %s) to the stick, encrypted", m.Hostname, m.Created.Format("2006-01-02 15:04"), HumanSize(m.Size))
	var total int64
	_, sums, err := SealFiles(ctx, io.NewOffsetWriter(out, off), files, pass, func(d, t int64) {
		total = t
		if progress != nil {
			progress(d, 2*t)
		}
	})
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if sums[m.Archive] != m.SHA256 {
		return errors.New("the system backup does not match its checksum: it is damaged, make a new one")
	}
	FlushBuffers(device)
	logf("Reading the system backup back from the stick to check it")
	in, err := os.Open(device)
	if err != nil {
		return err
	}
	defer in.Close()
	size, _ := in.Seek(0, io.SeekEnd)
	at, _, err := Find(in, size)
	if err != nil || at != off {
		return errors.New("the system backup cannot be found again on the stick: it may be faulty, try another one")
	}
	if _, err := Open(ctx, in, off, pass, "", func(d, t int64) {
		if progress != nil {
			progress(total+d, 2*total)
		}
	}); err != nil {
		return fmt.Errorf("the stick does not read back the system backup: %v", err)
	}
	logf("System backup on the stick checked")
	return nil
}
