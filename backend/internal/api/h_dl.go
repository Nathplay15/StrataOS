package api

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"strataos/internal/dl"
	"strataos/internal/store"
)

// Download manager (roadmap 0.18): aria2 as a component, driven over its
// loopback RPC API. Users add downloads (addresses, magnet links, .torrent
// files) into a folder of a share they can write to; administrators set the
// folder, the limits (with an optional night window), the watched feeds and
// enable the service in the settings of the page.

// dlAbs validates a NAS storage path and checks the caller may write there.
func (s *Server) dlAbs(r *http.Request, rel string) (string, error) {
	if rel == "" {
		return "", badRequest("choose the download folder")
	}
	t, err := s.locateFor(userOf(r), isAdmin(r), rel)
	if err != nil {
		return "", err
	}
	if !t.acc.write {
		return "", errForbidden
	}
	return t.abs, nil
}

// dlDefaultDir returns the settings' folder resolved, or an error telling to set it.
func (s *Server) dlDefaultDir(r *http.Request) (string, error) {
	var dir string
	s.store.Read(func(st *store.State) { dir = st.Settings.Downloads.Dir })
	if dir == "" {
		return "", &Error{Status: http.StatusConflict, Msg: "no download folder is set: an administrator sets it in the settings of this page"}
	}
	return s.dlAbs(r, dir)
}

func (s *Server) dlRoutes() {
	// The whole state of the queue, for the Downloads page.
	s.user("GET /api/downloads", func(r *http.Request) (any, error) {
		out := map[string]any{"installed": dl.Installed(), "running": false, "stats": nil, "active": []dl.Status{}, "waiting": []dl.Status{}, "stopped": []dl.Status{}}
		s.store.Read(func(st *store.State) { out["settings"] = st.Settings.Downloads })
		if !dl.Installed() {
			return out, nil
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		if _, err := dl.Version(ctx); err != nil {
			return out, nil // the service is off: only the settings matter
		}
		out["running"] = true
		if st, err := dl.GlobalStats(ctx); err == nil {
			out["stats"] = st
		}
		if a, err := dl.Active(ctx); err == nil {
			out["active"] = a
		}
		if w, err := dl.Waiting(ctx, 0, 100); err == nil {
			out["waiting"] = w
		}
		if st, err := dl.Stopped(ctx, 0, 50); err == nil {
			out["stopped"] = st
		}
		return out, nil
	})

	// Add one download: addresses (several = mirrors), a magnet link, or a
	// base64 .torrent file. dir is optional (the default folder).
	s.user("POST /api/downloads", func(r *http.Request) (any, error) {
		if !dl.Installed() {
			return nil, &Error{Status: http.StatusConflict, Msg: "the download manager is not installed: an administrator installs the component in Settings"}
		}
		var req struct {
			URIs    []string `json:"uris"`
			Torrent string   `json:"torrent"` // base64 .torrent file
			Dir     string   `json:"dir"`
			Out     string   `json:"out"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.URIs = cleanURIs(req.URIs)
		if len(req.URIs) == 0 && req.Torrent == "" {
			return nil, badRequest("give an address, a magnet link or a .torrent file")
		}
		if len(req.URIs) > 20 {
			return nil, badRequest("20 addresses at most per request")
		}
		if req.Out != "" && (strings.ContainsAny(req.Out, "/\\\x00") || strings.Contains(req.Out, "..")) {
			return nil, badRequest("invalid file name")
		}
		dir := req.Dir
		abs, err := s.dlAbs(r, dir)
		if err != nil {
			if dir != "" {
				return nil, err
			}
			abs, err = s.dlDefaultDir(r)
			if err != nil {
				return nil, err
			}
		}
		// The queue is not endless: refuse to pile up when it is full.
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if st, err := dl.GlobalStats(ctx); err == nil {
			if n := atoi(st.NumActive) + atoi(st.NumWaiting); n >= 200 {
				return nil, &Error{Status: http.StatusTooManyRequests, Msg: "the download queue is full (200 downloads waiting or active): finish or remove some first"}
			}
		}
		var useYTDLP bool
		s.store.Read(func(st *store.State) { useYTDLP = st.Settings.Downloads.UseYTDLP })
		if req.Torrent != "" {
			raw, err := base64.StdEncoding.DecodeString(req.Torrent)
			if err != nil || len(raw) == 0 || len(raw) > 10<<20 {
				return nil, badRequest("invalid .torrent file (base64, 10 MB at most)")
			}
			gid, err := dl.AddTorrent(ctx, base64.StdEncoding.EncodeToString(raw), abs)
			if err != nil {
				return nil, err
			}
			s.audit(r, "downloads", "Torrent added ("+gid+") into "+dir)
			return map[string]any{"gid": gid, "added": 1}, nil
		}
		// Each address is its own download (several addresses are NOT mirrors
		// here: a pasted list usually holds different files).
		gids := make([]string, 0, len(req.URIs))
		for _, u := range req.URIs {
			if useYTDLP && dl.NeedsYTDLP(u) && dl.YTDLPInstalled() {
				if d, err := dl.Resolve(ctx, u); err == nil {
					u = d
				}
				// On failure the raw address is tried anyway.
			}
			out := ""
			if len(req.URIs) == 1 {
				out = req.Out // the rename applies to a single download only
			}
			gid, err := dl.AddURI(ctx, []string{u}, abs, out)
			if err != nil {
				return nil, err
			}
			gids = append(gids, gid)
		}
		s.audit(r, "downloads", fmt.Sprintf("%d download(s) added into %s", len(gids), dir))
		return map[string]any{"gid": gids[0], "added": len(gids)}, nil
	})

	// Pause, resume or remove one download.
	s.user("POST /api/downloads/{gid}/pause", func(r *http.Request) (any, error) {
		if err := dl.Pause(r.Context(), r.PathValue("gid")); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})
	s.user("POST /api/downloads/{gid}/unpause", func(r *http.Request) (any, error) {
		if err := dl.Unpause(r.Context(), r.PathValue("gid")); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})
	s.user("POST /api/downloads/{gid}/remove", func(r *http.Request) (any, error) {
		force := r.URL.Query().Get("force") == "1"
		if err := dl.Remove(r.Context(), r.PathValue("gid"), force); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})
	// Purge the finished/error list.
	s.user("POST /api/downloads/purge", func(r *http.Request) (any, error) {
		if err := dl.Purge(r.Context()); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})

	// Settings: administrators only (the folder, the limits, the feeds).
	s.admin("GET /api/downloads/settings", func(r *http.Request) (any, error) {
		var set store.DLSettings
		s.store.Read(func(st *store.State) { set = st.Settings.Downloads })
		return map[string]any{"settings": set, "installed": dl.Installed(), "ytdlpInstalled": dl.YTDLPInstalled(), "running": dl.Running()}, nil
	})
	s.admin("PUT /api/downloads/settings", func(r *http.Request) (any, error) {
		var req struct {
			store.DLSettings
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		set := req.DLSettings
		if err := validateDLSettings(s, &set); err != nil {
			return nil, err
		}
		abs, err := s.dlAbs(r, set.Dir)
		if err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error {
			st.Settings.Downloads = set
			return nil
		}); err != nil {
			return nil, err
		}
		if dl.Installed() {
			if err := dl.Apply(r.Context(), set, abs); err != nil {
				return nil, &Error{Status: http.StatusBadGateway, Msg: "the download manager could not be (re)started: " + err.Error()}
			}
		}
		s.audit(r, "downloads", "Download manager settings saved")
		return map[string]any{"ok": true}, nil
	})

	// The background loop: apply the night limit every minute, poll the
	// feeds every 15 minutes.
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		s.dlLoop()
	}()
}

var dlFeedURLRe = regexp.MustCompile(`^https?://[^\s"']+$`)

// validateDLSettings checks the download manager settings before saving.
func validateDLSettings(s *Server, set *store.DLSettings) error {
	if set.MaxConcurrent < 0 || set.MaxConcurrent > 20 {
		return badRequest("at most 20 downloads at once")
	}
	for _, v := range []int{set.DownloadLimit, set.UploadLimit, set.NightLimit} {
		if v < 0 || v > 1<<20 {
			return badRequest("speed limits are in KiB/s, 0 (unlimited) to 1048576")
		}
	}
	if err := validClock(set.NightStart); err != nil {
		return badRequest("night window start: " + err.Error())
	}
	if err := validClock(set.NightEnd); err != nil {
		return badRequest("night window end: " + err.Error())
	}
	if set.Dir == "" && set.Enabled {
		return badRequest("choose the download folder")
	}
	if set.Dir != "" {
		if err := s.dlInShare(set.Dir); err != nil {
			return err
		}
	}
	if len(set.Feeds) > 20 {
		return badRequest("20 watched feeds at most")
	}
	for i := range set.Feeds {
		f := &set.Feeds[i]
		f.URL = strings.TrimSpace(f.URL)
		f.Dir = strings.TrimSpace(f.Dir)
		f.Filter = strings.TrimSpace(f.Filter)
		if !dlFeedURLRe.MatchString(f.URL) {
			return badRequest("feed address must be an http(s) address")
		}
		if f.Filter != "" {
			if _, err := regexp.Compile(f.Filter); err != nil {
				return badRequest("invalid filter for feed " + f.URL + ": " + err.Error())
			}
			if len(f.Filter) > 200 {
				return badRequest("the feed filter is 200 characters at most")
			}
		}
		if f.Dir != "" {
			if err := s.dlInShare(f.Dir); err != nil {
				return badRequest("the folder of feed " + f.URL + ": " + err.Error())
			}
		}
	}
	return nil
}

// dlInShare checks a path is inside an existing share (downloads land in
// shared storage, not in a raw volume folder).
func (s *Server) dlInShare(rel string) error {
	clean := path.Clean("/" + rel)
	ok := false
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			if clean == sh.Path || strings.HasPrefix(clean, sh.Path+"/") {
				ok = true
				return
			}
		}
	})
	if !ok {
		return badRequest("the folder must be inside a shared folder (e.g. /srv/strata/Documents/downloads), not a raw volume folder")
	}
	return nil
}

// validClock checks a "HH:MM" time.
func validClock(s string) error {
	if s == "" {
		return nil
	}
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 || len(s) != 5 {
		return fmt.Errorf("%q is not a HH:MM time", s)
	}
	return nil
}

// cleanURIs trims and drops empty addresses, and caps their length.
func cleanURIs(uris []string) []string {
	out := make([]string, 0, len(uris))
	for _, u := range uris {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if len(u) > 2048 {
			continue
		}
		out = append(out, u)
	}
	return out
}

func atoi(s string) int {
	n := 0
	fmt.Sscanf(s, "%d", &n)
	return n
}

// dlLoop applies the night window every minute and polls the feeds every 15
// minutes, while the download manager is installed and enabled.
func (s *Server) dlLoop() {
	lastLimit := -1
	ticks := 0
	for {
		select {
		case <-time.After(60 * time.Second):
		case <-s.loopStop:
			return
		}
		ticks++
		if !dl.Installed() {
			continue
		}
		var set store.DLSettings
		s.store.Read(func(st *store.State) { set = st.Settings.Downloads })
		if !set.Enabled {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if _, err := dl.Version(ctx); err != nil {
			cancel()
			continue // the service is off (or starting): nothing to apply
		}
		// The night window switches the global download limit.
		want := set.DownloadLimit
		if set.NightLimit > 0 && dl.InNightWindow(set.NightStart, set.NightEnd, time.Now()) {
			want = set.NightLimit
		}
		if want != lastLimit {
			if err := dl.SetGlobalLimit(ctx, want); err == nil {
				lastLimit = want
			}
		}
		if ticks%15 == 0 {
			resolve := func(rel string) (string, error) {
				t, err := s.locateFor("", true, rel) // admin view: any share path
				if err != nil {
					return "", err
				}
				return t.abs, nil
			}
			if _, err := dl.PollFeeds(ctx, s.store, set, resolve, func(f string, a ...any) {
				s.store.Log("info", "downloads", "", fmt.Sprintf(f, a...))
			}); err != nil {
				s.store.Log("warn", "downloads", "", "feed poll: "+err.Error())
			}
		}
		cancel()
	}
}
