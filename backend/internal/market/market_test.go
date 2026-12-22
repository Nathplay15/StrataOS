package market

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"strataos/internal/docker"
)

const stackDir = "/var/lib/strata/stacks/demo"

func analyze(t *testing.T, compose string, env map[string]string) (*Grants, error) {
	t.Helper()
	return Analyze(compose, env, stackDir, true)
}

func TestInterpolate(t *testing.T) {
	env := map[string]string{"A": "x", "E": ""}
	for in, want := range map[string]string{
		"plain": "plain", "${A}": "x", "$A/b": "x/b", "${E:-def}": "def", "${E-def}": "", "${A:+on}": "on", "${E:+on}": "",
		"$$A": "$A", "a$${A}": "a${A}",
	} {
		got, err := Interpolate(in, env)
		if err != nil || got != want {
			t.Errorf("Interpolate(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"${HOME}", "$HOME", "${HOME:-/root}", "${A:-${B}}", "${A", "a$", "$-", "${E:?required}"} {
		if _, err := Interpolate(bad, env); err == nil {
			t.Errorf("Interpolate(%q) should fail", bad)
		}
	}
}

func TestAnalyzeGrants(t *testing.T) {
	compose := `services:
  web:
    image: nginx:1.27
    restart: unless-stopped
    ports:
      - "${WEB_PORT}:80"
      - 127.0.0.1:5353:53/udp
      - target: 443
        published: "8443"
    volumes:
      - ${DATA_DIR}:/data
      - ./conf:/etc/nginx/conf.d:ro
      - cache:/cache
      - /etc/localtime:/etc/localtime:ro
    environment:
      - PASSWORD=${PASS}
  helper:
    image: alpine:3
    network_mode: host
    privileged: true
    pid: host
    cap_add: [NET_ADMIN]
    security_opt: ["apparmor:unconfined"]
    devices: ["/dev/ttyUSB0:/dev/ttyUSB0"]
    volumes:
      - type: bind
        source: /var/run/docker.sock
        target: /var/run/docker.sock
volumes:
  cache:
`
	g, err := analyze(t, compose, map[string]string{"WEB_PORT": "8080", "DATA_DIR": "/srv/strata/main/apps/demo", "PASS": "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Ports) != 3 || g.Ports[0].Published != "8080" || g.Ports[1].HostIP != "127.0.0.1" || g.Ports[1].Protocol != "udp" || g.Ports[2].Published != "8443" {
		t.Errorf("ports: %+v", g.Ports)
	}
	if len(g.Folders) != 2 || g.Folders[0].Source != "/srv/strata/main/apps/demo" || g.Folders[1].Source != stackDir+"/conf" || !g.Folders[1].ReadOnly {
		t.Errorf("folders: %+v", g.Folders)
	}
	hp := []string{}
	for _, m := range g.HostPaths {
		hp = append(hp, m.Source)
	}
	slices.Sort(hp)
	if strings.Join(hp, ",") != "/etc/localtime,/var/run/docker.sock" || !g.DockerSocket {
		t.Errorf("host paths: %v, docker socket %v", hp, g.DockerSocket)
	}
	if strings.Join(g.Privileged, ",") != "helper" || strings.Join(g.HostNetwork, ",") != "helper" || strings.Join(g.HostNamespaces, ",") != "helper: pid" ||
		strings.Join(g.Devices, ",") != "/dev/ttyUSB0" || strings.Join(g.Capabilities, ",") != "NET_ADMIN" || strings.Join(g.Volumes, ",") != "cache" ||
		strings.Join(g.Images, ",") != "alpine:3,nginx:1.27" {
		t.Errorf("grants: %+v", g)
	}

	req := g.Required()
	if err := (Approval{}).Covers(req); err == nil {
		t.Error("an empty approval covers risky grants")
	}
	partial := req
	partial.Privileged = false
	if err := partial.Covers(req); err == nil || !strings.Contains(err.Error(), "privileged") {
		t.Errorf("missing privileged approval: %v", err)
	}
	partial = req
	partial.HostPaths = []string{"/etc/localtime"}
	if err := partial.Covers(req); err == nil || !strings.Contains(err.Error(), "docker.sock") {
		t.Errorf("missing host path approval: %v", err)
	}
	if err := req.Covers(req); err != nil {
		t.Error(err)
	}
}

func TestAnalyzeSafeApp(t *testing.T) {
	g, err := analyze(t, "services:\n  w:\n    image: traefik/whoami\n    ports: [\"${P}:80\"]\n", map[string]string{"P": "8099"})
	if err != nil {
		t.Fatal(err)
	}
	if !g.Required().Empty() {
		t.Errorf("a plain app needs approvals: %+v", g.Required())
	}
}

func TestAnalyzeRefusals(t *testing.T) {
	env := map[string]string{"D": "/srv/strata/x"}
	for name, compose := range map[string]string{
		"build":              "services:\n  a:\n    build: .\n",
		"env_file":           "services:\n  a:\n    image: x\n    env_file: /etc/shadow\n",
		"extends":            "services:\n  a:\n    image: x\n    extends: {file: /etc/x.yml, service: b}\n",
		"include":            "include: [/etc/compose.yml]\nservices:\n  a:\n    image: x\n",
		"secrets":            "services:\n  a:\n    image: x\n    secrets: [s]\nsecrets:\n  s: {file: /etc/shadow}\n",
		"volumes_from":       "services:\n  a:\n    image: x\n    volumes_from: [other]\n",
		"no image":           "services:\n  a:\n    command: sh\n",
		"undeclared var":     "services:\n  a:\n    image: x\n    volumes: [\"${HOME}:/h\"]\n",
		"escape stack":       "services:\n  a:\n    image: x\n    volumes: [\"../../../../etc:/e\"]\n",
		"home":               "services:\n  a:\n    image: x\n    volumes: [\"~/.ssh:/s\"]\n",
		"external volume":    "services:\n  a:\n    image: x\n    volumes: [\"v:/v\"]\nvolumes:\n  v: {external: true}\n",
		"named other volume": "services:\n  a:\n    image: x\n    volumes: [\"v:/v\"]\nvolumes:\n  v: {name: portainer_data}\n",
		"bind in disguise":   "services:\n  a:\n    image: x\n    volumes: [\"v:/v\"]\nvolumes:\n  v: {driver_opts: {type: none, o: bind, device: /etc}}\n",
		"undeclared volume":  "services:\n  a:\n    image: x\n    volumes: [\"v:/v\"]\n",
		"macvlan":            "services:\n  a:\n    image: x\nnetworks:\n  n: {driver: macvlan}\n",
		"external network":   "services:\n  a:\n    image: x\nnetworks:\n  n: {external: true}\n",
		"container netns":    "services:\n  a:\n    image: x\n    network_mode: container:other\n",
		"pid container":      "services:\n  a:\n    image: x\n    pid: container:other\n",
		"bad device":         "services:\n  a:\n    image: x\n    devices: [\"/etc/shadow:/dev/x\"]\n",
		"rshared":            "services:\n  a:\n    image: x\n    volumes: [\"${D}:/d:rshared\"]\n",
		"runtime":            "services:\n  a:\n    image: x\n    runtime: nvidia\n",
		"cgroup_parent":      "services:\n  a:\n    image: x\n    cgroup_parent: /\n",
		"var in key":         "services:\n  a:\n    image: x\n    ${D}: 1\n",
		"syslog logging":     "services:\n  a:\n    image: x\n    logging: {driver: syslog, options: {syslog-address: \"udp://1.2.3.4\"}}\n",
		"project name":       "name: other\nservices:\n  a:\n    image: x\n",
	} {
		if _, err := analyze(t, compose, env); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := analyze(t, "services:\n  a:\n    image: x\n", map[string]string{"COMPOSE_FILE": "/etc/x"}); err == nil {
		t.Error("COMPOSE_FILE variable accepted")
	}
}

// TestAnalyzeComposeOutput reads the normalized output of docker compose
// config, as the second check does (with docker compose when it is here).
func TestAnalyzeComposeOutput(t *testing.T) {
	out := `{"name":"demo","networks":{"default":{"name":"demo_default","ipam":{}}},"services":{"web":{"command":null,"entrypoint":null,"image":"nginx",
"privileged":true,"network_mode":"host","devices":[{"source":"/dev/dri","target":"/dev/dri","permissions":"rwm"}],
"ports":[{"mode":"ingress","host_ip":"127.0.0.1","target":80,"published":"8080","protocol":"tcp"}],
"volumes":[{"type":"bind","source":"/srv/strata/main/a","target":"/a","read_only":true,"bind":{}},{"type":"bind","source":"/etc","target":"/e","bind":{}},
{"type":"volume","source":"data","target":"/d","volume":{}}]}},"volumes":{"data":{"name":"demo_data"}}}`
	g, err := Analyze(out, nil, stackDir, false)
	if err != nil {
		t.Fatal(err)
	}
	r := g.Required()
	if !r.Privileged || !r.HostNetwork || strings.Join(r.HostPaths, ",") != "/etc" || strings.Join(r.Devices, ",") != "/dev/dri" || len(g.Folders) != 1 || g.Ports[0].Published != "8080" {
		t.Errorf("grants of the compose output: %+v", g)
	}

	if _, err := exec.LookPath("docker"); err != nil || exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("docker compose not installed")
	}
	dir := t.TempDir()
	tmpl := "services:\n  a:\n    image: alpine\n    volumes:\n      - ${D}:/d\n      - ./x:/x\n      - /etc/hostname:/h:ro\n    ports: [\"${P}:80/udp\"]\n    cap_add: [SYS_ADMIN]\n"
	env := map[string]string{"D": "/srv/strata/main/d", "P": "9999"}
	g1, err := Analyze(tmpl, env, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(tmpl), 0o644)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("D=\"/srv/strata/main/d\"\nP=\"9999\"\n"), 0o644)
	b, err := exec.Command("docker", "compose", "-p", "demo", "--project-directory", dir, "-f", filepath.Join(dir, "compose.yaml"), "config", "--format", "json").Output()
	if err != nil {
		t.Fatal(err)
	}
	g2, err := Analyze(string(b), nil, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	j1, _ := json.Marshal(g1.Required())
	j2, _ := json.Marshal(g2.Required())
	if string(j1) != string(j2) || len(g1.Folders) != len(g2.Folders) || g2.Ports[0].Published != "9999" || g2.Ports[0].Protocol != "udp" {
		t.Errorf("the two checks differ:\n%s %+v\n%s %+v", j1, g1, j2, g2)
	}
}

func sampleCatalog() Catalog {
	return Catalog{Format: 1, Name: "Test catalog", Maintainer: "Tests", Apps: []App{
		{ID: "whoami", Name: "Who am I", Version: "1.0.0", Maintainer: "Tests", Category: "Tools", WebPort: "WEB_PORT",
			Vars:    []docker.AppVar{{Key: "WEB_PORT", Label: "Web port", Default: "8099", Type: "port"}},
			Compose: "services:\n  whoami:\n    image: traefik/whoami:v1.10\n    ports: [\"${WEB_PORT}:80\"]\n"},
		{ID: "bad", Name: "Bad", Version: "1", Maintainer: "x", Compose: "services:\n  a:\n    build: .\n"},
		{ID: "BAD id", Name: "Bad", Version: "1", Maintainer: "x", Compose: "services:\n  a:\n    image: x\n"},
		{ID: "pw", Name: "Password default", Version: "1", Maintainer: "x", Vars: []docker.AppVar{{Key: "P", Label: "P", Type: "password", Default: "12345678"}}, Compose: "services:\n  a:\n    image: x\n"},
		{ID: "from", Name: "Link", Version: "1", Maintainer: "x", Vars: []docker.AppVar{{Key: "P", Label: "P", Type: "text", From: "{x.Y}"}}, Compose: "services:\n  a:\n    image: x\n"},
		{ID: "whoami", Name: "Duplicate", Version: "1", Maintainer: "x", Compose: "services:\n  a:\n    image: x\n"},
	}}
}

func TestParse(t *testing.T) {
	b, _ := json.Marshal(sampleCatalog())
	c, invalid, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Apps) != 1 || c.Apps[0].ID != "whoami" || len(invalid) != 5 {
		t.Errorf("apps %d, invalid %+v", len(c.Apps), invalid)
	}
	for name, bad := range map[string]string{
		"format":  `{"format":2,"name":"x","apps":[]}`,
		"unknown": `{"format":1,"name":"x","apps":[],"script":"x"}`,
		"name":    `{"format":1,"name":"","apps":[]}`,
		"json":    `not json`,
	} {
		if _, _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestExampleCatalog(t *testing.T) {
	b, err := os.ReadFile("../../../packaging/catalog-example/catalog.json")
	if err != nil {
		t.Skip("no example catalog")
	}
	c, invalid, err := Parse(b)
	if err != nil || len(invalid) > 0 || len(c.Apps) == 0 {
		t.Fatalf("example catalog: %v %+v", err, invalid)
	}
	sig, err := os.ReadFile("../../../packaging/catalog-example/catalog.json.sig")
	if err != nil {
		t.Fatal("example catalog not signed")
	}
	pub, err := os.ReadFile("../../../packaging/catalog-example/public-key.txt")
	if err != nil {
		t.Fatal(err)
	}
	k, err := ParsePublicKey(string(pub))
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(k, b, sig); err != nil {
		t.Errorf("example catalog signature: %v (re-sign it after a change, see its README)", err)
	}
}

func TestParseLocation(t *testing.T) {
	for in, want := range map[string]Location{
		"https://example.org/catalog.json":           {Kind: KindHTTPS, URL: "https://example.org/catalog.json"},
		"https://github.com/me/apps.git":             {Kind: KindGit, URL: "https://github.com/me/apps.git"},
		"git+https://codeberg.org/me/apps#stable":    {Kind: KindGit, URL: "https://codeberg.org/me/apps", Ref: "stable"},
		"http://127.0.0.1:8879/catalog.json":         {Kind: KindHTTPS, URL: "http://127.0.0.1:8879/catalog.json"},
		" https://example.org/c.json?token=abc ":     {Kind: KindHTTPS, URL: "https://example.org/c.json?token=abc"},
		"https://github.com/me/apps.git#v1.2-branch": {Kind: KindGit, URL: "https://github.com/me/apps.git", Ref: "v1.2-branch"},
	} {
		got, err := ParseLocation(in)
		if err != nil || got != want {
			t.Errorf("ParseLocation(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"http://example.org/c.json", "ftp://x/c.json", "file:///etc/passwd", "git+file:///tmp/r", "https://u:p@x/c.json",
		"git+ssh://git@x/r", "https://x/r.git#--upload-pack=sh", "https://x/c.json#b", "javascript:alert(1)", "https://x/a b"} {
		if _, err := ParseLocation(bad); err == nil {
			t.Errorf("ParseLocation(%q) accepted", bad)
		}
	}
}

func TestSignature(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	index := []byte(`{"format":1}`)
	sig := ed25519.Sign(priv, index)
	k, err := ParsePublicKey(FormatPublicKey(pub))
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(k, index, sig); err != nil {
		t.Error(err)
	}
	if err := Verify(k, index, []byte(base64.StdEncoding.EncodeToString(sig)+"\n")); err != nil {
		t.Error("base64 signature:", err)
	}
	if Verify(k, []byte(`{"format":2}`), sig) == nil {
		t.Error("tampered index accepted")
	}
	if Verify(k, index, nil) == nil {
		t.Error("missing signature accepted")
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if Verify(other, index, sig) == nil {
		t.Error("signature of another key accepted")
	}
	if _, err := ParsePublicKey("ed25519:AAAA"); err == nil {
		t.Error("short key accepted")
	}
	pemKey := "-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEAGb9ECWmEzf6FQbrBZ9w7lshQhqowtrbLDFw4rXAxZuE=\n-----END PUBLIC KEY-----\n"
	if _, err := ParsePublicKey(pemKey); err != nil {
		t.Error("PEM key:", err)
	}
}

func TestFetchGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	allowFileURLs = true
	defer func() { allowFileURLs = false }()
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.MkdirAll(repo, 0o755)
	run("init", "-q", "-b", "main")
	b, _ := json.Marshal(sampleCatalog())
	os.WriteFile(filepath.Join(repo, "catalog.json"), b, 0o644)
	os.Symlink("/etc/passwd", filepath.Join(repo, "catalog.json.sig"))
	run("add", "-A")
	run("commit", "-q", "-m", "c")
	loc, err := ParseLocation("git+file://" + repo + "#main")
	if err != nil {
		t.Fatal(err)
	}
	f, err := Fetch(context.Background(), loc)
	if err != nil {
		t.Fatal(err)
	}
	if string(f.Index) != string(b) || len(f.Commit) != 40 {
		t.Errorf("fetched %d bytes, commit %q", len(f.Index), f.Commit)
	}
	// The symlink is checked out as a plain file holding its target: never followed.
	if strings.Contains(string(f.Sig), "root:") {
		t.Error("a symlink of the repository was followed")
	}
}

// A link created inside the app's folder at runtime (data -> /etc) must not be
// classified as an app folder: the mount is classified on the resolved target
// and lands in HostPaths, which needs an explicit approval.
func TestAnalyzeSymlinkMountIsHostPath(t *testing.T) {
	stack := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(stack, "data")); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(stack, "conf")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	compose := `services:
  app:
    image: demo/app:1
    volumes:
      - ./conf:/conf
      - ./data:/data
`
	g, err := Analyze(compose, nil, stack, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Folders) != 1 || g.Folders[0].Source != real {
		t.Errorf("folders: %+v, want only the real ./conf", g.Folders)
	}
	// The approval names the resolved destination, not the link.
	if len(g.HostPaths) != 1 || g.HostPaths[0].Source != outside {
		t.Errorf("hostPaths: %+v, want the resolved %s", g.HostPaths, outside)
	}
	// Inside resolves symlinks.
	if Inside(filepath.Join(stack, "data"), stack) {
		t.Error("link to outside reported inside")
	}
	if !Inside(real, stack) {
		t.Error("real subfolder refused")
	}
	if !Inside("/srv/strata/main/apps/demo", stack) {
		t.Error("allowed root refused")
	}
}

// The leaf does not exist yet under a symlinked parent: ./data/sub with
// data -> outside must still be a host path, not an app folder.
func TestAnalyzeSymlinkParentMissingLeafIsHostPath(t *testing.T) {
	stack := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(stack, "data")); err != nil {
		t.Fatal(err)
	}
	compose := "services:\n  app:\n    image: demo/app:1\n    volumes:\n      - ./data/sub:/data\n"
	g, err := Analyze(compose, nil, stack, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Folders) != 0 || len(g.HostPaths) != 1 {
		t.Errorf("folders=%+v hostPaths=%+v, want only a host path", g.Folders, g.HostPaths)
	}
	if Inside(filepath.Join(stack, "data", "sub"), stack) {
		t.Error("missing leaf under a link to outside reported inside")
	}
	if got := Resolve(filepath.Join(stack, "data", "sub"), stack); got != filepath.Join(outside, "sub") {
		t.Errorf("Resolve = %q, want %q", got, filepath.Join(outside, "sub"))
	}
	// A path outside the allowed roots is never followed on disk: it comes
	// back unchanged (and stays a host path), even through a symlink.
	link := filepath.Join(outside, "link")
	if err := os.Symlink(stack, link); err != nil {
		t.Fatal(err)
	}
	if got := Resolve(link, stack); got != link {
		t.Errorf("Resolve outside the roots = %q, want %q unchanged", got, link)
	}
	if Inside(link, stack) {
		t.Error("symlink outside the roots reported inside")
	}
	// A relative symlink escaping through .. resolves outside too.
	rel, err := filepath.Rel(stack, outside)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, filepath.Join(stack, "rel")); err != nil {
		t.Fatal(err)
	}
	if got := Resolve(filepath.Join(stack, "rel", "sub"), stack); got != filepath.Join(outside, "sub") {
		t.Errorf("Resolve relative link = %q, want %q", got, filepath.Join(outside, "sub"))
	}
	if Inside(filepath.Join(stack, "rel", "sub"), stack) {
		t.Error("relative link to outside reported inside")
	}
	// A missing leaf under a real folder stays inside.
	if err := os.MkdirAll(filepath.Join(stack, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !Inside(filepath.Join(stack, "real", "sub"), stack) {
		t.Error("missing leaf under a real folder refused")
	}
}

// A mount of the storage root, a whole volume, the stack folder itself or
// an ancestor of it is not a plain folder grant: it needs an explicit
// approval (HostPaths), read-only included. An app folder stays free.
func TestAnalyzeBroadMountsNeedApproval(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want bool // needs approval
	}{
		{"/srv/strata", true},
		{"/srv/strata:/mnt:ro", true},
		{"/srv/strata/main", true},         // a whole volume: ancestor of its shares
		{"/srv/strata/main:/mnt:ro", true}, // read-only still reads every share
		{"/srv/strata/apps", true},
		{stackDir, true},              // the stack itself: compose + .env
		{stackDir + ":/mnt:ro", true}, // read-only still reads the secrets
		{stackDir + "/compose.yaml", true},
		{stackDir + "/.env", true},
		{"/var/lib/strata/stacks", true}, // parent of the stack: every stack
		{"/var/lib/strata", true},
		{".", true}, // relative: the stack folder itself
		{"./data", false},
		{stackDir + "/data", false},
		{"/srv/strata/main/apps/demo", false},
		{"/srv/strata/main/Media", false}, // one share/folder of a volume
	} {
		spec := tc.src
		if !strings.Contains(spec, ":/mnt") {
			spec += ":/mnt"
		}
		compose := "services:\n  a:\n    image: x\n    volumes: [\"" + spec + "\"]\n"
		g, err := analyze(t, compose, nil)
		if err != nil {
			t.Errorf("%s: %v", tc.src, err)
			continue
		}
		needs := len(g.HostPaths) == 1 && len(g.Folders) == 0
		free := len(g.Folders) == 1 && len(g.HostPaths) == 0
		if tc.want && !needs {
			t.Errorf("%s: folders=%+v hostPaths=%+v, want an approval", tc.src, g.Folders, g.HostPaths)
		}
		if !tc.want && !free {
			t.Errorf("%s: folders=%+v hostPaths=%+v, want a plain folder", tc.src, g.Folders, g.HostPaths)
		}
		if tc.want && (Approval{}).Covers(g.Required()) == nil {
			t.Errorf("%s: an empty approval covers it", tc.src)
		}
	}
	// A symlink inside the stack folder pointing at the storage root is a
	// broad mount, and the approval names the resolved destination.
	stack := t.TempDir()
	if err := os.Symlink("/srv/strata", filepath.Join(stack, "all")); err != nil {
		t.Fatal(err)
	}
	g, err := Analyze("services:\n  a:\n    image: x\n    volumes: [\"./all:/mnt\"]\n", nil, stack, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.HostPaths) != 1 || g.HostPaths[0].Source != "/srv/strata" || len(g.Folders) != 0 {
		t.Errorf("symlink to the storage root: folders=%+v hostPaths=%+v", g.Folders, g.HostPaths)
	}
}

// group_add, container_name, labels, sysctls and ipam are approvals with
// their exact values, in the template reading and in the normalized
// compose reading alike (the two must agree, or every install of such an
// app would be refused after the compose check).
func TestAnalyzeDangerousKeys(t *testing.T) {
	compose := `services:
  web:
    image: nginx
    container_name: fixed-name
    group_add: [0, "1001"]
    labels:
      - traefik.enable=true
      - plain-label
    sysctls:
      net.core.somaxconn: 1024
    networks: [front]
networks:
  front:
    ipam:
      config:
        - subnet: 192.168.1.0/24
          gateway: 192.168.1.1
`
	g, err := analyze(t, compose, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := g.Required()
	if req.Empty() {
		t.Fatal("dangerous keys need no approval")
	}
	for name, got := range map[string][]string{
		"groups": req.Groups, "containerNames": req.ContainerNames, "labels": req.Labels,
		"sysctls": req.Sysctls, "ipam": req.IPAM,
	} {
		if len(got) == 0 {
			t.Errorf("%s empty in %+v", name, req)
		}
	}
	if !slices.Contains(req.Groups, "web: 0") || !slices.Contains(req.ContainerNames, "web: fixed-name") ||
		!slices.Contains(req.Labels, "web: traefik.enable=true") || !slices.Contains(req.Labels, "web: plain-label") ||
		!slices.Contains(req.Sysctls, "web: net.core.somaxconn=1024") ||
		!slices.Contains(req.IPAM, "front: subnet 192.168.1.0/24, gateway 192.168.1.1") {
		t.Errorf("required: %+v", req)
	}
	if err := (Approval{}).Covers(req); err == nil {
		t.Error("an empty approval covers the dangerous keys")
	}
	partial := req
	partial.Groups = nil
	if err := partial.Covers(req); err == nil || !strings.Contains(err.Error(), "group") {
		t.Errorf("missing group approval: %v", err)
	}
	if err := req.Covers(req); err != nil {
		t.Error(err)
	}

	// The normalized compose output of the same app (labels and sysctls as
	// mappings, group_add as strings, compose's own labels and the empty
	// default ipam added) requires exactly the same approval.
	out := `{"name":"demo","networks":{"default":{"name":"demo_default","ipam":{}},
"front":{"name":"demo_front","ipam":{"driver":"default","config":[{"subnet":"192.168.1.0/24","gateway":"192.168.1.1"}]}}},
"services":{"web":{"image":"nginx","container_name":"fixed-name","group_add":["0","1001"],
"labels":{"com.docker.compose.project":"demo","com.docker.compose.service":"web","traefik.enable":"true","plain-label":""},
"sysctls":{"net.core.somaxconn":"1024"}}}}`
	g2, err := Analyze(out, nil, stackDir, false)
	if err != nil {
		t.Fatal(err)
	}
	j1, _ := json.Marshal(req)
	j2, _ := json.Marshal(g2.Required())
	if string(j1) != string(j2) {
		t.Errorf("template and compose readings differ:\n%s\n%s", j1, j2)
	}

	// Claiming compose's own labels in a template is not waved through.
	g3, err := analyze(t, "services:\n  a:\n    image: x\n    labels: {com.docker.compose.project: other}\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(g3.Required().Labels) != 1 {
		t.Errorf("compose label spoofing not an approval: %+v", g3.Required())
	}
	// A bad container name is refused in a template.
	if _, err := analyze(t, "services:\n  a:\n    image: x\n    container_name: \"bad name!\"\n", nil); err == nil {
		t.Error("bad container_name accepted")
	}
}

// A writable ancestor bind mount plus a descendant bind mount lets the
// app swap the descendant for a symlink to / and get the host root at
// the next (possibly autonomous) start: refused. A read-only ancestor
// cannot plant the symlink and stays allowed.
func TestAnalyzeNestedBindMountsRefused(t *testing.T) {
	stack := "/srv/strata/apps/demo"
	nested := "services:\n  a:\n    image: x\n    volumes: [\"./data:/data\"]\n  b:\n    image: y\n    volumes: [\"./data/sub:/sub\"]\n"
	if _, err := Analyze(nested, nil, stack, true); err == nil {
		t.Error("nested writable bind mounts accepted")
	}
	ro := "services:\n  a:\n    image: x\n    volumes: [\"./data:/data:ro\"]\n  b:\n    image: y\n    volumes: [\"./data/sub:/sub\"]\n"
	if _, err := Analyze(ro, nil, stack, true); err != nil {
		t.Errorf("read-only ancestor refused: %v", err)
	}
}

// The license of an app: an SPDX identifier or "proprietary", one line.
func TestLicense(t *testing.T) {
	for lic, ok := range map[string]bool{"": true, "MIT": true, "AGPL-3.0-or-later": true, "Apache-2.0 OR MIT": true, "proprietary": true,
		"<b>x</b>": false, "GPL\n3": false, "-MIT": false, strings.Repeat("A", 70): false} {
		c := sampleCatalog()
		c.Apps = c.Apps[:1]
		c.Apps[0].License = lic
		b, _ := json.Marshal(c)
		got, invalid, err := Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		if ok != (len(invalid) == 0) {
			t.Errorf("license %q: invalid %+v", lic, invalid)
		}
		if ok && got.Apps[0].DockerApp().License != lic {
			t.Errorf("license %q lost", lic)
		}
	}
}
