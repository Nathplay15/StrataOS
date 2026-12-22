package rescue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"strataos/internal/tvapps/tvappstest"
)

func TestNames(t *testing.T) {
	if ISOName("0.19.1", "amd64") != "strataos-0.19.1-amd64.iso" || ISOName("0.20.0~beta.1", "arm64") != "strataos-0.20.0-beta.1-arm64.iso" {
		t.Error("names")
	}
	if u := ISOURL("0.19.1", "amd64"); u != "https://github.com/Nathplay15/StrataOS/releases/download/v0.19.1/strataos-0.19.1-amd64.iso" {
		t.Error(u)
	}
	if !Supported("amd64", false) || !Supported("arm64", false) || Supported("arm64", true) || Supported("riscv64", false) {
		t.Error("supported")
	}
	sums := []byte("abc  other\n" + strings.Repeat("A", 64) + " *strataos-0.19.1-amd64.iso\n")
	if s, err := SumOf(sums, "strataos-0.19.1-amd64.iso"); err != nil || s != strings.Repeat("a", 64) {
		t.Error(s, err)
	}
	if _, err := SumOf(sums, "strataos-0.19.1-arm64.iso"); err == nil {
		t.Error("missing name")
	}
}

type fixture struct {
	iso, sums, sig []byte
	hits           int
}

func setup(t *testing.T) (*fixture, *tvappstest.Key) {
	t.Helper()
	k := tvappstest.NewKey()
	dir := t.TempDir()
	kr := filepath.Join(dir, "keyring.gpg")
	if err := os.WriteFile(kr, k.Keyring(), 0o644); err != nil {
		t.Fatal(err)
	}
	oldK, oldC, oldB := Keyring, CacheDir, ReleaseBase
	t.Cleanup(func() { Keyring, CacheDir, ReleaseBase = oldK, oldC, oldB })
	Keyring, CacheDir = kr, filepath.Join(dir, "cache")
	f := &fixture{iso: []byte(strings.Repeat("ISO9660 ", 100000))}
	sum := sha256.Sum256(f.iso)
	f.sums = []byte(fmt.Sprintf("%s  strataos-0.19.1-amd64.iso\n", hex.EncodeToString(sum[:])))
	f.sig = k.Sign(f.sums, true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0.19.1/SHA256SUMS":
			_, _ = w.Write(f.sums)
		case "/v0.19.1/SHA256SUMS.asc":
			_, _ = w.Write(f.sig)
		case "/v0.19.1/strataos-0.19.1-amd64.iso":
			f.hits++
			_, _ = w.Write(f.iso)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	ReleaseBase = srv.URL
	return f, k
}

func TestFetchAndWrite(t *testing.T) {
	f, _ := setup(t)
	logf := func(string, ...any) {}
	ctx := context.Background()
	p, err := Fetch(ctx, "0.19.1", "amd64", logf, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := Cached("0.19.1", "amd64"); !ok {
		t.Fatal("not cached")
	}
	if _, err := Fetch(ctx, "0.19.1", "amd64", logf, nil); err != nil || f.hits != 1 {
		t.Fatalf("the cache is used: %v, %d downloads", err, f.hits)
	}
	// A damaged cache is downloaded again.
	_ = os.WriteFile(p, []byte("broken"), 0o600)
	if _, err := Fetch(ctx, "0.19.1", "amd64", logf, nil); err != nil || f.hits != 2 {
		t.Fatalf("damaged cache: %v, %d downloads", err, f.hits)
	}
	// "Write" to a file standing for the disk, larger than the image.
	disk := filepath.Join(t.TempDir(), "sdz")
	_ = os.WriteFile(disk, make([]byte, len(f.iso)+4096), 0o600)
	FlushBuffers = func(string) {}
	var last int64
	if err := Write(ctx, p, disk, logf, func(d, total int64) { last = total - d }); err != nil || last != 0 {
		t.Fatalf("write: %v (left %d)", err, last)
	}
	b, _ := os.ReadFile(disk)
	if string(b[:len(f.iso)]) != string(f.iso) {
		t.Fatal("the disk does not hold the image")
	}
}

func TestFetchRefusesUnsigned(t *testing.T) {
	f, _ := setup(t)
	other := tvappstest.NewKey()
	f.sig = other.Sign(f.sums, true)
	if _, err := Fetch(context.Background(), "0.19.1", "amd64", func(string, ...any) {}, nil); err == nil || !strings.Contains(err.Error(), "not signed") {
		t.Fatalf("signed by another key: %v", err)
	}
	f.sig = nil
	f2, k := setup(t)
	f2.iso = append(f2.iso, 'x') // does not match the signed checksum
	_ = k
	if _, err := Fetch(context.Background(), "0.19.1", "amd64", func(string, ...any) {}, nil); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("tampered image: %v", err)
	}
	if _, _, ok := Cached("0.19.1", "amd64"); ok {
		t.Fatal("a refused image stays in the cache")
	}
}
