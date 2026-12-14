package widevine

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"strataos/internal/plainerr"
)

// fakeELF is the smallest ELF header of a 64-bit shared object for machine.
func fakeELF(machine uint16) []byte {
	b := make([]byte, 64)
	copy(b, []byte{0x7f, 'E', 'L', 'F', 2, 1, 1})
	binary.LittleEndian.PutUint16(b[16:], 3) // ET_DYN
	binary.LittleEndian.PutUint16(b[18:], machine)
	binary.LittleEndian.PutUint32(b[20:], 1)
	binary.LittleEndian.PutUint16(b[52:], 64) // ehsize
	return b
}

// fakeCRX builds a CRX3 package holding files.
func fakeCRX(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	for name, data := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write(data)
	}
	w.Close()
	header := []byte("signed header bytes")
	var b bytes.Buffer
	b.WriteString("Cr24")
	binary.Write(&b, binary.LittleEndian, uint32(3))
	binary.Write(&b, binary.LittleEndian, uint32(len(header)))
	b.Write(header)
	b.Write(z.Bytes())
	return b.Bytes()
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func update(codebase, name, hash string, size int) string {
	return fmt.Sprintf(`)]}'
{"response":{"protocol":"3.1","app":[{"appid":"%s","status":"ok","updatecheck":{"status":"ok","urls":{"url":[{"codebase":"http://insecure.example/x/"},{"codebase":"%s"}]},"manifest":{"version":"4.10.3112.0","packages":{"package":[{"hash_sha256":"%s","size":%d,"name":"%s"}]}}}}]}}`,
		AppID, codebase, hash, size, name)
}

func TestParseUpdate(t *testing.T) {
	h := strings.Repeat("ab", 32)
	r, err := ParseUpdate([]byte(update("https://dl.google.com/release2/chrome_component/abc_4.10.3112.0/", "cdm.crx3", h, 21970001)), "156.0.8078.149")
	if err != nil {
		t.Fatal(err)
	}
	// The plain http address is skipped for the https one.
	if r.Version != "4.10.3112.0" || r.URL != "https://dl.google.com/release2/chrome_component/abc_4.10.3112.0/cdm.crx3" || r.SHA256 != h || r.Size != 21970001 {
		t.Errorf("%+v", r)
	}
	for name, body := range map[string]string{
		"not json":        "<html>",
		"no package":      `)]}'{"response":{"app":[{"appid":"` + AppID + `","updatecheck":{"status":"noupdate"}}]}}`,
		"bad hash":        update("https://dl.google.com/x/", "cdm.crx3", "zz", 10),
		"too big":         update("https://dl.google.com/x/", "cdm.crx3", h, MaxSize+1),
		"path in name":    update("https://dl.google.com/x/", "../../etc/passwd", h, 10),
		"http only":       strings.Replace(update("http://dl.google.com/x/", "cdm.crx3", h, 10), "https", "http", 1),
		"no crx3 package": update("https://dl.google.com/x/", "cdm.zip", h, 10),
	} {
		if _, err := ParseUpdate([]byte(body), "156.0.8078.149"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Several packages listed: the CRX3 one is chosen.
	multi := `)]}'{"response":{"protocol":"3.1","app":[{"appid":"` + AppID + `","status":"ok","updatecheck":{"status":"ok","urls":{"url":[{"codebase":"https://dl.google.com/x/"}]},"manifest":{"version":"4.10.3112.0","packages":{"package":[{"name":"notes.txt","hash_sha256":"` + h + `","size":10},{"name":"cdm.crx3","hash_sha256":"` + h + `","size":21970001}]}}}}]}}`
	r2, err := ParseUpdate([]byte(multi), "156.0.8078.149")
	if err != nil || r2.URL != "https://dl.google.com/x/cdm.crx3" {
		t.Errorf("multi-package: %v %+v", err, r2)
	}
	// "noupdate" gets its own sentence, naming the browser version sent.
	oldPV := ProdVersion
	ProdVersion = func() string { return "140.0.0.0" }
	defer func() { ProdVersion = oldPV }()
	if _, err := ParseUpdate([]byte(`)]}'{"response":{"app":[{"appid":"`+AppID+`","updatecheck":{"status":"noupdate"}}]}}`), "156.0.8078.149"); err == nil ||
		!strings.Contains(err.Error(), "no Widevine for this browser version") {
		t.Errorf("noupdate: %v", err)
	}
}

// Query sends the kiosk browser's own version as prodversion: Google offers
// the Widevine component matching the browser, and answers "noupdate" to
// an old hardcoded one.
func TestQuerySendsBrowserVersion(t *testing.T) {
	oldPV := ProdVersion
	ProdVersion = func() string { return "144.0.7539.84" }
	t.Cleanup(func() { ProdVersion = oldPV })
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		fmt.Fprint(w, update("http://"+r.Host+"/dl/", "cdm.crx3", strings.Repeat("ab", 32), 10))
	}))
	defer srv.Close()
	if _, err := Query(t.Context(), srv.Client(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"prodversion":"144.0.7539.84"`) {
		t.Errorf("prodversion not sent: %s", got)
	}
	// Without updaterversion Google answers "noupdate" for every version.
	if !strings.Contains(got, `"updaterversion":"144.0.7539.84"`) {
		t.Errorf("updaterversion not sent: %s", got)
	}
}

// The whole install against a fake update service: the file must match
// the announced size and SHA-256, and hold a library for this machine.
func TestInstallGoogle(t *testing.T) {
	root := t.TempDir()
	Dir, ChromiumDir = filepath.Join(root, "widevine"), filepath.Join(root, "chromium")
	t.Cleanup(func() { Dir, ChromiumDir = "/usr/local/lib/strata/widevine", "/usr/lib/chromium" })
	os.MkdirAll(ChromiumDir, 0o755)

	good := fakeCRX(t, map[string][]byte{
		"manifest.json": []byte(`{"name":"WidevineCdm","version":"4.10.3112.0"}`),
		"LICENSE":       []byte("license"),
		"_platform_specific/linux_x64/libwidevinecdm.so": fakeELF(62), // EM_X86_64
		"_platform_specific/linux_arm/ignored":           []byte("x"),
	})
	armOnly := fakeCRX(t, map[string][]byte{
		"manifest.json": []byte(`{"version":"4.10.3112.0"}`),
		"_platform_specific/linux_x64/libwidevinecdm.so": fakeELF(183), // EM_AARCH64
	})
	pkg := good
	announced := sum(good)
	size := len(good)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/update":
			fmt.Fprint(w, update("http://"+r.Host+"/dl/", "cdm.crx3", announced, size))
		case "/dl/cdm.crx3":
			w.Write(pkg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	var log []string
	step := func(f string, a ...any) { log = append(log, fmt.Sprintf(f, a...)) }

	// A file that differs from what was announced: nothing installed.
	pkg = append(append([]byte{}, good...), 'x')
	size = len(pkg)
	if _, err := InstallGoogle(t.Context(), srv.Client(), srv.URL+"/update", step); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("tampered file: %v", err)
	}
	if Installed() != "" {
		t.Fatal("installed despite a bad file")
	}
	// A library for another machine: refused.
	pkg, announced, size = armOnly, sum(armOnly), len(armOnly)
	if _, err := InstallGoogle(t.Context(), srv.Client(), srv.URL+"/update", step); err == nil || !strings.Contains(err.Error(), "not for this machine") {
		t.Fatalf("wrong architecture: %v", err)
	}
	// The real thing.
	pkg, announced, size = good, sum(good), len(good)
	ver, err := InstallGoogle(t.Context(), srv.Client(), srv.URL+"/update", step)
	if err != nil || ver != "4.10.3112.0" || Installed() != ver {
		t.Fatalf("install: %q %v (log %q)", ver, err, log)
	}
	if _, err := os.Stat(filepath.Join(Path(), "_platform_specific/linux_x64/libwidevinecdm.so")); err != nil {
		t.Error("library not in place")
	}
	if _, err := os.Stat(filepath.Join(Path(), "_platform_specific/linux_arm")); err == nil {
		t.Error("unrelated files extracted")
	}
	if l, _ := os.Readlink(filepath.Join(ChromiumDir, "WidevineCdm")); l != Path() {
		t.Errorf("chromium link %q", l)
	}
	if left, _ := filepath.Glob(filepath.Join(Dir, ".new-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	// Again (an update): replaced in place.
	if _, err := InstallGoogle(t.Context(), srv.Client(), srv.URL+"/update", step); err != nil {
		t.Fatal(err)
	}
	if err := Remove(); err != nil || Installed() != "" {
		t.Fatalf("remove: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(ChromiumDir, "WidevineCdm")); err == nil {
		t.Error("chromium link left")
	}
}

func TestOffline(t *testing.T) {
	_, err := Query(t.Context(), http.DefaultClient, "http://127.0.0.1:9/update")
	if err == nil || !strings.Contains(err.Error(), "cannot reach Google's servers") {
		t.Errorf("offline: %v", err)
	}
	if _, err := crxZip([]byte("PK\x03\x04zip")); err == nil {
		t.Error("a plain zip is not a CRX3")
	}
	if Platform("armhf") != "" || Platform("amd64") != "linux_x64" {
		t.Error("platforms")
	}
}

// The weekly check: a newer CDM from the (fake) update service replaces the
// installed one, checked like the first download; the same or an older
// one changes nothing; a bad file keeps the old one.
func TestUpdate(t *testing.T) {
	root := t.TempDir()
	Dir, ChromiumDir = filepath.Join(root, "widevine"), filepath.Join(root, "chromium")
	t.Cleanup(func() { Dir, ChromiumDir = "/usr/local/lib/strata/widevine", "/usr/lib/chromium" })
	crx := func(v string) []byte {
		return fakeCRX(t, map[string][]byte{
			"manifest.json": []byte(`{"version":"` + v + `"}`),
			"_platform_specific/linux_x64/libwidevinecdm.so": fakeELF(62),
		})
	}
	version := "4.10.3112.0"
	pkg := crx(version)
	announced := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/update":
			h := announced
			if h == "" {
				h = sum(pkg)
			}
			fmt.Fprint(w, strings.Replace(update("http://"+r.Host+"/dl/", "cdm.crx3", h, len(pkg)), "4.10.3112.0", version, 1))
		case "/dl/cdm.crx3":
			w.Write(pkg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	step := func(string, ...any) {}
	if _, _, err := Update(t.Context(), srv.Client(), srv.URL+"/update", step); err == nil {
		t.Fatal("update without protected video turned on")
	}
	if _, err := InstallGoogle(t.Context(), srv.Client(), srv.URL+"/update", step); err != nil {
		t.Fatal(err)
	}
	// The same version: nothing to do.
	if v, done, err := Update(t.Context(), srv.Client(), srv.URL+"/update", step); err != nil || done || v != "4.10.3112.0" {
		t.Fatalf("same version: %q %v %v", v, done, err)
	}
	// An older one: never downgraded.
	version, pkg = "4.9.0.0", crx("4.9.0.0")
	if _, done, err := Update(t.Context(), srv.Client(), srv.URL+"/update", step); err != nil || done || Installed() != "4.10.3112.0" {
		t.Fatalf("older: %v %v %s", done, err, Installed())
	}
	// A newer one whose file does not match: the old one stays.
	version, pkg, announced = "4.10.3200.0", crx("4.10.3200.0"), strings.Repeat("0", 64)
	if _, done, err := Update(t.Context(), srv.Client(), srv.URL+"/update", step); err == nil || done || Installed() != "4.10.3112.0" {
		t.Fatalf("bad newer file: %v %v %s", done, err, Installed())
	}
	// A newer good one: installed in place.
	announced = ""
	if v, done, err := Update(t.Context(), srv.Client(), srv.URL+"/update", step); err != nil || !done || v != "4.10.3200.0" || Installed() != "4.10.3200.0" {
		t.Fatalf("newer: %q %v %v %s", v, done, err, Installed())
	}
	for a, b := range map[string]string{"4.10.3200.0": "4.10.3112.0", "4.11": "4.10.9999.9", "10.0.0.0": "9.9.9.9"} {
		if !Newer(a, b) || Newer(b, a) {
			t.Errorf("Newer(%s, %s)", a, b)
		}
	}
	if Newer("4.10.3112.0", "4.10.3112.0") {
		t.Error("same version is not newer")
	}
}

// ProdVersion reads the installed kiosk browser's version: its own report
// first (--no-sandbox first, since the StrataOS service runs as root), then
// the APT package version when the binary cannot be run. The fallback is a
// version Google answers "noupdate" to, so detection must succeed.
func TestProdVersionDetection(t *testing.T) {
	oldHas, oldRun := hasCmd, runCmd
	t.Cleanup(func() { hasCmd, runCmd = oldHas, oldRun })

	t.Run("binary report", func(t *testing.T) {
		hasCmd = func(name string) bool { return name == "chromium" }
		runCmd = func(name string, args ...string) (string, error) {
			if name == "chromium" && len(args) > 0 && args[len(args)-1] == "--version" {
				return "Chromium 141.0.7390.65 built on Debian 13 (trixie)\n", nil
			}
			return "", errors.New("nope")
		}
		if v := ProdVersion(); v != "141.0.7390.65" {
			t.Fatalf("got %q", v)
		}
	})

	t.Run("root refuses --version, dpkg answers", func(t *testing.T) {
		hasCmd = func(name string) bool { return name == "chromium" }
		runCmd = func(name string, args ...string) (string, error) {
			if name == "chromium" {
				return "", errors.New("Running as root without --no-sandbox is not supported.")
			}
			if name == "dpkg-query" && args[len(args)-1] == "chromium" {
				return "141.0.7390.65-1\n", nil
			}
			return "", errors.New("nope")
		}
		if v := ProdVersion(); v != "141.0.7390.65" {
			t.Fatalf("dpkg fallback: got %q", v)
		}
	})

	t.Run("no browser at all: fallback", func(t *testing.T) {
		hasCmd = func(name string) bool { return false }
		runCmd = func(name string, args ...string) (string, error) { return "", errors.New("nope") }
		if v := ProdVersion(); v != fallbackProdVersion {
			t.Fatalf("fallback: got %q", v)
		}
	})

	t.Run("versionFromOutput", func(t *testing.T) {
		for in, want := range map[string]string{
			"Chromium 140.0.7339.82 built on Debian": "140.0.7339.82",
			"Google Chrome 144.0.7049.52 ":           "144.0.7049.52",
			"141.0.7390.65-1":                        "141.0.7390.65",
			"Firefox 145.0":                          "", // two-part version is not a prodversion
			"no version here":                        "",
		} {
			if got := versionFromOutput(in); got != want {
				t.Errorf("versionFromOutput(%q) = %q, want %q", in, got, want)
			}
		}
	})
}

// A browser build newer than any release Google knows gets "noupdate" for
// its own prodversion: Query then retries with the current stable Chrome
// version from the VersionHistory API, for which Google always has a Widevine.
func TestQueryFallsBackToStable(t *testing.T) {
	oldPV := ProdVersion
	ProdVersion = func() string { return "156.0.8078.149" } // newer than any release
	t.Cleanup(func() { ProdVersion = oldPV })
	oldStable := StableURL
	t.Cleanup(func() { StableURL = oldStable })

	var prods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		m := regexp.MustCompile(`"prodversion":"([^"]+)"`).FindSubmatch(b)
		prods = append(prods, string(m[1]))
		if strings.Contains(string(b), "156.0.8078.149") {
			fmt.Fprint(w, `)]}'{"response":{"app":[{"appid":"`+AppID+`","updatecheck":{"status":"noupdate"}}]}}`)
			return
		}
		fmt.Fprint(w, update("http://"+r.Host+"/dl/", "cdm.crx3", strings.Repeat("ab", 32), 10))
	}))
	defer srv.Close()
	stableSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"releases":[{"version":"144.0.7539.84","fraction":1}]}`)
	}))
	defer stableSrv.Close()
	StableURL = stableSrv.URL

	rel, err := Query(t.Context(), srv.Client(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "4.10.3112.0" {
		t.Errorf("release: %+v", rel)
	}
	if len(prods) != 2 || prods[0] != "156.0.8078.149" || prods[1] != "144.0.7539.84" {
		t.Errorf("prodversions sent: %v", prods)
	}

	// If the proxy is unreachable, the original noupdate error is kept.
	StableURL = "http://127.0.0.1:9/"
	prods = nil
	_, err = Query(t.Context(), srv.Client(), srv.URL)
	var pe *plainerr.Error
	if !errors.As(err, &pe) || pe.Code != "noupdate" || !strings.Contains(pe.Detail, "156.0.8078.149") {
		t.Errorf("fallback failed, want original noupdate: %v", err)
	}
	if len(prods) != 1 {
		t.Errorf("only the first query should have run: %v", prods)
	}
}
