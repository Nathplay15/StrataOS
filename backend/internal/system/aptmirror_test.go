package system

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mirrorURL = "https://dl.cloudsmith.io/public/strataos/strataos/deb/debian"

func TestParseMirrorConf(t *testing.T) {
	m, err := ParseMirrorConf("# backup\nURL=" + mirrorURL + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if m.URL != mirrorURL || m.Origin != "cloudsmith/strataos/strataos" || m.Host != "dl.cloudsmith.io" {
		t.Fatalf("got %+v", m)
	}
	m, err = ParseMirrorConf("URL=" + mirrorURL + "\nORIGIN=cloudsmith/other/repo\n")
	if err != nil || m.Origin != "cloudsmith/other/repo" {
		t.Fatalf("explicit origin: %+v %v", m, err)
	}
	for _, bad := range []string{
		"",
		"URL=http://dl.cloudsmith.io/public/a/b/deb/debian",                                    // not HTTPS
		"URL=https://example.com/public/a/b/deb/debian",                                        // not Cloudsmith
		"URL=https://dl.cloudsmith.io/public/a/b/deb/debian\nX Y",                              // not KEY=value
		"URL=https://dl.cloudsmith.io/public/a/b/deb/debian extra",                             // two values
		"URL=https://dl.cloudsmith.io/public/a/b/deb/debian\nORIGIN=x\nSigned-By: /etc/passwd", // bad origin
		"URL=https://dl.cloudsmith.io/public/A/b/deb/debian\n",                                 // slugs are lower case
	} {
		if _, err := ParseMirrorConf(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestMirrorFiles(t *testing.T) {
	m, _ := ParseMirrorConf("URL=" + mirrorURL)
	src := MirrorSourcesFor(m, false)
	for _, want := range []string{"URIs: " + mirrorURL + "\n", "Suites: trixie\n", "Components: main\n", "Signed-By: /usr/share/keyrings/strataos-mirror.gpg\n"} {
		if !strings.Contains(src, want) {
			t.Errorf("stable sources lack %q:\n%s", want, src)
		}
	}
	if s := MirrorSourcesFor(m, true); !strings.Contains(s, "Components: main testing\n") {
		t.Errorf("beta sources:\n%s", s)
	}
	// The security-only updates never read it (no -security suite).
	if sec := SecuritySourcesFor(map[string]string{"/etc/apt/sources.list.d/strataos-mirror.sources": src}, "trixie"); strings.Contains(sec, "cloudsmith") {
		t.Errorf("mirror in the security sources:\n%s", sec)
	}
	pref := MirrorPrefFor(m)
	for _, want := range []string{
		"Package: strataos\nPin: release o=StrataOS\nPin-Priority: 500\n\nPackage: strataos\nPin: origin \"dl.cloudsmith.io\"\nPin-Priority: 400\n",
		"Package: *\nPin: release o=cloudsmith/strataos/strataos\nPin-Priority: -1\n",
	} {
		if !strings.Contains(pref, want) {
			t.Errorf("pin lacks %q:\n%s", want, pref)
		}
	}
	if MirrorPriority >= 500 || MirrorPriority <= 100 {
		t.Errorf("priority %d: must stay below the main repository and above the installed version", MirrorPriority)
	}
}

func mirrorTestFiles(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := []string{StrataSources, BetaSources, MirrorConf, MirrorKey, MirrorSources, MirrorPref}
	StrataSources, BetaSources = filepath.Join(dir, "strataos.sources"), filepath.Join(dir, "strataos-beta.sources")
	MirrorConf, MirrorKey = filepath.Join(dir, "mirror.conf"), filepath.Join(dir, "strataos-mirror.gpg")
	MirrorSources, MirrorPref = filepath.Join(dir, "strataos-mirror.sources"), filepath.Join(dir, "strataos-mirror.pref")
	t.Cleanup(func() {
		StrataSources, BetaSources, MirrorConf, MirrorKey, MirrorSources, MirrorPref = old[0], old[1], old[2], old[3], old[4], old[5]
	})
	if err := os.WriteFile(StrataSources, []byte(strataSources), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestSyncMirror(t *testing.T) {
	mirrorTestFiles(t)
	// A package built without a mirror: nothing is written.
	if err := SyncMirror(false); err != nil || exists(MirrorSources) || exists(MirrorPref) {
		t.Fatalf("no mirror in the package: %v", err)
	}
	// mirror.conf without the key: still nothing.
	_ = os.WriteFile(MirrorConf, []byte("URL="+mirrorURL+"\n"), 0o644)
	if err := SyncMirror(false); err != nil || exists(MirrorSources) {
		t.Fatalf("no key: %v", err)
	}
	_ = os.WriteFile(MirrorKey, []byte("key"), 0o644)
	if err := SyncMirror(false); err != nil {
		t.Fatal(err)
	}
	if !exists(MirrorSources) || !exists(MirrorPref) || !MirrorEnabled() {
		t.Fatal("mirror not written")
	}
	if fi, _ := os.Stat(MirrorSources); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	// The channel follows: beta adds the pre-releases' component, stable removes it.
	if err := SetChannel("beta"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(MirrorSources); !strings.Contains(string(b), "Components: main testing\n") {
		t.Errorf("beta:\n%s", b)
	}
	if err := SetChannel("stable"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(MirrorSources); !strings.Contains(string(b), "Components: main\n") {
		t.Errorf("stable:\n%s", b)
	}
	// Off: both files go; a channel change does not bring them back.
	if err := SyncMirror(true); err != nil || exists(MirrorSources) || exists(MirrorPref) {
		t.Fatalf("off: %v", err)
	}
	if err := SetChannel("beta"); err != nil || exists(MirrorSources) {
		t.Fatalf("channel change brought the mirror back: %v", err)
	}
	// A package without the mirror any more removes it.
	_ = SyncMirror(false)
	_ = os.Remove(MirrorKey)
	if err := SyncMirror(false); err != nil || exists(MirrorSources) || exists(MirrorPref) {
		t.Fatalf("key gone: %v", err)
	}
}

func TestAptUpdateDegraded(t *testing.T) {
	primary := "https://nathplay15.github.io/StrataOS/apt"
	debian := "Hit:1 http://deb.debian.org/debian trixie InRelease\n"
	cases := []struct {
		name, out, failed string
		ok                bool
	}{
		{"mirror down", debian + "Err:3 " + mirrorURL + " trixie InRelease\n  Could not resolve 'dl.cloudsmith.io'\n" +
			"W: Failed to fetch " + mirrorURL + "/dists/trixie/InRelease  Could not resolve 'dl.cloudsmith.io'\n" +
			"W: Some index files failed to download. They have been ignored, or old ones used instead.\n", mirrorURL, true},
		{"mirror key", debian + "W: GPG error: " + mirrorURL + " trixie InRelease: The following signatures couldn't be verified\n" +
			"E: The repository '" + mirrorURL + " trixie InRelease' is not signed.\n", mirrorURL, true},
		{"primary gone", debian + "Err:2 " + primary + " stable InRelease\n  404  Not Found [IP: 192.0.2.1 443]\n" +
			"E: The repository '" + primary + " stable Release' does not have a Release file.\n", primary, true},
		{"both", "Err:2 " + primary + " stable InRelease\nErr:3 " + mirrorURL + " trixie InRelease\nE: Some index files failed to download. They have been ignored, or old ones used instead.\n", "", false},
		{"debian too", "Err:1 http://deb.debian.org/debian trixie InRelease\nErr:3 " + mirrorURL + " trixie InRelease\n", "", false},
		{"primary 404 (apt 3.0)", "Err:3 " + primary + " stable Release\n  404  File not found [IP: 192.0.2.1 443]\nE: The repository '" + primary + " stable Release' no longer has a Release file.\nN: Updating from such a repository can't be done securely, and is therefore disabled by default.\n", primary, true},
		{"lock", "E: Could not get lock /var/lib/apt/lists/lock. It is held by process 1234 (apt-get)\n", "", false},
		{"nothing", "", "", false},
		{"other warning", "W: " + primary + "/dists/stable/InRelease: Key is stored in legacy trusted.gpg keyring\nErr:3 " + mirrorURL + " trixie InRelease\n", mirrorURL, true},
	}
	for _, c := range cases {
		failed, ok := AptUpdateDegraded(c.out, primary+"/", mirrorURL)
		if failed != c.failed || ok != c.ok {
			t.Errorf("%s: got %q %v, want %q %v", c.name, failed, ok, c.failed, c.ok)
		}
	}
	if _, ok := AptUpdateDegraded("Err:3 "+mirrorURL+" trixie InRelease\n", "", mirrorURL); ok {
		t.Error("no primary: must not pass")
	}
}

// The mirror's source file must sort after the primary's: apt lists the
// versions of the first file read first.
func TestMirrorSourcesSortsAfterPrimary(t *testing.T) {
	if !(filepath.Base(MirrorSources) > filepath.Base(StrataSources)) || !(filepath.Base(MirrorSources) > filepath.Base(BetaSources)) {
		t.Errorf("%s sorts before the primary's sources", MirrorSources)
	}
}

func TestDuplicateVersions(t *testing.T) {
	// apt 3.0 (Debian 13), a mirror serving another 1.1 than the primary.
	split := `strataos:
  Installed: 1.0
  Candidate: 1.1
  Version table:
     1.2 400
         -1 http://dl.cloudsmith.io/public/strataos/strataos/deb/debian trixie/main amd64 Packages
     1.1 500
        500 https://nathplay15.github.io/StrataOS/apt stable/main amd64 Packages
     1.1 400
         -1 http://dl.cloudsmith.io/public/strataos/strataos/deb/debian trixie/main amd64 Packages
 *** 1.0 500
        500 https://nathplay15.github.io/StrataOS/apt stable/main amd64 Packages
         -1 http://dl.cloudsmith.io/public/strataos/strataos/deb/debian trixie/main amd64 Packages
        100 /var/lib/dpkg/status
`
	if d := DuplicateVersions(split); len(d) != 1 || d[0] != "1.1" {
		t.Errorf("split: %v", d)
	}
	// The same files: one version with both sources.
	same := `strataos:
  Installed: 1.0
  Candidate: 1.1
  Version table:
     1.1 500
         -1 http://dl.cloudsmith.io/public/strataos/strataos/deb/debian trixie/main amd64 Packages
        500 https://nathplay15.github.io/StrataOS/apt stable/main amd64 Packages
 *** 1.0 500
        500 https://nathplay15.github.io/StrataOS/apt stable/main amd64 Packages
        100 /var/lib/dpkg/status
`
	if d := DuplicateVersions(same); len(d) != 0 {
		t.Errorf("same: %v", d)
	}
	if d := DuplicateVersions(""); len(d) != 0 {
		t.Errorf("empty: %v", d)
	}
}
