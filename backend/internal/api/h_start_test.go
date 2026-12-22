package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

// The getting-started list: never on an upgraded NAS, ticked from the real
// state, hidden by an administrator; and the two-factor setup step waits
// for the storage on a new NAS.
func TestGettingStarted(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	s.startRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin", CreatedAt: time.Now()}, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	adm := s.sessions.create("admin", "admin", "127.0.0.1", time.Hour)
	usr := s.sessions.create("alice", "user", "127.0.0.1", time.Hour)
	call := func(tok, method, path, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		req.Header.Set("X-Strata", "1")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		var m map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		return rec.Code, m
	}
	if _, m := call(adm, "GET", "/api/ui/start", ""); m["show"] != false {
		t.Fatalf("upgraded NAS shows the list: %v", m)
	}
	if code, _ := call(usr, "GET", "/api/ui/start", ""); code != http.StatusForbidden {
		t.Errorf("list given to a user: %d", code)
	}
	_ = s.store.Update(func(st *store.State) error { st.UI.Start = "show"; return nil })
	_, m := call(adm, "GET", "/api/ui/start", "")
	if m["show"] != true || m["storage"] != false || m["share"] != false || m["user"] != true || m["backup"] != false || m["notifications"] != false || m["done"] != false {
		t.Fatalf("new NAS: %v", m)
	}
	// Two-factor setup: not before the storage on a new NAS.
	if _, me := call(adm, "GET", "/api/me", ""); me["twoFactorPrompt"] != nil {
		t.Errorf("two-factor step before any storage: %v", me["twoFactorPrompt"])
	}
	s.store.Read(func(st *store.State) {
		if !st.User("admin").TwoFactorPrompted.IsZero() {
			t.Error("grace period started while the step waits")
		}
	})
	_ = s.store.Update(func(st *store.State) error {
		st.Volumes = append(st.Volumes, &store.Volume{ID: "v", Name: "volume1"})
		st.Shares = append(st.Shares, &store.Share{Name: "Photos"})
		st.Backups = append(st.Backups, &store.BackupTask{ID: "b", Name: "usb", Enabled: true, History: []store.ScheduleRun{{Status: "failed"}}})
		st.Settings.NtfyURL = "https://ntfy.sh/strata-test"
		return nil
	})
	// A backup that never worked protects nothing yet: the step stays open.
	if _, m := call(adm, "GET", "/api/ui/start", ""); m["backup"] != false {
		t.Fatalf("failing backup ticked: %v", m)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Backups[0].History = append([]store.ScheduleRun{{Status: "success"}}, st.Backups[0].History...)
		return nil
	})
	if _, me := call(adm, "GET", "/api/me", ""); me["twoFactorPrompt"] == nil || me["twoFactorPrompt"].(map[string]any)["show"] != true {
		t.Errorf("two-factor step not shown once the storage exists: %v", me["twoFactorPrompt"])
	}
	_, m = call(adm, "GET", "/api/ui/start", "")
	if m["storage"] != true || m["share"] != true || m["backup"] != true || m["notifications"] != true || m["done"] != false {
		t.Fatalf("steps not ticked: %v", m)
	}
	if code, _ := call(usr, "PUT", "/api/ui/start", `{"hidden":true}`); code != http.StatusForbidden {
		t.Errorf("user hid the list: %d", code)
	}
	if _, m := call(adm, "PUT", "/api/ui/start", `{"hidden":true}`); m["show"] != false {
		t.Errorf("not hidden: %v", m)
	}
	// Five steps done, the four new ones open: shown again on request.
	if _, m := call(adm, "PUT", "/api/ui/start", `{"hidden":false}`); m["show"] != true || m["done"] != false {
		t.Errorf("not shown again: %v", m)
	}
	if code, _ := call(adm, "PUT", "/api/ui/start", `{"skip":"storage"}`); code != http.StatusBadRequest {
		t.Errorf("a core step skipped: %d", code)
	}
	// Skipping the phone app skips its photo backup too; the list hides
	// itself once every step is ticked or skipped.
	for _, id := range []string{"phoneApp", "usbCopy"} {
		if _, m := call(adm, "PUT", "/api/ui/start", `{"skip":"`+id+`"}`); m["show"] != true {
			t.Fatalf("hidden before the end (%s): %v", id, m)
		}
	}
	_, m = call(adm, "PUT", "/api/ui/start", `{"skip":"remoteAccess"}`)
	if m["show"] != false || m["done"] != true || len(m["skipped"].([]any)) != 3 {
		t.Fatalf("done list still shown: %v", m)
	}
	if _, m := call(adm, "PUT", "/api/ui/start", `{"unskip":"phoneApp"}`); m["show"] != true || m["done"] != false || m["phoneApp"] != false {
		t.Fatalf("unskipped step: %v", m)
	}
}

// The four steps of 0.19.1, ticked from the NAS: a paired phone (not a
// computer or a browser), a file its app sent, a backup that worked on a
// USB disk (plugged in or not).
func TestGettingStartedPhoneAndUSB(t *testing.T) {
	s := newTestServer(t)
	s.startRoutes()
	old := onUSBDisk
	onUSBDisk = func(dest string) bool { return strings.HasPrefix(dest, "/srv/strata/sdx/") }
	t.Cleanup(func() { onUSBDisk = old })
	_ = s.store.Update(func(st *store.State) error {
		st.UI.Start = "show"
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin", MobileDevices: []store.MobileDevice{{ID: "pc", Kind: "desktop"}, {ID: "web", Browser: true}}})
		st.Volumes = append(st.Volumes, &store.Volume{ID: "u", Name: "usb", MountPoint: "/srv/strata/usb", USB: true})
		st.Backups = append(st.Backups, &store.BackupTask{ID: "b", Enabled: true, DestType: "local", DestPath: "/srv/strata/data/copy", History: []store.ScheduleRun{{Status: "success"}}})
		return nil
	})
	l := s.startList()
	if l.PhoneApp || l.PhoneBackup || l.USBCopy || !l.Backup {
		t.Fatalf("computer, browser or internal copy counted: %+v", l)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Users[0].MobileDevices = append(st.Users[0].MobileDevices, store.MobileDevice{ID: "phone", Kind: "android"})
		st.Backups[0].DestPath = "/srv/strata/usb/NAS"
		return nil
	})
	if l = s.startList(); !l.PhoneApp || l.PhoneBackup || !l.USBCopy {
		t.Fatalf("phone or USB copy not ticked: %+v", l)
	}
	s.notePhoneUpload("admin", "pc")
	if l = s.startList(); l.PhoneBackup {
		t.Fatal("a computer's upload ticked the photo backup")
	}
	s.notePhoneUpload("admin", "phone")
	if l = s.startList(); !l.PhoneBackup {
		t.Fatal("photo backup not ticked")
	}
	// A USB disk found at run time (not yet known as such).
	_ = s.store.Update(func(st *store.State) error { st.Backups[0].DestPath = "/srv/strata/sdx/NAS"; return nil })
	if l = s.startList(); !l.USBCopy {
		t.Fatal("USB disk at run time not seen")
	}
	if usbVolumeHolds([]*store.Volume{{MountPoint: "/srv/strata/usb", USB: true}}, "/srv/strata/usb2/x") {
		t.Error("a neighbour folder taken for the USB disk")
	}
}

// An administrator of an older NAS (or one created long ago) is prompted
// as before, storage or not.
func TestTwoFactorPromptOldAdmin(t *testing.T) {
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin", CreatedAt: time.Now().Add(-4 * 24 * time.Hour)})
		return nil
	})
	if p := s.twoFactorPrompt("admin", false, ""); p == nil || !p.Show {
		t.Fatalf("old admin not prompted: %+v", p)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.User("admin").CreatedAt = time.Now()
		st.TwoFactor.Require = true
		return nil
	})
	if p := s.twoFactorPrompt("admin", false, ""); p == nil || !p.Show {
		t.Fatalf("required policy delayed: %+v", p)
	}
}

// The advisor's key follows the settings it reads, not the time.
func TestAdvisorKey(t *testing.T) {
	s := newTestServer(t)
	k1 := s.advisorKey()
	if k2 := s.advisorKey(); k1 != k2 {
		t.Fatalf("key not stable: %s %s", k1, k2)
	}
	_ = s.store.Update(func(st *store.State) error { st.Guard.Config.Enabled = true; return nil })
	k3 := s.advisorKey()
	if k3 == k1 {
		t.Error("address blocking change not seen")
	}
	_ = s.store.Update(func(st *store.State) error { st.Updates.Security = store.UpdateInstall; return nil })
	if s.advisorKey() == k3 {
		t.Error("security updates change not seen")
	}
}

// A new NAS: updates installed automatically at 3 AM and address blocking
// on, never blocking the local network.
func TestNewNASDefaults(t *testing.T) {
	var st store.State
	newNASDefaults(&st)
	u, g := st.Updates, st.Guard.Config
	if u.Strata != store.UpdateInstall || u.Security != store.UpdateInstall || u.System != store.UpdateInstall || u.Containers != store.UpdateOff || u.Hour != 3 || u.Reboot {
		t.Errorf("updates: %+v", u)
	}
	if !g.Enabled || !g.NeverLAN || g.MaxFailures != 5 || g.WindowMin != 10 || g.BlockMin != 60 {
		t.Errorf("address blocking: %+v", g)
	}
	if err := g.Validate(); err != nil {
		t.Error(err)
	}
}
