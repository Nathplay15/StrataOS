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

	"strataos/internal/store"
)

// appStoreServer: the warranty app (with a reminder due) and the App
// Center routes; the administrator has a password (asked again to delete
// an app's data).
func appStoreServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s, c := warrantyServer(t)
	s.appStoreRoutes()
	s.uiRoutes()
	hash, _ := hashPassword("Admin-Pass-1")
	_ = s.store.Update(func(st *store.State) error {
		st.User("admin").PasswordHash = hash
		return nil
	})
	return s, c
}

func appIDs(list []builtinAppState, want func(builtinAppState) bool) []string {
	out := []string{}
	for _, a := range list {
		if want(a) {
			out = append(out, a.ID)
		}
	}
	return out
}

// An upgraded NAS (no App Center record) keeps every app installed; an app
// its administrator had turned off stays installed but disabled.
func TestAppStoreUpgradeKeepsApps(t *testing.T) {
	s, c := appStoreServer(t)
	_ = s.store.Update(func(st *store.State) error { st.NotesApp.Off = true; return nil })
	states := s.builtinAppStates()
	if got := appIDs(states, func(a builtinAppState) bool { return !a.Installed }); len(got) != 0 {
		t.Fatalf("not installed after an upgrade: %v", got)
	}
	if got := appIDs(states, func(a builtinAppState) bool { return !a.Enabled }); !slices.Equal(got, []string{"notes"}) {
		t.Fatalf("disabled after an upgrade: %v", got)
	}
	set := s.appStoreSet()
	if len(set.Removed) != 0 || !slices.Equal(set.Disabled, []string{"notes"}) {
		t.Fatalf("installed set: %+v", set)
	}
	_, ui := c["alice"].do("GET", "/api/ui", nil)
	if !strings.Contains(strings.Join(anyStrings(ui["appsOff"]), ","), "notes") || len(anyStrings(ui["notInstalled"])) != 0 {
		t.Fatalf("ui: %v", ui)
	}
}

// A new NAS installs the starter set only; the others are offered.
func TestAppStoreNewNAS(t *testing.T) {
	var st store.State
	newNASDefaults(&st)
	for _, a := range builtinApps {
		if st.AppStore.Installed(a.ID) != a.Starter {
			t.Errorf("%s: installed %v on a new NAS, starter %v", a.ID, st.AppStore.Installed(a.ID), a.Starter)
		}
	}
	if st.AppStore.Installed("files") {
		// Not an app of the store: always there.
	} else {
		t.Error("files not installed")
	}
	if !slices.IsSorted(st.AppStore.Removed) {
		t.Error("removed list not sorted")
	}
}

// Uninstalling: the API answers 404 to everyone, the reminders stop, the
// icon leaves the desktops, the data stays; installing again finds it.
func TestAppStoreUninstallKeepsData(t *testing.T) {
	s, c := appStoreServer(t)
	end := time.Now().AddDate(0, 0, 5).Format(time.DateOnly)
	if code, _ := c["alice"].do("POST", "/api/warranty", map[string]any{"name": "Phone", "warrantyEnd": end}); code != http.StatusOK {
		t.Fatalf("add: %d", code)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.User("alice").Desktop = map[string][2]int{"warranty": {1, 2}, "files": {0, 0}}
		st.User("alice").DesktopGroups = &[]store.DesktopGroup{{ID: "home", Name: "Home", Apps: []string{"warranty", "notes"}}}
		return nil
	})
	if code, _ := c["alice"].do("POST", "/api/store/builtin/warranty/uninstall", map[string]any{}); code != http.StatusForbidden {
		t.Fatalf("user uninstall: %d", code)
	}
	if code, out := c["admin"].do("POST", "/api/store/builtin/warranty/uninstall", map[string]any{}); code != http.StatusOK {
		t.Fatalf("uninstall: %d %v", code, out)
	}
	for _, who := range []string{"alice", "admin"} {
		code, out := c[who].do("GET", "/api/warranty", nil)
		if code != http.StatusNotFound || out["error"] != "app not installed" {
			t.Fatalf("%s after uninstall: %d %v", who, code, out)
		}
	}
	if n := s.warrantyRemind(time.Now()); n != 0 {
		t.Fatalf("reminders of an uninstalled app: %d", n)
	}
	s.store.Read(func(st *store.State) {
		u := st.User("alice")
		if _, ok := u.Desktop["warranty"]; ok || len(u.Desktop) != 1 {
			t.Errorf("desktop: %v", u.Desktop)
		}
		if g := (*u.DesktopGroups)[0].Apps; !slices.Equal(g, []string{"notes"}) {
			t.Errorf("group: %v", g)
		}
	})
	_, ui := c["admin"].do("GET", "/api/ui", nil)
	if !slices.Contains(anyStrings(ui["notInstalled"]), "warranty") || !slices.Contains(anyStrings(ui["appsOff"]), "warranty") {
		t.Fatalf("ui: %v", ui)
	}
	if _, err := os.Stat(s.warrantyDir()); err != nil {
		t.Fatalf("data deleted without asking: %v", err)
	}
	if code, _ := c["admin"].do("POST", "/api/store/builtin/warranty/install", nil); code != http.StatusOK {
		t.Fatalf("install: %d", code)
	}
	_, list := c["alice"].do("GET", "/api/warranty", nil)
	if !strings.Contains(fmtAny(list), "Phone") {
		t.Fatalf("data after reinstall: %v", list)
	}
	if n := s.warrantyRemind(time.Now()); n != 1 {
		t.Fatalf("reminders after reinstall: %d", n)
	}
}

// Deleting the data asks for the password again; then the app starts empty.
func TestAppStoreUninstallDeletesData(t *testing.T) {
	s, c := appStoreServer(t)
	_, _ = c["alice"].do("POST", "/api/warranty", map[string]any{"name": "Phone"})
	for _, pw := range []string{"", "wrong"} {
		code, out := c["admin"].do("POST", "/api/store/builtin/warranty/uninstall", map[string]any{"deleteData": true, "password": pw})
		if code != http.StatusBadRequest || out["error"] != "incorrect password" {
			t.Fatalf("password %q: %d %v", pw, code, out)
		}
	}
	if !s.appInstalled("warranty") {
		t.Fatal("uninstalled despite a wrong password")
	}
	if code, out := c["admin"].do("POST", "/api/store/builtin/warranty/uninstall", map[string]any{"deleteData": true, "password": "Admin-Pass-1"}); code != http.StatusOK {
		t.Fatalf("uninstall: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(s.dataDir, "warranty")); !os.IsNotExist(err) {
		t.Fatalf("data kept: %v", err)
	}
	_, _ = c["admin"].do("POST", "/api/store/builtin/warranty/install", nil)
	code, list := c["alice"].do("GET", "/api/warranty", nil)
	if code != http.StatusOK || strings.Contains(fmtAny(list), "Phone") {
		t.Fatalf("after reinstall: %d %v", code, list)
	}
}

// Turning off keeps the app installed: its own switch for the apps that
// have one, the store's for the others (refused with 403, on again at once).
func TestAppStoreDisable(t *testing.T) {
	s, c := appStoreServer(t)
	s.agendaRoutes()
	if code, _ := c["admin"].do("POST", "/api/store/builtin/warranty/disable", nil); code != http.StatusOK {
		t.Fatal("disable")
	}
	s.store.Read(func(st *store.State) {
		if !st.WarrantyApp.Off || !st.AppStore.Installed("warranty") {
			t.Error("warranty: own switch not used")
		}
	})
	if code, _ := c["alice"].do("GET", "/api/warranty", nil); code != http.StatusForbidden {
		t.Fatalf("disabled warranty: %d", code)
	}
	_, _ = c["admin"].do("POST", "/api/store/builtin/agenda/disable", nil)
	if code, _ := c["alice"].do("GET", "/api/agenda/calendars", nil); code != http.StatusForbidden {
		t.Fatalf("disabled agenda: %d", code)
	}
	if s.appGate(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/agenda/settings", nil)) {
		t.Fatal("agenda settings refused")
	}
	_, ui := c["alice"].do("GET", "/api/ui", nil)
	if off := anyStrings(ui["appsOff"]); !slices.Contains(off, "agenda") || !slices.Contains(off, "warranty") {
		t.Fatalf("appsOff: %v", off)
	}
	_, _ = c["admin"].do("POST", "/api/store/builtin/agenda/enable", nil)
	_, _ = c["admin"].do("POST", "/api/store/builtin/warranty/enable", nil)
	if code, _ := c["alice"].do("GET", "/api/warranty", nil); code != http.StatusOK {
		t.Fatalf("enabled warranty: %d", code)
	}
	if code, _ := c["alice"].do("GET", "/api/agenda/calendars", nil); code == http.StatusForbidden {
		t.Fatalf("enabled agenda: %d", code)
	}
	// Turning off an app that is not installed: 404.
	_, _ = c["admin"].do("POST", "/api/store/builtin/news/uninstall", nil)
	if code, _ := c["admin"].do("POST", "/api/store/builtin/news/disable", nil); code != http.StatusNotFound {
		t.Fatalf("disable a removed app: %d", code)
	}
}

// The core of the NAS cannot be uninstalled.
func TestAppStoreSystemApps(t *testing.T) {
	_, c := appStoreServer(t)
	for _, id := range []string{"files", "storage", "control", "users", "backup"} {
		code, out := c["admin"].do("POST", "/api/store/builtin/"+id+"/uninstall", nil)
		if code != http.StatusBadRequest || !strings.Contains(fmtAny(out), "part of the system") {
			t.Fatalf("%s: %d %v", id, code, out)
		}
	}
}

// Paths kept open while an app is removed: photo thumbnails (Files uses
// them), the family albums (an app of their own), the settings.
func TestAppStoreGate(t *testing.T) {
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error { st.AppStore.Removed = []string{"photos", "notes"}; return nil })
	gated := func(p string) bool {
		return s.appGate(httptest.NewRecorder(), httptest.NewRequest("GET", p, nil))
	}
	for p, want := range map[string]bool{
		"/api/photos": true, "/api/photos/people": true, "/api/photos/thumb": false, "/api/photos/settings": false,
		"/api/photos/albums": false, "/api/photosx": false, "/api/notes/1": true, "/api/notes/settings": false,
		"/api/notesapp": false, "/api/warranty": false, "/api/files": false, "/notes": false,
	} {
		if got := gated(p); got != want {
			t.Errorf("%s: gated %v, want %v", p, got, want)
		}
	}
}

// The configuration backup carries the installed set; applying it
// installs and removes apps (never deleting data).
func TestAppStoreApply(t *testing.T) {
	s, c := appStoreServer(t)
	want := store.AppStore{Removed: []string{"kitty", "warranty"}, Disabled: []string{"agenda", "notes"}}
	if code, out := c["admin"].do("PUT", "/api/store/apps", want); code != http.StatusOK {
		t.Fatalf("put: %d %v", code, out)
	}
	if got := s.appStoreSet(); !slices.Equal(got.Removed, want.Removed) || !slices.Equal(got.Disabled, want.Disabled) {
		t.Fatalf("applied: %+v", got)
	}
	cfg, _ := s.currentConfig(false)
	if cfg.Apps == nil || !slices.Equal(cfg.Apps.Removed, want.Removed) {
		t.Fatalf("config backup: %+v", cfg.Apps)
	}
	if code, _ := c["admin"].do("PUT", "/api/store/apps", store.AppStore{}); code != http.StatusOK {
		t.Fatal("put back")
	}
	if got := s.appStoreSet(); len(got.Removed)+len(got.Disabled) != 0 {
		t.Fatalf("all back: %+v", got)
	}
}

func fmtAny(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
