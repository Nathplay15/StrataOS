package api

// The TV apps stay up to date (0.17): the list of apps updates itself every
// day from the StrataOS website (signed with the archive key, see
// tvapps/update.go) and on demand from the TV's store; the Widevine module
// is checked every week and replaced when Google has a newer one; APK files
// added to Android from a NAS folder are installed again when a newer
// version of the same app is put in that folder. Web apps are always the
// latest by nature; Kodi, RetroArch and Waydroid are Debian packages,
// updated with the system.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/tvapps"
	"strataos/internal/waydroid"
	"strataos/internal/widevine"
)

// widevineEvery: how often the Widevine module is checked.
const widevineEvery = 7 * 24 * time.Hour

// tvCheckMu: one check of the app list at a time; tvLastAsk: the last check
// asked from the store (at most one a minute).
var (
	tvCheckMu sync.Mutex
	tvLastAsk time.Time
)

// tvCheckCatalog checks the published app list now.
func (s *Server) tvCheckCatalog(ctx context.Context) (tvapps.Result, error) {
	tvCheckMu.Lock()
	defer tvCheckMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	res, err := s.tvCatalog().Check(ctx, &http.Client{Timeout: 60 * time.Second}, s.tvRowIDs())
	if err != nil {
		slog.Info("tv apps: app list not updated", "err", err)
	} else if res.Updated {
		slog.Info("tv apps: new app list", "version", res.Version, "added", res.Added)
		tvAppsChanged()
	}
	return res, err
}

// widevineCheck is the state of the weekly Widevine check.
type widevineCheck struct {
	Checked time.Time `json:"checked,omitzero"`
	Latest  string    `json:"latest"`
	Updated time.Time `json:"updated,omitzero"`
	Error   string    `json:"error"`
}

func (s *Server) widevineCheckFile() string { return filepath.Join(s.dataDir, "widevine-check.json") }

func (s *Server) widevineChecked() widevineCheck {
	var c widevineCheck
	if b, err := os.ReadFile(s.widevineCheckFile()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

// widevineWeekly replaces the Widevine module by Google's newer one, once
// a week (amd64; on a Raspberry Pi APT updates libwidevinecdm0).
func (s *Server) widevineWeekly(ctx context.Context, force bool) (widevineCheck, error) {
	c := s.widevineChecked()
	if widevine.Installed() == "" || widevineStatus().Method != "google" || (!force && time.Since(c.Checked) < widevineEvery) {
		return c, nil
	}
	componentMu.Lock()
	defer componentMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	latest, done, err := widevine.Update(ctx, widevine.Client(), s.widevineUpdateURL(), func(f string, a ...any) { slog.Info("widevine: "+f, a...) })
	c.Checked, c.Error = time.Now().UTC().Truncate(time.Second), ""
	if latest != "" {
		c.Latest = latest
	}
	if err != nil {
		c.Error = err.Error()
		slog.Warn("widevine: not updated", "err", err)
	}
	if done {
		c.Updated = c.Checked
		slog.Info("widevine: updated", "version", latest)
		tvAppsChanged()
	}
	if b, jerr := json.Marshal(c); jerr == nil {
		_ = os.WriteFile(s.widevineCheckFile(), b, 0o644)
	}
	return c, err
}

// tvUpdatesLoop: every day, the app list (unless turned off), the Widevine
// module (weekly), the TV components (APT, when they are installed) and the
// APK files of Android, and the apps from Flathub.
func (s *Server) tvUpdatesLoop() {
	time.Sleep(7 * time.Minute)
	for {
		ctx := context.Background()
		if !s.hdmiSettings().Apps.NoCatalogUpdate {
			_, _ = s.tvCheckCatalog(ctx)
		}
		_, _ = s.widevineWeekly(ctx, false)
		c, _ := s.tvComponentsCheck(ctx, false)
		if c.Auto && len(c.Updates) > 0 {
			pkgs := make([]string, 0, len(c.Updates))
			for _, u := range c.Updates {
				pkgs = append(pkgs, u.Name)
			}
			slog.Info("tv components: updating by themselves", "packages", pkgs)
			_ = s.jobs.Start("install", "Update the TV components", "", func(ctx context.Context, j *jobs.Job) error {
				componentMu.Lock()
				defer componentMu.Unlock()
				j.SetProgress(-1)
				return s.tvComponentsInstall(ctx, pkgs, j.Logf)
			})
		}
		s.flatpakDaily(ctx)
		if s.hdmiSettings().Apps.Android {
			if n := waydroid.QueueUpdates(); n > 0 {
				slog.Info("android: newer APK files queued", "count", n)
			}
		}
		time.Sleep(24 * time.Hour)
	}
}

// tvUpdatesView is what the settings show about the updates.
func (s *Server) tvUpdatesView() map[string]any {
	m := s.tvCatalog().Meta()
	return map[string]any{
		"auto": !s.hdmiSettings().Apps.NoCatalogUpdate, "version": m.Version, "source": m.Source,
		"updated": isoOrEmpty(m.Updated), "checked": isoOrEmpty(m.Checked), "error": m.Error, "apps": len(s.tvCatalog().Current().Apps),
		"widevine": s.widevineChecked(),
	}
}

// tvAskCheck is "Check for new apps", from the TV's store (on its channel)
// or the settings: at most one real check a minute, except for an
// administrator.
func (s *Server) tvAskCheck(ctx context.Context, admin bool) map[string]any {
	tvCheckMu.Lock()
	recent := !admin && time.Since(tvLastAsk) < time.Minute
	if !recent {
		tvLastAsk = time.Now()
	}
	tvCheckMu.Unlock()
	if recent {
		m := s.tvCatalog().Meta()
		return map[string]any{"version": m.Version, "updated": false, "added": 0, "error": m.Error, "apps": len(s.tvCatalog().Current().Apps)}
	}
	res, err := s.tvCheckCatalog(ctx)
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	return map[string]any{"version": res.Version, "updated": res.Updated, "added": res.Added, "error": msg, "apps": len(s.tvCatalog().Current().Apps)}
}

func (s *Server) hdmiAppsUpdateRoutes() {
	// "Check for new apps" (the settings; the TV asks on its channel).
	s.user("POST /api/tv/apps/check", func(r *http.Request) (any, error) {
		return s.tvAskCheck(r.Context(), isAdmin(r)), nil
	})
	// Check Widevine now (the weekly check, at once).
	s.admin("POST /api/system/hdmi/widevine/check", func(r *http.Request) (any, error) {
		if widevine.Installed() == "" {
			return nil, badRequest("protected video is not turned on")
		}
		if widevineStatus().Method != "google" {
			return map[string]any{"installed": widevine.Installed(), "latest": "", "error": ""}, nil
		}
		s.audit(r, "system", "Checking for a newer Widevine")
		return s.jobs.Start("install", "Update protected video (Widevine)", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			j.SetProgress(-1)
			_, err := s.widevineWeekly(ctx, true)
			return err
		}), nil
	})
}

// isoOrEmpty: a date, or "" for never.
func isoOrEmpty(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
