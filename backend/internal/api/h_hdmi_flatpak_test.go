package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strataos/internal/flatpak"
	"strataos/internal/hdmi"
	"strataos/internal/jobs"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/tvapps"
)

// fakeFlatpak stands for the flatpak command: the apps installed, the
// remote's state, and every command run.
type fakeFlatpak struct {
	mu        sync.Mutex
	installed map[string]string // id → origin
	remote    flatpak.RemoteState
	ran       []string
}

func (f *fakeFlatpak) cmds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.ran)
}

func newFakeFlatpak(t *testing.T) *fakeFlatpak {
	f := &fakeFlatpak{installed: map[string]string{}, remote: flatpak.RemoteState{Present: true, Verified: true}}
	oldRun, oldHas, oldRemote, oldApps, oldArch, oldHome := flatpakRun, flatpakHas, flatpakRemote, flatpakApps, flatpakArch, kioskHome
	home := t.TempDir()
	flatpakRun = func(_ context.Context, _ sys.Opts, args []string) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		line := strings.Join(args, " ")
		f.ran = append(f.ran, line)
		switch {
		case args[1] == "list":
			var b strings.Builder
			for id, origin := range f.installed {
				b.WriteString(id + "\t" + id + "\t1.0\t" + origin + "\tstable\n")
			}
			return b.String(), nil
		case args[1] == "install":
			id := strings.Split(args[len(args)-1], "/")[1]
			f.installed[id] = "flathub"
		case args[1] == "uninstall" && args[len(args)-1] != "--unused":
			delete(f.installed, args[len(args)-1])
		case args[1] == "remote-info" || args[1] == "info":
			return "[Context]\nshared=network;\nsockets=x11;pulseaudio;\ndevices=all;\n", nil
		case args[1] == "remote-ls":
			return "tv.kodi.Kodi\t22.0\tflathub\n", nil
		}
		return "", nil
	}
	flatpakHas = func() bool { return true }
	flatpakRemote = func() flatpak.RemoteState {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.remote
	}
	flatpakApps = func() (map[string]flatpak.Info, time.Time) { return map[string]flatpak.Info{}, time.Time{} }
	flatpakArch = func() string { return "x86_64" }
	kioskHome = func() string { return home }
	fpCache = &flatpakCache{busy: map[string]string{}, perms: map[string]flatpakPermsEntry{}}
	t.Cleanup(func() {
		flatpakRun, flatpakHas, flatpakRemote, flatpakApps, flatpakArch, kioskHome = oldRun, oldHas, oldRemote, oldApps, oldArch, oldHome
		fpCache = &flatpakCache{busy: map[string]string{}, perms: map[string]flatpakPermsEntry{}}
	})
	return f
}

func flatpakAppsOf(out map[string]any) map[string]map[string]any {
	m := map[string]map[string]any{}
	list, _ := out["apps"].([]any)
	for _, x := range list {
		a := x.(map[string]any)
		m[a["id"].(string)] = a
	}
	return m
}

func TestFlatpakAdmin(t *testing.T) {
	f := newFakeFlatpak(t)
	s, admin, _ := tvProfilesFixture(t)
	oldSock := hdmi.ControlSocket
	hdmi.ControlSocket = filepath.Join(t.TempDir(), "none.sock")
	t.Cleanup(func() { hdmi.ControlSocket = oldSock })
	_ = s.store.Update(func(st *store.State) error { st.UI.Level = store.UILevelSimple; return nil })

	code, out := admin.do("GET", "/api/system/hdmi/flatpak", nil)
	if code != http.StatusOK || out["installed"] != true || out["auto"] != true || out["tv"] != true || out["advanced"] != false || out["fingerprint"] != flatpak.KeyFingerprint {
		t.Fatalf("state: %d %v", code, out)
	}
	apps := flatpakAppsOf(out)
	if spot := apps["com.spotify.Client"]; spot == nil || spot["proprietary"] != true || spot["curated"] != true || spot["installed"] != false {
		t.Fatalf("Spotify: %v", spot)
	}
	if apps["org.mozilla.firefox"]["proprietary"] != false || apps["net.supertuxkart.SuperTuxKart"]["kids"] != true {
		t.Fatalf("Firefox / SuperTuxKart: %v", apps)
	}

	// Simple mode: the curated list only, no search of all of Flathub.
	if code, _ := admin.do("POST", "/api/system/hdmi/flatpak/apps/com.example.Other.App/install", map[string]any{}); code != http.StatusForbidden {
		t.Fatalf("a non-curated app in simple mode: %d", code)
	}
	if code, _ := admin.do("GET", "/api/system/hdmi/flatpak/search?q=vlc", nil); code != http.StatusForbidden {
		t.Fatalf("search in simple mode: %d", code)
	}
	if code, _ := admin.do("POST", "/api/system/hdmi/flatpak/apps/rm%20-rf/install", map[string]any{}); code != http.StatusBadRequest {
		t.Fatalf("an invalid id: %d", code)
	}

	// Nothing is installed while the signature check is not set up.
	f.mu.Lock()
	f.remote = flatpak.RemoteState{Present: true, Problem: "gpg"}
	f.mu.Unlock()
	if code, out := admin.do("POST", "/api/system/hdmi/flatpak/apps/org.videolan.VLC/install", map[string]any{}); code != http.StatusConflict || !strings.Contains(out["error"].(string), "signature") {
		t.Fatalf("unsigned install: %d %v", code, out)
	}
	f.mu.Lock()
	f.remote = flatpak.RemoteState{Present: true, Verified: true}
	f.mu.Unlock()

	// Install VLC, put in the row.
	code, out = admin.do("POST", "/api/system/hdmi/flatpak/apps/org.videolan.VLC/install", map[string]any{"row": true})
	if code != http.StatusOK {
		t.Fatalf("install: %d %v", code, out)
	}
	if j := waitJobDone(t, s, out); j.Status != jobs.Success {
		t.Fatalf("install job: %+v", j)
	}
	if !slices.ContainsFunc(f.cmds(), func(c string) bool {
		return strings.HasPrefix(c, "flatpak install --system --noninteractive -y --or-update flathub app/org.videolan.VLC/x86_64/stable")
	}) {
		t.Fatalf("commands: %v", f.cmds())
	}
	if !slices.Contains(s.tvRowIDs(), "flatpak:org.videolan.VLC") {
		t.Fatalf("row: %v", s.tvRowIDs())
	}
	_, out = admin.do("GET", "/api/system/hdmi/flatpak", nil)
	if vlc := flatpakAppsOf(out)["org.videolan.VLC"]; vlc["installed"] != true || vlc["inRow"] != true || vlc["version"] != "1.0" {
		t.Fatalf("VLC: %v", vlc)
	}

	// What the TV would start.
	code, out = admin.do("GET", "/api/system/hdmi/apps/flatpak:org.videolan.VLC/command", nil)
	if code != http.StatusOK || out["kind"] != "flatpak" {
		t.Fatalf("command: %d %v", code, out)
	}
	args := strings.Join(toStrings(out["args"]), " ")
	if !strings.Contains(args, `exec flatpak run --system "$1"`) || !strings.Contains(args, "strata-flatpak org.videolan.VLC") {
		t.Fatalf("args: %s", args)
	}

	// Permissions, plainly.
	code, out = admin.do("GET", "/api/system/hdmi/flatpak/apps/org.videolan.VLC/permissions", nil)
	if code != http.StatusOK || strings.Join(toStrings(out["items"]), ",") != "internet,sound,devices" {
		t.Fatalf("permissions: %d %v", code, out)
	}

	// Updates: the check, then one app.
	if code, out := admin.do("POST", "/api/system/hdmi/flatpak/check", nil); code != http.StatusOK || len(out["updates"].([]any)) != 1 {
		t.Fatalf("check: %d %v", code, out)
	}
	if code, _ := admin.do("POST", "/api/system/hdmi/flatpak/apps/tv.kodi.Kodi/update", nil); code != http.StatusNotFound {
		t.Fatalf("update of an app not installed: %d", code)
	}

	// A kids profile: never VLC, SuperTuxKart may.
	if code, _ := admin.do("POST", "/api/system/hdmi/profiles", map[string]any{"name": "Léa", "kids": true, "maxAge": 8, "apps": []string{"flatpak:org.videolan.VLC"}}); code != http.StatusBadRequest {
		t.Fatalf("VLC in a kids profile: %d", code)
	}
	if code, out := admin.do("POST", "/api/system/hdmi/profiles", map[string]any{"name": "Léa", "kids": true, "maxAge": 8, "apps": []string{"flatpak:net.supertuxkart.SuperTuxKart"}}); code != http.StatusOK {
		t.Fatalf("SuperTuxKart in a kids profile: %d %v", code, out)
	}

	// Removing it: out of the row, its data gone from the TV account.
	data := filepath.Join(kioskHome(), ".var", "app", "org.videolan.VLC")
	_ = os.MkdirAll(data, 0o755)
	code, out = admin.do("DELETE", "/api/system/hdmi/flatpak/apps/org.videolan.VLC", nil)
	if code != http.StatusOK {
		t.Fatalf("remove: %d %v", code, out)
	}
	if j := waitJobDone(t, s, out); j.Status != jobs.Success {
		t.Fatalf("remove job: %+v", j)
	}
	if slices.Contains(s.tvRowIDs(), "flatpak:org.videolan.VLC") {
		t.Fatal("still in the row")
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatal("its data stayed")
	}

	// Advanced mode: other apps of Flathub.
	_ = s.store.Update(func(st *store.State) error { st.UI.Level = store.UILevelAdvanced; return nil })
	flatpakApps = func() (map[string]flatpak.Info, time.Time) {
		return map[string]flatpak.Info{"org.example.Player": {ID: "org.example.Player", Name: "Player", License: "LicenseRef-proprietary"}}, time.Now()
	}
	if code, out := admin.do("GET", "/api/system/hdmi/flatpak/search?q=play", nil); code != http.StatusOK || len(out["apps"].([]any)) != 1 || out["apps"].([]any)[0].(map[string]any)["proprietary"] != true {
		t.Fatalf("search: %d %v", code, out)
	}
	if code, _ := admin.do("POST", "/api/system/hdmi/flatpak/apps/org.example.Missing/install", map[string]any{}); code != http.StatusNotFound {
		t.Fatalf("an app Flathub does not have: %d", code)
	}

	// Settings.
	if code, out := admin.do("PUT", "/api/system/hdmi/flatpak", map[string]any{"auto": false, "tv": false}); code != http.StatusOK || out["auto"] != false || out["tv"] != false {
		t.Fatalf("settings: %d %v", code, out)
	}
}

func toStrings(v any) []string {
	var out []string
	l, _ := v.([]any)
	for _, x := range l {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// The TV's store installs curated apps only, never from a kids profile,
// and not when an administrator turned it off.
func TestFlatpakFromTV(t *testing.T) {
	f := newFakeFlatpak(t)
	s, _, tv := tvProfilesFixture(t)
	oldSock := hdmi.ControlSocket
	hdmi.ControlSocket = filepath.Join(t.TempDir(), "none.sock")
	t.Cleanup(func() { hdmi.ControlSocket = oldSock })

	// The store lists the curated apps, to install.
	_, out := tv.do("GET", "/api/tv/apps", nil)
	var kodi map[string]any
	for _, x := range out["catalog"].([]any) {
		if a := x.(map[string]any); a["id"] == "flatpak:tv.kodi.Kodi" {
			kodi = a
		}
	}
	if kodi == nil || kodi["kind"] != "flatpak" || kodi["missing"] != "flatpak" || kodi["tvInstall"] != true || kodi["group"] != "flathub" {
		t.Fatalf("Kodi in the store: %v", kodi)
	}
	if code, out := tv.do("GET", "/api/tv/flatpak/tv.kodi.Kodi/permissions", nil); code != http.StatusOK || out["weak"] != false {
		t.Fatalf("permissions from the TV: %d %v", code, out)
	}
	if code, _ := tv.do("GET", "/api/tv/flatpak/org.example.Other.App/permissions", nil); code != http.StatusNotFound {
		t.Fatalf("permissions of a non-curated app: %d", code)
	}

	if err := s.flatpakFromTV("install", "flatpak:org.example.Other.App", "tv", nil); err == nil {
		t.Fatal("the TV installs a non-curated app")
	}
	if err := s.flatpakFromTV("install", "flatpak:tv.kodi.Kodi", "tv", &store.TVProfile{ID: "k", Kids: true}); err == nil {
		t.Fatal("a kids profile installs")
	}
	if err := s.flatpakFromTV("install", "flatpak:tv.kodi.Kodi", "tv", nil); err != nil {
		t.Fatalf("install from the TV: %v", err)
	}
	for i := 0; i < 200 && (flatpakBusy("tv.kodi.Kodi") != "" || !slices.Contains(s.tvRowIDs(), "flatpak:tv.kodi.Kodi")); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !slices.Contains(s.tvRowIDs(), "flatpak:tv.kodi.Kodi") {
		t.Fatalf("Kodi not added to the row: %v (%v)", s.tvRowIDs(), f.cmds())
	}
	l, err := s.tvLaunchFor("flatpak:tv.kodi.Kodi", "tv", nil)
	if err != nil || l.Kind != tvapps.KindFlatpak || l.Flatpak != "tv.kodi.Kodi" || l.Keys != "kodi" || l.Check() != nil {
		t.Fatalf("launch: %+v %v", l, err)
	}
	// A kids profile with it in its apps still cannot start it.
	if _, err := s.tvLaunchFor("flatpak:tv.kodi.Kodi", "tv", &store.TVProfile{ID: "k", Kids: true, Apps: []string{"flatpak:tv.kodi.Kodi"}}); err == nil {
		t.Fatal("a kids profile starts Kodi")
	}

	_ = s.store.Update(func(st *store.State) error { st.HDMI.Apps.NoFlatpakFromTV = true; return nil })
	if err := s.flatpakFromTV("uninstall", "flatpak:tv.kodi.Kodi", "tv", nil); err == nil {
		t.Fatal("the TV removes an app while it is turned off")
	}
}

// The other tests of the package never see the host's own Flatpak apps.
func init() { flatpakHas = func() bool { return false } }
