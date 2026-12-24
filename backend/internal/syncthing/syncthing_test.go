package syncthing

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"strataos/internal/mediasrv"
)

func TestSandboxDropIn(t *testing.T) {
	got, err := SandboxDropIn([]Bind{
		{Share: "Photos", Src: "/srv/strata/tank/Photos", Dst: "/srv/strata/tank/Photos", RW: true},
		{Share: "Mes documents", Src: "/srv/strata/tank/Mes documents", Dst: "/srv/strata/tank/Mes documents"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ExecStart=\nExecStart=/usr/bin/syncthing serve --no-browser --no-restart --home=/var/lib/syncthing --gui-address=127.0.0.1:8384\n",
		"CapabilityBoundingSet=\nCapabilityBoundingSet=CAP_DAC_READ_SEARCH CAP_DAC_OVERRIDE\n",
		"ProtectSystem=strict\n", "ProtectHome=yes\n", "UMask=0002\n",
		"InaccessiblePaths=-/var/lib/strata -/etc/strata -/etc/shadow -/etc/gshadow -/root\n",
		"ReadWritePaths=/var/lib/syncthing\n", "TemporaryFileSystem=/srv/strata:ro\n",
		"BindPaths=/srv/strata/tank/Photos:/srv/strata/tank/Photos\n",
		"BindReadOnlyPaths=\"/srv/strata/tank/Mes documents:/srv/strata/tank/Mes documents\"\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	// Sorted by path: Mes documents before Photos.
	if strings.Index(got, "Mes documents") > strings.Index(got, "Photos:") {
		t.Error("binds not sorted")
	}
	ro, _ := SandboxDropIn([]Bind{{Share: "A", Src: "/srv/strata/v/A", Dst: "/srv/strata/v/A"}})
	if strings.Contains(ro, "CAP_DAC_OVERRIDE") || !strings.Contains(ro, "AmbientCapabilities=CAP_DAC_READ_SEARCH\n") {
		t.Errorf("read-only: %s", ro)
	}
	for _, bad := range []Bind{{Src: "/etc/x", Dst: "/etc/x"}, {Src: "/srv/a:b", Dst: "/srv/a:b"}, {Src: "rel", Dst: "rel"}} {
		if _, err := SandboxDropIn([]Bind{bad}); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestPlanFolders(t *testing.T) {
	binds := []Bind{
		{Share: "Photos", Src: "/srv/strata/t/Photos", Dst: "/srv/strata/t/Photos", RW: true},
		{Share: "Docs", Src: "/srv/strata/t/Docs", Dst: "/srv/strata/t/Docs"},
		{Share: "Music", Src: "/srv/strata/t/Music", Dst: "/srv/strata/t/Music", RW: true},
		{Src: "/srv/strata/apps/syncthing/data", Dst: "/srv/strata/apps/syncthing/data", RW: true}, // a moved container's
	}
	ids := map[string]string{"/srv/strata/t/Photos": "aaaaa-bbbbb", "/srv/strata/t/Old": "zzzzz-zzzzz"}
	existing := []Folder{{ID: "aaaaa-bbbbb", Path: "/srv/strata/t/Photos"}, {ID: "music", Path: "/srv/strata/t/Music"}, {ID: "zzzzz-zzzzz", Path: "/srv/strata/t/Old"}}
	w := PlanFolders(binds, ids, existing)
	if len(w) != 3 {
		t.Fatalf("%+v", w)
	}
	if w[0] != (Want{"aaaaa-bbbbb", "Photos", "/srv/strata/t/Photos", SendReceive}) {
		t.Errorf("%+v", w[0])
	}
	if w[1].Type != SendOnly || !regexp.MustCompile(`^[a-z2-9]{5}-[a-z2-9]{5}$`).MatchString(w[1].ID) {
		t.Errorf("%+v", w[1])
	}
	if w[2].ID != "music" { // made by hand in Syncthing: kept
		t.Errorf("%+v", w[2])
	}
	if got := Stale(binds, ids, existing); !slices.Equal(got, []string{"zzzzz-zzzzz"}) {
		t.Errorf("stale %v", got)
	}
	if NewFolderID() == NewFolderID() {
		t.Error("ids repeat")
	}
	if !DefaultFolder(Folder{ID: "default", Path: "/var/lib/syncthing/Sync"}) || DefaultFolder(Folder{ID: "default", Path: "/srv/strata/t/Photos"}) ||
		DefaultFolder(Folder{ID: "default", Path: "~/Sync", Devices: []FolderDevice{{"A"}, {"B"}}}) {
		t.Error("default folder")
	}
}

const containerConf = `<configuration version="51">
    <folder id="photos-x" label="Photos" path="/data1/Photos" type="sendreceive">
        <device id="AAA"></device>
    </folder>
    <folder id="docs" label="Docs &amp; co" path="/shares/Docs" type="sendonly"></folder>
    <folder id="inside" label="Lost" path="/var/inside" type="sendreceive"></folder>
    <folder id="home" label="Home" path="~/Sync" type="sendreceive"></folder>
    <device id="AAA" name="Phone"></device>
    <gui enabled="true" tls="false">
        <address>0.0.0.0:8384</address>
        <apikey>key123</apikey>
    </gui>
    <defaults>
        <folder id="" label="" path="~" type="sendreceive"></folder>
    </defaults>
</configuration>`

func TestMigration(t *testing.T) {
	conf, err := ParseConfig([]byte(containerConf))
	if err != nil {
		t.Fatal(err)
	}
	if len(conf.Folders) != 4 || conf.GUI.APIKey != "key123" || len(conf.Devices) != 1 || conf.Folders[1].Label != "Docs & co" {
		t.Fatalf("%+v", conf)
	}
	mounts := []Mount{
		{Source: "/srv/strata/apps/syncthing", Destination: "/config", RW: true},
		{Source: "/srv/strata/apps/syncthing/data", Destination: "/data1", RW: true},
		{Source: "/srv/strata/tank/Docs", Destination: "/shares/Docs"},
	}
	have := map[string]bool{"/srv/strata/apps/syncthing/config.xml": true, "/srv/strata/apps/syncthing/cert.pem": true, "/srv/strata/apps/syncthing/key.pem": true, "/srv/strata/apps/syncthing/index-v2": true}
	exists := func(p string) bool { return have[p] }
	home := FindHome(mounts, exists)
	if home != "/srv/strata/apps/syncthing" {
		t.Fatal(home)
	}
	shares := []mediasrv.Share{{Name: "Docs", Path: "/srv/strata/tank/Docs"}}
	m, ok := PlanMigration(mounts, conf, home, shares, exists)
	if !ok {
		t.Fatal("not ok")
	}
	var copies []string
	for _, c := range m.Copies {
		copies = append(copies, c.From+">"+c.To)
	}
	if !slices.Equal(copies, []string{"/srv/strata/apps/syncthing/config.xml>/var/lib/syncthing/config.xml", "/srv/strata/apps/syncthing/cert.pem>/var/lib/syncthing/cert.pem", "/srv/strata/apps/syncthing/key.pem>/var/lib/syncthing/key.pem", "/srv/strata/apps/syncthing/index-v2>/var/lib/syncthing/index-v2"}) {
		t.Errorf("%v", copies)
	}
	if m.Paths["/data1/Photos"] != "/srv/strata/apps/syncthing/data/Photos" || m.Paths["/shares/Docs"] != "/srv/strata/tank/Docs" || len(m.Paths) != 2 {
		t.Errorf("%v", m.Paths)
	}
	want := []Bind{
		{Src: "/srv/strata/apps/syncthing/data/Photos", Dst: "/srv/strata/apps/syncthing/data/Photos", RW: true},
		{Share: "Docs", Src: "/srv/strata/tank/Docs", Dst: "/srv/strata/tank/Docs"},
	}
	if !slices.Equal(m.Binds, want) {
		t.Errorf("%+v", m.Binds)
	}
	if m.IDs["/srv/strata/tank/Docs"] != "docs" || len(m.Lost) != 2 {
		t.Errorf("%v %v", m.IDs, m.Lost)
	}
	out := string(RewritePaths([]byte(containerConf), m.Paths))
	for _, w := range []string{`path="/srv/strata/apps/syncthing/data/Photos" type`, `path="/srv/strata/tank/Docs"`, `path="/var/inside"`, `path="~/Sync"`, `<folder id="" label="" path="~"`, "<apikey>key123</apikey>"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %s in %s", w, out)
		}
	}
	if _, ok := PlanMigration(mounts, conf, "", shares, exists); ok {
		t.Error("no home: ok")
	}
	// Official image: home in /var/syncthing/config.
	off := []Mount{{Source: "/srv/strata/apps/st", Destination: "/var/syncthing", RW: true}}
	if h := FindHome(off, func(p string) bool { return p == "/srv/strata/apps/st/config/config.xml" }); h != "/srv/strata/apps/st/config" {
		t.Error(h)
	}
	// A path with a quote and an ampersand survives.
	if got := string(RewritePaths([]byte(`<folder id="a" path="/x"></folder>`), map[string]string{"/x": `/srv/a&b"c`})); got != `<folder id="a" path="/srv/a&amp;b&#34;c"></folder>` {
		t.Error(got)
	}
}

func TestDeviceID(t *testing.T) {
	id, err := NormalizeDeviceID(" mfzwi3d-bonsgyc-yltmrwg-c43enr5-qxgzcmt-2lmqk3e-swa5qfs-txmktat \n")
	if err != nil || id != "MFZWI3D-BONSGYC-YLTMRWG-C43ENR5-QXGZCMT-2LMQK3E-SWA5QFS-TXMKTAT" {
		t.Error(id, err)
	}
	if _, err := NormalizeDeviceID("MFZWI3DBONSGYCYLTMRWGC43ENR5QXGZCMT2LMQK3ESWA5QFSTXMKTAT"); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "ABC", strings.Repeat("A", 55), strings.Repeat("1", 56), "MFZWI3D-BONSGYC-YLTMRWG-C43ENR5-QXGZCMT-2LMQK3S-SWA5QFS-TXMKTAE", "P56IOI7-MZJNU2Y-IQGDREY-DM2MGTI-MGL3BXN-PQ6W5BM-TBBZ4TJ-XZWICQ3"} {
		if _, err := NormalizeDeviceID(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestClient(t *testing.T) {
	var calls []string
	var patched map[string]any
	folders := []Folder{{ID: "a", Path: "/x"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "k" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "GET /rest/system/ping":
			_, _ = w.Write([]byte(`{"ping":"pong"}`))
		case "GET /rest/system/status":
			_, _ = w.Write([]byte(`{"myID":"ME"}`))
		case "GET /rest/config/folders":
			_ = json.NewEncoder(w).Encode(folders)
		case "POST /rest/config/folders":
			var f Folder
			_ = json.NewDecoder(r.Body).Decode(&f)
			folders = append(folders, f)
		case "GET /rest/config/folders/b":
			_, _ = w.Write([]byte(`{"id":"b","devices":[{"deviceID":"ME"},{"deviceID":"UNTRUSTED","encryptionPassword":"secret"}]}`))
		case "PATCH /rest/config/folders/b":
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			patched = p
		case "DELETE /rest/config/folders/a b":
		case "GET /rest/cluster/pending/devices":
			_, _ = w.Write([]byte(`{"PHONE":{"name":"Phone","address":"192.0.2.5:22000"}}`))
		case "GET /rest/system/connections":
			_, _ = w.Write([]byte(`{"connections":{"PHONE":{"connected":true},"PC":{"connected":false}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	bad := &Client{Base: srv.URL, APIKey: "x"}
	if _, err := bad.Status(ctx); err == nil || !strings.Contains(err.Error(), "403") {
		t.Error(err)
	}
	c := &Client{Base: srv.URL, APIKey: "k"}
	if err := c.WaitReady(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if s, err := c.Status(ctx); err != nil || s.MyID != "ME" {
		t.Error(s, err)
	}
	if err := c.AddFolder(ctx, Folder{ID: "b", Path: "/y", Type: SendOnly}); err != nil {
		t.Error(err)
	}
	if f, _ := c.Folders(ctx); len(f) != 2 || f[1].Type != SendOnly {
		t.Error(f)
	}
	if err := c.ShareFolder(ctx, "b", "PHONE"); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(patched); string(b) != `{"devices":[{"deviceID":"ME"},{"deviceID":"UNTRUSTED","encryptionPassword":"secret"},{"deviceID":"PHONE"}]}` {
		t.Errorf("devices patched: %s", b)
	}
	patched = nil
	if err := c.ShareFolder(ctx, "b", "ME"); err != nil || patched != nil {
		t.Errorf("shared twice: %v %v", err, patched)
	}
	if err := c.RemoveFolder(ctx, "a b"); err != nil {
		t.Error(err)
	}
	if p, _ := c.PendingDevices(ctx); len(p) != 1 || p[0].Name != "Phone" {
		t.Error(p)
	}
	if m, _ := c.Connected(ctx); !m["PHONE"] || m["PC"] {
		t.Error(m)
	}
	if err := c.PatchGUI(ctx, map[string]any{"user": "x"}); err == nil {
		t.Error("404 not an error")
	}
}

func TestInstalled(t *testing.T) {
	dir := t.TempDir()
	old := DpkgInfo
	DpkgInfo = dir
	defer func() { DpkgInfo = old }()
	_ = os.WriteFile(filepath.Join(dir, "syncthing-relaysrv.list"), nil, 0o644)
	if Installed() {
		t.Error("relaysrv is not syncthing")
	}
	_ = os.WriteFile(filepath.Join(dir, "syncthing.list"), nil, 0o644)
	if !Installed() {
		t.Error("not installed")
	}
	if !Supported("arm64") || Supported("riscv64") {
		t.Error("arches")
	}
}
