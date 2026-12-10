package tvapps

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/tvapps/tvappstest"
)

type testKey = tvappstest.Key

func newTestKey(*testing.T) *testKey { return tvappstest.NewKey() }

func TestVerify(t *testing.T) {
	k, other := newTestKey(t), newTestKey(t)
	keys, err := ReadKeyring(k.Keyring())
	if err != nil || len(keys) != 1 {
		t.Fatalf("keyring: %v %d", err, len(keys))
	}
	data := []byte(`{"version":2}`)
	for _, armor := range []bool{false, true} {
		if _, err := Verify(k.Sign(data, armor), data, keys); err != nil {
			t.Errorf("good signature (armor %v) refused: %v", armor, err)
		}
	}
	bad := map[string][]byte{
		"other data":     k.Sign([]byte(`{"version":3}`), false),
		"other key":      other.Sign(data, true),
		"empty":          nil,
		"garbage":        []byte("hello"),
		"truncated":      k.Sign(data, false)[:40],
		"flipped":        flip(k.Sign(data, false)),
		"armored broken": []byte("-----BEGIN PGP SIGNATURE-----\n\n!!!\n-----END PGP SIGNATURE-----\n"),
	}
	for name, sig := range bad {
		if _, err := Verify(sig, data, keys); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Verify(k.Sign(data, false), data, nil); err == nil {
		t.Error("no key: accepted")
	}
	if _, err := ReadKeyring([]byte("not a key")); err == nil {
		t.Error("garbage keyring accepted")
	}
}

func flip(b []byte) []byte {
	b = bytes.Clone(b)
	b[len(b)-5] ^= 1
	return b
}

// The real thing: a key and a signature made by gpg, as the Pages
// workflow does (make-repo.sh sign), when gpg is installed.
func TestVerifyGnuPG(t *testing.T) {
	if _, err := exec.LookPath("gpg"); err != nil {
		t.Skip("no gpg")
	}
	home := t.TempDir()
	gpg := func(args ...string) {
		t.Helper()
		c := exec.Command("gpg", append([]string{"--batch", "--quiet", "--homedir", home}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Skipf("gpg %v: %v %s", args, err, out)
		}
	}
	gpg("--passphrase", "", "--quick-gen-key", "Throwaway <throwaway@example.invalid>", "ed25519", "sign", "never")
	data := Builtin()
	b, _ := json.Marshal(data)
	f := filepath.Join(home, "catalog.json")
	_ = os.WriteFile(f, b, 0o644)
	gpg("--armor", "--detach-sign", "-o", f+".asc", f)
	gpg("--export", "-o", filepath.Join(home, "key.gpg"))
	kb, _ := os.ReadFile(filepath.Join(home, "key.gpg"))
	sig, _ := os.ReadFile(f + ".asc")
	keys, err := ReadKeyring(kb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(sig, b, keys); err != nil {
		t.Fatalf("gpg's signature refused: %v", err)
	}
	if _, err := Verify(sig, append(b, ' '), keys); err == nil {
		t.Fatal("changed data accepted")
	}
	// The archive key of the repository is read too.
	if ab, err := os.ReadFile("../../../packaging/keys/strataos-archive.gpg"); err == nil {
		ks, err := ReadKeyring(ab)
		if err != nil || len(ks) != 1 || !strings.HasSuffix(strings.ToUpper(hexs(ks[0].Fingerprint[:])), "068283FBD5C83F95") {
			t.Errorf("archive key: %v %v", err, ks)
		}
	}
}

func hexs(b []byte) string {
	const h = "0123456789abcdef"
	var s strings.Builder
	for _, c := range b {
		s.WriteByte(h[c>>4])
		s.WriteByte(h[c&15])
	}
	return s.String()
}

// catalogJSON with a version and the built-in apps minus some.
func testCatalog(t *testing.T, version int64, drop ...string) []byte {
	c := *Builtin()
	c.Version = version
	c.Apps = slices.DeleteFunc(slices.Clone(c.Apps), func(a App) bool { return slices.Contains(drop, a.ID) })
	c.Apps = append(c.Apps, App{ID: "newtube", Name: "New Tube", Kind: KindWeb, Group: "video", URL: "https://newtube.example", Color: "#112233", Text: "#FFFFFF"})
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type fakeSite struct {
	data, sig []byte
	hits      int
}

func (f *fakeSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.hits++
	switch r.URL.Path {
	case "/tv/catalog.json":
		_, _ = w.Write(f.data)
	case "/tv/catalog.json.asc":
		if f.sig == nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(f.sig)
	default:
		http.NotFound(w, r)
	}
}

func setupStore(t *testing.T) (*testKey, string) {
	k := newTestKey(t)
	dir := t.TempDir()
	kr := filepath.Join(dir, "archive.gpg")
	if err := os.WriteFile(kr, k.Keyring(), 0o644); err != nil {
		t.Fatal(err)
	}
	old := Keyring
	Keyring = kr
	t.Cleanup(func() { Keyring = old })
	return k, filepath.Join(dir, "data")
}

func TestStoreCheck(t *testing.T) {
	k, dir := setupStore(t)
	site := &fakeSite{}
	srv := httptest.NewServer(site)
	defer srv.Close()
	oldURL := UpdateURL
	UpdateURL = srv.URL + "/tv/catalog.json"
	defer func() { UpdateURL = oldURL }()
	ctx := context.Background()
	builtinV := Builtin().Version
	row := []string{"youtube", "netflix", "arte"}

	s := NewStore(dir, Builtin(), row)
	if s.Current() != Builtin() || s.Meta().Source != "builtin" {
		t.Fatal("a new NAS uses the built-in catalog")
	}
	// Offline / missing: the built-in catalog stays.
	site.data = nil
	if _, err := s.Check(ctx, srv.Client(), row); err == nil || s.Current() != Builtin() {
		t.Fatal("an empty answer must be refused")
	}
	// Unsigned.
	site.data, site.sig = testCatalog(t, builtinV+1, "arte"), nil
	if _, err := s.Check(ctx, srv.Client(), row); err == nil || !strings.Contains(err.Error(), "signature") || s.Current() != Builtin() {
		t.Fatalf("unsigned catalog: %v", err)
	}
	if s.Meta().Error == "" || s.Meta().Checked.IsZero() {
		t.Error("the failed check is not recorded")
	}
	// Badly signed (another key).
	site.sig = newTestKey(t).Sign(site.data, true)
	if _, err := s.Check(ctx, srv.Client(), row); err == nil || s.Current() != Builtin() {
		t.Fatal("catalog signed by another key accepted")
	}
	// Signed but invalid.
	invalid := []byte(`{"version":` + jsonInt(builtinV+5) + `,"apps":[{"id":"x","name":"X","kind":"shell","group":"video","color":"#000000","text":"#FFFFFF"}]}`)
	site.data, site.sig = invalid, k.Sign(invalid, true)
	if _, err := s.Check(ctx, srv.Client(), row); err == nil || !strings.Contains(err.Error(), "not valid") || s.Current() != Builtin() {
		t.Fatalf("invalid catalog: %v", err)
	}
	// Signed, valid, but older or the same: never downgrade.
	for _, v := range []int64{builtinV - 1, builtinV} {
		site.data = testCatalog(t, v)
		site.sig = k.Sign(site.data, false)
		if r, err := s.Check(ctx, srv.Client(), row); err != nil || r.Updated || s.Current() != Builtin() {
			t.Fatalf("version %d: %+v %v", v, r, err)
		}
	}
	// Newer, signed, valid: used; arte left it but stays for the row.
	site.data = testCatalog(t, builtinV+1, "arte", "twitch")
	site.sig = k.Sign(site.data, true)
	r, err := s.Check(ctx, srv.Client(), row)
	if err != nil || !r.Updated || r.Version != builtinV+1 || r.Added != 1 {
		t.Fatalf("newer catalog: %+v %v", r, err)
	}
	if s.Current().Version != builtinV+1 || s.Meta().Source != "downloaded" || s.Meta().Updated.IsZero() || s.Meta().Error != "" {
		t.Fatalf("meta %+v", s.Meta())
	}
	if a, removed := s.Find("arte"); a == nil || !removed || a.URL != "https://www.arte.tv" {
		t.Errorf("arte, in the row, must keep working: %v %v", a, removed)
	}
	if a, _ := s.Find("twitch"); a != nil {
		t.Error("twitch was not in the row: gone")
	}
	if a, removed := s.Find("newtube"); a == nil || removed {
		t.Error("the new app is in the catalog")
	}
	// After a restart: the saved catalog is checked again and used.
	s2 := NewStore(dir, Builtin(), row)
	if s2.Current().Version != builtinV+1 || s2.Meta().Source != "downloaded" {
		t.Fatalf("restart: %+v", s2.Meta())
	}
	if a, removed := s2.Find("arte"); a == nil || !removed {
		t.Error("kept app lost at restart")
	}
	// Removed from the row: forgotten.
	s2.Forget([]string{"youtube"})
	if a, _ := s2.Find("arte"); a != nil {
		t.Error("arte left the row: it must be forgotten")
	}
	// A tampered saved catalog is refused at the next start.
	_ = os.WriteFile(filepath.Join(dir, savedFile), testCatalog(t, builtinV+9), 0o644)
	if s3 := NewStore(dir, Builtin(), row); s3.Current() != Builtin() {
		t.Error("tampered saved catalog used")
	}
	// A newer built-in catalog (a StrataOS update) wins over an older download.
	site.data = testCatalog(t, builtinV+2, "arte")
	site.sig = k.Sign(site.data, false)
	_ = os.WriteFile(filepath.Join(dir, savedFile), site.data, 0o644)
	_ = os.WriteFile(filepath.Join(dir, sigFile), site.sig, 0o644)
	newer := *Builtin()
	newer.Version = builtinV + 3
	newer.Apps = slices.DeleteFunc(slices.Clone(newer.Apps), func(a App) bool { return a.ID == "netflix" })
	s4 := NewStore(dir, &newer, row)
	if s4.Current() != &newer {
		t.Fatal("newer built-in catalog not used")
	}
	if a, removed := s4.Find("netflix"); a == nil || !removed {
		t.Error("netflix, in the row, left the new built-in catalog: kept")
	}
}

func jsonInt(v int64) string { b, _ := json.Marshal(v); return string(b) }

func TestStoreTestSettings(t *testing.T) {
	_, dir := setupStore(t)
	s := NewStore(dir, Builtin(), nil)
	if s.URL() != UpdateURL {
		t.Fatal("default address")
	}
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, TestURLFile), []byte("http://127.0.0.1:8999/tv/catalog.json\n"), 0o644)
	old := rootOnly
	defer func() { rootOnly = old }()
	rootOnly = func(string) bool { return false }
	if s.URL() != UpdateURL {
		t.Error("a test address not owned by root is ignored")
	}
	rootOnly = func(string) bool { return true }
	if s.URL() != "http://127.0.0.1:8999/tv/catalog.json" {
		t.Errorf("test address %q", s.URL())
	}
	for _, u := range []string{"http://192.0.2.1/x", "file:///etc/passwd", "ftp://x"} {
		_ = os.WriteFile(filepath.Join(dir, TestURLFile), []byte(u), 0o644)
		if s.URL() != UpdateURL {
			t.Errorf("%s accepted", u)
		}
	}
	// The test key is trusted only when root owns it.
	k2 := newTestKey(t)
	_ = os.WriteFile(filepath.Join(dir, TestKeyringFile), k2.Keyring(), 0o644)
	if n := len(s.keyrings()); n != 2 {
		t.Errorf("keys with the test keyring: %d", n)
	}
	rootOnly = func(string) bool { return false }
	if n := len(s.keyrings()); n != 1 {
		t.Errorf("keys without root's test keyring: %d", n)
	}
}

func TestCheckTimeout(t *testing.T) {
	_, dir := setupStore(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(300 * time.Millisecond) }))
	defer srv.Close()
	old := UpdateURL
	UpdateURL = srv.URL + "/tv/catalog.json"
	defer func() { UpdateURL = old }()
	s := NewStore(dir, Builtin(), nil)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.Check(ctx, srv.Client(), nil); err == nil || s.Current() != Builtin() {
		t.Fatal("a timed out check must change nothing")
	}
}

// Every address of the catalog is well formed: https, a real host name,
// no credentials, query or spaces.
func TestCatalogURLs(t *testing.T) {
	host := regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)
	for _, a := range Builtin().Apps {
		if a.URL == "" {
			continue
		}
		u, err := url.Parse(a.URL)
		if err != nil || u.Scheme != "https" || !host.MatchString(u.Host) || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			t.Errorf("%s: bad address %q", a.ID, a.URL)
		}
	}
}
