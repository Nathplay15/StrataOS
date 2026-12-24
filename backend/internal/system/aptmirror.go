package system

// Backup APT source of StrataOS updates (0.22): a copy of the packages on
// Cloudsmith (.github/workflows/cloudsmith.yml), used only behind the
// signed repository of the package (StrataSources).
//
// Cloudsmith signs its indexes with its own key, not with the StrataOS
// archive key: the package carries that key (pinned by fingerprint when it
// is built, packaging/build-deb.sh) and the mirror's source alone trusts it
// (Signed-By). Without that key and mirror.conf in the package, no backup
// source is written.
//
// The pin keeps the primary repository in charge (checked with apt 3.0 of
// Debian 13 and two local repositories, see docs/DEVELOPMENT.md): a version
// the primary lists has priority 500 (apt gives a version the first
// specific pin that matches one of its sources), a version only the mirror
// lists 400. So when both work apt installs what the primary lists, and
// the update check and the staged rollout read the primary's versions; a
// version both list is one version for apt when the files are the same
// (same hash), and apt downloads it from the mirror when the primary
// cannot serve it; when the primary's lists are gone, the mirror's newer
// versions are installed. Nothing else may come from the mirror (-1).
//
// A mirror that serves another file under a version of the primary would
// give apt two versions with the same number: `apt-get install
// strataos=<version>` could then take the mirror's. The mirror's source
// file sorts after the primary's (apt lists the first one first), and
// DuplicateVersions lets StrataOS drop the mirror when that happens.

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"strataos/internal/release"
	"strataos/internal/sys"
)

// Files of the backup source (variables for the tests).
var (
	// MirrorConf is written by the package when it was built with a mirror:
	// URL=... and ORIGIN=... (the Origin field of its Release files).
	MirrorConf = "/usr/lib/strata/apt/mirror.conf"
	// MirrorKey is the mirror's public signing key (Cloudsmith's).
	MirrorKey = "/usr/share/keyrings/strataos-mirror.gpg"
	// MirrorSources and MirrorPref are written and removed by StrataOS.
	// "_" sorts after "." (strataos.sources, the primary): apt reads the
	// primary first.
	MirrorSources = "/etc/apt/sources.list.d/strataos_mirror.sources"
	MirrorPref    = "/etc/apt/preferences.d/strataos-mirror.pref"
)

const (
	// MirrorPriority is below the default 500 of the primary repository and
	// above the 100 of the installed version.
	MirrorPriority = 400
	// PrimaryOrigin is the Origin field of the primary repository
	// (packaging/make-repo.sh).
	PrimaryOrigin = "StrataOS"
	// MirrorSuite is the Cloudsmith distribution (debian/trixie): a fixed
	// name of the mirror, not the Debian release running (a release
	// upgrade leaves it as it is).
	MirrorSuite = "trixie"
	// MirrorStable and MirrorBeta are the components of the two channels.
	MirrorStable = "main"
	MirrorBeta   = release.Testing
)

var (
	mirrorURLRe    = regexp.MustCompile(`^https://(dl\.cloudsmith\.io)/public/([a-z0-9][a-z0-9_-]*)/([a-z0-9][a-z0-9_-]*)/deb/debian$`)
	mirrorOriginRe = regexp.MustCompile(`^cloudsmith/[a-z0-9][a-z0-9_-]*/[a-z0-9][a-z0-9_-]*$`)
)

// Mirror is the backup source the package describes.
type Mirror struct {
	URL    string `json:"url"`
	Origin string `json:"-"`
	Host   string `json:"-"`
}

// ParseMirrorConf reads mirror.conf (KEY=value lines, # comments).
func ParseMirrorConf(text string) (Mirror, error) {
	var m Mirror
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			return Mirror{}, fmt.Errorf("invalid line in %s", MirrorConf)
		}
		switch strings.TrimSpace(k) {
		case "URL":
			m.URL = strings.TrimSpace(v)
		case "ORIGIN":
			m.Origin = strings.TrimSpace(v)
		}
	}
	u := mirrorURLRe.FindStringSubmatch(m.URL)
	if u == nil {
		return Mirror{}, fmt.Errorf("invalid mirror URL in %s", MirrorConf)
	}
	m.Host = u[1]
	if m.Origin == "" {
		m.Origin = "cloudsmith/" + u[2] + "/" + u[3]
	}
	if !mirrorOriginRe.MatchString(m.Origin) {
		return Mirror{}, fmt.Errorf("invalid mirror origin in %s", MirrorConf)
	}
	return m, nil
}

// ReadMirror is the backup source of the installed package (ok false when
// it has none: no mirror.conf or no key).
func ReadMirror() (Mirror, bool) {
	b, err := os.ReadFile(MirrorConf)
	if err != nil {
		return Mirror{}, false
	}
	if st, err := os.Stat(MirrorKey); err != nil || st.Size() == 0 {
		return Mirror{}, false
	}
	m, err := ParseMirrorConf(string(b))
	if err != nil {
		return Mirror{}, false
	}
	return m, true
}

// MirrorSourcesFor is the mirror's deb822 source; the beta channel reads
// the pre-releases' component too.
func MirrorSourcesFor(m Mirror, beta bool) string {
	comps := MirrorStable
	if beta {
		comps += " " + MirrorBeta
	}
	return fmt.Sprintf(`# Backup source of StrataOS updates (Cloudsmith), used behind the main one.
# Written by StrataOS (Updates → Update channel, advanced settings): turn it
# off there. Signed by Cloudsmith's key, trusted for this source only.
Types: deb
URIs: %s
Suites: %s
Components: %s
Signed-By: %s
`, m.URL, MirrorSuite, comps, MirrorKey)
}

// MirrorPrefFor is the pin of the mirror: StrataOS below the primary
// repository, nothing else at all.
func MirrorPrefFor(m Mirror) string {
	return fmt.Sprintf(`# Backup source of StrataOS updates (Cloudsmith). Written by StrataOS.
# A StrataOS version of the main repository (Origin: %s) comes first, one
# only on the backup source after it; the first matching pin applies.
Package: strataos
Pin: release o=%s
Pin-Priority: 500

Package: strataos
Pin: origin "%s"
Pin-Priority: %d

# Nothing else is ever installed from the backup source.
Package: *
Pin: release o=%s
Pin-Priority: -1
`, PrimaryOrigin, PrimaryOrigin, m.Host, MirrorPriority, m.Origin)
}

// MirrorEnabled tells whether the backup source is in use.
func MirrorEnabled() bool {
	_, err := os.Stat(MirrorSources)
	return err == nil
}

// SyncMirror writes the backup source and its pin (pin first), or removes
// them when off or when the package has no mirror (source first). It
// follows the update channel of the sources files.
func SyncMirror(off bool) error {
	m, ok := ReadMirror()
	if off || !ok {
		for _, p := range []string{MirrorSources, MirrorPref} {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		return nil
	}
	if err := writeIfChanged(MirrorPref, MirrorPrefFor(m)); err != nil {
		return err
	}
	return writeIfChanged(MirrorSources, MirrorSourcesFor(m, Channel() == "beta"))
}

// refreshMirror follows a change of channel when the mirror is in use.
func refreshMirror() error {
	if !MirrorEnabled() {
		return nil
	}
	return SyncMirror(false)
}

func writeIfChanged(path, text string) error {
	if b, err := os.ReadFile(path); err == nil && string(b) == text {
		return nil
	}
	return sys.WriteFileAtomic(path, []byte(text), 0o644)
}

// AptUpdateDegraded reads the output of a failed `apt-get update`: when
// the only sources that failed are one of the two StrataOS sources (the
// primary repository or the mirror), the other one still serves StrataOS
// and the update may go on. It returns that failed URL.
func AptUpdateDegraded(out, primary, mirror string) (string, bool) {
	primary, mirror = strings.TrimRight(primary, "/"), strings.TrimRight(mirror, "/")
	if primary == "" || mirror == "" {
		return "", false
	}
	failed := ""
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		// Failures: "Err:N URL ...", "E: ..." and "W: Failed to fetch URL ...";
		// other warnings (key formats, unsupported architectures) do not count.
		if !strings.HasPrefix(l, "E:") && !strings.HasPrefix(l, "Err:") && !strings.HasPrefix(l, "W: Failed to fetch") {
			continue
		}
		var urls []string
		for _, f := range strings.Fields(l) {
			f = strings.Trim(f, "'\"(),")
			if strings.Contains(f, "://") {
				urls = append(urls, f)
			}
		}
		if len(urls) == 0 {
			// "E: Some index files failed to download...": the URL lines say which.
			if strings.HasPrefix(l, "E:") && !strings.Contains(l, "failed to download") {
				return "", false
			}
			continue
		}
		for _, u := range urls {
			var src string
			switch {
			case u == primary || strings.HasPrefix(u, primary+"/"):
				src = primary
			case u == mirror || strings.HasPrefix(u, mirror+"/"):
				src = mirror
			default:
				return "", false // another source failed too
			}
			if failed != "" && failed != src {
				return "", false // both StrataOS sources failed
			}
			failed = src
		}
	}
	return failed, failed != ""
}

// DuplicateVersions lists the versions `apt-cache policy` shows more than
// once in the version table: the same number with different files.
func DuplicateVersions(policy string) []string {
	seen := map[string]bool{}
	var dups []string
	in := false
	for _, l := range strings.Split(policy, "\n") {
		t := strings.TrimSpace(l)
		if t == "Version table:" {
			in = true
			continue
		}
		if !in || t == "" {
			continue
		}
		f := strings.Fields(strings.TrimPrefix(t, "***"))
		// A version line holds "<version> <priority>"; a source line starts
		// with the priority, then the URL or /var/lib/dpkg/status.
		if len(f) != 2 || strings.Contains(f[1], "/") || strings.Contains(f[0], "/") {
			continue
		}
		if seen[f[0]] && !slices.Contains(dups, f[0]) {
			dups = append(dups, f[0])
		}
		seen[f[0]] = true
	}
	return dups
}
