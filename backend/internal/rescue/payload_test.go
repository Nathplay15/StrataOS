package rescue

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"strataos/internal/sysdisk"
)

// stick is a fake device: an "ISO" with a PVD, then the payload.
func fakeStick(t *testing.T, files map[string][]byte, order []string, pass string, isoSize int64) ([]byte, int64) {
	t.Helper()
	src := t.TempDir()
	var paths []string
	for _, n := range order {
		p := filepath.Join(src, n)
		if err := os.WriteFile(p, files[n], 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	var buf bytes.Buffer
	n, sums, err := SealFiles(context.Background(), &buf, paths, pass, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n != int64(buf.Len()) {
		t.Fatalf("size %d, wrote %d", n, buf.Len())
	}
	var total int64
	for _, n := range order {
		total += int64(len(files[n]))
		if len(sums[n]) != 64 {
			t.Fatalf("no checksum for %s", n)
		}
	}
	if PayloadSize(total) != n {
		t.Fatalf("PayloadSize %d, real %d", PayloadSize(total), n)
	}
	off := PayloadOffset(isoSize)
	dev := make([]byte, off+n+3*PayloadAlign)
	pvd := dev[16*2048:]
	pvd[0] = 1
	copy(pvd[1:6], "CD001")
	binary.LittleEndian.PutUint32(pvd[80:84], uint32(isoSize/2048))
	binary.LittleEndian.PutUint16(pvd[128:130], 2048)
	copy(dev[off:], buf.Bytes())
	return dev, off
}

func TestPayloadRoundTrip(t *testing.T) {
	big := make([]byte, 2*chunkSize+12345)
	_, _ = rand.Read(big)
	files := map[string][]byte{"manifest.json": []byte(`{"x":1}`), "manifest.sig": []byte("sig\n"), "system.tar.zst": big}
	order := []string{"manifest.json", "manifest.sig", "system.tar.zst"}
	pass := "correct horse battery"
	dev, off := fakeStick(t, files, order, pass, 5*PayloadAlign+4096)
	r := bytes.NewReader(dev)
	at, h, err := Find(r, int64(len(dev)))
	if err != nil || at != off {
		t.Fatalf("Find: %v at %d, want %d", err, at, off)
	}
	if h.Total() != int64(len(big)+11) {
		t.Fatalf("total %d", h.Total())
	}
	if err := CheckPassphrase(h, "wrong passphrase!"); !errors.Is(err, ErrPassphrase) {
		t.Fatalf("wrong passphrase accepted: %v", err)
	}
	if err := CheckPassphrase(h, pass); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), r, off, pass, "", nil); err != nil {
		t.Fatalf("check only: %v", err)
	}
	dir := t.TempDir()
	if _, err := Open(context.Background(), r, off, pass, dir, nil); err != nil {
		t.Fatal(err)
	}
	for _, n := range order {
		got, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil || !bytes.Equal(got, files[n]) {
			t.Fatalf("%s differs after the round trip (%v)", n, err)
		}
	}
	// Existing files are never overwritten.
	if _, err := Open(context.Background(), r, off, pass, dir, nil); err == nil {
		t.Fatal("overwrote an existing file")
	}
}

func TestPayloadTamper(t *testing.T) {
	files := map[string][]byte{"manifest.json": []byte("m"), "system.tar.gz": bytes.Repeat([]byte("a"), chunkSize+10)}
	order := []string{"manifest.json", "system.tar.gz"}
	pass := "a long passphrase"
	dev, off := fakeStick(t, files, order, pass, 3*PayloadAlign)
	// A flipped byte in the data.
	bad := bytes.Clone(dev)
	bad[off+headerSize+100] ^= 1
	if _, err := Open(context.Background(), bytes.NewReader(bad), off, pass, "", nil); err == nil {
		t.Fatal("damaged chunk accepted")
	}
	// The header changed (a file made shorter): every chunk fails.
	h, block, err := ReadHeader(bytes.NewReader(dev), off)
	if err != nil {
		t.Fatal(err)
	}
	h.Files[1].Size -= 5
	nb, _ := encodeHeader(h)
	bad = bytes.Clone(dev)
	copy(bad[off:], nb)
	if bytes.Equal(nb, block) {
		t.Fatal("header unchanged")
	}
	if _, err := Open(context.Background(), bytes.NewReader(bad), off, pass, "", nil); err == nil {
		t.Fatal("changed header accepted")
	}
	// Chunks swapped / stream cut: the last chunk dropped.
	n := PayloadSize(h.Total() + 5)
	cut := bytes.Clone(dev[:off+n-int64(10+16)])
	if _, err := Open(context.Background(), bytes.NewReader(cut), off, pass, "", nil); err == nil {
		t.Fatal("cut stream accepted")
	}
}

func TestPayloadRefusesNames(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "passwd")
	_ = os.WriteFile(p, []byte("x"), 0o600)
	if _, _, err := SealFiles(context.Background(), &bytes.Buffer{}, []string{p}, "long enough pass", nil); err == nil {
		t.Fatal("unexpected name accepted")
	}
	q := filepath.Join(dir, "manifest.json")
	_ = os.WriteFile(q, []byte("x"), 0o600)
	if _, _, err := SealFiles(context.Background(), &bytes.Buffer{}, []string{q}, "short", nil); err == nil {
		t.Fatal("short passphrase accepted")
	}
	// A header naming a path is refused when read.
	h := Header{Format: 1, KDF: "argon2id", Time: 1, Memory: 8 * 1024, Threads: 1, Salt: make([]byte, 16), Check: make([]byte, 16), Chunk: chunkSize,
		Files: []PayloadFile{{Name: "../etc/shadow", Size: 1}}}
	b, _ := encodeHeader(h)
	dev := append(make([]byte, PayloadAlign), b...)
	if _, _, err := ReadHeader(bytes.NewReader(dev), PayloadAlign); err == nil || errors.Is(err, ErrNoPayload) {
		t.Fatalf("path in the header accepted: %v", err)
	}
	if _, _, err := Find(bytes.NewReader(make([]byte, 4*PayloadAlign)), 4*PayloadAlign); !errors.Is(err, ErrNoPayload) {
		t.Fatalf("empty stick: %v", err)
	}
}

// signedBackup makes a system backup folder like sysdisk.Backup does.
func signedBackup(t *testing.T, archive []byte) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "nas-2026-12-24_04-30-00")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "system.tar.zst"), archive, 0o600)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sum := sha256.Sum256(archive)
	m := sysdisk.Manifest{Format: 1, Hostname: "nas", Created: time.Now().UTC(), Arch: "amd64", Archive: "system.tar.zst", Size: int64(len(archive)),
		SHA256: hex.EncodeToString(sum[:]), SigningKey: base64.StdEncoding.EncodeToString(pub), KeyFingerprint: sysdisk.KeyFingerprint(pub)}
	b, _ := json.MarshalIndent(m, "", "  ")
	b = append(b, '\n')
	_ = os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o600)
	_ = os.WriteFile(filepath.Join(dir, "manifest.sig"), []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b))+"\n"), 0o600)
	return dir
}

func TestWriteBackupToStick(t *testing.T) {
	old := FlushBuffers
	FlushBuffers = func(string) {}
	t.Cleanup(func() { FlushBuffers = old })
	archive := bytes.Repeat([]byte("system"), 300000)
	dir := signedBackup(t, archive)
	dev := filepath.Join(t.TempDir(), "stick")
	iso := int64(3*PayloadAlign + 2048)
	img := make([]byte, iso)
	copy(img[16*2048:], []byte{1, 'C', 'D', '0', '0', '1'})
	binary.LittleEndian.PutUint32(img[16*2048+80:], uint32(iso/2048))
	binary.LittleEndian.PutUint16(img[16*2048+128:], 2048)
	_ = os.WriteFile(dev, append(img, make([]byte, 8*PayloadAlign)...), 0o600)
	logf := func(string, ...any) {}
	if err := WriteBackup(context.Background(), dev, iso, dir, "the passphrase 1", logf, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dev)
	if !bytes.Equal(got[:iso], img) {
		t.Fatal("the image was changed")
	}
	out := t.TempDir()
	f, _ := os.Open(dev)
	defer f.Close()
	off, _, err := Find(f, int64(len(got)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), f, off, "the passphrase 1", out, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := BackupFiles(out); err != nil {
		t.Fatalf("the restored backup does not verify: %v", err)
	}
	// A damaged archive is refused (its checksum is in the signed manifest).
	_ = os.WriteFile(filepath.Join(dir, "system.tar.zst"), append(archive[:len(archive)-1], 'X'), 0o600)
	if err := WriteBackup(context.Background(), dev, iso, dir, "the passphrase 1", logf, nil); err == nil {
		t.Fatal("damaged archive written")
	}
	// An unsigned backup is refused.
	_ = os.Remove(filepath.Join(dir, "manifest.sig"))
	if _, _, err := BackupFiles(dir); err == nil {
		t.Fatal("unsigned backup accepted")
	}
}

func TestCLI(t *testing.T) {
	files := map[string][]byte{"manifest.json": []byte("{}"), "manifest.sig": []byte("s"), "system.tar.zst": []byte("data")}
	pass := "cli passphrase 12"
	dev, _ := fakeStick(t, files, []string{"manifest.json", "manifest.sig", "system.tar.zst"}, pass, 2*PayloadAlign)
	d := t.TempDir()
	stick := filepath.Join(d, "stick")
	_ = os.WriteFile(stick, dev, 0o600)
	pf := filepath.Join(d, "pass")
	_ = os.WriteFile(pf, []byte(pass+"\n"), 0o600)
	bad := filepath.Join(d, "bad")
	_ = os.WriteFile(bad, []byte("not the one at all"), 0o600)
	var out, errb bytes.Buffer
	if c := CLI([]string{"probe", stick}, &out, &errb); c != 0 {
		t.Fatalf("probe %d: %s", c, errb.String())
	}
	if c := CLI([]string{"check", stick, bad}, &out, &errb); c != 3 {
		t.Fatalf("wrong passphrase: %d", c)
	}
	if c := CLI([]string{"check", stick, pf}, &out, &errb); c != 0 {
		t.Fatalf("check %d", c)
	}
	dst := filepath.Join(d, "out")
	_ = os.Mkdir(dst, 0o700)
	if c := CLI([]string{"extract", stick, pf, dst}, &out, &errb); c != 0 {
		t.Fatalf("extract %d: %s", c, errb.String())
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "system.tar.zst")); string(b) != "data" {
		t.Fatalf("extracted %q", b)
	}
	empty := filepath.Join(d, "empty")
	_ = os.WriteFile(empty, make([]byte, 3*PayloadAlign), 0o600)
	if c := CLI([]string{"probe", empty}, &out, &errb); c != 2 {
		t.Fatalf("no payload: %d", c)
	}
}
