package api

// Apps from Flathub on the TV (0.19.1): GUI programs (Kodi, VLC,
// Moonlight, Steam Link, RetroArch, Spotify, a browser, Plex HTPC…)
// installed system-wide with Flatpak and shown on the TV in place of the
// menu, next to the web apps and the Android apps. Server apps stay
// Docker containers.
//
// Only the Flathub remote, with the signing key shipped in StrataOS and
// its fingerprint checked (flatpak.CheckRemote): nothing is installed or
// updated otherwise. Simple mode installs only the curated list; advanced
// mode searches all of Flathub. The TV's own store installs and removes
// curated apps (unless an administrator turned that off), never from a
// kids profile; a kids profile only gets the curated apps marked as
// suitable for children. The apps update by themselves every day.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/flatpak"
	"strataos/internal/hdmi"
	"strataos/internal/jobs"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/tvapps"
)

// Test seams: the flatpak command, whether it is installed, the remote's
// state and the AppStream data.
var (
	flatpakRun = func(ctx context.Context, o sys.Opts, args []string) (string, error) {
		return sys.RunOpts(ctx, o, args[0], args[1:]...)
	}
	flatpakHas    = func() bool { return sys.Has("flatpak") }
	flatpakRemote = flatpak.CheckRemote
	flatpakApps   = func() (map[string]flatpak.Info, time.Time) { return flatpak.TheCatalog.Apps() }
	flatpakArch   = flatpak.Arch
)

// flatpakCache keeps the list of installed apps for a while (the TV reads
// it with every apps request) and what is being done to which app.
type flatpakCache struct {
	mu    sync.Mutex
	list  []flatpak.Installed
	at    time.Time
	busy  map[string]string            // id → install | update | uninstall
	perms map[string]flatpakPermsEntry // id(@version) → permissions
}

type flatpakPermsEntry struct {
	p  flatpak.Permissions
	at time.Time
}

var fpCache = &flatpakCache{busy: map[string]string{}, perms: map[string]flatpakPermsEntry{}}

// flatpakInstalled lists the apps installed system-wide, by id (cached
// for 30 seconds; nil when Flatpak is not installed).
func flatpakInstalled() map[string]flatpak.Installed {
	if !flatpakHas() {
		return nil
	}
	fpCache.mu.Lock()
	defer fpCache.mu.Unlock()
	if fpCache.list == nil || time.Since(fpCache.at) > 30*time.Second {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		out, err := flatpakRun(ctx, sys.Opts{}, flatpak.ListArgs())
		cancel()
		if err != nil {
			slog.Info("flatpak: list failed", "err", err)
			out = ""
		}
		fpCache.list, fpCache.at = flatpak.ParseList(out), time.Now()
	}
	m := map[string]flatpak.Installed{}
	for _, a := range fpCache.list {
		m[a.ID] = a
	}
	return m
}

func flatpakForget() {
	fpCache.mu.Lock()
	fpCache.list = nil
	fpCache.mu.Unlock()
}

func flatpakBusy(id string) string {
	fpCache.mu.Lock()
	defer fpCache.mu.Unlock()
	return fpCache.busy[id]
}

// flatpakReady refuses to install or update while Flathub is not set up
// with its signature checked.
func flatpakReady() error {
	if flatpakArch() == "" {
		return &Error{Status: http.StatusConflict, Msg: "Flathub has no apps for this processor (amd64 or arm64 only)"}
	}
	if !flatpakHas() {
		return &Error{Status: http.StatusConflict, Msg: "Flatpak is not installed: install it from TV settings, Apps from Flathub"}
	}
	if st := flatpakRemote(); !st.Verified {
		return &Error{Status: http.StatusConflict, Msg: "Flathub's signature check is not set up: repair it in TV settings, Apps from Flathub"}
	}
	return nil
}

// flatpakEnsureRemote adds Flathub with the key shipped in StrataOS (or
// puts it back that way), refreshes its app data, and checks the result.
func flatpakEnsureRemote(ctx context.Context, out *jobs.Job) error {
	dir, err := os.MkdirTemp("", "strata-flathub-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	key := filepath.Join(dir, "flathub.gpg")
	if err := os.WriteFile(key, flatpak.Key, 0o644); err != nil {
		return err
	}
	o := sys.Opts{Timeout: 10 * time.Minute}
	if out != nil {
		o.Output = out
		out.Logf("Adding Flathub (signing key %s)", flatpak.KeyFingerprint)
	}
	if _, err := flatpakRun(ctx, o, flatpak.RemoteAddArgs(key)); err != nil {
		return err
	}
	if _, err := flatpakRun(ctx, o, flatpak.RemoteFixArgs(key)); err != nil {
		return err
	}
	if st := flatpakRemote(); !st.Verified {
		return errors.New("Flathub's signature check could not be set up (" + st.Problem + ")")
	}
	if _, err := flatpakRun(ctx, o, flatpak.AppstreamArgs()); err != nil && out != nil {
		out.Logf("Flathub's app list was not downloaded yet: %v", err)
	}
	return nil
}

// flatpakUpdatesStatus is the state of the daily check and update.
type flatpakUpdatesStatus struct {
	Checked time.Time        `json:"checked,omitzero"`
	Updated time.Time        `json:"updated,omitzero"`
	Error   string           `json:"error"`
	Updates []flatpak.Update `json:"updates"`
}

func (s *Server) flatpakUpdatesFile() string { return filepath.Join(s.dataDir, "flatpak-updates.json") }

func (s *Server) flatpakUpdates() flatpakUpdatesStatus {
	var c flatpakUpdatesStatus
	if b, err := os.ReadFile(s.flatpakUpdatesFile()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Updates == nil {
		c.Updates = []flatpak.Update{}
	}
	return c
}

func (s *Server) saveFlatpakUpdates(c flatpakUpdatesStatus) {
	if b, err := json.Marshal(c); err == nil {
		_ = sys.WriteFileAtomic(s.flatpakUpdatesFile(), b, 0o644)
	}
}

// flatpakCheck asks Flathub which installed apps have a newer version.
func (s *Server) flatpakCheck(ctx context.Context) flatpakUpdatesStatus {
	c := s.flatpakUpdates()
	c.Checked, c.Error = time.Now().UTC().Truncate(time.Second), ""
	if err := flatpakReady(); err != nil {
		c.Error = err.Error()
	} else if out, err := flatpakRun(ctx, sys.Opts{Timeout: 5 * time.Minute}, flatpak.UpdatesArgs()); err != nil {
		c.Error = err.Error()
	} else {
		c.Updates = flatpak.ParseUpdates(out)
	}
	s.saveFlatpakUpdates(c)
	return c
}

// flatpakRefs are the installed refs (apps and runtimes) of Flathub: the
// automatic update touches those only, never another remote's.
func flatpakRefs(ctx context.Context) ([]string, error) {
	out, err := flatpakRun(ctx, sys.Opts{Timeout: time.Minute}, []string{"flatpak", "list", "--system", "--columns=ref,origin"})
	if err != nil {
		return nil, err
	}
	return flatpak.ParseRefs(out), nil
}

// flatpakUpdateAll updates every app and runtime of Flathub.
func (s *Server) flatpakUpdateAll(ctx context.Context, j *jobs.Job) error {
	if err := flatpakReady(); err != nil {
		return err
	}
	refs, err := flatpakRefs(ctx)
	if err != nil {
		return err
	}
	c := s.flatpakUpdates()
	if len(refs) > 0 {
		_, err = flatpakRun(ctx, sys.Opts{Output: j, Timeout: 2 * time.Hour}, append(flatpak.UpdateArgs(""), refs...))
	}
	_, _ = flatpakRun(ctx, sys.Opts{Timeout: 10 * time.Minute}, flatpak.AppstreamArgs())
	flatpakForget()
	now := time.Now().UTC().Truncate(time.Second)
	c.Checked, c.Error = now, ""
	if err != nil {
		c.Error = err.Error()
	} else {
		c.Updated, c.Updates = now, []flatpak.Update{}
	}
	s.saveFlatpakUpdates(c)
	tvAppsChanged()
	return err
}

// flatpakDaily: every day (from the TV updates loop) Flathub's app data,
// and the apps themselves unless an administrator turned that off.
func (s *Server) flatpakDaily(ctx context.Context) {
	if !flatpakHas() || flatpakRemote().Problem == "missing" {
		return
	}
	if s.hdmiSettings().Apps.NoFlatpakUpdate {
		s.flatpakCheck(ctx)
		_, _ = flatpakRun(ctx, sys.Opts{Timeout: 10 * time.Minute}, flatpak.AppstreamArgs())
		return
	}
	if len(flatpakInstalled()) == 0 {
		_, _ = flatpakRun(ctx, sys.Opts{Timeout: 10 * time.Minute}, flatpak.AppstreamArgs())
		return
	}
	_ = s.jobs.Start("install", "Update the apps from Flathub", "", func(ctx context.Context, j *jobs.Job) error {
		componentMu.Lock()
		defer componentMu.Unlock()
		j.SetProgress(-1)
		return s.flatpakUpdateAll(ctx, j)
	})
}

// flatpakPermissions reads what an app may reach: from the installed app,
// or from Flathub before installing (cached a day).
func flatpakPermissions(ctx context.Context, id string) (flatpak.Permissions, error) {
	inst, installed := flatpakInstalled()[id]
	key := id
	if installed {
		key = id + "@" + inst.Version
	}
	fpCache.mu.Lock()
	e, ok := fpCache.perms[key]
	fpCache.mu.Unlock()
	if ok && time.Since(e.at) < 24*time.Hour {
		return e.p, nil
	}
	var args []string
	if installed {
		args = flatpak.InfoMetadataArgs(id)
	} else {
		if err := flatpakReady(); err != nil {
			return flatpak.Permissions{}, err
		}
		args = flatpak.RemoteMetadataArgs(id)
	}
	out, err := flatpakRun(ctx, sys.Opts{Timeout: 90 * time.Second}, args)
	if err != nil {
		return flatpak.Permissions{}, &Error{Status: http.StatusBadGateway, Msg: "the permissions of this app could not be read from Flathub", Err: err}
	}
	p := flatpak.ParsePermissions([]byte(out))
	fpCache.mu.Lock()
	if len(fpCache.perms) > 500 {
		clear(fpCache.perms)
	}
	fpCache.perms[key] = flatpakPermsEntry{p: p, at: time.Now()}
	fpCache.mu.Unlock()
	return p, nil
}

// flatpakAppView is one app as the settings show it.
type flatpakAppView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Summary     string `json:"summary"`
	License     string `json:"license"`
	Proprietary bool   `json:"proprietary"`
	Curated     bool   `json:"curated"`
	Shelf       string `json:"shelf"`
	Kids        bool   `json:"kids"`
	Remote      bool   `json:"remote"`
	Gamepad     bool   `json:"gamepad"`
	Color       string `json:"color"`
	Text        string `json:"text"`
	// Available: Flathub has it for this processor (true while Flathub's
	// app data is not downloaded yet).
	Available bool   `json:"available"`
	Installed bool   `json:"installed"`
	Version   string `json:"version"`
	// Origin: the remote it came from (another than Flathub: shown, never
	// updated or started by StrataOS).
	Origin string `json:"origin"`
	// Update: the newer version Flathub has ("" none known).
	Update string `json:"update"`
	// Busy: install, update or uninstall in progress.
	Busy  string `json:"busy"`
	InRow bool   `json:"inRow"`
}

const (
	flatpakColor = "#4A86CF"
	flatpakText  = "#FFFFFF"
)

// flatpakView describes one app (curated or not) from what is known.
func flatpakView(id string, inst map[string]flatpak.Installed, info map[string]flatpak.Info, updates map[string]string) flatpakAppView {
	v := flatpakAppView{ID: id, Name: id, Color: flatpakColor, Text: flatpakText, Available: len(info) == 0}
	if c := flatpak.Find(id); c != nil {
		v.Name, v.License, v.Curated, v.Shelf, v.Kids, v.Remote, v.Gamepad, v.Color, v.Text = c.Name, c.License, true, c.Shelf, c.Kids, c.Remote, c.Gamepad, c.Color, c.Text
	}
	if i, ok := info[id]; ok {
		v.Available, v.Summary = true, i.Summary
		if !v.Curated {
			v.Name = i.Name
		}
		if i.License != "" {
			v.License = i.License
		}
	}
	if a, ok := inst[id]; ok {
		v.Installed, v.Version, v.Origin = true, a.Version, a.Origin
		if !v.Curated && v.Name == id {
			v.Name = a.Name
		}
	}
	v.Proprietary = flatpak.Proprietary(v.License)
	v.Update = updates[id]
	v.Busy = flatpakBusy(id)
	return v
}

// flatpakList is the curated list, then the other apps installed.
func (s *Server) flatpakList() []flatpakAppView {
	inst := flatpakInstalled()
	info, _ := flatpakApps()
	ups := map[string]string{}
	for _, u := range s.flatpakUpdates().Updates {
		ups[u.ID] = u.Version
	}
	row := map[string]bool{}
	for _, id := range s.tvRowIDs() {
		row[id] = true
	}
	out := []flatpakAppView{}
	for _, c := range flatpak.List() {
		v := flatpakView(c.ID, inst, info, ups)
		v.InRow = row[tvapps.FlatpakPrefix+c.ID]
		out = append(out, v)
	}
	var others []flatpakAppView
	for id := range inst {
		if flatpak.Find(id) == nil {
			v := flatpakView(id, inst, info, ups)
			v.InRow = row[tvapps.FlatpakPrefix+id]
			others = append(others, v)
		}
	}
	slices.SortFunc(others, func(a, b flatpakAppView) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return append(out, others...)
}

// flatpakFromFlathub: the app is installed, from Flathub.
func flatpakFromFlathub(id string) bool {
	a, ok := flatpakInstalled()[id]
	return ok && a.Origin == flatpak.Remote
}

// flatpakAllowed checks an install asked by someone: a valid id, the
// curated list unless advanced mode (always for the TV), and an app
// Flathub has for this processor.
func (s *Server) flatpakAllowed(id string, tv bool) error {
	if !flatpak.ValidID(id) {
		return badRequest("invalid app")
	}
	if flatpak.Find(id) == nil {
		var adv bool
		s.store.Read(func(st *store.State) { adv = st.UI.Advanced() })
		if tv || !adv {
			return forbidden("only the apps of the StrataOS list can be installed here (advanced mode can search all of Flathub)")
		}
	}
	if info, _ := flatpakApps(); len(info) > 0 {
		if _, ok := info[id]; !ok {
			return notFound("Flathub has no such app for this NAS")
		}
	}
	return nil
}

// flatpakJob installs, updates or removes one app, as a job; then (for an
// install) after() runs, e.g. to put it in the TV's row. Errors of a job
// started from the TV are shown on the TV.
func (s *Server) flatpakJob(op, id, who string, fromTV bool, after func()) (jobs.Snapshot, error) {
	if err := flatpakReady(); err != nil && op != "uninstall" {
		return jobs.Snapshot{}, err
	}
	fpCache.mu.Lock()
	if b := fpCache.busy[id]; b != "" {
		fpCache.mu.Unlock()
		return jobs.Snapshot{}, &Error{Status: http.StatusConflict, Msg: "this app is already being installed, updated or removed"}
	}
	fpCache.busy[id] = op
	fpCache.mu.Unlock()
	tvAppsChanged()
	title := map[string]string{"install": "Install ", "update": "Update ", "uninstall": "Remove "}[op] + id
	return s.jobs.Start("install", title, who, func(ctx context.Context, j *jobs.Job) (err error) {
		defer func() {
			fpCache.mu.Lock()
			delete(fpCache.busy, id)
			fpCache.mu.Unlock()
			flatpakForget()
			if err == nil && after != nil {
				after()
			}
			if err != nil && fromTV {
				hdmiRemoteHub.broadcastJSON(map[string]any{"appError": "The app could not be installed, updated or removed: " + err.Error()})
			}
			tvAppsChanged()
		}()
		componentMu.Lock()
		defer componentMu.Unlock()
		j.SetProgress(-1)
		o := sys.Opts{Output: j, Timeout: 2 * time.Hour}
		switch op {
		case "install":
			// The check again, inside the lock: nothing unsigned.
			if err := flatpakReady(); err != nil {
				return err
			}
			_, err = flatpakRun(ctx, o, flatpak.InstallArgs(id))
		case "update":
			if err := flatpakReady(); err != nil {
				return err
			}
			_, err = flatpakRun(ctx, o, flatpak.UpdateArgs(id))
			if err == nil {
				c := s.flatpakUpdates()
				c.Updates = slices.DeleteFunc(c.Updates, func(u flatpak.Update) bool { return u.ID == id })
				s.saveFlatpakUpdates(c)
			}
		case "uninstall":
			if _, err = flatpakRun(ctx, o, flatpak.UninstallArgs(id)); err != nil {
				return err
			}
			_, _ = flatpakRun(ctx, o, flatpak.UnusedArgs())
			s.flatpakForgetApp(id)
		}
		return err
	}), nil
}

// flatpakForgetApp removes a removed app from the TV's row and the
// profiles, and its settings and sign-ins from the TV account.
func (s *Server) flatpakForgetApp(id string) {
	rowID := tvapps.FlatpakPrefix + id
	_ = s.store.Update(func(st *store.State) error {
		st.HDMI.Apps.Row = slices.DeleteFunc(st.HDMI.Apps.Row, func(e store.HDMIApp) bool { return e.ID == rowID })
		for i := range st.TVProfiles.List {
			st.TVProfiles.List[i].Apps = slices.DeleteFunc(st.TVProfiles.List[i].Apps, func(a string) bool { return a == rowID })
		}
		return nil
	})
	if home := kioskHome(); home != "" && flatpak.ValidID(id) {
		// os.Root: a link the TV account made cannot lead elsewhere.
		if root, err := os.OpenRoot(home); err == nil {
			_ = root.RemoveAll(filepath.Join(".var", "app", id))
			root.Close()
		}
	}
}

// kioskHome is the TV account's home folder ("" if there is none).
var kioskHome = func() string {
	u, err := user.Lookup(hdmi.KioskUser)
	if err != nil {
		return ""
	}
	if u.HomeDir == "" || u.HomeDir == "/" || u.HomeDir == "/nonexistent" {
		return "/var/lib/" + hdmi.KioskUser
	}
	return u.HomeDir
}

// flatpakFromTV is an install, update or removal asked by the TV's store.
func (s *Server) flatpakFromTV(op, rowID, acct string, p *store.TVProfile) error {
	id := tvapps.FlatpakApp(rowID)
	switch {
	case id == "":
		return badRequest("unknown app")
	case p != nil && p.Kids:
		return forbidden("a kids profile cannot install apps")
	case s.hdmiSettings().Apps.NoFlatpakFromTV:
		return forbidden("installing apps from the TV is turned off (TV settings)")
	}
	var after func()
	switch op {
	case "install":
		if err := s.flatpakAllowed(id, true); err != nil {
			return err
		}
		after = func() {
			var err error
			if p != nil && !p.AllApps {
				err = s.tvProfileRowEdit(p, "add", rowID)
			} else {
				err = s.tvRowEdit("add", rowID, acct)
			}
			if err != nil {
				slog.Info("flatpak: not added to the row", "app", id, "err", err)
			}
		}
	case "update", "uninstall":
		if !flatpakFromFlathub(id) {
			return notFound("this app is not installed from Flathub")
		}
	default:
		return badRequest("invalid change")
	}
	s.store.Log("info", "system", "tv", "TV store: "+op+" "+id+" (Flathub)")
	_, err := s.flatpakJob(op, id, "", true, after)
	return err
}

func (s *Server) hdmiFlatpakRoutes() {
	s.admin("GET /api/system/hdmi/flatpak", func(r *http.Request) (any, error) {
		var adv bool
		s.store.Read(func(st *store.State) { adv = st.UI.Advanced() })
		_, appstream := flatpakApps()
		c := s.flatpakUpdates()
		set := s.hdmiSettings().Apps
		return map[string]any{
			"installed": flatpakHas(), "arch": flatpakArch(), "supported": flatpakArch() != "",
			"remote": flatpakRemote(), "fingerprint": flatpak.KeyFingerprint,
			"advanced": adv, "auto": !set.NoFlatpakUpdate, "tv": !set.NoFlatpakFromTV,
			"checked": isoOrEmpty(c.Checked), "updated": isoOrEmpty(c.Updated), "error": c.Error,
			"appstream": isoOrEmpty(appstream), "apps": s.flatpakList(),
		}, nil
	})
	s.admin("PUT /api/system/hdmi/flatpak", func(r *http.Request) (any, error) {
		var req struct {
			Auto *bool `json:"auto"`
			TV   *bool `json:"tv"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error {
			if req.Auto != nil {
				st.HDMI.Apps.NoFlatpakUpdate = !*req.Auto
			}
			if req.TV != nil {
				st.HDMI.Apps.NoFlatpakFromTV = !*req.TV
			}
			return nil
		}); err != nil {
			return nil, err
		}
		s.audit(r, "system", "Apps from Flathub: settings saved")
		tvAppsChanged()
		set := s.hdmiSettings().Apps
		return map[string]any{"auto": !set.NoFlatpakUpdate, "tv": !set.NoFlatpakFromTV}, nil
	})
	// Add Flathub, or put it back with its signature checked.
	s.admin("POST /api/system/hdmi/flatpak/remote", func(r *http.Request) (any, error) {
		if !flatpakHas() {
			return nil, &Error{Status: http.StatusConflict, Msg: "Flatpak is not installed: install it from TV settings, Apps from Flathub"}
		}
		s.audit(r, "system", "Setting up Flathub (signature checked)")
		return s.jobs.Start("install", "Set up Flathub", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			componentMu.Lock()
			defer componentMu.Unlock()
			j.SetProgress(-1)
			defer tvAppsChanged()
			return flatpakEnsureRemote(ctx, j)
		}), nil
	})
	// All of Flathub (advanced mode).
	s.admin("GET /api/system/hdmi/flatpak/search", func(r *http.Request) (any, error) {
		var adv bool
		s.store.Read(func(st *store.State) { adv = st.UI.Advanced() })
		if !adv {
			return nil, forbidden("searching all of Flathub is for advanced mode")
		}
		q := r.URL.Query().Get("q")
		if len(q) > 100 {
			return nil, badRequest("search too long")
		}
		info, _ := flatpakApps()
		inst := flatpakInstalled()
		out := []flatpakAppView{}
		for _, i := range flatpak.Search(info, q, 50) {
			out = append(out, flatpakView(i.ID, inst, info, nil))
		}
		return map[string]any{"apps": out, "total": len(info)}, nil
	})
	s.admin("GET /api/system/hdmi/flatpak/apps/{id}/permissions", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if !flatpak.ValidID(id) {
			return nil, badRequest("invalid app")
		}
		return flatpakPermissions(r.Context(), id)
	})
	s.admin("POST /api/system/hdmi/flatpak/apps/{id}/install", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		var req struct {
			// Row: put it in the TV's apps row once installed.
			Row bool `json:"row"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.flatpakAllowed(id, false); err != nil {
			return nil, err
		}
		var after func()
		if req.Row {
			after = func() {
				if err := s.tvRowEdit("add", tvapps.FlatpakPrefix+id, ""); err != nil {
					slog.Info("flatpak: not added to the row", "app", id, "err", err)
				}
			}
		}
		s.audit(r, "system", "Installing "+id+" from Flathub")
		return s.flatpakJob("install", id, userOf(r), false, after)
	})
	s.admin("POST /api/system/hdmi/flatpak/apps/{id}/update", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if !flatpak.ValidID(id) || !flatpakFromFlathub(id) {
			return nil, notFound("this app is not installed from Flathub")
		}
		s.audit(r, "system", "Updating "+id+" from Flathub")
		return s.flatpakJob("update", id, userOf(r), false, nil)
	})
	s.admin("DELETE /api/system/hdmi/flatpak/apps/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if !flatpak.ValidID(id) {
			return nil, badRequest("invalid app")
		}
		if _, ok := flatpakInstalled()[id]; !ok {
			return nil, notFound("this app is not installed")
		}
		s.audit(r, "system", "Removing "+id+" (Flatpak)")
		return s.flatpakJob("uninstall", id, userOf(r), false, nil)
	})
	s.admin("POST /api/system/hdmi/flatpak/check", func(r *http.Request) (any, error) {
		c := s.flatpakCheck(r.Context())
		return map[string]any{"checked": isoOrEmpty(c.Checked), "error": c.Error, "updates": c.Updates}, nil
	})
	s.admin("POST /api/system/hdmi/flatpak/update", func(r *http.Request) (any, error) {
		if err := flatpakReady(); err != nil {
			return nil, err
		}
		s.audit(r, "system", "Updating the apps from Flathub")
		return s.jobs.Start("install", "Update the apps from Flathub", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			componentMu.Lock()
			defer componentMu.Unlock()
			j.SetProgress(-1)
			return s.flatpakUpdateAll(ctx, j)
		}), nil
	})
	// What an app may reach, for the TV's store (the curated apps and
	// those installed; anyone signed in, the TV included).
	s.user("GET /api/tv/flatpak/{id}/permissions", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if !flatpak.ValidID(id) || (flatpak.Find(id) == nil && !flatpakFromFlathub(id)) {
			return nil, notFound("unknown app")
		}
		return flatpakPermissions(r.Context(), id)
	})
}

// tvFlatpakView fills the TV's view of a Flathub app.
func (s *Server) tvFlatpakView(v tvAppView, id string) tvAppView {
	inst := flatpakInstalled()
	info, _ := flatpakApps()
	ups := map[string]string{}
	for _, u := range s.flatpakUpdates().Updates {
		ups[u.ID] = u.Version
	}
	f := flatpakView(id, inst, info, ups)
	v.Name, v.Kind, v.Color, v.Text, v.Group, v.Flatpak = f.Name, tvapps.KindFlatpak, f.Color, f.Text, "flathub", id
	v.Gamepad, v.Proprietary, v.Kids, v.Keyboard, v.Busy, v.Update = f.Gamepad, f.Proprietary, f.Kids, !f.Remote, f.Busy, f.Update != ""
	v.TVInstall = !s.hdmiSettings().Apps.NoFlatpakFromTV && (f.Curated || (f.Installed && f.Origin == flatpak.Remote))
	switch {
	case !flatpakHas():
		v.Missing = "install"
	case !f.Installed || f.Origin != flatpak.Remote:
		v.Missing = "flatpak"
	}
	return v
}
