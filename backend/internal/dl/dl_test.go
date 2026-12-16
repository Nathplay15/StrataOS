package dl

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

// fakeRPC emulates the aria2 JSON-RPC endpoint: it records the calls and
// answers canned results per method.
func fakeRPC(t *testing.T, handler func(method string, params []any) (any, error)) {
	t.Helper()
	oldDo := httpDo
	httpDo = func(ctx context.Context, body []byte) ([]byte, error) {
		var req struct {
			ID     string `json:"id"`
			Method string `json:"method"`
			Params []any  `json:"params"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		method := strings.TrimPrefix(req.Method, "aria2.")
		if len(req.Params) == 0 || !strings.HasPrefix(req.Params[0].(string), "token:") {
			return nil, fmt.Errorf("no token")
		}
		res, err := handler(method, req.Params[1:])
		out := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if err != nil {
			out["error"] = map[string]any{"code": 1, "message": err.Error()}
		} else {
			out["result"] = res
		}
		return json.Marshal(out)
	}
	t.Cleanup(func() { httpDo = oldDo })
}

// useTempConf points the configuration at a temp dir with a known token.
func useTempConf(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	oldConf, oldState, oldLegacy := ConfPath, StateDir, LegacyStateDir
	ConfPath = filepath.Join(dir, "aria2.conf")
	StateDir = dir
	LegacyStateDir = filepath.Join(dir, "legacy")
	t.Cleanup(func() { ConfPath, StateDir, LegacyStateDir = oldConf, oldState, oldLegacy })
	os.MkdirAll(LegacyStateDir, 0o700)
	os.WriteFile(filepath.Join(LegacyStateDir, "aria2.conf"), []byte("rpc-secret=old\n"), 0o600)
	oldReady := proxyReady
	proxyReady = func() error { return nil }
	t.Cleanup(func() { proxyReady = oldReady })
	if err := os.WriteFile(ConfPath, []byte("dir=/tmp\nrpc-secret=deadbeef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRPCTokenAndCalls(t *testing.T) {
	useTempConf(t)
	var seen []string
	fakeRPC(t, func(method string, params []any) (any, error) {
		seen = append(seen, method)
		switch method {
		case "addUri":
			uris := params[0].([]any)
			if len(uris) == 0 {
				return nil, fmt.Errorf("empty uris")
			}
			return "GID123", nil
		case "getVersion":
			return map[string]string{"version": "1.37.0"}, nil
		case "tellActive":
			return []map[string]any{{"gid": "GID123", "status": "active", "files": []any{}}}, nil
		case "getGlobalStat":
			return map[string]string{"numActive": "1", "downloadSpeed": "1024"}, nil
		case "changeGlobalOption":
			return "OK", nil
		}
		return "OK", nil
	})
	ctx := context.Background()
	gid, err := AddURI(ctx, []string{"https://example.com/f.iso"}, "/tmp/dl", "f.iso")
	if err != nil || gid != "GID123" {
		t.Fatalf("addUri: %q %v", gid, err)
	}
	if v, err := Version(ctx); err != nil || v != "1.37.0" {
		t.Fatalf("version: %q %v", v, err)
	}
	active, err := Active(ctx)
	if err != nil || len(active) != 1 || active[0].GID != "GID123" {
		t.Fatalf("active: %v %v", active, err)
	}
	if active[0].Files == nil {
		t.Fatal("files must be an empty list, not null (the page reads them)")
	}
	st, err := GlobalStats(ctx)
	if err != nil || st.NumActive != "1" {
		t.Fatalf("stats: %v %v", st, err)
	}
	if err := SetGlobalLimit(ctx, 512); err != nil {
		t.Fatal(err)
	}
	if err := Pause(ctx, "GID123"); err != nil {
		t.Fatal(err)
	}
	if len(seen) < 5 {
		t.Fatalf("calls: %v", seen)
	}
}

func TestRPCError(t *testing.T) {
	useTempConf(t)
	fakeRPC(t, func(method string, params []any) (any, error) {
		return nil, fmt.Errorf("No URI available")
	})
	if _, err := AddURI(context.Background(), []string{"https://x"}, "", ""); err == nil || !strings.Contains(err.Error(), "No URI available") {
		t.Fatalf("error should surface: %v", err)
	}
}

func TestWriteConfKeepsTokenAndPerms(t *testing.T) {
	dir := t.TempDir()
	oldConf, oldState, oldLegacy := ConfPath, StateDir, LegacyStateDir
	ConfPath = filepath.Join(dir, "aria2.conf")
	StateDir = dir
	LegacyStateDir = filepath.Join(dir, "legacy")
	t.Cleanup(func() { ConfPath, StateDir, LegacyStateDir = oldConf, oldState, oldLegacy })
	os.MkdirAll(LegacyStateDir, 0o700)
	os.WriteFile(filepath.Join(LegacyStateDir, "aria2.conf"), []byte("rpc-secret=old\n"), 0o600)
	oldReady := proxyReady
	proxyReady = func() error { return nil }
	t.Cleanup(func() { proxyReady = oldReady })

	set := store.DLSettings{Enabled: true, Dir: "/Documents/dl", MaxConcurrent: 3, DownloadLimit: 512, UploadLimit: 64}
	if err := WriteConf(set); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(ConfPath)
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(ConfPath)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("conf must be 0600 (it holds the secret): %o", fi.Mode().Perm())
	}
	s := string(data)
	// The global folder is aria2's own state folder: every download names
	// its staging folder; nothing is overwritten, and seeding stops when the
	// files are complete (they are then delivered).
	for _, want := range []string{"dir=" + dir + "\n", "enable-rpc=true\n", "rpc-secret=", "rpc-listen-all=false", "max-concurrent-downloads=3", "max-overall-download-limit=512K", "max-overall-upload-limit=64K", "allow-overwrite=false\n", "seed-time=0\n"} {
		if !strings.Contains(s, want) {
			t.Fatalf("conf missing %q:\n%s", want, s)
		}
	}
	if _, err := os.Stat(LegacyStateDir); !os.IsNotExist(err) {
		t.Error("the configuration of the root-run aria2 was kept")
	}
	// The token is created once and kept across rewrites.
	tok1, _ := token()
	if err := WriteConf(set); err != nil {
		t.Fatal(err)
	}
	tok2, _ := token()
	if tok1 == "" || tok1 != tok2 {
		t.Fatalf("token should be stable: %q vs %q", tok1, tok2)
	}
	// Limits of 0 mean unlimited.
	set.DownloadLimit = 0
	if err := WriteConf(set); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(ConfPath)
	if !strings.Contains(string(data), "max-overall-download-limit=0\n") {
		t.Fatalf("0 limit should be written as 0:\n%s", data)
	}
}

func TestInNightWindow(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 12, h, m, 0, 0, time.Local) }
	if !InNightWindow("22:00", "08:00", at(23, 30)) {
		t.Fatal("23:30 should be in 22:00-08:00")
	}
	if !InNightWindow("22:00", "08:00", at(3, 0)) {
		t.Fatal("03:00 should be in 22:00-08:00")
	}
	if InNightWindow("22:00", "08:00", at(12, 0)) {
		t.Fatal("12:00 should not be in 22:00-08:00")
	}
	if !InNightWindow("08:00", "22:00", at(12, 0)) {
		t.Fatal("12:00 should be in 08:00-22:00")
	}
	if InNightWindow("08:00", "22:00", at(23, 0)) {
		t.Fatal("23:00 should not be in 08:00-22:00")
	}
	if InNightWindow("", "", at(0, 0)) || InNightWindow("25:00", "08:00", at(0, 0)) || InNightWindow("22:00", "22:00", at(22, 0)) {
		t.Fatal("invalid or empty windows must be false")
	}
}

func TestNeedsYTDLP(t *testing.T) {
	if NeedsYTDLP("magnet:?xt=urn:btih:abc") {
		t.Fatal("magnet is not a page")
	}
	if NeedsYTDLP("https://example.com/file.iso") {
		t.Fatal("direct file is not a page")
	}
	if !NeedsYTDLP("https://www.youtube.com/watch?v=abc") {
		t.Fatal("a watch page needs resolution")
	}
	if !NeedsYTDLP("https://peertube.example/videos/watch/123") {
		t.Fatal("a peertube page needs resolution")
	}
}

// Magnets keep only HTTP(S) trackers: UDP trackers and embedded peer
// addresses would bypass the validating proxy.
func TestSanitizeMagnet(t *testing.T) {
	in := "magnet:?xt=urn:btih:abc&dn=Name&tr=udp%3A%2F%2Ftracker.example%3A6969&tr=https%3A%2F%2Ftracker.example%2Fannounce&x.pe=192.168.1.10%3A6881"
	out := sanitizeMagnet(in)
	if strings.Contains(out, "udp") || strings.Contains(out, "192.168") {
		t.Errorf("udp tracker or peer kept: %s", out)
	}
	if !strings.Contains(out, "xt=urn%3Abtih%3Aabc") || !strings.Contains(out, "https") {
		t.Errorf("info hash or https tracker lost: %s", out)
	}
	if got := sanitizeMagnet("https://example.com/file.iso"); got != "https://example.com/file.iso" {
		t.Errorf("plain address changed: %s", got)
	}
}

// aria2 sends every number as a string: the queue must parse a real
// tellStopped answer (it failed with a plain int64 since 0.18.0) and still
// answer numbers to the pages.
func TestStatusParsesAria2Numbers(t *testing.T) {
	raw := `[{"completedLength":"7","dir":"/srv/strata/main/.strata-dl/x","downloadSpeed":"0","errorCode":"0","files":[{"completedLength":"7","index":"1","length":"7","path":"/srv/strata/main/.strata-dl/x/VERSION","selected":"true"}],"gid":"50658de6e4124586","status":"complete","totalLength":"7","uploadLength":"0","uploadSpeed":"0"}]`
	var out []Status
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].TotalLength != 7 || out[0].Files[0].Length != 7 || out[0].Dir != "/srv/strata/main/.strata-dl/x" {
		t.Fatalf("parsed %+v", out)
	}
	b, _ := json.Marshal(out[0])
	if !strings.Contains(string(b), `"totalLength":7,`) {
		t.Fatalf("numbers must stay numbers for the pages: %s", b)
	}
	var n Num
	if err := json.Unmarshal([]byte(`12`), &n); err != nil || n != 12 {
		t.Fatalf("plain number: %v %v", n, err)
	}
}
