package api

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strataos/internal/components"
	"strataos/internal/hdmi"
)

func TestTVComponentsRoutes(t *testing.T) {
	s := newTestServer(t)
	s.hdmiRoutes()
	addTestUsers(s)
	oldSock := hdmi.ControlSocket
	hdmi.ControlSocket = filepath.Join(t.TempDir(), "none.sock") // no runner: no TV
	t.Cleanup(func() { hdmi.ControlSocket = oldSock })
	admin := albumClient(t, s, "admin", "admin")

	oldCache, oldUpd := components.AptCache, components.AptUpdate
	components.AptUpdate = func() error { return nil }
	components.AptCache = func(pkg string) (string, error) {
		if pkg == "kodi" {
			return "kodi:\n  Installed: 21.1+dfsg-1\n  Candidate: 22.0+dfsg-1\n", nil
		}
		return pkg + ":\n  Installed: (none)\n  Candidate: (none)\n", nil
	}
	t.Cleanup(func() { components.AptCache, components.AptUpdate = oldCache, oldUpd })
	// The install is recorded, never run (no real apt-get install).
	var mu sync.Mutex
	var installs [][]string
	oldInstall := tvAptInstall
	tvAptInstall = func(_ context.Context, names []string) error {
		mu.Lock()
		defer mu.Unlock()
		installs = append(installs, slices.Clone(names))
		return nil
	}
	t.Cleanup(func() { tvAptInstall = oldInstall })

	// GET before any check: 200, no updates.
	w := admin.req("GET", "/api/system/hdmi/components", nil)
	if w.Code != 200 {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}

	// Force a check: kodi has a newer candidate.
	w = admin.req("POST", "/api/system/hdmi/components/check", nil)
	if w.Code != 200 {
		t.Fatalf("check: %d %s", w.Code, w.Body.String())
	}
	var st struct {
		Checked string                 `json:"checked"`
		Error   string                 `json:"error"`
		Updates []components.PkgUpdate `json:"updates"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Error != "" || len(st.Updates) != 1 || st.Updates[0].Name != "kodi" {
		t.Errorf("status: %+v", st)
	}
	// A second check within the day is throttled (no new apt run).
	w = admin.req("POST", "/api/system/hdmi/components/check", nil)
	if w.Code != 200 {
		t.Fatalf("check2: %d %s", w.Code, w.Body.String())
	}

	// Update with a package that is not a TV component: refused.
	w = admin.req("POST", "/api/system/hdmi/components/update", map[string]any{"packages": []string{"evil-package"}})
	if w.Code != 400 {
		t.Fatalf("evil package accepted: %d %s", w.Code, w.Body.String())
	}
	// Update with the right one: a job starts (apt-get itself may fail in
	// the test environment; the route must accept and start it).
	w = admin.req("POST", "/api/system/hdmi/components/update", map[string]any{"packages": []string{"kodi"}})
	if w.Code != 200 {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	// Default (no packages): uses the checked updates.
	w = admin.req("POST", "/api/system/hdmi/components/update", map[string]any{})
	if w.Code != 200 {
		t.Fatalf("update default: %d %s", w.Code, w.Body.String())
	}

	// Both update jobs install kodi, and only kodi.
	var got [][]string
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		mu.Lock()
		got = slices.Clone(installs)
		mu.Unlock()
		if len(got) >= 2 {
			break
		}
	}
	if len(got) != 2 || !slices.Equal(got[0], []string{"kodi"}) || !slices.Equal(got[1], []string{"kodi"}) {
		t.Errorf("installs: %v", got)
	}

	// The auto switch goes through the apps settings and shows in GET apps.
	w = admin.req("PUT", "/api/system/hdmi/apps", map[string]any{"autoComponents": true})
	if w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	if !s.hdmiSettings().Apps.AutoComponents {
		t.Error("AutoComponents not saved")
	}
	w = admin.req("GET", "/api/system/hdmi/apps", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"auto":true`) {
		t.Fatalf("get apps: %d %s", w.Code, w.Body.String())
	}
}
