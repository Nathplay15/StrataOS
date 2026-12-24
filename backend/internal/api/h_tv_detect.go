package api

// The TV found by itself (0.21): when a TV is plugged into the HDMI output,
// the NAS reads what it is (EDID), chooses the resolution of the menu, finds
// the remotes (the TV's own through HDMI-CEC, infrared receivers, USB and
// Bluetooth remotes) and reads their keys with one key map, tells the
// administrators and offers the TV mode in one click; the TV itself shows a
// welcome screen until then. Bluetooth accessories can be paired from the
// TV with its remote.

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/bluetooth"
	"strataos/internal/cec"
	"strataos/internal/cinema"
	"strataos/internal/console"
	"strataos/internal/hdmi"
	"strataos/internal/store"
	"strataos/internal/tvdetect"
)

// ---- Detection ----

// tvInputs lists the input devices (a variable for tests).
var tvInputs = tvdetect.List

// tvScreen describes the connected screen ("connected": false without one).
func (s *Server) tvScreen() map[string]any {
	d, ok := hdmi.Connected()
	if !ok {
		return map[string]any{"connected": false}
	}
	modes := hdmi.Modes(d.Connector)
	setting := s.hdmiSettings().Resolution
	out := map[string]any{"connected": true, "connector": d.Connector, "modes": nonNil(modes),
		"mode": hdmi.PickMode(modes, setting), "preferred": d.Mode}
	if si, ok := hdmi.Screen(d.Connector); ok {
		out["screen"] = si
	} else {
		out["screen"] = nil
	}
	return out
}

// tvRemoteWay is how the menu is driven, for a beginner: "cec" (the TV's
// own remote), "ir", "remote" (USB or Bluetooth), "keyboard", "gamepad",
// "phone" (nothing plugged in: the phone remote).
func tvRemoteWay(cecTV bool, sum tvdetect.Summary) string {
	switch {
	case cecTV:
		return "cec"
	case slices.ContainsFunc(sum.Remotes, func(d tvdetect.Device) bool { return d.Kind == tvdetect.KindIR }):
		return "ir"
	case len(sum.Remotes) > 0:
		return "remote"
	case len(sum.Gamepads) > 0:
		return "gamepad"
	case len(sum.Keyboards) > 0:
		return "keyboard"
	}
	return "phone"
}

// tvDetection is everything found around the TV.
func (s *Server) tvDetection(ctx context.Context) map[string]any {
	c := s.hdmiSettings()
	sum := tvdetect.Summarize(tvInputs())
	cecDev, cecTV := "", false
	if cec.Installed() {
		cecDev = cecDevice()
	}
	if cecDev != "" {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		cecTV = cec.PhysAddr(cctx, cecDev) != ""
		cancel()
	}
	return map[string]any{
		"screen":     s.tvScreen(),
		"resolution": c.Resolution,
		"cec":        map[string]any{"adapter": cecDev != "", "tv": cecTV, "installed": cec.Installed()},
		"inputs":     sum,
		"remote":     tvRemoteWay(cecTV, sum),
		"bluetooth":  map[string]any{"installed": bluetooth.Installed(), "adapter": bluetooth.HasAdapter()},
		"setUp":      !c.Off && c.Account != "",
		"enabled":    !c.Off,
	}
}

// ---- The remotes read by the NAS ----

type tvInputWatchers struct {
	mu   sync.Mutex
	stop map[string]context.CancelFunc // event node → its reader
}

var tvWatch = &tvInputWatchers{stop: map[string]context.CancelFunc{}}

// tvInputKey sends a key of a remote to the menu (or the app shown).
var tvInputKey = func(k string) {
	if volumeKey(k) {
		remoteVolume(k)
	} else {
		remoteKey(k)
	}
}

// tvWatchFn reads one remote (a variable for tests).
var tvWatchFn = tvdetect.Watch

// syncRemotes keeps one reader per remote while the menu runs, and lets
// the remotes go when it is off.
func (w *tvInputWatchers) sync(want bool, list []tvdetect.Device) {
	w.mu.Lock()
	defer w.mu.Unlock()
	keep := map[string]bool{}
	if want {
		for _, d := range list {
			if d.Drives() {
				keep[d.Event] = true
			}
		}
	}
	for ev, cancel := range w.stop {
		if !keep[ev] {
			cancel()
			delete(w.stop, ev)
		}
	}
	for ev := range keep {
		if _, ok := w.stop[ev]; ok {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		w.stop[ev] = cancel
		go func(ev string) {
			err := tvWatchFn(ctx, ev, func(k string) { tvInputKey(k) })
			if ctx.Err() == nil {
				slog.Info("tv: remote gone", "node", ev, "err", err)
			}
			w.mu.Lock()
			if c, ok := w.stop[ev]; ok && ctx.Err() == nil {
				c()
				delete(w.stop, ev)
			}
			w.mu.Unlock()
		}(ev)
	}
}

func (w *tvInputWatchers) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.stop)
}

// tvDetectLoop: the remotes and the TVs plugged in, every 10 seconds.
func (s *Server) tvDetectLoop() {
	if os.Geteuid() != 0 {
		return
	}
	// The runner reads the resolution from the data folder.
	if err := hdmi.WriteResolution(s.dataDir, s.hdmiSettings().Resolution); err != nil {
		slog.Warn("tv: resolution", "err", err)
	}
	for {
		s.tvDetectTick()
		time.Sleep(10 * time.Second)
	}
}

func (s *Server) tvDetectTick() {
	c := s.hdmiSettings()
	// Only while a screen shows the menu: without one, the keys stay the
	// system's (a keyboard's media keys on the console screen).
	_, screen := hdmi.Connected()
	tvWatch.sync(screen && !c.Off && !c.RemoteKeysOff && hdmiInstalled(), tvInputs())
	s.tvAnnounce(c)
}

// screenID names a screen for the announcements.
func screenID(connector string, si hdmi.ScreenInfo) string {
	return strings.Join([]string{connector, si.Maker, si.Name}, "|")
}

// screenLabel is how a screen is named to people ("Samsung SAMSUNG 55"").
func screenLabel(si hdmi.ScreenInfo) string {
	parts := []string{}
	if si.Maker != "" {
		parts = append(parts, si.Maker)
	}
	if si.Name != "" && !strings.EqualFold(si.Name, si.Maker) {
		parts = append(parts, si.Name)
	}
	if si.Inches > 0 {
		parts = append(parts, strconv.Itoa(si.Inches)+"\"")
	}
	if len(parts) == 0 {
		return "TV"
	}
	return strings.Join(parts, " ")
}

// tvAnnounce tells the administrators, once per screen, that a TV is
// plugged in and waits for its one-click setup.
func (s *Server) tvAnnounce(c store.HDMIConsole) {
	if c.Off || c.Account != "" {
		return
	}
	d, ok := hdmi.Connected()
	if !ok {
		return
	}
	si, _ := hdmi.Screen(d.Connector)
	id := screenID(d.Connector, si)
	if slices.Contains(c.Announced, id) {
		return
	}
	if err := s.store.Update(func(st *store.State) error {
		st.HDMI.Announced = append(st.HDMI.Announced, id)
		if len(st.HDMI.Announced) > 20 {
			st.HDMI.Announced = st.HDMI.Announced[len(st.HDMI.Announced)-20:]
		}
		return nil
	}); err != nil {
		return
	}
	s.notifyKey("info", "TV", "A TV is plugged into the NAS ({0}). Open Settings, TV (HDMI output) to set up the TV mode in one click.", screenLabel(si))
}

// tvSetupURL is the settings page the TV's welcome screen shows as a QR
// code (plain HTTP on the LAN, like the phone remote's).
func (s *Server) tvSetupURL() string {
	port := s.httpPort
	if port == "" {
		port = "7070"
	}
	u := tvRemoteURL(console.LANAddresses(), port)
	if u == "" {
		return ""
	}
	return strings.TrimSuffix(u, "/tv-remote") + "/system/settings#settings-hdmi"
}

// ---- Bluetooth, from the settings and from the TV ----

func btStartScan() error {
	if err := btUsable(); err != nil {
		return err
	}
	btState.mu.Lock()
	defer btState.mu.Unlock()
	if !btState.scanning {
		btState.scanning, btState.scanErr = true, ""
		go func() {
			btReady()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			err := bluetooth.Scan(ctx, 12*time.Second)
			cancel()
			btState.mu.Lock()
			btState.scanning = false
			if err != nil {
				btState.scanErr = err.Error()
			}
			btState.mu.Unlock()
		}()
	}
	return nil
}

func (s *Server) btStartPair(r *http.Request, macIn string) error {
	mac := strings.ToUpper(strings.TrimSpace(macIn))
	if !bluetooth.ValidMAC(mac) {
		return badRequest("invalid device address")
	}
	if err := btUsable(); err != nil {
		return err
	}
	btState.mu.Lock()
	if p := btState.pairing; p != nil && (p.State == "pairing" || p.State == "pin") {
		btState.mu.Unlock()
		return &Error{Status: http.StatusConflict, Msg: "another device is being paired"}
	}
	btState.pairing = &bluetooth.PairState{MAC: mac, State: "pairing"}
	btState.mu.Unlock()
	if isKiosk(r) {
		s.auditAs(r, "TV", "system", "Pairing Bluetooth device "+mac+" from the TV")
	} else {
		s.audit(r, "system", "Pairing Bluetooth device "+mac)
	}
	go func() {
		btReady()
		err := bluetooth.Pair(context.Background(), mac, func(p bluetooth.PairState) {
			btState.mu.Lock()
			cp := p
			btState.pairing = &cp
			btState.mu.Unlock()
		})
		btState.mu.Lock()
		if err != nil && (btState.pairing == nil || btState.pairing.State != "failed") {
			btState.pairing = &bluetooth.PairState{MAC: mac, State: "failed", Error: err.Error()}
		}
		btState.mu.Unlock()
	}()
	return nil
}

// auditAs records an action of the TV (its session may have no account yet).
func (s *Server) auditAs(r *http.Request, who, category, msg string) {
	if userOf(r) != "" {
		s.audit(r, category, msg)
		return
	}
	slog.Info("audit", "user", who, "category", category, "msg", msg)
}

// ---- The TV's own routes without an account ----

// hdmiKioskOpen are the kiosk routes that work before an account is chosen
// for the TV: its welcome screen and the pairing of a remote.
var hdmiKioskOpen = []string{"GET /api/tv/setup", "GET /api/tv/bluetooth", "POST /api/tv/bluetooth/scan", "POST /api/tv/bluetooth/pair"}

func hdmiKioskOpenPath(method, p string) bool { return slices.Contains(hdmiKioskOpen, method+" "+p) }

var errNotKiosk = &Error{Status: http.StatusNotFound, Msg: "not found"}

// ---- Folders: every other media of the NAS ----

// tvMediaKind is what the TV does with a file: "video", "audio", "image"
// or "" (not shown).
func tvMediaKind(name string) string {
	ext := strings.ToLower(path.Ext(name))
	switch {
	case cinema.IsVideo(name):
		return "video"
	case slices.Contains([]string{".mp3", ".flac", ".ogg", ".oga", ".opus", ".m4a", ".aac", ".wav", ".wma", ".alac", ".aiff", ".aif"}, ext):
		return "audio"
	case tvPictureTypes[ext] != "":
		return "image"
	}
	return ""
}

// tvPictureTypes are the pictures a browser shows by itself (never SVG:
// it may hold scripts).
var tvPictureTypes = map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif",
	".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp"}

type tvEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Kind string `json:"kind"` // folder | video | audio | image
	Size int64  `json:"size,omitempty"`
}

const tvFolderMax = 3000

// tvFolders lists a folder for the TV: its sub-folders and its media files
// only. With no path, the shared folders the account may read.
func (s *Server) tvFolders(r *http.Request, p string) (map[string]any, error) {
	me := userOf(r)
	if p == "" {
		out := []tvEntry{}
		grants := s.shareGrants(me)
		s.store.Read(func(st *store.State) {
			for _, sh := range st.Shares {
				if g, ok := grantFor(grants, sh.Path); ok && g.path == sh.Path && readablePerm(g.perm) {
					out = append(out, tvEntry{Name: sh.Name, Path: sh.Path, Kind: "folder"})
				}
			}
		})
		sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
		return map[string]any{"path": "", "parent": "", "entries": out}, nil
	}
	t, err := s.locate(r, p)
	if err != nil {
		return nil, err
	}
	if !t.acc.read || t.acc.ancestor {
		return nil, notFound("folder not found")
	}
	if t.acc.e2e != "" {
		return map[string]any{"path": t.abs, "parent": s.tvParent(r, t.abs), "entries": []tvEntry{}, "locked": true}, nil
	}
	rt, err := t.open()
	if err != nil {
		return nil, err
	}
	defer rt.Close()
	dir, err := rt.Open(t.rel)
	if err != nil {
		return nil, notFound("folder not found")
	}
	ents, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return nil, notFound("not a folder")
	}
	out := []tvEntry{}
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, ".") || strings.HasPrefix(n, "@") || n == "#recycle" {
			continue
		}
		c := t.child(n)
		if e.IsDir() {
			// A nested share closed to the account is not shown.
			if ct, err := s.locate(r, c.abs); err != nil || !ct.acc.read {
				continue
			}
			out = append(out, tvEntry{Name: n, Path: c.abs, Kind: "folder"})
		} else if k := tvMediaKind(n); k != "" && e.Type().IsRegular() {
			var size int64
			if fi, err := e.Info(); err == nil {
				size = fi.Size()
			}
			out = append(out, tvEntry{Name: n, Path: c.abs, Kind: k, Size: size})
		}
		if len(out) >= tvFolderMax {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Kind == "folder") != (out[j].Kind == "folder") {
			return out[i].Kind == "folder"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return map[string]any{"path": t.abs, "parent": s.tvParent(r, t.abs), "entries": out}, nil
}

// tvParent is the folder Back goes to: the parent inside the share, ""
// (the list of shares) at a share's root.
func (s *Server) tvParent(r *http.Request, abs string) string {
	me := userOf(r)
	if g, ok := grantFor(s.shareGrants(me), abs); ok && g.path == abs {
		return ""
	}
	parent := path.Dir(abs)
	if t, err := s.locate(r, parent); err != nil || t.acc.ancestor {
		return ""
	}
	return parent
}

// ---- Routes ----

func (s *Server) tvDetectRoutes() {
	s.admin("GET /api/system/hdmi/detect", func(r *http.Request) (any, error) {
		return s.tvDetection(r.Context()), nil
	})
	// "Set up the TV mode": the menu on, the library of the chosen account,
	// the automatic resolution, the TV's remote read.
	s.admin("POST /api/system/hdmi/setup", func(r *http.Request) (any, error) {
		var req struct {
			Account string `json:"account"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		acct := strings.TrimSpace(req.Account)
		if acct == "" {
			return nil, badRequest("choose the account whose films, photos and music the TV shows")
		}
		if _, err := s.usersExist([]string{acct}); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error {
			st.HDMI.Account, st.HDMI.Off, st.HDMI.Decided = acct, false, true
			st.HDMI.CEC.KeysOff, st.HDMI.RemoteKeysOff = false, false
			return nil
		}); err != nil {
			return nil, err
		}
		if hdmiInstalled() && (unitState("is-enabled", hdmiUnit) != "enabled" || unitState("is-active", hdmiUnit) != "active") {
			if err := setHDMI(true); err != nil {
				return nil, err
			}
		}
		// The welcome screen of the TV becomes the menu.
		hdmiRemoteHub.broadcastJSON(map[string]any{"profiles": "changed"})
		s.audit(r, "system", "TV mode set up for the account "+acct)
		return map[string]any{"setUp": true}, nil
	})

	// The welcome screen of the TV, before the TV mode is set up.
	s.user("GET /api/tv/setup", func(r *http.Request) (any, error) {
		if !isKiosk(r) {
			return nil, errNotKiosk
		}
		c := s.hdmiSettings()
		out := map[string]any{"setUp": c.Account != "", "url": "", "screen": nil, "remote": ""}
		if c.Account == "" {
			out["url"] = s.tvSetupURL()
			d := s.tvDetection(r.Context())
			out["remote"] = d["remote"]
			if sc, _ := d["screen"].(map[string]any); sc != nil {
				if si, ok := sc["screen"].(hdmi.ScreenInfo); ok {
					out["screen"] = map[string]any{"label": screenLabel(si)}
				}
			}
		}
		return out, nil
	})

	s.user("GET /api/tv/bluetooth", func(r *http.Request) (any, error) {
		if !isKiosk(r) {
			return nil, errNotKiosk
		}
		out := s.bluetoothStatus(r.Context())
		out["allowed"] = !s.hdmiSettings().NoPairFromTV
		return out, nil
	})
	tvPairAllowed := func(r *http.Request) error {
		if !isKiosk(r) {
			return errNotKiosk
		}
		if s.hdmiSettings().NoPairFromTV {
			return forbidden("pairing from the TV is turned off (Settings, Accessories)")
		}
		return nil
	}
	s.user("POST /api/tv/bluetooth/scan", func(r *http.Request) (any, error) {
		if err := tvPairAllowed(r); err != nil {
			return nil, err
		}
		if err := btStartScan(); err != nil {
			return nil, err
		}
		return map[string]any{"scanning": true}, nil
	})
	s.user("POST /api/tv/bluetooth/pair", func(r *http.Request) (any, error) {
		if err := tvPairAllowed(r); err != nil {
			return nil, err
		}
		var req struct {
			MAC string `json:"mac"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.btStartPair(r, req.MAC); err != nil {
			return nil, err
		}
		return map[string]any{"pairing": true}, nil
	})

	// A picture of a folder, as it is (the browser's own formats only).
	s.userRaw("GET /api/tv/picture", func(w http.ResponseWriter, r *http.Request) {
		ct := tvPictureTypes[strings.ToLower(path.Ext(r.URL.Query().Get("path")))]
		if ct == "" {
			writeErr(w, badRequest("not a picture the TV can show"))
			return
		}
		t, f, fi, err := s.openRead(r, r.URL.Query().Get("path"))
		if err != nil {
			writeErr(w, err)
			return
		}
		defer f.Close()
		if !fi.Mode().IsRegular() || fi.Size() > 80<<20 {
			writeErr(w, badRequest("not a picture the TV can show"))
			return
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		http.ServeContent(w, r, path.Base(t.abs), fi.ModTime(), f)
	})
	// Every other media of the NAS: the folders the TV account may read.
	s.user("GET /api/tv/folders", func(r *http.Request) (any, error) {
		return s.tvFolders(r, r.URL.Query().Get("path"))
	})
}
