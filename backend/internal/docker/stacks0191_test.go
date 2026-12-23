package docker

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCheckSyntax(t *testing.T) {
	// A key less indented than its siblings: the line of that key.
	if is := CheckSyntax("services:\n  web:\n    image: traefik/whoami\n   ports: [80]\n", ""); is == nil || is.Line != 4 {
		t.Fatalf("misindented key: %+v", is)
	}
	if l := misindentedLine("a:\n  b: |\n     x\n   y\n  c: 1\n"); l != 0 {
		t.Fatalf("block scalar taken for a misindented line: %d", l)
	}
	if is := CheckSyntax("services:\n  web:\n    image: nginx\n", "A=1\n# c\n\nexport B=2\n"); is != nil {
		t.Fatalf("valid file refused: %v", is)
	}
	is := CheckSyntax("services:\n  web:\n    image: nginx\n   ports: [1\n", "")
	if is == nil || is.File != "compose" || is.Line == 0 {
		t.Fatalf("yaml error without line: %+v", is)
	}
	is = CheckSyntax("services: {}\n", "A=1\nnot a line\n")
	if is == nil || is.File != "env" || is.Line != 2 {
		t.Fatalf("env error: %+v", is)
	}
	if is := CheckSyntax("- a\n- b\n", ""); is == nil || is.Line != 1 {
		t.Fatalf("list root accepted: %+v", is)
	}
}

func TestIssueLine(t *testing.T) {
	yml := "services:\n  web:\n    image: nginx\n    ports:\n      - 80:80\n      - bad\n  db:\n    imagee: postgres\n"
	cases := map[string]int{
		"services.web.ports.1 must be a string":                    6,
		"services.db Additional property imagee is not allowed":    8,
		`service "db" depends on undefined service "x": invalid`:   7,
		"yaml: line 3: mapping values are not allowed":             3,
		"something unrelated":                                      0,
		"services.web.environment.FOO must be a string":            2,
		"validating x: services.web.ports.0 invalid":               5,
		"services.db additional properties 'imagee' not allowed":   8,
		`service "web" refers to undefined network foo: invalid`:   2,
		"networks.missing is not declared":                         0,
		"services.unknown.image is invalid":                        1,
		"services.web.ports.9 out of range (index past the end)":   4,
		"invalid interpolation format for services.web.image.":     3,
		"services.web.deploy.resources must be a mapping (absent)": 2,
	}
	for msg, want := range cases {
		if got := IssueLine(yml, msg); got != want {
			t.Errorf("%q: line %d, want %d", msg, got, want)
		}
	}
}

func TestHistory(t *testing.T) {
	StacksDir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(StacksDir, "s"), 0o750); err != nil {
		t.Fatal(err)
	}
	recordHistory("s", []byte("v1"), []byte("E=1"))
	recordHistory("s", []byte("v1"), []byte("E=1")) // unchanged: not kept twice
	recordHistory("s", []byte("v2"), nil)
	h := History("s")
	if len(h) != 2 {
		t.Fatalf("history: %+v", h)
	}
	y, e, err := HistoryVersion("s", h[1].ID)
	if err != nil || y != "v1" || e != "E=1" {
		t.Fatalf("version: %q %q %v", y, e, err)
	}
	if _, _, err := HistoryVersion("s", "../x"); err == nil {
		t.Fatal("bad id accepted")
	}
	for i := 0; i < historyKeep+5; i++ {
		recordHistory("s", []byte{byte('a' + i%26), byte(i)}, nil)
	}
	if n := len(History("s")); n != historyKeep {
		t.Fatalf("kept %d versions", n)
	}
}

func TestMetaAndComposeArgs(t *testing.T) {
	StacksDir = t.TempDir()
	dir := filepath.Join(StacksDir, "app")
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, ".env"), []byte("A=1"), 0o600)
	args := strings.Join(composeArgs("app", filepath.Join(dir, "compose.yaml"), ReadMeta("app")), " ")
	if strings.Contains(args, "--env-file") || !strings.Contains(args, "--project-directory "+dir) {
		t.Fatalf("plain args: %s", args)
	}
	if err := UpdateMeta("app", func(m *StackMeta) error {
		m.ProjectDir, m.Profiles = "git/deploy", []string{"gpu"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(dir, metaFile)); st.Mode().Perm() != 0o600 {
		t.Fatalf("meta mode %v", st.Mode())
	}
	args = strings.Join(composeArgs("app", filepath.Join(dir, "compose.yaml"), ReadMeta("app")), " ")
	for _, want := range []string{"--project-directory " + dir + "/git/deploy", "--env-file " + dir + "/.env", "--profile gpu"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %s", want, args)
		}
	}
	// A relative project folder cannot leave the stack folder.
	if p := projectDir("app", StackMeta{ProjectDir: "../../etc"}); p != dir {
		t.Fatalf("escape: %s", p)
	}
	_ = UpdateMeta("app", func(m *StackMeta) error { *m = StackMeta{}; return nil })
	if _, err := os.Stat(filepath.Join(dir, metaFile)); !os.IsNotExist(err) {
		t.Fatal("empty meta kept")
	}
	if ValidProfiles([]string{"a", "a"}) == nil || ValidProfiles([]string{"-x"}) == nil || ValidProfiles([]string{"dev", "gpu.1"}) != nil {
		t.Fatal("profiles")
	}
}

func TestGitSource(t *testing.T) {
	ok := []StackSource{{URL: "https://github.com/a/b.git"}, {URL: "http://192.0.2.5/r.git", Branch: "release/1.0", Path: "deploy/compose.yaml"}}
	for _, s := range ok {
		if err := GitSource(&s); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	bad := []StackSource{{URL: "file:///etc"}, {URL: "ssh://git@x/y"}, {URL: "https://u:p@x/y"}, {URL: "https://x/y", Branch: "-x"},
		{URL: "https://x/y", Branch: "a..b"}, {URL: "https://x/y", Path: "../etc/passwd"}, {URL: "https://x/y", Path: "/etc/passwd"}, {URL: "ext::sh -c id"}}
	for _, s := range bad {
		if err := GitSource(&s); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}

func TestWebhookAllowed(t *testing.T) {
	sec := NewSecret()
	if len(sec) != 48 || NewSecret() == sec {
		t.Fatal("secret")
	}
	body := []byte(`{"ref":"main"}`)
	mac := hmac.New(sha256.New, []byte(sec))
	mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !WebhookAllowed(sec, sec, "", nil) || !WebhookAllowed(sec, "", sig, body) {
		t.Fatal("valid call refused")
	}
	if WebhookAllowed(sec, "nope", "", nil) || WebhookAllowed(sec, "", sig, []byte("other")) || WebhookAllowed("", "", "", nil) {
		t.Fatal("bad call accepted")
	}
}

func service(t *testing.T, yml, name string) map[string]any {
	t.Helper()
	var f map[string]any
	if err := yaml.Unmarshal([]byte(yml), &f); err != nil {
		t.Fatalf("%v\n%s", err, yml)
	}
	s, _ := f["services"].(map[string]any)[name].(map[string]any)
	if s == nil {
		t.Fatalf("no service %s in\n%s", name, yml)
	}
	return s
}

func TestConvertRun(t *testing.T) {
	cmd := `sudo docker run -d --name=jelly -p 8096:8096 -p 7359:7359/udp \
  -v /srv/strata/v1/apps/jf:/config -v media:/media:ro -e TZ="Europe/Paris" -e PUID=1000 \
  --device /dev/dri:/dev/dri --cap-add NET_ADMIN --restart always --network host -it \
  --health-cmd "curl -f http://localhost" --log-opt max-size=10m --mystery-flag \
  jellyfin/jellyfin:10.9 --ffmpeg /usr/bin/ffmpeg`
	yml, warnings, err := ConvertRun(cmd)
	if err != nil {
		t.Fatal(err)
	}
	s := service(t, yml, "jelly")
	if s["image"] != "jellyfin/jellyfin:10.9" || s["restart"] != "always" || s["network_mode"] != "host" || s["container_name"] != "jelly" {
		t.Errorf("service: %v", s)
	}
	if env := s["environment"].(map[string]any); env["TZ"] != "Europe/Paris" || env["PUID"] != "1000" {
		t.Errorf("env %v", env)
	}
	if len(s["ports"].([]any)) != 2 || len(s["volumes"].([]any)) != 2 || s["tty"] != true || s["stdin_open"] != true {
		t.Errorf("ports/volumes/tty: %v", s)
	}
	if cmd := s["command"].([]any); len(cmd) != 2 || cmd[0] != "--ffmpeg" {
		t.Errorf("command %v", cmd)
	}
	if !strings.Contains(yml, "media:\n        external: true") {
		t.Errorf("named volume not external:\n%s", yml)
	}
	if len(warnings) != 1 || warnings[0] != "--mystery-flag" {
		t.Errorf("warnings %v", warnings)
	}
	if _, _, err := ConvertRun("ls -la"); err == nil {
		t.Error("not a docker run accepted")
	}
	if _, _, err := ConvertRun("docker run -d --name x"); err == nil {
		t.Error("missing value accepted")
	}
	if _, _, err := ConvertRun(`docker run "nginx`); err == nil {
		t.Error("open quote accepted")
	}
	yml, _, err = ConvertRun("docker run --mount type=bind,source=/a,target=/b,readonly --gpus all nginx")
	if err != nil || !strings.Contains(yml, "/a:/b:ro") || !strings.Contains(yml, "nvidia") || !strings.Contains(yml, "restart: unless-stopped") {
		t.Errorf("mount/gpus: %v\n%s", err, yml)
	}
}

func TestContainerCompose(t *testing.T) {
	ctr := map[string]any{
		"Id":   "0123456789abcdef0123",
		"Name": "/My App",
		"Config": map[string]any{
			"Image": "nginx:1", "Hostname": "0123456789ab", "Env": []any{"PATH=/usr/bin", "A=1"},
			"Cmd": []any{"nginx", "-g", "daemon off;"}, "Labels": map[string]any{"com.docker.compose.x": "1", "mine": "yes", "maintainer": "img"},
		},
		"HostConfig": map[string]any{
			"PortBindings":  map[string]any{"80/tcp": []any{map[string]any{"HostIp": "", "HostPort": "8080"}}, "53/udp": []any{map[string]any{"HostIp": "127.0.0.1", "HostPort": "5353"}}},
			"RestartPolicy": map[string]any{"Name": "on-failure", "MaximumRetryCount": 3.0},
			"NetworkMode":   "mynet", "CapAdd": []any{"NET_ADMIN"}, "Memory": 512.0 * 1024 * 1024,
			"Devices":   []any{map[string]any{"PathOnHost": "/dev/dri", "PathInContainer": "/dev/dri"}},
			"LogConfig": map[string]any{"Type": "json-file", "Config": map[string]any{"max-size": "10m"}},
		},
		"Mounts": []any{
			map[string]any{"Type": "bind", "Source": "/srv/strata/v/x", "Destination": "/data", "RW": true},
			map[string]any{"Type": "volume", "Name": "cache", "Destination": "/cache", "RW": false},
			map[string]any{"Type": "volume", "Name": strings.Repeat("a", 64), "Destination": "/anon"},
		},
		"NetworkSettings": map[string]any{"Networks": map[string]any{"mynet": map[string]any{}}},
	}
	img := map[string]any{"Config": map[string]any{"Env": []any{"PATH=/usr/bin"}, "Cmd": []any{"nginx", "-g", "daemon off;"}, "Labels": map[string]any{"maintainer": "img"}}}
	yml, svc, warnings, err := ContainerCompose(ctr, img)
	if err != nil || svc != "my-app" {
		t.Fatal(err, svc)
	}
	s := service(t, yml, "my-app")
	if s["hostname"] != nil || s["command"] != nil || s["restart"] != "on-failure:3" || s["mem_limit"] != "512m" {
		t.Errorf("service: %v", s)
	}
	if l := s["labels"].(map[string]any); len(l) != 1 || l["mine"] != "yes" {
		t.Errorf("labels %v", l)
	}
	if env := s["environment"].(map[string]any); len(env) != 1 || env["A"] != "1" {
		t.Errorf("env %v", env)
	}
	ports := s["ports"].([]any)
	if len(ports) != 2 || ports[0] != "127.0.0.1:5353:53/udp" || ports[1] != "8080:80" {
		t.Errorf("ports %v", ports)
	}
	for _, want := range []string{"/srv/strata/v/x:/data", "cache:/cache:ro", "max-size: 10m", "mynet:\n        external: true", "cache:\n        external: true"} {
		if !strings.Contains(yml, want) {
			t.Errorf("missing %q in\n%s", want, yml)
		}
	}
	if len(warnings) != 1 {
		t.Errorf("warnings %v", warnings)
	}
	// The same container as a creation request (edit, duplicate).
	spec := SpecFromInspect(ctr, img)
	if spec.Network != "mynet" || spec.MemoryMB != 512 || spec.LogMaxSize != "10m" || len(spec.Volumes) != 3 || spec.Restart != "on-failure" || len(spec.Ports) != 2 {
		t.Errorf("spec %+v", spec)
	}
}

func TestCreateReqChecks(t *testing.T) {
	good := CreateReq{Image: "nginx", CapAdd: []string{"NET_ADMIN"}, User: "1000:1000", Hostname: "web.lan", DNS: []string{"192.0.2.1"},
		Timezone: "Europe/Paris", LogMaxSize: "10m", LogMaxFiles: 3, Devices: []string{"/dev/dri", "/dev/ttyUSB0:/dev/zigbee:rw"},
		Healthcheck: &HealthCheck{Test: "curl -f localhost", Interval: 30, Retries: 3}, Env: map[string]string{"TZ": "UTC", "A": "1"}}
	body, err := good.Body()
	if err != nil {
		t.Fatal(err)
	}
	env := body["Env"].([]any)
	if len(env) != 2 || env[1] != "TZ=Europe/Paris" {
		t.Errorf("env %v", env)
	}
	host := body["HostConfig"].(map[string]any)
	if host["LogConfig"].(map[string]any)["Config"].(map[string]any)["max-file"] != "3" || len(host["Devices"].([]any)) != 2 {
		t.Errorf("host %v", host)
	}
	if d := host["Devices"].([]any)[1].(map[string]any); d["PathInContainer"] != "/dev/zigbee" || d["CgroupPermissions"] != "rw" {
		t.Errorf("device %v", d)
	}
	if body["Healthcheck"].(map[string]any)["Interval"] != int64(30e9) {
		t.Errorf("health %v", body["Healthcheck"])
	}
	for _, bad := range []CreateReq{{}, {Image: "x", CapAdd: []string{"net admin"}}, {Image: "x", User: "a b"}, {Image: "x", DNS: []string{"dns.google"}},
		{Image: "x", Timezone: "../../etc"}, {Image: "x", LogMaxSize: "10"}, {Image: "x", Devices: []string{"/etc/shadow"}}, {Image: "x", Devices: []string{"/dev/../etc"}},
		{Image: "x", Hostname: "-bad"}, {Image: "x", Ports: []PortMap{{Container: 0}}}} {
		if err := bad.Check(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	// Editing keeps what the form does not show and drops the old networks
	// when the network changes.
	base := map[string]any{"StopSignal": "SIGINT", "Labels": map[string]any{"io.strataos.managed": "true", "old": "1"},
		"HostConfig":       map[string]any{"NetworkMode": "a", "Mounts": []any{"x"}, "ShmSize": 1.0},
		"NetworkingConfig": map[string]any{}}
	out, extra, err := EditBody(base, map[string]any{"b": map[string]any{}}, CreateReq{Image: "nginx:2", Network: "c", Labels: map[string]string{"new": "2"}})
	if err != nil {
		t.Fatal(err)
	}
	h := out["HostConfig"].(map[string]any)
	if out["StopSignal"] != "SIGINT" || h["ShmSize"] != 1.0 || h["Mounts"] != nil || out["NetworkingConfig"] != nil || len(extra) != 0 {
		t.Errorf("edit body %v %v", out, extra)
	}
	if l := out["Labels"].(map[string]any); l["old"] != nil || l["new"] != "2" || l["io.strataos.managed"] != "true" {
		t.Errorf("labels %v", l)
	}
}

func TestRegistry(t *testing.T) {
	DockerConfigDir = t.TempDir()
	for in, want := range map[string]string{"": "docker.io", "https://index.docker.io/v1/": "docker.io", "GHCR.io": "ghcr.io", "registry.example.com:5000/x": "registry.example.com:5000"} {
		if got, err := RegistryHost(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	if _, err := RegistryHost("bad host!"); err == nil {
		t.Error("bad host accepted")
	}
	if err := SetLogins([]RegistryLogin{{Server: "ghcr.io", Username: "me", Password: "tok"}, {Server: "docker.io", Username: "u", Password: "p"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(DockerConfigDir, "config.json"))
	if !strings.Contains(string(b), "https://index.docker.io/v1/") || !strings.Contains(string(b), "ghcr.io") {
		t.Errorf("config %s", b)
	}
	if st, _ := os.Stat(filepath.Join(DockerConfigDir, "config.json")); st.Mode().Perm() != 0o600 {
		t.Error("config readable by others")
	}
	if AuthHeader("ghcr.io/me/app:1") == "" || AuthHeader("nginx") == "" || AuthHeader("quay.io/x/y") != "" {
		t.Error("auth header")
	}
	if env := composeEnv(); len(env) != 1 {
		t.Errorf("env %v", env)
	}
	_ = SetLogins(nil)
	if _, err := os.Stat(filepath.Join(DockerConfigDir, "config.json")); !os.IsNotExist(err) || composeEnv() != nil {
		t.Error("config kept")
	}
}

func TestStackBackupHelpers(t *testing.T) {
	StacksDir = t.TempDir()
	root := t.TempDir()
	saved := systemPaths
	defer func() { systemPaths = saved }()
	systemPaths = []string{"/etc", "/var/run", "/proc"}
	app, media := filepath.Join(root, "apps/x"), filepath.Join(root, "Media")
	_ = os.MkdirAll(app, 0o755)
	_ = os.MkdirAll(filepath.Join(media, "movies"), 0o755)
	keep, skipped := copiedBinds("s", []string{app, filepath.Join(media, "movies"), "/etc", "/var/run/docker.sock", filepath.Join(StacksDir, "s/data")}, []string{media})
	if len(keep) != 1 || keep[0] != app || len(skipped) != 3 {
		t.Errorf("keep %v skipped %v", keep, skipped)
	}
	s := "A=/srv/x/app\nB=/srv/x/apps\nC=\"/srv/x/app\"\n - /srv/x/app:/c\n"
	got := replacePath(s, "/srv/x/app", "/srv/x/app-copy$1")
	want := "A=/srv/x/app-copy$1\nB=/srv/x/apps\nC=\"/srv/x/app-copy$1\"\n - /srv/x/app-copy$1:/c\n"
	if got != want {
		t.Errorf("replace:\n%s", got)
	}
	if _, err := ReadManifest(root); err == nil {
		t.Error("manifest without file")
	}
}

func TestParseServices(t *testing.T) {
	cfg := `{"services":{"web":{"image":"nginx","ports":[{"target":80,"published":"8080","protocol":"tcp"},{"target":81}]},"build":{"build":{"context":"."},"profiles":["dev"]}}}`
	svcs, prof, err := ParseServices(cfg)
	if err != nil || len(svcs) != 2 || svcs[0].Name != "build" || !svcs[0].Build || len(prof) != 1 || len(svcs[1].Ports) != 1 || svcs[1].Ports[0].Host != 8080 {
		t.Fatalf("%+v %v %v", svcs, prof, err)
	}
	if healthOf("Up 2 hours (healthy)") != "healthy" || healthOf("Up 1 second (health: starting)") != "starting" || healthOf("Exited (0)") != "" {
		t.Error("health")
	}
	if a := strings.Join(DeployArgs(DeployOptions{Pull: true, Recreate: true, Build: true}), " "); a != "up -d --remove-orphans --pull always --force-recreate --build" {
		t.Error(a)
	}
}
