package system

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const strataSources = `# StrataOS updates
Types: deb
URIs: https://nathplay15.github.io/StrataOS/apt
Suites: stable
Components: main
Signed-By: /usr/share/keyrings/strataos-archive.gpg
`

func TestBetaSources(t *testing.T) {
	got, err := BetaSourcesFor(strataSources)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\nTypes: deb\n", "\nURIs: https://nathplay15.github.io/StrataOS/apt\n", "\nSuites: testing\n", "\nComponents: main\n", "\nSigned-By: /usr/share/keyrings/strataos-archive.gpg\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "stable\n") && strings.Contains(got, "Suites: stable") {
		t.Errorf("stable suite kept:\n%s", got)
	}
	for _, bad := range []string{
		"",
		"Types: deb-src\nURIs: https://x\nSuites: stable\nComponents: main\n",
		"Types: deb\nURIs: https://x\nSuites: stable\nComponents: main\nEnabled: no\n",
		"Types: deb\nURIs: https://x;rm\nSuites: stable\nComponents: main\n",
	} {
		if out, err := BetaSourcesFor(bad); err == nil {
			t.Errorf("accepted %q:\n%s", bad, out)
		}
	}
}

// Switching to beta and back: the beta file is written beside the package's
// own sources (same repository, same signing key, suite testing) and
// removed again; the package's file, a dpkg conffile, is never changed.
func TestSetChannelRoundTrip(t *testing.T) {
	dir := t.TempDir()
	oldMain, oldBeta := StrataSources, BetaSources
	StrataSources, BetaSources = filepath.Join(dir, "strataos.sources"), filepath.Join(dir, "strataos-beta.sources")
	defer func() { StrataSources, BetaSources = oldMain, oldBeta }()

	if err := SetChannel("beta"); err == nil || !strings.Contains(err.Error(), "no StrataOS update repository") {
		t.Fatalf("beta without the package's sources: %v", err)
	}
	if err := os.WriteFile(StrataSources, []byte(strataSources), 0o644); err != nil {
		t.Fatal(err)
	}
	if Channel() != "stable" {
		t.Fatalf("channel %q at first", Channel())
	}
	if err := SetChannel("beta"); err != nil {
		t.Fatal(err)
	}
	if Channel() != "beta" {
		t.Fatalf("channel %q after beta", Channel())
	}
	b, err := os.ReadFile(BetaSources)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Suites: testing\n", "Signed-By: /usr/share/keyrings/strataos-archive.gpg\n", "URIs: https://nathplay15.github.io/StrataOS/apt\n"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("beta sources lack %q:\n%s", want, b)
		}
	}
	if fi, _ := os.Stat(BetaSources); fi.Mode().Perm() != 0o644 {
		t.Errorf("beta sources mode %v (apt reads them as _apt)", fi.Mode().Perm())
	}
	// Choosing beta again rewrites the same file.
	if err := SetChannel("beta"); err != nil {
		t.Fatal(err)
	}
	if err := SetChannel("stable"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(BetaSources); !os.IsNotExist(err) {
		t.Errorf("beta sources still there: %v", err)
	}
	if Channel() != "stable" {
		t.Fatalf("channel %q after stable", Channel())
	}
	// Stable twice is fine; the package's sources are untouched.
	if err := SetChannel("stable"); err != nil {
		t.Fatal(err)
	}
	if m, _ := os.ReadFile(StrataSources); string(m) != strataSources {
		t.Errorf("package sources changed:\n%s", m)
	}
	if err := SetChannel("nightly"); err == nil {
		t.Error("unknown channel accepted")
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(matches) != 1 {
		t.Errorf("files left: %v", matches)
	}
}

func TestSecuritySources(t *testing.T) {
	files := map[string]string{
		"/etc/apt/sources.list": `# main archive
deb http://deb.debian.org/debian/ trixie main non-free-firmware
deb-src http://deb.debian.org/debian/ trixie main
deb [arch=amd64 signed-by=/usr/share/keyrings/debian-archive-keyring.gpg] http://security.debian.org/debian-security trixie-security main non-free-firmware
deb http://deb.debian.org/debian/ trixie-updates main
`,
		"/etc/apt/sources.list.d/debian.sources": `Types: deb deb-src
URIs: http://deb.debian.org/debian
Suites: trixie trixie-updates
Components: main

Types: deb
URIs: http://mirror.example/debian-security
Suites: trixie-security
Components: main contrib
Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg
`,
		"/etc/apt/sources.list.d/strataos.sources": strataSources,
		"/etc/apt/sources.list.d/docker.list":      "deb [signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian trixie stable\n",
	}
	got := SecuritySourcesFor(files, "trixie")
	if strings.Count(got, "Types: deb\n") != 2 {
		t.Fatalf("want 2 security entries:\n%s", got)
	}
	for _, want := range []string{
		"URIs: http://security.debian.org/debian-security\nSuites: trixie-security\nComponents: main non-free-firmware\nSigned-By: /usr/share/keyrings/debian-archive-keyring.gpg\nArchitectures: amd64\n",
		"URIs: http://mirror.example/debian-security\nSuites: trixie-security\nComponents: main contrib\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, bad := range []string{"Suites: trixie\n", "trixie-updates", "strataos", "docker", "stable"} {
		if strings.Contains(got, bad) {
			t.Errorf("non-security source %q kept:\n%s", bad, got)
		}
	}

	// No security entry: Debian's security archive for the release.
	got = SecuritySourcesFor(map[string]string{"/etc/apt/sources.list": "deb http://deb.debian.org/debian trixie main\n"}, "trixie")
	if !strings.Contains(got, "URIs: http://security.debian.org/debian-security\nSuites: trixie-security\n") {
		t.Errorf("fallback:\n%s", got)
	}
}

func TestMadisonVersions(t *testing.T) {
	out := `  strataos | 0.8.0~beta.1 | https://nathplay15.github.io/StrataOS/apt testing/main amd64 Packages
  strataos |      0.7.1 | https://nathplay15.github.io/StrataOS/apt stable/main amd64 Packages
  strataos |      0.7.1 | https://nathplay15.github.io/StrataOS/apt testing/main amd64 Packages
  strataos |      0.7.0 | https://nathplay15.github.io/StrataOS/apt stable/main amd64 Packages
  strataos |     0.10.0 | file:/var/tmp/repo stable/main all Packages
`
	if got := Newest(MadisonVersions(out, "stable")); got != "0.10.0" {
		t.Errorf("stable: %s", got)
	}
	if got := Newest(MadisonVersions(out, "testing")); got != "0.8.0~beta.1" {
		t.Errorf("testing: %s", got)
	}
	if got := Newest(MadisonVersions("", "stable")); got != "" {
		t.Errorf("empty: %s", got)
	}
}

func TestCodenameAndSuites(t *testing.T) {
	if got := codenameOf("PRETTY_NAME=\"Debian GNU/Linux forky/sid\"\nVERSION_CODENAME=forky\n"); got != "forky" {
		t.Fatalf("codename %q", got)
	}
	if got := codenameOf("VERSION_CODENAME=\"tri xie;\"\n"); got != "" {
		t.Fatalf("invalid codename accepted: %q", got)
	}
	if got := SuiteCandidates("forky", "trixie"); strings.Join(got, ",") != "forky,trixie" {
		t.Fatalf("candidates %v", got)
	}
	if got := SuiteCandidates("trixie", "trixie"); strings.Join(got, ",") != "trixie" {
		t.Fatalf("candidates %v", got)
	}
	if got := SuiteCandidates("", "trixie"); strings.Join(got, ",") != "trixie" {
		t.Fatalf("candidates %v", got)
	}
	src := "Types: deb\nURIs: https://archive.raspberrypi.com/debian\nSuites: trixie\nComponents: main\n"
	if SourcesSuite(src) != "trixie" {
		t.Fatal("suite not read")
	}
	if got := WithSuite(src, "forky"); !strings.Contains(got, "\nSuites: forky\nComponents: main\n") || SourcesSuite(got) != "forky" {
		t.Fatalf("suite not set: %q", got)
	}
}
