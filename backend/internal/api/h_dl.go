package api

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"strataos/internal/dl"
	"strataos/internal/netguard"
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
	// The validating proxy the download manager and yt-dlp send ALL their
	// HTTP(S) traffic through (all-proxy): internal addresses are refused at
	// connect time, redirects and DNS rebinding included (SSRF).
	if err := dl.ServeProxy(); err != nil {
		slog.Warn("download proxy not started: downloads stay refused (fail closed)", "err", err)
	}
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
			out["active"] = s.dlMine(r, a)
		}
		// Fetch wide, filter by owner, then truncate: filtering after a
		// narrow global page hid a user's downloads behind other people's.
		if w, err := dl.Waiting(ctx, 0, 1000); err == nil {
			out["waiting"] = truncateDL(s.dlMine(r, w), 100)
		}
		if st, err := dl.Stopped(ctx, 0, 500); err == nil {
			out["stopped"] = truncateDL(s.dlMine(r, st), 50)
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
		// SSRF gate: http(s) or magnet only, and every address the name
		// resolves to must be public (the proxy re-checks at connect time).
		for _, u := range req.URIs {
			if err := validDLURI(r.Context(), u); err != nil {
				return nil, badRequest(err.Error())
			}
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
			stage, err := s.dlStage(abs, userOf(r))
			if err != nil {
				return nil, err
			}
			gid, err := dl.AddTorrent(ctx, base64.StdEncoding.EncodeToString(raw), stage)
			if err != nil {
				s.dlDropStage(stage)
				return nil, err
			}
			if err := s.dlSetOwner(gid, userOf(r)); err != nil {
				_ = dl.Remove(ctx, gid, true)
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
			// Each download gets its own staging folder (delivered into abs
			// as the user once complete).
			stage, err := s.dlStage(abs, userOf(r))
			if err != nil {
				return nil, err
			}
			gid, err := dl.AddURI(ctx, []string{u}, stage, out)
			if err != nil {
				s.dlDropStage(stage)
				return nil, err
			}
			if err := s.dlSetOwner(gid, userOf(r)); err != nil {
				_ = dl.Remove(ctx, gid, true)
				return nil, err
			}
			gids = append(gids, gid)
		}
		s.audit(r, "downloads", fmt.Sprintf("%d download(s) added into %s", len(gids), dir))
		return map[string]any{"gid": gids[0], "added": len(gids)}, nil
	})

	// Pause, resume or remove one download: its owner (or an administrator) only.
	s.user("POST /api/downloads/{gid}/pause", func(r *http.Request) (any, error) {
		gid := r.PathValue("gid")
		if !s.dlCanTouch(r, gid) {
			return nil, errForbidden
		}
		if err := dl.Pause(r.Context(), gid); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})
	s.user("POST /api/downloads/{gid}/unpause", func(r *http.Request) (any, error) {
		gid := r.PathValue("gid")
		if !s.dlCanTouch(r, gid) {
			return nil, errForbidden
		}
		if err := dl.Unpause(r.Context(), gid); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})
	s.user("POST /api/downloads/{gid}/remove", func(r *http.Request) (any, error) {
		gid := r.PathValue("gid")
		if !s.dlCanTouch(r, gid) {
			return nil, errForbidden
		}
		force := r.URL.Query().Get("force") == "1"
		if err := dl.Remove(r.Context(), gid, force); err != nil {
			return nil, err
		}
		s.dlForgetOwner(gid)
		return map[string]any{"ok": true}, nil
	})
	// Purge the finished/error list: an administrator purges it all, a user
	// only their own entries.
	s.user("POST /api/downloads/purge", func(r *http.Request) (any, error) {
		if isAdmin(r) {
			if err := dl.Purge(r.Context()); err != nil {
				return nil, err
			}
			return map[string]any{"ok": true}, nil
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		stopped, err := dl.Stopped(ctx, 0, 1000)
		if err != nil {
			return nil, err
		}
		n := 0
		for _, x := range s.dlMine(r, stopped) {
			if err := dl.RemoveResult(ctx, x.GID); err == nil {
				s.dlForgetOwner(x.GID)
				n++
			}
		}
		return map[string]any{"ok": true, "purged": n}, nil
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
		if _, err := s.dlAbs(r, set.Dir); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error {
			st.Settings.Downloads = set
			return nil
		}); err != nil {
			return nil, err
		}
		if dl.Installed() {
			if err := dl.Apply(r.Context(), set); err != nil {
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
		// The feed address itself is admin-chosen (a LAN server is allowed),
		// but never the NAS, loopback or link-local.
		if u, perr := url.Parse(f.URL); perr != nil || netguard.CheckURLLAN(u, false, true) != nil {
			return badRequest("invalid address")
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

// validDLURI checks one download address (a variable so tests can stub the
// DNS part): http(s) or magnet only, no credentials in the address, and for
// http(s) EVERY address the name resolves to must be public — the NAS
// itself, loopback, link-local (cloud metadata) and private ranges are
// refused. aria2 and yt-dlp still re-check at connect time through the
// validating proxy (redirects, DNS rebinding), this is the first gate.
// lookupIP resolves a name for validDLURI (a variable so tests can stub it).
var lookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

var validDLURI = func(ctx context.Context, u string) error {
	if strings.HasPrefix(u, "magnet:") {
		// BitTorrent: peer traffic is piece-hash verified, and the HTTP
		// trackers go through the validating proxy like everything else.
		return nil
	}
	p, err := url.Parse(u)
	if err != nil {
		return fmt.Errorf("invalid address")
	}
	if err := netguard.CheckURL(p, false); err != nil {
		return err
	}
	ips, err := lookupIP(ctx, p.Hostname())
	if err != nil || len(ips) == 0 {
		return fmt.Errorf("invalid address") // cannot resolve: refuse
	}
	for _, ip := range ips {
		if a, ok := netip.AddrFromSlice(ip); ok && netguard.Blocked(a.Unmap()) {
			return fmt.Errorf("%w: %s", netguard.ErrBlocked, p.Hostname())
		}
	}
	return nil
}

// dlSetOwner records who added a download (aria2 gid → account).
func truncateDL(list []dl.Status, n int) []dl.Status {
	if len(list) > n {
		return list[:n]
	}
	return list
}

func (s *Server) dlSetOwner(gid, owner string) error {
	if gid == "" {
		return nil
	}
	return s.store.Update(func(st *store.State) error {
		if st.DLOwners == nil {
			st.DLOwners = map[string]string{}
		}
		st.DLOwners[gid] = owner
		// Keep the map bounded by pruning old entries a batch at a time,
		// never by forgetting every owner at once.
		for len(st.DLOwners) > 5000 {
			pruned := false
			for k := range st.DLOwners {
				if k == gid {
					continue
				}
				delete(st.DLOwners, k)
				pruned = true
				if len(st.DLOwners) <= 4500 {
					break
				}
			}
			if !pruned {
				break
			}
		}
		return nil
	})
}

// dlForgetOwner drops the ownership record of a removed download.
func (s *Server) dlForgetOwner(gid string) {
	_ = s.store.Update(func(st *store.State) error {
		delete(st.DLOwners, gid)
		return nil
	})
}

// dlCanTouch tells whether the caller may pause, resume or remove a download:
// its owner, or an administrator. A gid with no record (added before this
// version) is admin-managed — gids are random and only shown to their owner.
func (s *Server) dlCanTouch(r *http.Request, gid string) bool {
	if isAdmin(r) {
		return true
	}
	me := userOf(r)
	var owner string
	var ok bool
	s.store.Read(func(st *store.State) { owner, ok = st.DLOwners[gid] })
	if ok {
		return owner == me
	}
	// A magnet's real download has its own gid; its owner is recorded on
	// the metadata gid it follows.
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if st, err := dl.TellStatus(ctx, gid); err == nil && st.Following != "" {
		s.store.Read(func(state *store.State) { owner, ok = state.DLOwners[st.Following] })
		return ok && owner == me
	}
	return false
}

// dlMine filters a download list to the caller's own downloads (an
// administrator keeps the whole queue, with the owner of each entry).
func (s *Server) dlMine(r *http.Request, list []dl.Status) []dl.Status {
	admin := isAdmin(r)
	me := userOf(r)
	out := make([]dl.Status, 0, len(list))
	s.store.Read(func(st *store.State) {
		for _, x := range list {
			dlShowDest(&x, st.DLStages)
			owner, ok := st.DLOwners[x.GID]
			if !ok && x.Following != "" {
				owner, ok = st.DLOwners[x.Following]
			}
			if admin {
				x.Owner = owner
				out = append(out, x)
			} else if ok && owner == me {
				out = append(out, x)
			}
		}
	})
	return out
}

func atoi(s string) int {
	n := 0
	fmt.Sscanf(s, "%d", &n)
	return n
}

// dlLoop delivers the complete downloads and applies the night window every
// 15 seconds, and polls the feeds every 15 minutes, while the download
// manager is installed and enabled.
func (s *Server) dlLoop() {
	lastLimit := -1
	ticks := 0
	s.dlUpgradeConf()
	for {
		select {
		case <-time.After(15 * time.Second):
		case <-s.loopStop:
			return
		}
		ticks++
		if !dl.Installed() {
			continue
		}
		var set store.DLSettings
		s.store.Read(func(st *store.State) { set = st.Settings.Downloads })
		if !set.Enabled || !s.appRuns("downloads") {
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
		s.dlDeliverAll(ctx)
		if ticks%60 == 0 {
			resolve := func(rel string) (string, error) {
				t, err := s.locateFor("", true, rel) // admin view: any share path
				if err != nil {
					return "", err
				}
				return s.dlStage(t.abs, "")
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

// dlUpgradeConf moves an enabled download manager of 0.18.6 or before (aria2
// as root, configuration under /var/lib/strata/dl) to the strata-dl account
// and its own configuration folder, once at start.
func (s *Server) dlUpgradeConf() {
	var set store.DLSettings
	s.store.Read(func(st *store.State) { set = st.Settings.Downloads })
	if !set.Enabled || !dl.Installed() {
		return
	}
	if _, err := os.Stat(dl.ConfPath); err == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := dl.Apply(ctx, set); err != nil {
		s.store.Log("warning", "downloads", "", "download manager not restarted with its new account: "+err.Error())
	}
}
