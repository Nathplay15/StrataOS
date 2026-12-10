package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"strataos/internal/docker"
	"strataos/internal/hdmi"
	"strataos/internal/store"
)

func rowIDs(v any) []string {
	var ids []string
	list, _ := v.([]any)
	for _, x := range list {
		m, _ := x.(map[string]any)
		id, _ := m["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

func TestTVAppsRow(t *testing.T) {
	s := newTestServer(t)
	s.hdmiRoutes()
	addTestUsers(s)
	prev := docker.StacksDir
	docker.StacksDir = t.TempDir()
	t.Cleanup(func() { docker.StacksDir = prev })
	oldSock := hdmi.ControlSocket
	hdmi.ControlSocket = filepath.Join(t.TempDir(), "none.sock") // no runner: no TV
	t.Cleanup(func() { hdmi.ControlSocket = oldSock })
	oldKodi := kodiInstalled
	kodiInstalled = func() bool { return false }
	t.Cleanup(func() { kodiInstalled = oldKodi })
	// Jellyfin from the NAS Store, on port 8097.
	st := filepath.Join(docker.StacksDir, "jellyfin")
	os.MkdirAll(st, 0o755)
	os.WriteFile(filepath.Join(st, ".strata-app"), []byte("jellyfin\n"), 0o644)
	os.WriteFile(filepath.Join(st, ".env"), []byte("WEB_PORT=8097\n"), 0o644)
	_ = s.store.Update(func(st *store.State) error {
		st.HDMI.Account, st.HDMI.Remote = "tv", []string{"bob"}
		return nil
	})
	admin, tv, bob := albumClient(t, s, "admin", "admin"), albumClient(t, s, "tv", "user"), albumClient(t, s, "bob", "user")

	// Default row: YouTube and the media server the NAS runs.
	code, out := admin.do("GET", "/api/system/hdmi/apps", nil)
	if code != http.StatusOK || strings.Join(rowIDs(out["row"]), ",") != "youtube,jellyfin" {
		t.Fatalf("default row: %d %v", code, out["row"])
	}
	code, out = admin.do("GET", "/api/system/hdmi/apps/jellyfin/command", nil)
	if code != http.StatusOK || out["url"] != "http://127.0.0.1:8097/web/" || out["profile"] != "/var/lib/strata-kiosk/apps/jellyfin" {
		t.Fatalf("jellyfin command: %d %v", code, out)
	}
	// Chosen row: Netflix hidden for the TV account, Emby elsewhere.
	body := map[string]any{"row": []map[string]any{{"id": "netflix", "hidden": []string{"tv"}}, {"id": "youtube"}, {"id": "emby", "server": "192.0.2.20:8096"}, {"id": "kodi"}}}
	if code, out := admin.do("PUT", "/api/system/hdmi/apps", body); code != http.StatusOK {
		t.Fatalf("save: %d %v", code, out)
	}
	_, out = tv.do("GET", "/api/tv/apps", nil)
	if got := strings.Join(rowIDs(out["row"]), ","); got != "youtube,emby,kodi" {
		t.Errorf("TV account's row: %s", got)
	}
	_, out = bob.do("GET", "/api/tv/apps", nil)
	if got := strings.Join(rowIDs(out["row"]), ","); got != "netflix,youtube,emby,kodi" {
		t.Errorf("bob's row: %s", got)
	}
	code, out = admin.do("GET", "/api/system/hdmi/apps/emby/command", nil)
	if code != http.StatusOK || out["url"] != "http://192.0.2.20:8096/web/index.html" {
		t.Errorf("emby command: %d %v", code, out)
	}
	if code, out := admin.do("GET", "/api/system/hdmi/apps/kodi/command", nil); code != http.StatusConflict || !strings.Contains(out["error"].(string), "Kodi is not installed") {
		t.Errorf("kodi not installed: %d %v", code, out)
	}
	if code, _ := admin.do("GET", "/api/system/hdmi/apps/plex/command", nil); code != http.StatusNotFound {
		t.Errorf("app outside the row: %d", code)
	}
	for _, bad := range []map[string]any{
		{"row": []map[string]any{{"id": "nope"}}},
		{"row": []map[string]any{{"id": "youtube"}, {"id": "youtube"}}},
		{"row": []map[string]any{{"id": "emby", "server": "ftp://192.0.2.1"}}},
		{"row": []map[string]any{{"id": "youtube", "hidden": []string{"ghost"}}}},
		{"row": []map[string]any{{"id": "android:x;reboot"}}},
	} {
		if code, _ := admin.do("PUT", "/api/system/hdmi/apps", bad); code != http.StatusBadRequest {
			t.Errorf("%v accepted: %d", bad, code)
		}
	}
	if code, _ := bob.do("PUT", "/api/system/hdmi/apps", body); code != http.StatusForbidden {
		t.Errorf("member saved the row: %d", code)
	}
	// The TV's own store: add, move, remove (only for the TV account when
	// it is a shared row).
	if err := s.tvRowEdit("add", "twitch", "tv"); err != nil {
		t.Fatal(err)
	}
	if err := s.tvRowEdit("left", "twitch", "tv"); err != nil {
		t.Fatal(err)
	}
	if err := s.tvRowEdit("remove", "youtube", "tv"); err != nil {
		t.Fatal(err)
	}
	_, out = tv.do("GET", "/api/tv/apps", nil)
	if got := strings.Join(rowIDs(out["row"]), ","); got != "emby,twitch,kodi" {
		t.Errorf("after the TV's changes: %s", got)
	}
	_, out = bob.do("GET", "/api/tv/apps", nil)
	if got := strings.Join(rowIDs(out["row"]), ","); got != "netflix,youtube,emby,twitch,kodi" {
		t.Errorf("bob keeps YouTube: %s", got)
	}
	if s.tvRowEdit("add", "rm -rf", "tv") == nil || s.tvRowEdit("explode", "twitch", "tv") == nil {
		t.Error("bad change accepted")
	}
	// Launch: no TV menu running, said plainly; others not allowed.
	if code, out := bob.do("POST", "/api/hdmi/apps/launch", map[string]any{"id": "twitch"}); code != http.StatusConflict || out["error"] != "the TV menu is not running" {
		t.Errorf("launch without a TV: %d %v", code, out)
	}
	if code, _ := bob.do("POST", "/api/hdmi/apps/launch", map[string]any{"id": "netflix"}); code != http.StatusNotFound {
		t.Errorf("app hidden for the TV account launched: %d", code)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "eve", Role: "user"})
		return nil
	})
	eve := albumClient(t, s, "eve", "user")
	if code, _ := eve.do("POST", "/api/hdmi/apps/launch", map[string]any{"id": "twitch"}); code != http.StatusForbidden {
		t.Errorf("account not allowed: %d", code)
	}
	// Android is off: its row entries are refused.
	if err := s.tvRowEdit("add", "android:org.fdroid.fdroid", "tv"); err != nil {
		t.Fatal(err)
	}
	if code, _ := admin.do("GET", "/api/system/hdmi/apps/android:org.fdroid.fdroid/command", nil); code != http.StatusConflict {
		t.Errorf("android off: %d", code)
	}
	if code, out := admin.do("POST", "/api/system/hdmi/android/apk", map[string]any{"path": "/srv/x.apk"}); code != http.StatusConflict {
		t.Errorf("apk while android off: %d %v", code, out)
	}
	_, out = tv.do("GET", "/api/tv/apps", nil)
	if got := strings.Join(rowIDs(out["row"]), ","); strings.Contains(got, "android") {
		t.Errorf("android app on the TV while off: %s", got)
	}
}

func TestWidevineUpdateURL(t *testing.T) {
	s := newTestServer(t)
	if u := s.widevineUpdateURL(); u != "https://update.googleapis.com/service/update2/json" {
		t.Errorf("default %q", u)
	}
	os.WriteFile(filepath.Join(s.dataDir, "widevine.update-url"), []byte("http://127.0.0.1:9/update\n"), 0o600)
	if u := s.widevineUpdateURL(); u != "http://127.0.0.1:9/update" {
		t.Errorf("test server %q", u)
	}
	os.WriteFile(filepath.Join(s.dataDir, "widevine.update-url"), []byte("http://192.0.2.1/update\n"), 0o600)
	if u := s.widevineUpdateURL(); !strings.HasPrefix(u, "https://update.googleapis.com") {
		t.Errorf("plain http elsewhere accepted: %q", u)
	}
}
