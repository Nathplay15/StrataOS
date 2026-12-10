package market

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"strataos/internal/docker"
)

// The addresses of 0.17.1: GitHub archives, ZimaOS store.json, CDN forms.
func TestParseLocation0171(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/IceWhaleTech/CasaOS-AppStore/archive/refs/heads/main.zip":              "zip",
		"https://chicohaager.github.io/zima-appstore/store.json":                                   "https",
		"https://play.cuse.eu.org/store.json":                                                      "https",
		"https://cdn.jsdelivr.net/gh/Lissy93/portainer-templates@main/templates.json":              "https",
		"https://github.com/bigbeartechworld/big-bear-casaos.git#master":                           "git",
		"https://github.com/IceWhaleTech/CasaOS-AppStore/tree/main":                                "git",
		"https://casaos-appstore.paodayag.dev/linuxserver.zip":                                     "zip",
		"https://github.com/mr-manuel/CasaOS-HomeAutomation-AppStore/archive/refs/tags/latest.zip": "zip",
	} {
		l, err := ParseLocation(in)
		if err != nil || l.Kind != want {
			t.Errorf("%s: %+v %v, want %s", in, l, err, want)
		}
	}
	for in, want := range map[string]string{
		"https://github.com/IceWhaleTech/CasaOS-AppStore/archive/refs/heads/main.zip":              "https://github.com/IceWhaleTech/CasaOS-AppStore.git#main",
		"https://github.com/mr-manuel/CasaOS-HomeAutomation-AppStore/archive/refs/tags/latest.zip": "https://github.com/mr-manuel/CasaOS-HomeAutomation-AppStore.git#latest",
		"https://github.com/justserdar/ZimaOS-AppStore/archive/refs/tags/latest-v0.0.8.zip":        "https://github.com/justserdar/ZimaOS-AppStore.git#latest-v0.0.8",
		"https://github.com/WisdomSky/CasaOS-Coolstore/archive/main.zip":                           "https://github.com/WisdomSky/CasaOS-Coolstore.git#main",
	} {
		l, ok := githubArchiveRepo(in)
		if !ok || l.String() != want {
			t.Errorf("%s: %q %v, want %q", in, l.String(), ok, want)
		}
	}
	for _, in := range []string{"https://casaos-appstore.paodayag.dev/coolstore.zip", "https://github.com/a/b/archive/refs/heads/--upload-pack.zip", "https://github.com/a/b/releases/x.zip"} {
		if _, ok := githubArchiveRepo(in); ok {
			t.Errorf("%s taken for a GitHub archive", in)
		}
	}
}

// The archive CasaOS itself downloads keeps the store deep in it.
func TestZipNestedStore(t *testing.T) {
	compose, _ := os.ReadFile("testdata/casaos-jellyfin.yml")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("build/sysroot/var/lib/casaos/appstore/default.new/recommend-list.json")
	_, _ = w.Write([]byte("[]"))
	w, _ = zw.Create("build/sysroot/var/lib/casaos/appstore/default.new/Apps/Jellyfin/docker-compose.yml")
	_, _ = w.Write(compose)
	// A deeper Apps folder (an example) does not win over the store's.
	w, _ = zw.Create("build/sysroot/var/lib/casaos/appstore/default.new/docs/example/Apps/X/docker-compose.yml")
	_, _ = w.Write(compose)
	_ = zw.Close()
	zr, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if root := storeRoot(zr); root != "build/sysroot/var/lib/casaos/appstore/default.new" {
		t.Fatalf("root = %q", root)
	}
	idx, err := zipCatalog(buf.Bytes(), "https://casaos.app/store/main.zip")
	if err != nil {
		t.Fatal(err)
	}
	cat, invalid, err := Parse(idx)
	if err != nil || len(invalid) != 0 || len(cat.Apps) != 1 || cat.Apps[0].ID != "jellyfin" || cat.Name != "main" || cat.Apps[0].Icon != "" {
		t.Fatalf("parse: %v %v %+v", err, invalid, cat)
	}
}

// A .zip archive is read from a temporary file (the official CasaOS store
// is about 250 MB): served over plain http on loopback here.
func TestFetchZipToFile(t *testing.T) {
	compose, _ := os.ReadFile("testdata/casaos-jellyfin.yml")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("store-main/Apps/Jellyfin/docker-compose.yml")
	_, _ = w.Write(compose)
	_ = zw.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(buf.Bytes()) }))
	defer srv.Close()
	old := archiveTmpDir
	archiveTmpDir = t.TempDir()
	defer func() { archiveTmpDir = old }()
	l, err := ParseLocation(srv.URL + "/store.zip")
	if err != nil || l.Kind != KindZip {
		t.Fatal(l, err)
	}
	f, err := Fetch(context.Background(), l)
	if err != nil {
		t.Fatal(err)
	}
	if cat, _, err := Parse(f.Index); err != nil || len(cat.Apps) != 1 {
		t.Fatalf("parse: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(archiveTmpDir, "*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// A ZimaOS store given by its store.json (as ZimaOS users copy it): the
// index is next to it; the folder works too.
func TestZimaStoreJSON(t *testing.T) {
	for _, store := range []string{"zima-lintuxer", "zima-play"} {
		srv := httptest.NewServer(http.FileServer(http.Dir("testdata/" + store)))
		for _, addr := range []string{srv.URL + "/store.json", srv.URL, srv.URL + "/"} {
			l, err := ParseLocation(addr)
			if err != nil {
				t.Fatal(addr, err)
			}
			f, err := Fetch(context.Background(), l)
			if err != nil {
				t.Fatalf("%s: %v", addr, err)
			}
			want, _ := os.ReadFile("testdata/" + store + "/index.json")
			if !bytes.Equal(f.Index, want) || f.Sig != nil {
				t.Fatalf("%s: index %.80q sig %q", addr, f.Index, f.Sig)
			}
		}
		srv.Close()
	}
	// The conversion, its compose files next to the index (base_url).
	for store, base := range map[string]string{"zima-lintuxer": "https://chicohaager.github.io/zima-appstore", "zima-play": "https://play.cuse.eu.org"} {
		b, _ := os.ReadFile("testdata/" + store + "/index.json")
		files := map[string]string{base + "/store.json": store + "/store.json"}
		_ = filepath.Walk("testdata/"+store+"/apps", func(p string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() {
				rel := strings.TrimPrefix(p, "testdata/"+store)
				files[base+rel] = store + rel
			}
			return nil
		})
		out, err := Convert(context.Background(), b, fakeFetch(t, files))
		if err != nil {
			t.Fatal(store, err)
		}
		cat, invalid, err := Parse(out)
		if err != nil || len(cat.Apps) == 0 {
			t.Fatalf("%s: %v %v", store, err, invalid)
		}
		if cat.Name != map[string]string{"zima-lintuxer": "Lintuxer Apps", "zima-play": "Play AppStore"}[store] {
			t.Errorf("%s: name %q", store, cat.Name)
		}
		t.Logf("%s: %d apps, %d left out %v", store, len(cat.Apps), len(invalid), invalid)
	}
	// A store.json without an index next to it.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/store.json" {
			_, _ = w.Write([]byte(`{"version":2,"name":"x"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	l, _ := ParseLocation(srv.URL + "/store.json")
	if _, err := Fetch(context.Background(), l); err == nil || !strings.Contains(err.Error(), "no index.json next to its store.json") {
		t.Fatalf("err = %v", err)
	}
}

// Lissy93's list: multi-line descriptions, a mode in the bind, a variable
// listed twice, stacks using variables the template forgot.
func TestLissy93Sample(t *testing.T) {
	b, _ := os.ReadFile("testdata/lissy93-sample.json")
	fetch := fakeFetch(t, map[string]string{
		"https://raw.githubusercontent.com/NotAFlightRisk/portainer-templates-extras/HEAD/apps/2fauth/compose.yml": "lissy93-stacks/NotAFlightRisk_portainer-templates-extras_apps_2fauth_compose.yml",
		"https://raw.githubusercontent.com/trahloff/Aldine/HEAD/docker-compose.yml":                                "lissy93-stacks/trahloff_Aldine_docker-compose.yml",
		"https://raw.githubusercontent.com/xneo1/portainer_templates/HEAD/Template/Stack/authentik.yml":            "lissy93-stacks/xneo1_portainer_templates_Template_Stack_authentik.yml",
	})
	out, err := Convert(context.Background(), b, fetch)
	if err != nil {
		t.Fatal(err)
	}
	// Deterministic: the same input gives the same bytes (the checksum the
	// administrator pins).
	for range 3 {
		again, err := Convert(context.Background(), b, fetch)
		if err != nil || !bytes.Equal(out, again) {
			t.Fatal("two conversions of the same list differ")
		}
	}
	cat, invalid, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, a := range cat.Apps {
		ids = append(ids, a.ID)
		if strings.Contains(a.Description, "\n") {
			t.Errorf("%s: multi-line description", a.ID)
		}
	}
	for _, want := range []string{"2fauth", "aldine", "audiosilo", "change-detection", "deluge-openvpn", "fail2ban", "gitea"} {
		if !slices.Contains(ids, want) {
			t.Errorf("%s left out: %v", want, invalid)
		}
	}
	// What would read files next to the compose file stays out, and says so.
	if !slices.ContainsFunc(invalid, func(x Invalid) bool { return x.ID == "authentik" && strings.Contains(x.Error, "env_file") }) {
		t.Errorf("authentik: %v", invalid)
	}
	if a := cat.Find("audiosilo"); a != nil && strings.Contains(a.Compose, ":ro:") {
		t.Errorf("audiosilo: %s", a.Compose)
	}
	t.Logf("%d apps, left out: %v", len(cat.Apps), invalid)
}

func TestNormalizeForeign(t *testing.T) {
	compose := `
services:
  web:
    image: nginx:1
    ports: ["8080:80", "53:53/UDP"]
    volumes: [" /etc/timezone:/etc/timezone:ro", "cache:/cache"]
    deploy: {replicas: 1}
    networks: [front]
  debug:
    image: busybox
    profiles: [debug]
networks:
  front:
    name: my-front
volumes:
  data:
    name: my-data
`
	a := casaosApp("Web", []byte(compose), "")
	if a == nil {
		t.Fatal("not converted")
	}
	for _, bad := range []string{"my-front", "my-data", "UDP", "replicas", "debug", "\" /etc"} {
		if strings.Contains(a.Compose, bad) {
			t.Errorf("%q kept:\n%s", bad, a.Compose)
		}
	}
	if err := a.Validate(); err != nil {
		t.Fatalf("validate: %v\n%s", err, a.Compose)
	}
	if !strings.Contains(a.Compose, "cache: null") {
		t.Errorf("named volume not declared:\n%s", a.Compose)
	}
	// The Docker socket and privileged mode are untouched: still for the
	// approvals.
	priv := "services:\n  x:\n    image: a\n    privileged: true\n    volumes: [/var/run/docker.sock:/var/run/docker.sock]\n"
	if b := casaosApp("X", []byte(priv), ""); b == nil || !strings.Contains(b.Compose, "privileged: true") || !strings.Contains(b.Compose, "docker.sock") {
		t.Fatalf("privileged app changed: %+v", b)
	}
}

func TestDeclareMissing(t *testing.T) {
	compose := "services:\n  x:\n    image: a\n    environment:\n      A: ${PUBLIC_URL:-http://nas:8080}\n      B: ${DB_PASSWORD}\n      C: $$NOT_A_VAR\n      D: ${HOSTNAME}\n      E: ${lower}\n      F: ${KEPT}\n"
	vars := declareMissing(compose, []docker.AppVar{{Key: "KEPT", Label: "k", Type: "text"}})
	got := map[string]docker.AppVar{}
	for _, v := range vars {
		got[v.Key] = v
	}
	if len(vars) != 3 || got["PUBLIC_URL"].Default != "http://nas:8080" || got["DB_PASSWORD"].Type != "password" || got["DB_PASSWORD"].Default != "" {
		t.Fatalf("vars = %+v", vars)
	}
}

func TestSummarize(t *testing.T) {
	g := Summarize([]Invalid{
		{ID: "a", Error: "Docker Swarm stacks are not supported (a NAS is a single Docker host)"},
		{ID: "b", Error: "compose: service b: build is not allowed in community apps"},
		{ID: "c", Error: "compose: service c: build is not allowed in community apps"},
		{ID: "d", Error: "compose: service d: deploy device reservations are not allowed (use devices)"},
		{ID: "e", Error: "something new"},
	})
	if len(g) != 4 || g[0].Count != 2 || !strings.Contains(g[0].Reason, "Built from source") || !slices.Equal(g[0].Apps, []string{"b", "c"}) {
		t.Fatalf("groups = %+v", g)
	}
	if len(Summarize(nil)) != 0 {
		t.Fatal("empty")
	}
}

// An old Portainer container template: protocols in capitals, a ":ro" bind,
// a variable listed twice, a description on several lines.
func TestPortainerOldContainer(t *testing.T) {
	in := `{"version":"2","templates":[{"type":1,"title":"Old","name":"old","description":"Line one.\nLine two.","image":"traefik/whoami:v1.10",
"ports":["8195:80/TCP","8194:53/UDP"],"volumes":[{"container":"/config","bind":"/opt/old/config:ro"}],
"env":[{"name":"TZ","label":"Time zone","default":"UTC"},{"name":"TZ","label":"Time zone","default":"UTC"}]}]}`
	out, err := Convert(context.Background(), []byte(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	cat, invalid, err := Parse(out)
	if err != nil || len(cat.Apps) != 1 || len(invalid) != 0 {
		t.Fatalf("%v %v", err, invalid)
	}
	a := cat.Apps[0]
	if !strings.Contains(a.Compose, "53/udp") || strings.Contains(a.Compose, "UDP") || !strings.Contains(a.Compose, "${WEB_PORT}:80") || a.Description != "Line one. Line two." {
		t.Fatalf("%q\n%s", a.Description, a.Compose)
	}
}
