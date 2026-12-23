// Package flatpak brings apps from Flathub to the TV mode (0.19.1): GUI
// programs shown on the TV in place of the menu (Kodi, VLC, Moonlight,
// Steam Link, RetroArch, Spotify, a browser, Plex HTPC…), next to the web
// apps and the Android apps. Server apps stay Docker containers.
//
// Only the Flathub remote is used, system-wide, with its signing key
// shipped in StrataOS (flathub.gpg) and its fingerprint pinned here:
// Flatpak checks the GPG signature of everything it downloads from it,
// and StrataOS refuses to install or update anything while the remote is
// not set up that way (CheckRemote). In simple mode only the curated list
// (curated.json) can be installed; advanced mode can search all of
// Flathub (its AppStream data, appstream.go). The sandbox permissions of
// an app are said plainly (perms.go).
//
// This package only builds commands and reads files: the API runs them.
package flatpak

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
)

const (
	// Remote is the only remote StrataOS installs from.
	Remote = "flathub"
	// RemoteURL is Flathub's repository (https only).
	RemoteURL = "https://dl.flathub.org/repo/"
	// KeyFingerprint is the fingerprint of the Flathub Repo Signing Key
	// <flathub@flathub.org> (RSA 4096, 2017-06-16), the key of flathub.gpg.
	KeyFingerprint = "6E5C05D979C76DAF93C081354184DD4D907A7CAE"
)

// Key is Flathub's public signing key (binary OpenPGP).
//
//go:embed flathub.gpg
var Key []byte

// Paths read to check the remote (variables for the tests).
var (
	RepoDir = "/var/lib/flatpak/repo"
	// AppstreamDir holds the AppStream data of the remote, per architecture.
	AppstreamDir = "/var/lib/flatpak/appstream/" + Remote
)

var idRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*(\.[A-Za-z0-9_-]+){2,}$`)

// ValidID reports whether id is a Flatpak application id (reverse DNS,
// three parts at least: org.videolan.VLC). Nothing else ever reaches a
// command line.
func ValidID(id string) bool {
	return len(id) <= 255 && idRe.MatchString(id) && !strings.HasSuffix(id, ".Debug") &&
		!strings.HasSuffix(id, ".Locale") && !strings.HasSuffix(id, ".Sources")
}

// Arch is Flatpak's name of this NAS's architecture ("" when Flathub has
// nothing for it).
func Arch() string { return archOf(runtime.GOARCH) }

func archOf(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	}
	return ""
}

// ---- commands (run as root by the API) ----

// RemoteAddArgs adds Flathub system-wide with the shipped key (keyFile:
// Key written to a file).
func RemoteAddArgs(keyFile string) []string {
	return []string{"flatpak", "remote-add", "--system", "--if-not-exists", "--gpg-import=" + keyFile, Remote, RemoteURL}
}

// RemoteFixArgs puts the remote back the way StrataOS wants it, whatever
// was changed by hand: the Flathub address, signatures checked, the
// shipped key imported again (a renewed key comes with StrataOS updates).
func RemoteFixArgs(keyFile string) []string {
	return []string{"flatpak", "remote-modify", "--system", "--gpg-verify", "--enable", "--url=" + RemoteURL, "--gpg-import=" + keyFile, Remote}
}

// InstallArgs installs an app (and its runtime) from Flathub only.
func InstallArgs(id string) []string {
	return []string{"flatpak", "install", "--system", "--noninteractive", "-y", "--or-update", Remote, "app/" + id + "/" + Arch() + "/stable"}
}

// UpdateArgs updates one app, or all of them (id "").
func UpdateArgs(id string) []string {
	args := []string{"flatpak", "update", "--system", "--noninteractive", "-y"}
	if id != "" {
		args = append(args, id)
	}
	return args
}

// UninstallArgs removes an app; UnusedArgs then removes the runtimes no
// app uses any more.
func UninstallArgs(id string) []string {
	return []string{"flatpak", "uninstall", "--system", "--noninteractive", "-y", id}
}

// UnusedArgs removes the runtimes no app needs any more.
func UnusedArgs() []string {
	return []string{"flatpak", "uninstall", "--system", "--noninteractive", "-y", "--unused"}
}

// AppstreamArgs refreshes Flathub's AppStream data (the names, summaries
// and licenses searched in advanced mode).
func AppstreamArgs() []string {
	return []string{"flatpak", "update", "--system", "--noninteractive", "--appstream", Remote}
}

// ListArgs lists the installed apps (ParseList reads the answer).
func ListArgs() []string {
	return []string{"flatpak", "list", "--system", "--app", "--columns=application,name,version,origin,branch"}
}

// UpdatesArgs lists the installed apps Flathub has a newer version of.
func UpdatesArgs() []string {
	return []string{"flatpak", "remote-ls", "--system", "--updates", "--app", "--columns=application,version,origin"}
}

// RemoteMetadataArgs reads the permissions of an app on Flathub, before
// installing it; InfoMetadataArgs those of an installed app.
func RemoteMetadataArgs(id string) []string {
	return []string{"flatpak", "remote-info", "--system", "--show-metadata", Remote, "app/" + id + "/" + Arch() + "/stable"}
}

// InfoMetadataArgs reads the permissions of an installed app.
func InfoMetadataArgs(id string) []string {
	return []string{"flatpak", "info", "--system", "--show-metadata", id}
}

// Installed is an app installed system-wide.
type Installed struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Origin  string `json:"origin"`
}

// ParseList reads ListArgs' answer (tab-separated columns). Apps of
// another remote are kept with their origin: StrataOS shows them but
// never updates or launches them.
func ParseList(out string) []Installed {
	apps := []Installed{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 4 || !ValidID(f[0]) {
			continue
		}
		name := clean(f[1], 60)
		if name == "" {
			name = f[0]
		}
		apps = append(apps, Installed{ID: f[0], Name: name, Version: clean(f[2], 40), Origin: clean(f[3], 60)})
	}
	return apps
}

// Update is an app Flathub has a newer version of.
type Update struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// ParseUpdates reads UpdatesArgs' answer (Flathub's apps only).
func ParseUpdates(out string) []Update {
	ups := []Update{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 3 || !ValidID(f[0]) || f[2] != Remote {
			continue
		}
		ups = append(ups, Update{ID: f[0], Version: clean(f[1], 40)})
	}
	return ups
}

// clean removes control characters and bounds a text read from a command.
func clean(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > n {
		s = string(r[:n])
	}
	return s
}

// ---- the remote and its signature ----

// RemoteState says whether Flathub is set up so that every download is
// checked against its signing key.
type RemoteState struct {
	// Present: the remote exists.
	Present bool `json:"present"`
	// Verified: Flathub's address, GPG checks on, and the pinned key
	// imported. Nothing is installed or updated otherwise.
	Verified bool `json:"verified"`
	// Problem: why it is not verified ("missing", "url", "gpg",
	// "disabled", "key").
	Problem string `json:"problem"`
}

// CheckRemote reads the system repository's config and the keyring
// Flatpak keeps for the remote.
func CheckRemote() RemoteState {
	cfg, err := os.ReadFile(RepoDir + "/config")
	if err != nil {
		return RemoteState{Problem: "missing"}
	}
	keyring, _ := os.ReadFile(RepoDir + "/" + Remote + ".trustedkeys.gpg")
	return checkRemote(cfg, keyring)
}

func checkRemote(cfg, keyring []byte) RemoteState {
	sec := keyFile(cfg)["remote \""+Remote+"\""]
	if sec == nil {
		return RemoteState{Problem: "missing"}
	}
	st := RemoteState{Present: true}
	switch {
	case strings.TrimRight(sec["url"], "/") != strings.TrimRight(RemoteURL, "/"):
		st.Problem = "url"
	case sec["gpg-verify"] != "true":
		st.Problem = "gpg"
	case sec["disabled"] == "true":
		st.Problem = "disabled"
	case !hasKey(keyring, KeyFingerprint):
		st.Problem = "key"
	default:
		st.Verified = true
	}
	return st
}

// keyFile reads a GKeyFile ([group] then key=value lines).
func keyFile(b []byte) map[string]map[string]string {
	out := map[string]map[string]string{}
	var cur map[string]string
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || l[0] == '#' {
			continue
		}
		if l[0] == '[' && strings.HasSuffix(l, "]") {
			cur = map[string]string{}
			out[l[1:len(l)-1]] = cur
			continue
		}
		if k, v, ok := strings.Cut(l, "="); ok && cur != nil {
			cur[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

// hasKey reports whether a binary keyring holds a primary public key with
// this fingerprint (OpenPGP v4: SHA-1 of the key packet).
func hasKey(keyring []byte, fpr string) bool {
	for _, f := range Fingerprints(keyring) {
		if f == fpr {
			return true
		}
	}
	return false
}

// Fingerprints lists the v4 fingerprints of the primary public keys of a
// binary keyring (upper-case hex).
func Fingerprints(b []byte) []string {
	var out []string
	for len(b) > 0 {
		tag, body, rest, err := packet(b)
		if err != nil {
			break
		}
		b = rest
		if tag != 6 || len(body) < 1 || body[0] != 4 {
			continue
		}
		h := sha1.New()
		h.Write([]byte{0x99, byte(len(body) >> 8), byte(len(body))})
		h.Write(body)
		out = append(out, strings.ToUpper(hex.EncodeToString(h.Sum(nil))))
	}
	return out
}

// packet reads one OpenPGP packet (old or new format header).
func packet(b []byte) (tag int, body, rest []byte, err error) {
	if len(b) < 2 || b[0]&0x80 == 0 {
		return 0, nil, nil, errors.New("not an OpenPGP packet")
	}
	var n, hdr int
	if b[0]&0x40 != 0 { // new format
		tag = int(b[0] & 0x3f)
		switch l := int(b[1]); {
		case l < 192:
			n, hdr = l, 2
		case l < 224:
			if len(b) < 3 {
				return 0, nil, nil, errors.New("short packet")
			}
			n, hdr = (l-192)<<8+int(b[2])+192, 3
		case l == 255:
			if len(b) < 6 {
				return 0, nil, nil, errors.New("short packet")
			}
			n, hdr = int(b[2])<<24|int(b[3])<<16|int(b[4])<<8|int(b[5]), 6
		default:
			return 0, nil, nil, errors.New("partial packets are not supported")
		}
	} else { // old format
		tag = int(b[0]>>2) & 0x0f
		switch b[0] & 3 {
		case 0:
			n, hdr = int(b[1]), 2
		case 1:
			if len(b) < 3 {
				return 0, nil, nil, errors.New("short packet")
			}
			n, hdr = int(b[1])<<8|int(b[2]), 3
		case 2:
			if len(b) < 5 {
				return 0, nil, nil, errors.New("short packet")
			}
			n, hdr = int(b[1])<<24|int(b[2])<<16|int(b[3])<<8|int(b[4]), 5
		default:
			return 0, nil, nil, errors.New("indeterminate packet length")
		}
	}
	if n < 0 || hdr+n > len(b) {
		return 0, nil, nil, fmt.Errorf("packet of %d bytes past the end", n)
	}
	return tag, b[hdr : hdr+n], b[hdr+n:], nil
}

// refRe: a ref as "flatpak list" prints it (id/arch/branch, the kind
// sometimes first), never starting with a dash.
var refRe = regexp.MustCompile(`^((app|runtime)/)?[A-Za-z][A-Za-z0-9._-]*/[a-z0-9_]+/[A-Za-z0-9._-]+$`)

// ParseRefs reads "flatpak list --columns=ref,origin" and keeps Flathub's
// refs (apps and runtimes): what the automatic update touches.
func ParseRefs(out string) []string {
	refs := []string{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) >= 2 && f[1] == Remote && refRe.MatchString(f[0]) {
			refs = append(refs, f[0])
		}
	}
	return refs
}
