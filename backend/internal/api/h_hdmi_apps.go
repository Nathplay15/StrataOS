package api

// The apps of the TV home screen (0.17): a row of streaming services, media
// servers, Kodi, Android apps and apps from Flathub (0.19.1) under the NAS's own media, chosen in the
// TV's store or in the TV settings, per account, and started on the TV by
// the HDMI runner (hdmi/apps.go). Protected video (Widevine) is downloaded
// from Google only when an administrator turns it on.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"strataos/internal/cec"
	"strataos/internal/docker"
	"strataos/internal/events"
	"strataos/internal/flatpak"
	"strataos/internal/hdmi"
	"strataos/internal/jobs"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/system"
	"strataos/internal/tvapps"
	"strataos/internal/waydroid"
	"strataos/internal/widevine"
)

// maxRow bounds the apps row.
const maxRow = 40

// storeApps maps the Store apps installed on the NAS to their stack.
func storeApps() map[string]string {
	out := map[string]string{}
	ents, err := os.ReadDir(docker.StacksDir)
	if err != nil {
		return out
	}
	for _, e := range ents {
		if !e.IsDir() || docker.ValidStack(e.Name()) != nil {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(docker.StacksDir, e.Name(), ".strata-app")); err == nil {
			if id := strings.TrimSpace(string(b)); id != "" {
				out[id] = e.Name()
			}
		}
	}
	return out
}

// localPort is the web port of a media server the NAS runs (0 if it
// does not).
func localPort(installed map[string]string, a *tvapps.App) int {
	if a.Kind != tvapps.KindServer {
		return 0
	}
	st, ok := installed[a.Store]
	if !ok {
		// Installed from its package (Jellyfin, Plex: h_mediasrv.go).
		return mediaNativePort(a.Store)
	}
	p, err := strconv.Atoi(docker.AppWebPort(st))
	if err != nil || p < 1 {
		return a.Port
	}
	return p
}

// nativeInstalled: the program of a native app (kodi, retroarch) is there.
var nativeInstalled = func(cmd string) bool { return sys.Has(cmd) }

// tvCatalog is the catalog of TV apps in use: the built-in one, or the
// newer signed one downloaded (tvapps.Store).
func (s *Server) tvCatalog() *tvapps.Store {
	s.tvcatOnce.Do(func() { s.tvcat = tvapps.NewStore(s.dataDir, tvapps.Builtin(), s.tvRowIDs()) })
	return s.tvcat
}

// tvRowIDs: the apps of the chosen row.
func (s *Server) tvRowIDs() []string {
	var ids []string
	for _, e := range s.hdmiSettings().Apps.Row {
		ids = append(ids, e.ID)
	}
	return ids
}

// tvPreferred: the countries whose services the store shows first (the
// NAS's, from its time zone, else its language's).
func (s *Server) tvPreferred() []string {
	var lang string
	s.store.Read(func(st *store.State) { lang = st.MessageLang() })
	return tvapps.Preferred(tvCountry(), lang)
}

var tvCountry = func() string { return tvapps.Country(system.CurrentTimezone()) }

// tvRow is the apps row: the one chosen, or by default YouTube and the
// media servers the NAS runs.
func (s *Server) tvRow(installed map[string]string) []store.HDMIApp {
	c := s.hdmiSettings().Apps
	if c.Set {
		return slices.Clone(c.Row)
	}
	return defaultRow(installed)
}

func defaultRow(installed map[string]string) []store.HDMIApp {
	row := []store.HDMIApp{{ID: "youtube"}}
	for _, id := range []string{"jellyfin", "plex", "emby"} {
		if a := tvapps.Builtin().Find(id); a != nil && localPort(installed, a) > 0 {
			row = append(row, store.HDMIApp{ID: id})
		}
	}
	return row
}

// tvAppView is one app as the TV and the settings show it.
type tvAppView struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Color     string   `json:"color"`
	Text      string   `json:"text"`
	DRM       bool     `json:"drm"`
	Countries []string `json:"countries"`
	// InRow: in the row (for this account, on the TV's own store).
	InRow  bool     `json:"inRow"`
	Hidden []string `json:"hidden"`
	Server string   `json:"server"`
	// Local: the NAS runs this media server itself.
	Local bool `json:"local"`
	// Missing: what it still needs ("" ready, "server" an address,
	// "install" Kodi or Android to install, "android" Android turned off).
	Missing string `json:"missing"`
	// Package of an Android app.
	Package string `json:"package"`
	// Group: its section of the store; Notes: its warnings ("linux",
	// "geo"); Gamepad: played with a gamepad.
	Group   string   `json:"group"`
	Notes   []string `json:"notes"`
	Gamepad bool     `json:"gamepad"`
	// Other: a service of other countries than the NAS's.
	Other bool `json:"other"`
	// Removed: no longer in the catalog (it stays in the row until removed).
	Removed bool `json:"removed"`
	// Component: what installs a native app (kodi, retroarch).
	Component string `json:"component"`
	// Flathub apps (0.19.1): Flatpak is its Flathub id; Proprietary a
	// closed-source app; Kids suitable for a kids profile; Keyboard a
	// keyboard and a mouse help; Busy install, update or uninstall in
	// progress; Update a newer version is known; TVInstall the TV's store
	// may install, update or remove it.
	Flatpak     string `json:"flatpak"`
	Proprietary bool   `json:"proprietary"`
	Kids        bool   `json:"kids"`
	Keyboard    bool   `json:"keyboard"`
	Busy        string `json:"busy"`
	Update      bool   `json:"update"`
	TVInstall   bool   `json:"tvInstall"`
}

// androidApps is the list of Android apps by package.
func androidApps() map[string]string {
	out := map[string]string{}
	for _, a := range waydroid.SavedApps() {
		out[a.Package] = a.Name
	}
	return out
}

func (s *Server) tvView(id string, e store.HDMIApp, inRow bool, installed map[string]string, android map[string]string, preferred []string) (tvAppView, bool) {
	v := tvAppView{ID: id, InRow: inRow, Hidden: append([]string{}, e.Hidden...), Server: e.Server, Countries: []string{}, Notes: []string{}}
	if fid := tvapps.FlatpakApp(id); fid != "" {
		return s.tvFlatpakView(v, fid), true
	}
	if pkg := tvapps.AndroidPackage(id); pkg != "" {
		v.Name, v.Kind, v.Color, v.Text, v.Package, v.Group = android[pkg], tvapps.KindAndroid, "#3DDC84", "#062B12", pkg, "android"
		if v.Name == "" {
			v.Name = pkg
		}
		if !s.hdmiSettings().Apps.Android {
			v.Missing = "android"
		}
		return v, true
	}
	a, removed := s.tvCatalog().Find(id)
	if a == nil {
		return v, false
	}
	v.Name, v.Kind, v.Color, v.Text, v.DRM = a.Name, a.Kind, a.Color, a.Text, a.DRM
	v.Group, v.Gamepad, v.Removed, v.Other = a.Group, a.Gamepad, removed, tvapps.Rank(a, preferred) == 2
	v.Countries = append(v.Countries, a.Countries...)
	v.Notes = append(v.Notes, a.Notes...)
	switch a.Kind {
	case tvapps.KindServer:
		v.Local = localPort(installed, a) > 0
		if a.Address(localPort(installed, a), e.Server) == "" {
			v.Missing = "server"
		}
	case tvapps.KindNative:
		v.Component = a.Command
		if !nativeInstalled(a.Command) {
			v.Missing = "install"
		}
	case tvapps.KindAndroid:
		if !s.hdmiSettings().Apps.Android {
			v.Missing = "android"
		} else if !sys.Has("waydroid") {
			v.Missing = "install"
		}
	}
	return v, true
}

// tvApps is the row (visible to acct, or all of it when acct is "") and
// the catalog with what is in the row.
func (s *Server) tvApps(acct string) ([]tvAppView, []tvAppView) {
	return s.tvAppsFor(acct, nil)
}

// tvAppsFor is tvApps for a profile of the TV (nil: none): its own row
// when it has one (h_tv_profiles.go).
func (s *Server) tvAppsFor(acct string, p *store.TVProfile) ([]tvAppView, []tvAppView) {
	installed := storeApps()
	android := androidApps()
	row := s.tvRowFor(installed, acct, p)
	if p != nil && p.Kids {
		// Only the Flathub apps suitable for children reach a kids profile.
		row = slices.DeleteFunc(row, func(e store.HDMIApp) bool {
			f := tvapps.FlatpakApp(e.ID)
			return f != "" && !flatpak.KidsOK(f)
		})
	}
	preferred := s.tvPreferred()
	rowOut, cat := []tvAppView{}, []tvAppView{}
	inRow := map[string]store.HDMIApp{}
	for _, e := range row {
		if v, ok := s.tvView(e.ID, e, true, installed, android, preferred); ok {
			if v.Kind == tvapps.KindAndroid && v.Missing == "android" && acct != "" {
				continue // Android turned off: its apps leave the TV
			}
			rowOut = append(rowOut, v)
			inRow[e.ID] = e
		}
	}
	// The store's order: the services of the NAS's country first, those of
	// other countries last.
	for _, p := range tvapps.Sorted(s.tvCatalog().Current(), preferred) {
		a := p.App
		if a.Kind == tvapps.KindAndroid && !s.hdmiSettings().Apps.Android {
			continue
		}
		e, ok := inRow[a.ID]
		if !ok {
			e = store.HDMIApp{ID: a.ID}
		}
		if v, ok2 := s.tvView(a.ID, e, ok, installed, android, preferred); ok2 {
			cat = append(cat, v)
		}
	}
	if s.hdmiSettings().Apps.Android {
		for pkg := range android {
			id := tvapps.AndroidPrefix + pkg
			e, ok := inRow[id]
			if !ok {
				e = store.HDMIApp{ID: id}
			}
			if v, ok2 := s.tvView(id, e, ok, installed, android, preferred); ok2 {
				cat = append(cat, v)
			}
		}
		slices.SortStableFunc(cat, func(a, b tvAppView) int {
			if (a.Package != "") != (b.Package != "") {
				if a.Package != "" {
					return 1
				}
				return -1
			}
			return strings.Compare(a.Package, b.Package)
		})
	}
	// The apps from Flathub, once Flatpak is installed: the curated list,
	// then the others installed (advanced mode).
	if flatpakHas() && flatpakArch() != "" {
		inst := flatpakInstalled()
		info, _ := flatpakApps()
		ids := []string{}
		for _, c := range flatpak.List() {
			if _, ok := info[c.ID]; ok || len(info) == 0 {
				ids = append(ids, c.ID)
			}
		}
		var others []string
		for id, a := range inst {
			if flatpak.Find(id) == nil && a.Origin == flatpak.Remote {
				others = append(others, id)
			}
		}
		slices.Sort(others)
		for _, id := range append(ids, others...) {
			rid := tvapps.FlatpakPrefix + id
			e, ok := inRow[rid]
			if !ok {
				e = store.HDMIApp{ID: rid}
			}
			if v, ok2 := s.tvView(rid, e, ok, installed, android, preferred); ok2 {
				cat = append(cat, v)
			}
		}
	}
	return rowOut, cat
}

// widevineStatus says what protected video needs on this NAS.
func widevineStatus() widevine.Status {
	st := widevine.Status{Version: widevine.Installed()}
	st.Installed = st.Version != ""
	switch runtime.GOARCH {
	case "amd64":
		st.Method = "google"
	case "arm64":
		if rpiArchive() {
			st.Method = "apt"
		}
	}
	return st
}

// rpiArchive: the Raspberry Pi archive is configured (the Raspberry Pi
// image of StrataOS), which has libwidevinecdm0.
var rpiArchive = func() bool {
	_, err := os.Stat("/etc/apt/sources.list.d/raspberrypi.sources")
	return err == nil
}

// widevineUpdateURL is Google's update service, or a test server named in
// the data folder by root (the end-to-end tests, offline).
func (s *Server) widevineUpdateURL() string {
	if b, err := os.ReadFile(filepath.Join(s.dataDir, "widevine.update-url")); err == nil {
		if u := strings.TrimSpace(string(b)); strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://127.0.0.1:") {
			return u
		}
	}
	return widevine.UpdateURL
}

// tvLaunch builds what the runner starts for an app of acct's row.
func (s *Server) tvLaunch(id, acct string) (*tvapps.Launch, error) {
	return s.tvLaunchFor(id, acct, nil)
}

// tvLaunchFor is tvLaunch for a profile of the TV (nil: none).
func (s *Server) tvLaunchFor(id, acct string, p *store.TVProfile) (*tvapps.Launch, error) {
	installed := storeApps()
	var entry *store.HDMIApp
	for _, e := range s.tvRowFor(installed, acct, p) {
		if e.ID == id {
			entry = &e
			break
		}
	}
	if entry == nil {
		return nil, notFound("this app is not in the TV's apps row")
	}
	if pkg := tvapps.AndroidPackage(id); pkg != "" || id == "android" {
		if !s.hdmiSettings().Apps.Android {
			return nil, &Error{Status: http.StatusConflict, Msg: "Android apps are turned off (TV settings)"}
		}
		return &tvapps.Launch{ID: id, Name: "Android", Kind: tvapps.KindAndroid, Package: pkg}, nil
	}
	if fid := tvapps.FlatpakApp(id); fid != "" {
		if p != nil && p.Kids && !flatpak.KidsOK(fid) {
			return nil, forbidden("this app is not for a kids profile")
		}
		if !flatpakHas() || !flatpakFromFlathub(fid) {
			return nil, &Error{Status: http.StatusConflict, Msg: "This app is not installed yet: install it from the TV's store or TV settings"}
		}
		l := &tvapps.Launch{ID: id, Name: fid, Kind: tvapps.KindFlatpak, Flatpak: fid}
		if c := flatpak.Find(fid); c != nil {
			l.Name, l.Keys = c.Name, c.Keys
		} else if a, ok := flatpakInstalled()[fid]; ok {
			l.Name = a.Name
		}
		return l, nil
	}
	a, _ := s.tvCatalog().Find(id)
	if a == nil {
		return nil, notFound("this app is not in the TV's apps row")
	}
	l := &tvapps.Launch{ID: a.ID, Name: a.Name, Kind: a.Kind, UserAgent: a.UserAgent}
	switch a.Kind {
	case tvapps.KindWeb, tvapps.KindServer:
		l.URL = a.Address(localPort(installed, a), entry.Server)
		if l.URL == "" {
			return nil, &Error{Status: http.StatusConflict, Msg: "enter the address of the media server in TV settings, Apps on the TV"}
		}
		if widevine.Installed() != "" {
			l.Widevine = widevine.Path()
		}
	case tvapps.KindNative:
		if !nativeInstalled(a.Command) {
			if a.Command == "kodi" {
				return nil, &Error{Status: http.StatusConflict, Msg: "Kodi is not installed: install it from TV settings, Apps on the TV"}
			}
			return nil, &Error{Status: http.StatusConflict, Msg: "This program is not installed: install it from TV settings, Apps on the TV"}
		}
		l.Command = a.Command
	}
	return l, nil
}

// tvStart starts an app on the TV.
func (s *Server) tvStart(id, acct string) (hdmi.Reply, error) {
	return s.tvStartFor(id, acct, nil)
}

// tvStartFor is tvStart for a profile of the TV (nil: none).
func (s *Server) tvStartFor(id, acct string, p *store.TVProfile) (hdmi.Reply, error) {
	l, err := s.tvLaunchFor(id, acct, p)
	if err != nil {
		return hdmi.Reply{}, err
	}
	r, err := hdmi.Send(hdmi.Request{Op: "launch", App: l})
	if errors.Is(err, hdmi.ErrNoRunner) || (err != nil && err.Error() == hdmi.ErrNoRunner.Error()) {
		return r, &Error{Status: http.StatusConflict, Msg: "the TV menu is not running"}
	}
	if err != nil {
		return r, &Error{Status: http.StatusBadGateway, Msg: "the app did not start on the TV: " + err.Error(), Err: err}
	}
	s.cecWake("app")
	return r, nil
}

// remoteKey sends a key of a remote to the app shown on the TV, or to the
// menu when none is.
func remoteKey(key string) {
	if r, err := hdmi.Send(hdmi.Request{Op: "key", Key: key}); err == nil && r.App != "" {
		return
	}
	hdmiRemoteHub.broadcast(key)
}

// volumeKey: a volume key of the remote (0.17.2).
func volumeKey(key string) bool { return key == "volumeup" || key == "volumedown" || key == "mute" }

// tvVolumeDevice is the CEC adapter the volume keys go through ("" when
// the NAS has none: the menu's player, Kodi and Android apps take them).
var tvVolumeDevice = func() string {
	if !cec.Installed() {
		return ""
	}
	return cecDevice()
}

// tvVolumeWay says where the volume keys go: "tv" (the TV's own volume,
// through HDMI-CEC) or "player" (the menu's player and the apps).
func tvVolumeWay() string {
	if tvVolumeDevice() != "" {
		return "tv"
	}
	return "player"
}

// remoteVolume sends a volume key to the TV through HDMI-CEC, or else to
// the app shown or the menu.
func remoteVolume(key string) {
	if dev := tvVolumeDevice(); dev != "" {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := cecVolume(ctx, dev, key); err != nil {
				slog.Info("hdmi-cec: volume not sent", "err", err)
			}
		}()
		return
	}
	remoteKey(key)
}

var cecVolume = cec.Volume

// tvRowEdit changes the row from the TV's own store (as the TV account):
// add, remove, or move an app one place left or right.
func (s *Server) tvRowEdit(op, id, acct string) error {
	if !s.tvCatalog().Current().ValidRowID(id) {
		if _, removed := s.tvCatalog().Find(id); !removed || op == "add" {
			return badRequest("unknown app")
		}
	}
	installed := storeApps()
	defer func() { s.tvCatalog().Forget(s.tvRowIDs()) }()
	return s.store.Update(func(st *store.State) error {
		var row []store.HDMIApp
		if st.HDMI.Apps.Set {
			row = slices.Clone(st.HDMI.Apps.Row)
		} else {
			row = defaultRow(installed)
		}
		i := slices.IndexFunc(row, func(e store.HDMIApp) bool { return e.ID == id })
		switch op {
		case "add":
			if i < 0 {
				if len(row) >= maxRow {
					return badRequest("the apps row is full")
				}
				row = append(row, store.HDMIApp{ID: id})
			} else {
				row[i].Hidden = slices.DeleteFunc(slices.Clone(row[i].Hidden), func(a string) bool { return a == acct })
			}
		case "remove":
			if i < 0 {
				return nil
			}
			// Others still see it: hidden for this account only.
			if acct != "" {
				row[i].Hidden = append(slices.Clone(row[i].Hidden), acct)
			} else {
				row = slices.Delete(row, i, i+1)
			}
		case "left", "right":
			if i < 0 {
				return nil
			}
			j := i - 1
			if op == "right" {
				j = i + 1
			}
			if j >= 0 && j < len(row) {
				row[i], row[j] = row[j], row[i]
			}
		default:
			return badRequest("invalid change")
		}
		st.HDMI.Apps.Row, st.HDMI.Apps.Set = row, true
		return nil
	})
}

// tvAppShown: an app is on the TV in place of the menu.
func tvAppShown() bool {
	r, err := hdmi.Send(hdmi.Request{Op: "status"})
	return err == nil && r.App != ""
}

// tvAppsChanged tells the TV menu to read its apps again.
func tvAppsChanged() { hdmiRemoteHub.broadcastJSON(map[string]any{"apps": "changed"}) }

func (s *Server) hdmiAppsRoutes() {
	// The row of the TV account (the kiosk), or of the signed-in account.
	s.user("GET /api/tv/apps", func(r *http.Request) (any, error) {
		acct := userOf(r)
		p := s.kioskProfile(r)
		row, cat := s.tvAppsFor(acct, p)
		// ?q=: the catalog filtered as the TV's store searches.
		if q := r.URL.Query().Get("q"); q != "" {
			cat = slices.DeleteFunc(cat, func(v tvAppView) bool { return !tvapps.Matches(v.Name, q) })
		}
		app := ""
		if rep, err := hdmi.Send(hdmi.Request{Op: "status"}); err == nil {
			app = rep.App
		}
		wv := widevineStatus()
		// A kids profile has no store on the TV.
		if p != nil && p.Kids {
			cat = []tvAppView{}
		}
		return map[string]any{"row": row, "catalog": cat, "widevine": wv.Installed, "android": s.hdmiSettings().Apps.Android, "app": app, "store": p == nil || !p.Kids}, nil
	})
	s.admin("GET /api/system/hdmi/apps", func(r *http.Request) (any, error) {
		row, cat := s.tvApps("")
		checks := waydroid.Checks(waydroid.System())
		return map[string]any{
			"row": row, "catalog": cat,
			"widevine": widevineStatus(), "arch": runtime.GOARCH,
			"kodi":       nativeInstalled("kodi"),
			"native":     map[string]bool{"kodi": nativeInstalled("kodi"), "retroarch": nativeInstalled("retroarch")},
			"updates":    s.tvUpdatesView(),
			"components": s.tvComponentsChecked(),
			"xdotool":    sys.Has("xdotool"),
			"browser":    filepath.Base(hdmi.Browser()),
			"android": map[string]any{
				"enabled": s.hdmiSettings().Apps.Android, "checks": checks, "ready": waydroid.Ready(checks),
				"hardware": waydroid.HardwareOK(checks), "refusal": waydroid.Refusal(checks), "apps": waydroid.SavedApps(),
			},
		}, nil
	})
	s.admin("PUT /api/system/hdmi/apps", func(r *http.Request) (any, error) {
		var req struct {
			Row *[]struct {
				ID     string   `json:"id"`
				Hidden []string `json:"hidden"`
				Server string   `json:"server"`
			} `json:"row"`
			Android *bool `json:"android"`
			// AutoUpdate: the app list updates itself (on by default).
			AutoUpdate *bool `json:"autoUpdate"`
			// AutoComponents: Kodi, RetroArch and Android update
			// by themselves when APT has newer packages.
			AutoComponents *bool `json:"autoComponents"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Android != nil && *req.Android {
			if err := s.needExperimental(); err != nil {
				return nil, err
			}
		}
		var row []store.HDMIApp
		if req.Row != nil {
			if len(*req.Row) > maxRow {
				return nil, badRequest("the apps row is full")
			}
			row = []store.HDMIApp{}
			for _, e := range *req.Row {
				if _, removed := s.tvCatalog().Find(e.ID); !s.tvCatalog().Current().ValidRowID(e.ID) && !removed {
					return nil, badRequest("unknown app: " + e.ID)
				}
				if slices.ContainsFunc(row, func(x store.HDMIApp) bool { return x.ID == e.ID }) {
					return nil, badRequest("an app is twice in the row")
				}
				hidden, err := s.usersExist(e.Hidden)
				if err != nil {
					return nil, err
				}
				srv := ""
				if a, _ := s.tvCatalog().Find(e.ID); a != nil && a.Kind == tvapps.KindServer {
					if srv, err = tvapps.ServerURL(e.Server); err != nil {
						return nil, badErr(err)
					}
				}
				row = append(row, store.HDMIApp{ID: e.ID, Hidden: hidden, Server: srv})
			}
		}
		if err := s.store.Update(func(st *store.State) error {
			if req.Row != nil {
				st.HDMI.Apps.Row, st.HDMI.Apps.Set = row, true
			}
			if req.Android != nil {
				st.HDMI.Apps.Android = *req.Android
			}
			if req.AutoUpdate != nil {
				st.HDMI.Apps.NoCatalogUpdate = !*req.AutoUpdate
			}
			if req.AutoComponents != nil {
				st.HDMI.Apps.AutoComponents = *req.AutoComponents
			}
			return nil
		}); err != nil {
			return nil, err
		}
		s.tvCatalog().Forget(s.tvRowIDs())
		s.audit(r, "system", "TV apps saved")
		tvAppsChanged()
		row2, _ := s.tvApps("")
		return map[string]any{"row": row2}, nil
	})
	// What the runner would start for an app (the VM has no TV: the tests
	// and the curious read the command here).
	s.admin("GET /api/system/hdmi/apps/{id}/command", func(r *http.Request) (any, error) {
		l, err := s.tvLaunch(r.PathValue("id"), "")
		if err != nil {
			return nil, err
		}
		browser := hdmi.Browser()
		if browser == "" {
			browser = "chromium"
		}
		home := "/var/lib/" + hdmi.KioskUser
		var cmd tvapps.Command
		switch l.Kind {
		case tvapps.KindWeb, tvapps.KindServer:
			cmd = tvapps.BrowserCommand(browser, home, *l)
		case tvapps.KindNative:
			cmd = tvapps.NativeCommand(*l)
		case tvapps.KindFlatpak:
			cmd = tvapps.FlatpakCommand(*l, sys.Has("dbus-run-session"), sys.Has("pulseaudio"))
		case tvapps.KindAndroid:
			steps := waydroid.StartSteps()
			cmd = tvapps.Command{Args: steps[len(steps)-1].Args}
			if l.Package != "" {
				cmd.Files = map[string]string{"then": strings.Join(waydroid.LaunchArgs(l.Package), " ")}
			}
		}
		if cmd.Files == nil {
			cmd.Files = map[string]string{}
		}
		return map[string]any{"kind": l.Kind, "user": hdmi.KioskUser, "profile": tvapps.ProfileDir(home, l.ID), "url": l.URL,
			"args": cmd.Args, "files": cmd.Files, "widevine": l.Widevine != ""}, nil
	})
	// Start an app on the TV, or come back to the menu (phone remote).
	s.user("POST /api/hdmi/apps/launch", func(r *http.Request) (any, error) {
		var req struct {
			ID string `json:"id"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if !s.hdmiRemoteAllowed(r) {
			return nil, forbidden("the TV remote is not allowed for this account")
		}
		rep, err := s.tvStart(req.ID, s.hdmiSettings().Account)
		if err != nil {
			return nil, err
		}
		return map[string]any{"app": rep.App}, nil
	})
	s.user("POST /api/hdmi/apps/home", func(r *http.Request) (any, error) {
		if !s.hdmiRemoteAllowed(r) {
			return nil, forbidden("the TV remote is not allowed for this account")
		}
		if _, err := hdmi.Send(hdmi.Request{Op: "home"}); err != nil {
			return nil, &Error{Status: http.StatusConflict, Msg: "the TV menu is not running"}
		}
		return map[string]any{"app": ""}, nil
	})

	// Protected video: Widevine, downloaded at the administrator's request.
	s.admin("POST /api/system/hdmi/widevine/install", func(r *http.Request) (any, error) {
		wv := widevineStatus()
		if wv.Method == "" {
			return nil, &Error{Status: http.StatusConflict, Msg: "Widevine is not available for this NAS: protected services (Netflix, Prime Video, Disney+…) cannot play on its TV"}
		}
		s.audit(r, "system", "Enabling protected video (Widevine)")
		endpoint := s.widevineUpdateURL()
		return s.jobs.Start("install", "Enable protected video (Widevine)", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			componentMu.Lock()
			defer componentMu.Unlock()
			defer tvAppsChanged()
			j.SetProgress(-1)
			if wv.Method == "apt" {
				return s.widevineAPT(ctx, j)
			}
			_, err := widevine.InstallGoogle(ctx, widevine.Client(), endpoint, j.Logf)
			return err
		}), nil
	})
	s.admin("DELETE /api/system/hdmi/widevine", func(r *http.Request) (any, error) {
		if runtime.GOARCH == "arm64" && sys.Has("dpkg-query") {
			if out, _ := sys.Run("dpkg-query", "-W", "-f=${Status}", "libwidevinecdm0"); strings.Contains(out, "install ok installed") {
				if _, err := sys.RunOpts(r.Context(), sys.Opts{Timeout: 10 * time.Minute, Env: []string{"DEBIAN_FRONTEND=noninteractive"}}, "apt-get", "remove", "-y", "libwidevinecdm0"); err != nil {
					return nil, err
				}
			}
		}
		if err := widevine.Remove(); err != nil {
			return nil, err
		}
		s.audit(r, "system", "Protected video (Widevine) removed")
		tvAppsChanged()
		return map[string]any{"installed": false}, nil
	})

	// Android: an APK of a NAS folder, installed at the next Android start.
	s.admin("POST /api/system/hdmi/android/apk", func(r *http.Request) (any, error) {
		var req struct {
			Path string `json:"path"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if !s.hdmiSettings().Apps.Android {
			return nil, &Error{Status: http.StatusConflict, Msg: "Android apps are turned off (TV settings)"}
		}
		if !strings.HasSuffix(strings.ToLower(req.Path), ".apk") {
			return nil, badRequest("choose an .apk file")
		}
		t, err := s.locate(r, req.Path)
		if err != nil || !t.acc.read || t.acc.ancestor {
			return nil, firstErr(err, errForbidden)
		}
		f, err := os.Open(t.abs)
		if err != nil {
			return nil, notFound("file not found")
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > 2<<30 {
			return nil, badRequest("choose an .apk file")
		}
		var magic [4]byte
		if _, err := io.ReadFull(f, magic[:]); err != nil || string(magic[:]) != "PK\x03\x04" {
			return nil, badRequest("this file is not an Android app (APK)")
		}
		f.Close()
		if err := waydroid.Queue(t.abs); err != nil {
			return nil, err
		}
		// Remembered: a newer version of it put in the same folder is
		// installed too (daily check).
		if info, err := waydroid.ParseAPK(t.abs); err == nil {
			_ = waydroid.Track(t.abs, info)
		}
		s.audit(r, "system", "Android app queued for the TV: "+filepath.Base(t.abs))
		return map[string]any{"queued": true}, nil
	})
	s.hdmiAppsUpdateRoutes()
}

// widevineAPT installs Raspberry Pi's libwidevinecdm0 (arm64): only that
// package is allowed from the Raspberry Pi archive (its pin is -1 for
// everything but the kernel).
func (s *Server) widevineAPT(ctx context.Context, j *jobs.Job) error {
	pin := "/etc/apt/preferences.d/strataos-widevine"
	if err := os.WriteFile(pin, []byte("# Protected video on the TV (Widevine), enabled in TV settings.\nPackage: libwidevinecdm0\nPin: origin archive.raspberrypi.com\nPin-Priority: 990\n"), 0o644); err != nil {
		return err
	}
	opts := sys.Opts{Output: j, Timeout: 30 * time.Minute, Env: []string{"DEBIAN_FRONTEND=noninteractive", "APT_LISTCHANGES_FRONTEND=none"}}
	if _, err := sys.RunOpts(ctx, opts, "apt-get", "update"); err != nil {
		return err
	}
	if _, err := sys.RunOpts(ctx, opts, "apt-get", "install", "-y", "--no-install-recommends", "libwidevinecdm0"); err != nil {
		_ = os.Remove(pin)
		return err
	}
	events.Publish(events.Components, "widevine")
	return widevine.LinkRPi()
}

// kioskAppMsg handles what the TV menu asks about apps on its channel: it
// acts as the TV account; an error is sent back to the page to show.
func (s *Server) kioskAppMsg(ctx context.Context, c *websocket.Conn, m kioskMsg) {
	acct := s.hdmiSettings().Account
	var err error
	if m.Check {
		// The answer goes back on the channel (the TV's session only reads).
		r := s.tvAskCheck(ctx, false)
		b, _ := json.Marshal(map[string]any{"appCheck": r})
		wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = c.Write(wctx, websocket.MessageText, b)
		cancel()
		return
	}
	p := s.tvActiveProfile()
	if m.Launch != "" {
		_, err = s.tvStartFor(m.Launch, acct, p)
	} else if m.Row != nil && (m.Row.Op == "install" || m.Row.Op == "update" || m.Row.Op == "uninstall") {
		// An app from Flathub (h_hdmi_flatpak.go): the TV hears back with
		// "apps changed" when it is done.
		err = s.flatpakFromTV(m.Row.Op, m.Row.ID, acct, p)
	} else if m.Row != nil {
		switch {
		case p != nil && p.Kids:
			err = forbidden("a kids profile cannot change its apps")
		case p != nil && !p.AllApps:
			err = s.tvProfileRowEdit(p, m.Row.Op, m.Row.ID)
		default:
			err = s.tvRowEdit(m.Row.Op, m.Row.ID, acct)
		}
		if err == nil {
			tvAppsChanged()
		}
	}
	if err != nil {
		b, _ := json.Marshal(map[string]any{"appError": err.Error()})
		wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = c.Write(wctx, websocket.MessageText, b)
		cancel()
	}
}
