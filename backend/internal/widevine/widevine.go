// Package widevine installs, at the administrator's request only, the
// Widevine CDM that Netflix, Prime Video, Disney+ and other protected
// services need in the kiosk browser. Debian's Chromium has none, and
// StrataOS never ships it: it is downloaded from Google on the NAS.
//
//   - amd64: Google's own component, the way Chrome and the
//     chromium-widevine installers get it — the component update service
//     (update.googleapis.com) names the current version with the SHA-256
//     and size of its CRX3 package; the download must match both, then the
//     library is taken out of the package's zip.
//   - arm64: Google publishes no Linux build; the ChromeOS-derived CDM that
//     Raspberry Pi OS packages (libwidevinecdm0, from archive.raspberrypi.com)
//     is installed with APT when that archive is configured (the Raspberry Pi
//     image of StrataOS), signed by APT like the kernel.
//
// In a browser on Linux, these services stream at 720p at most (often
// less): the interface says so.
package widevine

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"strataos/internal/plainerr"
	"strataos/internal/sys"
)

// AppID is the component id of the Widevine CDM in Google's updater.
const AppID = "oimompecagnajdejgnnjijobebaeigek"

// browsers are the kiosk browser binaries, in the order the HDMI runner
// tries them.
var browsers = []string{"chromium", "chromium-browser", "google-chrome-stable", "google-chrome"}

var prodVersionRe = regexp.MustCompile(`\d+\.\d+\.\d+(\.\d+)?`)

// fallbackProdVersion is sent when no browser version can be read at all.
// Google answers "noupdate" for it (it is not a real browser build), so the
// detection below must find the real one: a fake or too-old prodversion is
// exactly what makes the update service refuse the Widevine component.
const fallbackProdVersion = "140.0.0.0"

// browserPkgs maps a kiosk browser binary to its APT package, to read the
// version from dpkg when the binary cannot be run (e.g. as root, where
// Chromium refuses to start without --no-sandbox).
var browserPkgs = map[string]string{
	"chromium":             "chromium",
	"chromium-browser":     "chromium",
	"google-chrome-stable": "google-chrome-stable",
	"google-chrome":        "google-chrome-stable",
}

// runCmd and hasCmd wrap sys for tests.
var (
	runCmd = sys.Run
	hasCmd = sys.Has
)

// versionFromOutput extracts the first version-looking token of a
// "<browser> --version" answer or of a package version ("140.0.7339.82-1").
func versionFromOutput(out string) string { return prodVersionRe.FindString(out) }

// ProdVersion is the browser version sent to Google's update service as
// prodversion: the Widevine component Google offers matches the browser
// version, and a hardcoded old one can be answered "noupdate" (which used
// to surface as an "unexpected answer"). It reads the installed kiosk
// browser's own version: its own report first (with --no-sandbox, since the
// StrataOS service runs as root and Chromium may refuse to print anything
// else), then the APT package version, which works even then. Tests replace it.
var ProdVersion = func() string {
	for _, b := range browsers {
		if !hasCmd(b) {
			continue
		}
		for _, args := range [][]string{{"--no-sandbox", "--version"}, {"--version"}} {
			if out, err := runCmd(b, args...); err == nil {
				if v := versionFromOutput(out); v != "" {
					return v
				}
			}
		}
		if pkg, ok := browserPkgs[b]; ok {
			if out, err := runCmd("dpkg-query", "-W", "-f=${Version}", pkg); err == nil {
				if v := versionFromOutput(out); v != "" {
					return v
				}
			}
		}
	}
	return fallbackProdVersion
}

var (
	// UpdateURL is Google's component update service.
	UpdateURL = "https://update.googleapis.com/service/update2/json"
	// StableURL names the current stable Chrome version (VersionHistory
	// API; the old omahaproxy service was decommissioned), used when the
	// kiosk browser's own version is unknown to the component service (a
	// build newer than the latest release gets "noupdate").
	StableURL = "https://versionhistory.googleapis.com/v1/chrome/platforms/linux/channels/stable/versions/all/releases?filter=endtime=none"
	// Dir holds the installed CDM (readable by the kiosk account).
	Dir = "/usr/local/lib/strata/widevine"
	// ChromiumDir is where Debian's Chromium looks for a bundled CDM.
	ChromiumDir = "/usr/lib/chromium"
	// RPiDir is where Raspberry Pi's libwidevinecdm0 puts it.
	RPiDir = "/opt/WidevineCdm"
)

// MaxSize bounds the download (the CDM package is about 20 MB).
const MaxSize = 100 << 20

// Path is the CDM folder given to the browser (manifest.json and
// _platform_specific/<platform>/libwidevinecdm.so inside).
func Path() string { return filepath.Join(Dir, "WidevineCdm") }

// Platform is the CDM folder name of an architecture ("" if unsupported).
func Platform(arch string) string {
	switch arch {
	case "amd64":
		return "linux_x64"
	case "arm64":
		return "linux_arm64"
	}
	return ""
}

// Status is what the settings show.
type Status struct {
	Installed bool   `json:"installed"`
	Version   string `json:"version"`
	// Method: "google" (amd64), "apt" (arm64 with the Raspberry Pi
	// archive), "" (not available on this machine).
	Method string `json:"method"`
}

// Installed reads the version of the installed CDM ("" if none).
func Installed() string {
	b, err := os.ReadFile(filepath.Join(Path(), "manifest.json"))
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(b, &m) != nil || !versionRe.MatchString(m.Version) {
		return ""
	}
	return m.Version
}

var versionRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}$`)

// Release is the current CDM package named by Google's updater.
type Release struct {
	Version string
	URL     string
	SHA256  string
	Size    int64
}

// StableProdVersion reads the current stable Chrome version from Google's
// VersionHistory API, for the fallback below.
func StableProdVersion(ctx context.Context, client *http.Client) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second) // best effort, short
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, StableURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", offline(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the version service answered %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", offline(err)
	}
	var r struct {
		Releases []struct {
			Version  string  `json:"version"`
			Fraction float64 `json:"fraction"`
		} `json:"releases"`
	}
	if json.Unmarshal(b, &r) != nil {
		return "", errors.New("unexpected answer from the version service")
	}
	best := ""
	for _, rel := range r.Releases {
		if rel.Fraction > 0 && versionRe.MatchString(rel.Version) && (best == "" || Newer(rel.Version, best)) {
			best = rel.Version
		}
	}
	if best == "" {
		return "", errors.New("unexpected answer from the version service")
	}
	return best, nil
}

// Query asks the update service for the current CDM of arch (amd64 only).
// It first sends the kiosk browser's own version as prodversion. When Google
// answers "noupdate" for it — a build newer (or older) than any release its
// server knows, which is exactly the case for a recent distro Chromium — it
// asks again with the current stable Chrome version: Google always has a
// Widevine component for that one, and a CDM loads in any newer browser.
func Query(ctx context.Context, client *http.Client, endpoint string) (*Release, error) {
	prod := ProdVersion()
	rel, err := queryProd(ctx, client, endpoint, prod)
	if err == nil {
		return rel, nil
	}
	var pe *plainerr.Error
	if !errors.As(err, &pe) || pe.Code != "noupdate" {
		return nil, err
	}
	stable, serr := StableProdVersion(ctx, client)
	if serr != nil || stable == "" || stable == prod {
		return nil, err // keep the original noupdate error
	}
	return queryProd(ctx, client, endpoint, stable)
}

// queryProd is one updatecheck with the given prodversion. Both
// prodversion and updaterversion must be sent: without updaterversion
// Google answers "noupdate" for every browser version (verified against
// the live service 2026-12-14; with it, the CDM is served).
func queryProd(ctx context.Context, client *http.Client, endpoint, prod string) (*Release, error) {
	body := `{"request":{"@os":"linux","@updater":"chromium","acceptformat":"crx3","app":[{"appid":"` + AppID + `","updatecheck":{}}],` +
		`"arch":"x64","os":{"arch":"x86_64","platform":"Linux"},"prodversion":"` + prod + `","protocol":"3.1","updaterversion":"` + prod + `"}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, offline(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Google's update service answered %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, offline(err)
	}
	return ParseUpdate(b, prod)
}

// ParseUpdate reads the answer of the update service (JSON after the
// ")]}'" guard line); prod is the prodversion that was sent, named in the
// "noupdate" detail.
func ParseUpdate(b []byte, prod string) (*Release, error) {
	b = bytes.TrimPrefix(bytes.TrimSpace(b), []byte(")]}'"))
	var r struct {
		Response struct {
			App []struct {
				AppID       string `json:"appid"`
				Status      string `json:"status"`
				UpdateCheck struct {
					Status string `json:"status"`
					URLs   struct {
						URL []struct {
							Codebase string `json:"codebase"`
						} `json:"url"`
					} `json:"urls"`
					Manifest struct {
						Version  string `json:"version"`
						Packages struct {
							Package []struct {
								Name   string `json:"name"`
								SHA256 string `json:"hash_sha256"`
								Size   int64  `json:"size"`
							} `json:"package"`
						} `json:"packages"`
					} `json:"manifest"`
				} `json:"updatecheck"`
			} `json:"app"`
		} `json:"response"`
	}
	bad := errors.New("unexpected answer from Google's update service")
	if json.Unmarshal(b, &r) != nil || len(r.Response.App) != 1 {
		return nil, bad
	}
	a := r.Response.App[0]
	uc := a.UpdateCheck
	if a.AppID != AppID {
		return nil, bad
	}
	if uc.Status == "noupdate" {
		return nil, plainerr.New("noupdate",
			"Google's update service has no Widevine for this browser version",
			fmt.Sprintf("updatecheck status noupdate, prodversion %s", prod))
	}
	if uc.Status != "ok" || !versionRe.MatchString(uc.Manifest.Version) {
		return nil, bad
	}
	// Google may list several packages; the CDM is the CRX3 one.
	pkg := -1
	for i, c := range uc.Manifest.Packages.Package {
		if len(c.SHA256) == 64 && isHex(c.SHA256) && c.Size > 0 && c.Size <= MaxSize &&
			strings.HasSuffix(c.Name, ".crx3") && !strings.ContainsAny(c.Name, "/?#\\") {
			pkg = i
			break
		}
	}
	if pkg < 0 {
		return nil, bad
	}
	p := uc.Manifest.Packages.Package[pkg]
	// Only an https address (or a local test server).
	for _, u := range uc.URLs.URL {
		base, err := url.Parse(u.Codebase)
		if err != nil || !(base.Scheme == "https" || (base.Scheme == "http" && isLoopback(base.Hostname()))) {
			continue
		}
		return &Release{Version: uc.Manifest.Version, URL: strings.TrimRight(u.Codebase, "/") + "/" + p.Name, SHA256: strings.ToLower(p.SHA256), Size: p.Size}, nil
	}
	return nil, bad
}

func isHex(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// offline turns a network failure into a plain sentence, the raw failure
// kept as its technical detail.
func offline(err error) error {
	return plainerr.New("unreachable", "cannot reach Google's servers: is the NAS connected to the Internet?", err.Error())
}

// Download fetches the release into dst and checks its size and SHA-256.
func Download(ctx context.Context, client *http.Client, rel *Release, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rel.URL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return offline(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download refused by Google's server (%d)", resp.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, rel.Size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return offline(err)
	}
	if n != rel.Size || hex.EncodeToString(h.Sum(nil)) != rel.SHA256 {
		return errors.New("the downloaded file does not match what Google announced (size or SHA-256): nothing was installed")
	}
	return nil
}

// crxZip returns the zip inside a CRX3 package ("Cr24", version 3, header
// length, header, zip).
func crxZip(b []byte) ([]byte, error) {
	if len(b) < 12 || string(b[:4]) != "Cr24" || binary.LittleEndian.Uint32(b[4:8]) != 3 {
		return nil, errors.New("not a Chrome component package (CRX3)")
	}
	hl := int64(binary.LittleEndian.Uint32(b[8:12]))
	if 12+hl > int64(len(b)) {
		return nil, errors.New("damaged Chrome component package")
	}
	return b[12+hl:], nil
}

// Extract takes the CDM out of a downloaded CRX3 package into dir:
// manifest.json, LICENSE when present and the library of arch, which must
// be an ELF shared object for that architecture.
func Extract(crx, dir, arch string) (string, error) {
	plat := Platform(arch)
	if plat == "" {
		return "", fmt.Errorf("no Widevine for %s", arch)
	}
	b, err := os.ReadFile(crx)
	if err != nil {
		return "", err
	}
	z, err := crxZip(b)
	if err != nil {
		return "", err
	}
	zr, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		return "", errors.New("damaged Chrome component package")
	}
	lib := "_platform_specific/" + plat + "/libwidevinecdm.so"
	want := map[string]bool{"manifest.json": true, "LICENSE": true, lib: true}
	got := map[string]bool{}
	for _, f := range zr.File {
		if !want[f.Name] || f.UncompressedSize64 > MaxSize {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(f.Name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			rc.Close()
			return "", err
		}
		_, err = io.Copy(out, io.LimitReader(rc, MaxSize))
		rc.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return "", err
		}
		got[f.Name] = true
	}
	if !got["manifest.json"] || !got[lib] {
		return "", errors.New("the package holds no Widevine library for this machine")
	}
	if err := checkELF(filepath.Join(dir, filepath.FromSlash(lib)), arch); err != nil {
		return "", err
	}
	mb, _ := os.ReadFile(filepath.Join(dir, "manifest.json"))
	var m struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(mb, &m) != nil || !versionRe.MatchString(m.Version) {
		return "", errors.New("the package's manifest has no version")
	}
	return m.Version, nil
}

// checkELF: a shared library of the machine's architecture.
func checkELF(path, arch string) error {
	f, err := elf.Open(path)
	if err != nil {
		return errors.New("the Widevine library is not a Linux library")
	}
	defer f.Close()
	want := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[arch]
	if f.Machine != want {
		return fmt.Errorf("the Widevine library is for %s, not for this machine", f.Machine)
	}
	return nil
}

// Step is one line of the install log.
type Step func(format string, args ...any)

// InstallGoogle downloads the current CDM from Google (amd64) and puts it
// in Dir, replacing a previous one only once the new one is complete.
func InstallGoogle(ctx context.Context, client *http.Client, endpoint string, log Step) (string, error) {
	log("Asking Google's update service for the current Widevine")
	rel, err := Query(ctx, client, endpoint)
	if err != nil {
		return "", err
	}
	return installRelease(ctx, client, rel, log)
}

// Newer reports whether version a is newer than b (dotted numbers).
func Newer(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// Update checks Google's update service for a newer CDM than the one
// installed (amd64) and installs it in place, checked like the first
// download (size, SHA-256, ELF library of this machine). It returns the
// current version (Google's) and whether it was installed now.
func Update(ctx context.Context, client *http.Client, endpoint string, log Step) (string, bool, error) {
	cur := Installed()
	if cur == "" {
		return "", false, errors.New("protected video is not turned on")
	}
	rel, err := Query(ctx, client, endpoint)
	if err != nil {
		return "", false, err
	}
	if !Newer(rel.Version, cur) {
		return rel.Version, false, nil
	}
	log("Widevine %s replaces %s", rel.Version, cur)
	v, err := installRelease(ctx, client, rel, log)
	return v, err == nil, err
}

// installRelease downloads and installs a release named by the updater.
func installRelease(ctx context.Context, client *http.Client, rel *Release, log Step) (string, error) {
	log("Downloading Widevine %s (%d MB) from %s", rel.Version, (rel.Size+(1<<20)-1)>>20, hostOf(rel.URL))
	if err := os.MkdirAll(Dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(Dir, ".new-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	pkg := filepath.Join(tmp, "cdm.crx3")
	if err := Download(ctx, client, rel, pkg); err != nil {
		return "", err
	}
	log("Checked: size and SHA-256 match")
	cdm := filepath.Join(tmp, "WidevineCdm")
	ver, err := Extract(pkg, cdm, "amd64")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", err
	}
	if err := replace(cdm, Path()); err != nil {
		return "", err
	}
	linkChromium()
	log("Widevine %s installed", ver)
	return ver, nil
}

// replace moves the new CDM folder in place of the old one.
func replace(src, dst string) error {
	old := dst + ".old"
	_ = os.RemoveAll(old)
	if _, err := os.Lstat(dst); err == nil {
		if err := os.Rename(dst, old); err != nil {
			return err
		}
	}
	if err := os.Rename(src, dst); err != nil {
		_ = os.Rename(old, dst)
		return err
	}
	return os.RemoveAll(old)
}

// linkChromium points Debian's Chromium to the CDM (its bundled-CDM
// folder), when Chromium is installed and the folder is not someone
// else's.
func linkChromium() {
	if st, err := os.Stat(ChromiumDir); err != nil || !st.IsDir() {
		return
	}
	link := filepath.Join(ChromiumDir, "WidevineCdm")
	if fi, err := os.Lstat(link); err == nil {
		if fi.Mode()&os.ModeSymlink == 0 {
			return // a real folder: not ours
		}
		_ = os.Remove(link)
	}
	_ = os.Symlink(Path(), link)
}

// LinkRPi makes the CDM of Raspberry Pi's libwidevinecdm0 (installed by
// APT) the one given to the browser.
func LinkRPi() error {
	if _, err := os.Stat(filepath.Join(RPiDir, "manifest.json")); err != nil {
		return errors.New("libwidevinecdm0 did not install a Widevine library")
	}
	if err := os.MkdirAll(Dir, 0o755); err != nil {
		return err
	}
	_ = os.RemoveAll(Path())
	if err := os.Symlink(RPiDir, Path()); err != nil {
		return err
	}
	linkChromium()
	return nil
}

// Remove takes the CDM away (the APT package, if any, is removed by the
// caller).
func Remove() error {
	link := filepath.Join(ChromiumDir, "WidevineCdm")
	if fi, err := os.Lstat(link); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if t, _ := os.Readlink(link); t == Path() {
			_ = os.Remove(link)
		}
	}
	return os.RemoveAll(Path())
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Host
	}
	return ""
}

// Client is the HTTP client of the downloads.
func Client() *http.Client { return &http.Client{Timeout: 10 * time.Minute} }
