package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"strataos/internal/dl"
	"strataos/internal/scheduler"
	"strataos/internal/store"
)

// fakeAria2 is a small aria2 JSON-RPC emulator for the route tests.
type fakeAria2 struct {
	t       *testing.T
	added   [][]any
	paused  map[string]bool
	removed map[string]bool
	limit   string
}

func (f *fakeAria2) handler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string `json:"id"`
		Method string `json:"method"`
		Params []any  `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", 400)
		return
	}
	out := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	fail := func(msg string) {
		out["error"] = map[string]any{"code": 1, "message": msg}
		_ = json.NewEncoder(w).Encode(out)
	}
	if len(req.Params) == 0 || !strings.HasPrefix(req.Params[0].(string), "token:secret-") {
		fail("unauthorized")
		return
	}
	method := strings.TrimPrefix(req.Method, "aria2.")
	params := req.Params[1:]
	switch method {
	case "getVersion":
		out["result"] = map[string]string{"version": "1.37.0"}
	case "addUri":
		f.added = append(f.added, params[0].([]any))
		opts, _ := params[1].(map[string]any)
		if opts != nil {
			// Downloads go into a staging folder (delivered later), never
			// straight into a share folder.
			if d, _ := opts["dir"].(string); filepath.Base(filepath.Dir(d)) != dl.StageDirName {
				fail("dir is not a staging folder")
				return
			}
		}
		out["result"] = fmt.Sprintf("GID%03d", len(f.added))
	case "addTorrent":
		out["result"] = "GIDTOR"
	case "getGlobalStat":
		out["result"] = map[string]string{"numActive": "1", "numWaiting": "0", "numStopped": "2", "downloadSpeed": "2048", "uploadSpeed": "0"}
	case "tellActive":
		out["result"] = []any{map[string]any{"gid": "GID001", "status": "active", "totalLength": 1000.0, "completedLength": 400.0, "downloadSpeed": 2048.0, "files": []any{}}}
	case "tellWaiting":
		out["result"] = []any{}
	case "tellStopped":
		out["result"] = []any{map[string]any{"gid": "GIDSTP", "status": "complete", "files": []any{}}}
	case "pause":
		f.paused[params[0].(string)] = true
		out["result"] = params[0]
	case "unpause":
		delete(f.paused, params[0].(string))
		out["result"] = params[0]
	case "remove", "forceRemove", "removeDownloadResult":
		f.removed[params[0].(string)] = true
		out["result"] = params[0]
	case "purgeDownloadResult", "pauseAll", "unpauseAll":
		out["result"] = "OK"
	case "changeGlobalOption":
		o := params[0].(map[string]any)
		f.limit, _ = o["max-overall-download-limit"].(string)
		out["result"] = "OK"
	default:
		fail("unknown method " + method)
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

// setupDL points the dl package at a fake aria2 and temp paths, and adds one share.
func setupDL(t *testing.T, s *Server) *fakeAria2 {
	t.Helper()
	f := &fakeAria2{t: t, paused: map[string]bool{}, removed: map[string]bool{}}
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	oldRPC, oldConf, oldState := dl.RPCURL, dl.ConfPath, dl.StateDir
	oldInst, oldYTDLP, oldRunning, oldService := dl.Installed, dl.YTDLPInstalled, dl.Running, dl.Service
	dl.RPCURL = srv.URL + "/jsonrpc"
	dl.ConfPath = filepath.Join(dir, "aria2.conf")
	dl.StateDir = dir
	dl.Installed = func() bool { return true }
	dl.YTDLPInstalled = func() bool { return false }
	dl.Running = func() bool { return true }
	var serviceCalls []string
	dl.Service = func(ctx context.Context, action string) error {
		serviceCalls = append(serviceCalls, action)
		return nil
	}
	t.Cleanup(func() {
		dl.RPCURL, dl.ConfPath, dl.StateDir = oldRPC, oldConf, oldState
		dl.Installed, dl.YTDLPInstalled, dl.Running, dl.Service = oldInst, oldYTDLP, oldRunning, oldService
	})
	if err := os.WriteFile(dl.ConfPath, []byte("dir=/srv/strata/Documents/dl\nrpc-secret=secret-abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	vol := t.TempDir()
	oldVol := dlVolumeRoot
	dlVolumeRoot = func(string) (string, error) { return vol, nil }
	t.Cleanup(func() { dlVolumeRoot = oldVol })
	// DNS of the test: every name "resolves" to a public address.
	oldLookup := lookupIP
	lookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}
	t.Cleanup(func() { lookupIP = oldLookup })
	// One share, existing on disk (locateFor resolves symlinks).
	shareDir := "/srv/strata/Documents"
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Skipf("no /srv writable: %v", err)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{Name: "Documents", Path: shareDir, Permissions: map[string]string{"alice": "rw", "admin": "rw"}})
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"}, &store.User{Username: "admin", Role: "admin"})
		st.Settings.Downloads = store.DLSettings{Enabled: true, Dir: "/srv/strata/Documents/dl", MaxConcurrent: 3}
		// The downloads the fake aria2 already reports belong to alice.
		st.DLOwners = map[string]string{"GID001": "alice", "GIDSTP": "alice"}
		return nil
	})
	_ = serviceCalls
	return f
}

func TestDLRoutes(t *testing.T) {
	s := newTestServer(t)
	s.dlRoutes()
	f := setupDL(t, s)
	alice := albumClient(t, s, "alice", "user")

	// GET: the queue and the settings.
	code, out := alice.do("GET", "/api/downloads", nil)
	if code != 200 {
		t.Fatalf("GET: %d %v", code, out)
	}
	if out["installed"] != true || out["running"] != true {
		t.Fatalf("installed/running: %v", out)
	}
	active, _ := out["active"].([]any)
	if len(active) != 1 {
		t.Fatalf("active: %v", out["active"])
	}
	stats, _ := out["stats"].(map[string]any)
	if stats["numActive"] != "1" {
		t.Fatalf("stats: %v", stats)
	}

	// POST: add by address into the default folder.
	code, out = alice.do("POST", "/api/downloads", map[string]any{"uris": []string{"https://example.com/big.iso"}})
	if code != 200 || out["gid"] == "" {
		t.Fatalf("POST add: %d %v", code, out)
	}
	if len(f.added) != 1 {
		t.Fatalf("aria2 saw %v", f.added)
	}
	// POST with a dir outside the shares: refused.
	if code, _ := alice.do("POST", "/api/downloads", map[string]any{"uris": []string{"https://x/f"}, "dir": "/etc"}); code != 403 && code != 400 {
		t.Fatalf("dir outside storage: %d", code)
	}
	// POST with a dir the user cannot write: refused (bob has no access to Documents).
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "bob", Role: "user"})
		return nil
	})
	bob := albumClient(t, s, "bob", "user")
	if code, _ := bob.do("POST", "/api/downloads", map[string]any{"uris": []string{"https://x/f"}}); code != 403 {
		t.Fatalf("bob has no write access to the default folder: %d", code)
	}
	// Empty body: 400.
	if code, _ := alice.do("POST", "/api/downloads", map[string]any{}); code != 400 {
		t.Fatalf("empty add: %d", code)
	}
	// Torrent (base64) works.
	if code, out := alice.do("POST", "/api/downloads", map[string]any{"torrent": "ZEdQQQ=="}); code != 200 || out["gid"] != "GIDTOR" {
		t.Fatalf("torrent add: %d %v", code, out)
	}
	// Pause / unpause / remove: the owner may, another user may not.
	if code, _ := alice.do("POST", "/api/downloads/GID001/pause", nil); code != 200 || !f.paused["GID001"] {
		t.Fatalf("pause: %d paused=%v", code, f.paused)
	}
	if code, _ := alice.do("POST", "/api/downloads/GID001/unpause", nil); code != 200 || f.paused["GID001"] {
		t.Fatalf("unpause: %d", code)
	}
	if code, _ := bob.do("POST", "/api/downloads/GID001/pause", nil); code != 403 {
		t.Fatalf("bob paused alice's download: %d", code)
	}
	// The queue is filtered per owner: bob sees nothing, the admin sees all
	// with the owner of each entry.
	admin := albumClient(t, s, "admin", "admin")
	_, out = bob.do("GET", "/api/downloads", nil)
	if act, _ := out["active"].([]any); len(act) != 0 {
		t.Fatalf("bob sees alice's downloads: %v", out["active"])
	}
	_, out = admin.do("GET", "/api/downloads", nil)
	act, _ := out["active"].([]any)
	if len(act) != 1 || act[0].(map[string]any)["owner"] != "alice" {
		t.Fatalf("admin queue: %v", out["active"])
	}
	if code, _ := alice.do("POST", "/api/downloads/GID001/remove?force=1", nil); code != 200 || !f.removed["GID001"] {
		t.Fatalf("remove: %d", code)
	}
	// A gid with no ownership record (added before this version) is admin-managed.
	if code, _ := alice.do("POST", "/api/downloads/GID999/pause", nil); code != 403 {
		t.Fatalf("unknown gid touchable by a user: %d", code)
	}
	// Purge: a user purges only their own finished entries, an admin all.
	if code, _ := alice.do("POST", "/api/downloads/purge", nil); code != 200 || !f.removed["GIDSTP"] {
		t.Fatalf("user purge: %d removed=%v", code, f.removed)
	}
	if code, _ := admin.do("POST", "/api/downloads/purge", nil); code != 200 {
		t.Fatalf("admin purge: %d", code)
	}
}

// Download addresses are validated before reaching aria2: only http(s) or
// magnet, no credentials, and every resolved address must be public.
func TestDLURIsSSRF(t *testing.T) {
	s := newTestServer(t)
	s.dlRoutes()
	setupDL(t, s)
	alice := albumClient(t, s, "alice", "user")
	// DNS of the test: localhost and rebind.example resolve to loopback (blocked),
	// everything else to a public address.
	oldLookup := lookupIP
	lookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
		if host == "localhost" || host == "rebind.example" {
			return []net.IP{net.ParseIP("127.0.0.1")}, nil
		}
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}
	t.Cleanup(func() { lookupIP = oldLookup })
	for _, bad := range []string{
		"http://127.0.0.1:8080/x",
		"http://localhost:8080/x",
		"http://192.168.1.1/x",
		"http://10.0.0.5/x",
		"http://169.254.169.254/latest/meta-data",
		"http://[::1]/x",
		"file:///etc/passwd",
		"ftp://example.com/x",
		"http://user:pass@example.com/x",
		"https://example.com/x\nHost: evil",
	} {
		if code, out := alice.do("POST", "/api/downloads", map[string]any{"uris": []string{bad}}); code != 400 {
			t.Errorf("uri %q accepted: %d %v", bad, code, out)
		}
	}
	// A name resolving to a private address is refused (DNS rebinding pre-check).
	if code, _ := alice.do("POST", "/api/downloads", map[string]any{"uris": []string{"http://rebind.example/x"}}); code != 400 {
		t.Errorf("rebinding name accepted: %d", code)
	}
	// http(s) to a public address and magnet links are accepted.
	if code, _ := alice.do("POST", "/api/downloads", map[string]any{"uris": []string{"https://example.com/f.iso"}}); code != 200 {
		t.Errorf("https refused: %d", code)
	}
	if code, _ := alice.do("POST", "/api/downloads", map[string]any{"uris": []string{"magnet:?xt=urn:btih:0123456789abcdef"}}); code != 200 {
		t.Errorf("magnet refused: %d", code)
	}
}

func TestDLSettingsAdminOnly(t *testing.T) {
	s := newTestServer(t)
	s.dlRoutes()
	setupDL(t, s)
	alice := albumClient(t, s, "alice", "user")
	admin := albumClient(t, s, "admin", "admin")

	// A non-admin cannot read or write the settings.
	if code, _ := alice.do("GET", "/api/downloads/settings", nil); code != 403 {
		t.Fatalf("alice GET settings: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/downloads/settings", map[string]any{"enabled": true}); code != 403 {
		t.Fatalf("alice PUT settings: %d", code)
	}
	// Admin: invalid values refused.
	if code, _ := admin.do("PUT", "/api/downloads/settings", map[string]any{"enabled": true, "dir": "/srv/strata/Documents/dl", "maxConcurrent": 99}); code != 400 {
		t.Fatalf("maxConcurrent 99: %d", code)
	}
	if code, _ := admin.do("PUT", "/api/downloads/settings", map[string]any{"enabled": true, "dir": "/etc"}); code != 400 {
		t.Fatalf("dir outside a share: %d", code)
	}
	if code, _ := admin.do("PUT", "/api/downloads/settings", map[string]any{"enabled": true, "dir": "/srv/strata/Documents/dl", "feeds": []any{map[string]any{"url": "notaurl", "enabled": true}}}); code != 400 {
		t.Fatalf("bad feed url: %d", code)
	}
	if code, _ := admin.do("PUT", "/api/downloads/settings", map[string]any{"enabled": true, "dir": "/srv/strata/Documents/dl", "feeds": []any{map[string]any{"url": "https://example.com/rss", "enabled": true, "filter": "(["}}}); code != 400 {
		t.Fatalf("bad filter regex: %d", code)
	}
	// Valid save: stored, conf written, service restarted.
	code, out := admin.do("PUT", "/api/downloads/settings", map[string]any{
		"enabled": true, "dir": "/srv/strata/Documents/dl", "maxConcurrent": 4, "downloadLimit": 1024,
		"nightLimit": 256, "nightStart": "22:00", "nightEnd": "08:00",
		"feeds": []any{map[string]any{"url": "https://example.com/rss.xml", "enabled": true, "filter": "release"}},
	})
	if code != 200 {
		t.Fatalf("PUT settings: %d %v", code, out)
	}
	var got store.DLSettings
	s.store.Read(func(st *store.State) { got = st.Settings.Downloads })
	if got.MaxConcurrent != 4 || got.DownloadLimit != 1024 || got.NightLimit != 256 || got.NightStart != "22:00" || len(got.Feeds) != 1 || got.Feeds[0].Filter != "release" {
		t.Fatalf("stored: %+v", got)
	}
	conf, err := os.ReadFile(dl.ConfPath)
	if err != nil || !strings.Contains(string(conf), "max-concurrent-downloads=4") || !strings.Contains(string(conf), "max-overall-download-limit=1024K") {
		t.Fatalf("conf: %v\n%s", err, conf)
	}
	// Bad clock refused.
	if code, _ := admin.do("PUT", "/api/downloads/settings", map[string]any{"enabled": true, "dir": "/srv/strata/Documents/dl", "nightStart": "25:00"}); code != 400 {
		t.Fatalf("bad clock: %d", code)
	}
}

func TestDLNotInstalled(t *testing.T) {
	s := newTestServer(t)
	s.dlRoutes()
	old := dl.Installed
	dl.Installed = func() bool { return false }
	t.Cleanup(func() { dl.Installed = old })
	addTestUsers(s)
	bob := albumClient(t, s, "bob", "user")
	code, out := bob.do("GET", "/api/downloads", nil)
	if code != 200 || out["installed"] != false {
		t.Fatalf("GET not installed: %d %v", code, out)
	}
	if code, _ := bob.do("POST", "/api/downloads", map[string]any{"uris": []string{"https://x/f"}}); code != 409 {
		t.Fatalf("POST not installed: %d", code)
	}
}

func TestSchedulerDownloadsAction(t *testing.T) {
	s := newTestServer(t)
	f := setupDL(t, s)
	ctx := context.Background()
	out, err := runScheduledAction(ctx, "downloads", "", "pause", func(string, ...any) {})
	if err != nil || !strings.Contains(out, "paused") {
		t.Fatalf("pause: %q %v", out, err)
	}
	if _, err := runScheduledAction(ctx, "downloads", "", "resume", func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	out, err = runScheduledAction(ctx, "downloads", "", "limit:512", func(string, ...any) {})
	if err != nil || f.limit != "512K" || !strings.Contains(out, "512") {
		t.Fatalf("limit: %q %v limit=%q", out, err, f.limit)
	}
	if _, err := runScheduledAction(ctx, "downloads", "", "explode", func(string, ...any) {}); err == nil {
		t.Fatal("unknown action should fail")
	}
	// Validation of the schedule itself.
	sched := store.Schedule{Name: "night", Type: "action", Cron: "0 22 * * *", TargetKind: "downloads", Action: "limit:256"}
	if err := schedulerValidate(sched); err != nil {
		t.Fatalf("valid downloads schedule: %v", err)
	}
	sched.Action = "nope"
	if err := schedulerValidate(sched); err == nil {
		t.Fatal("invalid action should be refused")
	}
	sched.Action = "limit:99999999"
	if err := schedulerValidate(sched); err == nil {
		t.Fatal("absurd limit should be refused")
	}
}

func schedulerValidate(s store.Schedule) error {
	return scheduler.Validate(&s, func(string) (string, bool) { return "", false })
}
