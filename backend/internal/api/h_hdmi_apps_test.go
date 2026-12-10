package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/docker"
	"strataos/internal/hdmi"
	"strataos/internal/store"
	"strataos/internal/tvapps"
	"strataos/internal/tvapps/tvappstest"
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
	oldNative := nativeInstalled
	nativeInstalled = func(string) bool { return false }
	t.Cleanup(func() { nativeInstalled = oldNative })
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

// The app list updates itself (signed), an app that leaves it keeps
// working in the row until removed, the store's order follows the NAS's
// country.
func TestTVCatalogUpdate(t *testing.T) {
	s := newTestServer(t)
	s.hdmiRoutes()
	addTestUsers(s)
	prev := docker.StacksDir
	docker.StacksDir = t.TempDir()
	t.Cleanup(func() { docker.StacksDir = prev })
	oldSock := hdmi.ControlSocket
	hdmi.ControlSocket = filepath.Join(t.TempDir(), "none.sock")
	t.Cleanup(func() { hdmi.ControlSocket = oldSock })
	oldCountry := tvCountry
	tvCountry = func() string { return "FR" }
	t.Cleanup(func() { tvCountry = oldCountry })
	tvLastAsk = time.Time{}
	key := tvappstest.NewKey()
	kr := filepath.Join(t.TempDir(), "archive.gpg")
	os.WriteFile(kr, key.Keyring(), 0o644)
	oldKR, oldURL := tvapps.Keyring, tvapps.UpdateURL
	t.Cleanup(func() { tvapps.Keyring, tvapps.UpdateURL = oldKR, oldURL })
	tvapps.Keyring = kr
	var data, sig []byte
	hits := 0
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		switch r.URL.Path {
		case "/tv/catalog.json":
			w.Write(data)
		case "/tv/catalog.json.asc":
			if sig == nil {
				http.NotFound(w, r)
				return
			}
			w.Write(sig)
		}
	}))
	defer site.Close()
	tvapps.UpdateURL = site.URL + "/tv/catalog.json"
	_ = s.store.Update(func(st *store.State) error {
		st.HDMI.Account = "tv"
		return nil
	})
	admin, tv := albumClient(t, s, "admin", "admin"), albumClient(t, s, "tv", "user")

	code, out := admin.do("GET", "/api/system/hdmi/apps", nil)
	up, _ := out["updates"].(map[string]any)
	if code != http.StatusOK || up["auto"] != true || up["source"] != "builtin" || up["version"].(float64) != float64(tvapps.Builtin().Version) {
		t.Fatalf("updates: %d %v", code, up)
	}
	// The store: French services first, other countries last.
	_, out = tv.do("GET", "/api/tv/apps", nil)
	cat, _ := out["catalog"].([]any)
	first, _ := cat[0].(map[string]any)
	lastApp, _ := cat[len(cat)-1].(map[string]any)
	if first["group"] != "films" || first["other"] != false || lastApp["other"] != true {
		t.Errorf("order: first %v, last %v", first["id"], lastApp["id"])
	}
	ids := rowIDs(out["catalog"])
	if !(slices.Index(ids, "canalplus") < slices.Index(ids, "netflix") && slices.Index(ids, "netflix") < slices.Index(ids, "iplayer")) {
		t.Errorf("French order: %v", ids[:12])
	}
	body := map[string]any{"row": []map[string]any{{"id": "youtube"}, {"id": "arte"}}}
	if code, out := admin.do("PUT", "/api/system/hdmi/apps", body); code != http.StatusOK {
		t.Fatalf("save: %d %v", code, out)
	}
	// Unsigned: refused, said.
	c := *tvapps.Builtin()
	c.Version++
	c.Apps = slices.DeleteFunc(slices.Clone(c.Apps), func(a tvapps.App) bool { return a.ID == "arte" })
	data, _ = json.Marshal(c)
	code, out = tv.do("POST", "/api/tv/apps/check", nil)
	if code != http.StatusOK || out["updated"] != false || !strings.Contains(out["error"].(string), "signature") {
		t.Fatalf("unsigned: %d %v", code, out)
	}
	// Asked again within a minute: no new download (an administrator may).
	before := hits
	tv.do("POST", "/api/tv/apps/check", nil)
	if hits != before {
		t.Error("checked twice in a minute")
	}
	admin.do("POST", "/api/tv/apps/check", nil)
	if hits == before {
		t.Error("an administrator checks at once")
	}
	// Signed: used.
	sig = key.Sign(data, true)
	tvLastAsk = time.Time{}
	code, out = tv.do("POST", "/api/tv/apps/check", nil)
	if code != http.StatusOK || out["updated"] != true || out["version"].(float64) != float64(c.Version) {
		t.Fatalf("signed: %d %v", code, out)
	}
	_, out = tv.do("GET", "/api/tv/apps", nil)
	if slices.Contains(rowIDs(out["catalog"]), "arte") {
		t.Error("arte left the catalog")
	}
	row, _ := out["row"].([]any)
	arte, _ := row[1].(map[string]any)
	if arte["id"] != "arte" || arte["removed"] != true {
		t.Errorf("arte stays in the row, marked: %v", arte)
	}
	if code, out := admin.do("GET", "/api/system/hdmi/apps/arte/command", nil); code != http.StatusOK || out["url"] != "https://www.arte.tv" {
		t.Errorf("arte keeps working: %d %v", code, out)
	}
	// It can be saved again in the row, not added anew.
	if code, out := admin.do("PUT", "/api/system/hdmi/apps", body); code != http.StatusOK {
		t.Errorf("saving the row with a removed app: %d %v", code, out)
	}
	if err := s.tvRowEdit("remove", "arte", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.tvRowEdit("add", "arte", "tv"); err == nil {
		t.Error("a removed app added again")
	}
	if code, _ := admin.do("GET", "/api/system/hdmi/apps/arte/command", nil); code != http.StatusNotFound {
		t.Errorf("arte removed from the row: %d", code)
	}
	// The setting.
	if code, _ := admin.do("PUT", "/api/system/hdmi/apps", map[string]any{"autoUpdate": false}); code != http.StatusOK {
		t.Fatal("autoUpdate")
	}
	_, out = admin.do("GET", "/api/system/hdmi/apps", nil)
	up, _ = out["updates"].(map[string]any)
	if up["auto"] != false || up["source"] != "downloaded" || up["updated"] == "" {
		t.Errorf("updates after: %v", up)
	}
	if !s.hdmiSettings().Apps.NoCatalogUpdate {
		t.Error("not saved")
	}
}
