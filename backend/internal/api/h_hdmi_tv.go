package api

// The TV around the HDMI menu (0.16): the TV's own remote and power through
// HDMI-CEC, Bluetooth accessories (remotes, gamepads, keyboards), what the
// menu is doing (for the phone remote and the TV's standby), and the extras
// of its screen saver (clock, weather, QR code of the phone remote).

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/bluetooth"
	"strataos/internal/cec"
	"strataos/internal/console"
	"strataos/internal/hdmi"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/weather"
)

// ---- What the menu is doing ----

// kioskStates are the states the kiosk page reports.
var kioskStates = map[string]bool{"menu": true, "playing": true, "music": true, "saver": true, "photos": true}

// nowPlaying is what the TV plays, as the kiosk reports it (shown by the
// phone remote).
type nowPlaying struct {
	Kind     string  `json:"kind"` // video | music | photos
	Title    string  `json:"title"`
	Artist   string  `json:"artist,omitempty"`
	Album    string  `json:"album,omitempty"`
	At       float64 `json:"at"`
	Duration float64 `json:"duration"`
	Paused   bool    `json:"paused"`
}

// kioskMsg is a message of the kiosk page on its channel.
type kioskMsg struct {
	State string      `json:"state"`
	Now   *nowPlaying `json:"now"`
	// Launch: start this app of the row (0.17).
	Launch string `json:"launch"`
	// Row: a change of the apps row from the TV's own store.
	Row *struct {
		Op string `json:"op"` // add | remove | left | right
		ID string `json:"id"`
	} `json:"row"`
	// Check: "Check for new apps" from the TV's store.
	Check bool `json:"check"`
}

// sanitize keeps a report within bounds (it is shown to other accounts).
func (n *nowPlaying) sanitize() {
	cut := func(s string) string {
		s = strings.Map(func(r rune) rune {
			if r < 0x20 {
				return -1
			}
			return r
		}, s)
		if len([]rune(s)) > 200 {
			s = string([]rune(s)[:200])
		}
		return s
	}
	switch n.Kind {
	case "video", "music", "photos":
	default:
		n.Kind = "video"
	}
	n.Title, n.Artist, n.Album = cut(n.Title), cut(n.Artist), cut(n.Album)
	if n.At < 0 || n.At > 1e7 {
		n.At = 0
	}
	if n.Duration < 0 || n.Duration > 1e7 {
		n.Duration = 0
	}
}

// kioskReport records a message of the kiosk; it returns the new state when
// it changed ("" otherwise).
func (h *remoteHub) kioskReport(m kioskMsg, now time.Time) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !kioskStates[m.State] {
		return ""
	}
	if m.Now != nil {
		m.Now.sanitize()
	}
	changed := m.State != h.state
	if changed {
		h.state, h.since, h.standbySent = m.State, now, false
	}
	h.now = m.Now
	if changed {
		return m.State
	}
	return ""
}

// kioskStatus is what the phone remote shows.
func (h *remoteHub) kioskStatus() map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]any{"connected": h.kiosks > 0, "state": h.state, "now": nil}
	if h.kiosks == 0 {
		out["state"] = ""
	} else if h.now != nil {
		cp := *h.now
		out["now"] = &cp
	}
	return out
}

// kioskConnected counts a kiosk page; it reports whether the menu starts
// (no kiosk page was there for ten minutes): the TV may be switched on.
func (h *remoteHub) kioskConnected(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.kiosks++
	start := h.kiosks == 1 && (h.lastGone.IsZero() || now.Sub(h.lastGone) > 10*time.Minute)
	h.state, h.since, h.now, h.standbySent = "menu", now, nil, false
	return start
}

func (h *remoteHub) kioskGone(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.kiosks > 0 {
		h.kiosks--
	}
	if h.kiosks == 0 {
		h.lastGone, h.state, h.now = now, "", nil
	}
}

// standbyDue reports, once per screen saver, that it has run for d.
func (h *remoteHub) standbyDue(d time.Duration, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if d <= 0 || h.kiosks == 0 || h.state != "saver" || h.standbySent || now.Sub(h.since) < d {
		return false
	}
	h.standbySent = true
	return true
}

// broadcastJSON sends a command (not a key) to the kiosk pages.
func (h *remoteHub) broadcastJSON(v any) {
	b, err := json.Marshal(v)
	if err == nil {
		h.broadcast(string(b))
	}
}

// ---- HDMI-CEC ----

type cecRunner struct {
	mu     sync.Mutex
	dev    string
	cancel context.CancelFunc
	err    string
}

var cecState = &cecRunner{}

// cecDevice is the adapter used: the first one (a Raspberry Pi 4 has one
// per HDMI port; the kiosk uses the first connected screen).
func cecDevice() string {
	if d := cec.Devices(); len(d) > 0 {
		return d[0]
	}
	return ""
}

// cecLoop keeps a listener on the CEC adapter while the HDMI menu is on and
// the TV remote is allowed, and puts the TV in standby after the screen
// saver ran the chosen time.
func (s *Server) cecLoop() {
	for {
		s.cecTick(time.Now())
		time.Sleep(15 * time.Second)
	}
}

func (s *Server) cecTick(now time.Time) {
	c := s.hdmiSettings()
	dev := ""
	if !c.Off && cec.Installed() {
		dev = cecDevice()
	}
	want := dev != "" && !c.CEC.KeysOff
	cecState.mu.Lock()
	if cecState.cancel != nil && (!want || cecState.dev != dev) {
		cecState.cancel()
		cecState.cancel, cecState.dev = nil, ""
	}
	if want && cecState.cancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		cecState.cancel, cecState.dev, cecState.err = cancel, dev, ""
		go func() {
			if err := cec.Configure(ctx, dev); err != nil {
				slog.Warn("hdmi-cec: configure", "dev", dev, "err", err)
			}
			err := cec.Listen(ctx, dev, remoteKey)
			cecState.mu.Lock()
			if err != nil {
				cecState.err = err.Error()
				slog.Warn("hdmi-cec: listener stopped", "dev", dev, "err", err)
			}
			// Started again by the next tick.
			if cecState.dev == dev && ctx.Err() == nil {
				cecState.cancel, cecState.dev = nil, ""
			}
			cecState.mu.Unlock()
			cancel()
		}()
	}
	cecState.mu.Unlock()
	// Never while an app is shown (the menu behind it sits idle).
	if dev != "" && !tvAppShown() && hdmiRemoteHub.standbyDue(time.Duration(c.CEC.StandbyMinutes)*time.Minute, now) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if err := cec.Standby(ctx, dev); err != nil {
			slog.Warn("hdmi-cec: standby", "err", err)
		} else {
			slog.Info("hdmi-cec: TV put in standby after the screen saver")
		}
		cancel()
	}
}

// cecWake switches the TV on and to the NAS input when the administrator
// allowed it (in the background: a CEC bus answers slowly).
func (s *Server) cecWake(why string) {
	c := s.hdmiSettings()
	if c.Off || !c.CEC.Wake || !cec.Installed() {
		return
	}
	dev := cecDevice()
	if dev == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := cec.Wake(ctx, dev); err != nil {
			slog.Info("hdmi-cec: TV not switched on", "why", why, "err", err)
		}
	}()
}

// cecStatus is what the settings show about HDMI-CEC.
func cecStatus(ctx context.Context) map[string]any {
	devs := cec.Devices()
	out := map[string]any{"installed": cec.Installed(), "devices": append([]string{}, devs...), "tv": false, "listening": false, "error": ""}
	cecState.mu.Lock()
	out["listening"] = cecState.cancel != nil
	out["error"] = cecState.err
	cecState.mu.Unlock()
	if len(devs) > 0 && cec.Installed() {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		out["tv"] = cec.PhysAddr(ctx, devs[0]) != ""
		cancel()
	}
	return out
}

// ---- Bluetooth ----

type btRunner struct {
	mu       sync.Mutex
	scanning bool
	pairing  *bluetooth.PairState
	scanErr  string
}

var btState = &btRunner{}

// btReady starts BlueZ when its service is installed but stopped.
func btReady() {
	if unitState("is-active", "bluetooth.service") != "active" {
		_, _ = sys.Run("systemctl", "start", "bluetooth.service")
	}
}

func (s *Server) bluetoothStatus(ctx context.Context) map[string]any {
	installed, adapter := bluetooth.Installed(), bluetooth.HasAdapter()
	out := map[string]any{"installed": installed, "adapter": adapter, "scanning": false, "devices": []bluetooth.Device{}, "pairing": nil, "error": ""}
	btState.mu.Lock()
	out["scanning"], out["error"] = btState.scanning, btState.scanErr
	if btState.pairing != nil {
		cp := *btState.pairing
		out["pairing"] = &cp
	}
	btState.mu.Unlock()
	if installed && adapter {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if list, err := bluetooth.List(ctx); err == nil && list != nil {
			// Phones and headphones are not for the TV menu: only what
			// drives it is offered.
			kept := []bluetooth.Device{}
			for _, d := range list {
				if d.Paired || d.Type == "remote" || d.Type == "gamepad" || d.Type == "keyboard" || d.Type == "mouse" || d.Type == "other" {
					kept = append(kept, d)
				}
			}
			out["devices"] = kept
		}
	}
	return out
}

var errNoBluetooth = &Error{Status: http.StatusConflict, Msg: "this NAS has no Bluetooth adapter"}

func btUsable() error {
	if !bluetooth.Installed() {
		return &Error{Status: http.StatusConflict, Msg: "Bluetooth is not installed: install the TV remote and accessories component"}
	}
	if !bluetooth.HasAdapter() {
		return errNoBluetooth
	}
	return nil
}

// ---- Screen saver ----

var tvWeather = weather.New()

// tvRemoteURL is the address of the QR code of the screen saver: the phone
// remote page on the NAS's LAN address, in plain HTTP like the console's QR
// code (a phone opens it without a certificate warning). The phone signs in
// there as usual: never a token or a password in it.
func tvRemoteURL(addrs []string, port string) string {
	if len(addrs) == 0 || port == "" {
		return ""
	}
	return "http://" + net.JoinHostPort(addrs[0], port) + "/tv-remote"
}

func (s *Server) screensaver(ctx context.Context) map[string]any {
	c := s.hdmiSettings().Saver
	out := map[string]any{"clock": !c.ClockOff, "clock12": c.Clock12, "weather": nil, "qr": "", "place": ""}
	if !c.WeatherOff && weather.ValidCoords(c.Lat, c.Lon) {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		if w := tvWeather.Get(ctx, c.WeatherURL, c.Lat, c.Lon, c.Fahrenheit); w != nil {
			out["weather"], out["place"] = w, c.Place
		}
		cancel()
	}
	if !c.QROff {
		port := s.httpPort
		if port == "" {
			port = "7070"
		}
		out["qr"] = tvRemoteURL(console.LANAddresses(), port)
	}
	return out
}

// ---- Routes ----

func (s *Server) hdmiTVRoutes() {
	// The screen saver of the TV (and of the cinema page): what it shows.
	s.user("GET /api/hdmi/screensaver", func(r *http.Request) (any, error) {
		return s.screensaver(r.Context()), nil
	})
	// What the TV menu is doing, for the phone remote.
	s.user("GET /api/hdmi/now", func(r *http.Request) (any, error) {
		if !s.hdmiRemoteAllowed(r) {
			return nil, forbidden("the TV remote is not allowed for this account")
		}
		out := hdmiRemoteHub.kioskStatus()
		// The remote has volume keys (0.17.2): "tv" through HDMI-CEC,
		// "player" the menu's player and the apps.
		out["volume"] = tvVolumeWay()
		out["app"] = ""
		if rep, err := hdmi.Send(hdmi.Request{Op: "status"}); err == nil {
			out["app"] = rep.Name
		}
		return out, nil
	})
	// Play a video of the library on the TV ("Play on the TV").
	s.user("POST /api/hdmi/remote/play", func(r *http.Request) (any, error) {
		var req struct {
			Path  string  `json:"path"`
			Start float64 `json:"start"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if !s.hdmiRemoteAllowed(r) {
			return nil, forbidden("the TV remote is not allowed for this account")
		}
		t, err := s.locate(r, req.Path)
		if err != nil || !t.acc.read || t.acc.ancestor {
			return nil, firstErr(err, errForbidden)
		}
		// The TV plays it as its own account: it must be able to read it.
		acct := s.hdmiSettings().Account
		if acct == "" {
			return nil, badRequest("no account is chosen for the TV (Settings, Console screen)")
		}
		if tt, err := s.locateFor(acct, false, t.abs); err != nil || !tt.acc.read || tt.acc.ancestor {
			return nil, badRequest("the TV account cannot read this video")
		}
		if hdmiRemoteHub.kioskStatus()["connected"] != true {
			return nil, &Error{Status: http.StatusConflict, Msg: "the TV menu is not running"}
		}
		if req.Start < 0 || req.Start > 1e7 {
			req.Start = 0
		}
		s.cecWake("play")
		hdmiRemoteHub.broadcastJSON(map[string]any{"play": t.abs, "start": req.Start})
		return map[string]any{"sent": true}, nil
	})

	s.admin("POST /api/system/hdmi/cec/test", func(r *http.Request) (any, error) {
		var req struct {
			Action string `json:"action"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if !cec.Installed() {
			return nil, &Error{Status: http.StatusConflict, Msg: "HDMI-CEC is not installed: install the TV remote and accessories component"}
		}
		dev := cecDevice()
		if dev == "" {
			return nil, &Error{Status: http.StatusConflict, Msg: "this NAS has no HDMI-CEC adapter"}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		var err error
		switch req.Action {
		case "wake":
			err = cec.Wake(ctx, dev)
		case "standby":
			err = cec.Standby(ctx, dev)
		default:
			return nil, badRequest("invalid action")
		}
		if err != nil {
			return nil, &Error{Status: http.StatusBadGateway, Msg: "the TV did not answer: " + err.Error()}
		}
		return map[string]any{"ok": true}, nil
	})

	s.admin("GET /api/system/hdmi/bluetooth", func(r *http.Request) (any, error) {
		return s.bluetoothStatus(r.Context()), nil
	})
	s.admin("POST /api/system/hdmi/bluetooth/scan", func(r *http.Request) (any, error) {
		if err := btUsable(); err != nil {
			return nil, err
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
		return map[string]any{"scanning": true}, nil
	})
	s.admin("POST /api/system/hdmi/bluetooth/pair", func(r *http.Request) (any, error) {
		var req struct {
			MAC string `json:"mac"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		mac := strings.ToUpper(strings.TrimSpace(req.MAC))
		if !bluetooth.ValidMAC(mac) {
			return nil, badRequest("invalid device address")
		}
		if err := btUsable(); err != nil {
			return nil, err
		}
		btState.mu.Lock()
		if p := btState.pairing; p != nil && (p.State == "pairing" || p.State == "pin") {
			btState.mu.Unlock()
			return nil, &Error{Status: http.StatusConflict, Msg: "another device is being paired"}
		}
		btState.pairing = &bluetooth.PairState{MAC: mac, State: "pairing"}
		btState.mu.Unlock()
		s.audit(r, "system", "Pairing Bluetooth device "+mac)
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
		return map[string]any{"pairing": true}, nil
	})
	s.admin("POST /api/system/hdmi/bluetooth/remove", func(r *http.Request) (any, error) {
		var req struct {
			MAC string `json:"mac"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		mac := strings.ToUpper(strings.TrimSpace(req.MAC))
		if !bluetooth.ValidMAC(mac) {
			return nil, badRequest("invalid device address")
		}
		if err := btUsable(); err != nil {
			return nil, err
		}
		if err := bluetooth.Remove(r.Context(), mac); err != nil {
			return nil, badErr(err)
		}
		btState.mu.Lock()
		if btState.pairing != nil && btState.pairing.MAC == mac {
			btState.pairing = nil
		}
		btState.mu.Unlock()
		s.audit(r, "system", "Removed Bluetooth device "+mac)
		return nil, nil
	})

	// City search for the weather of the screen saver.
	s.admin("GET /api/system/hdmi/weather/search", func(r *http.Request) (any, error) {
		base := ""
		if u := s.hdmiSettings().Saver.WeatherURL; u != "" {
			// A self-hosted Open-Meteo answers the search on the same host.
			if i := strings.Index(u, "/v1/"); i > 0 {
				base = u[:i] + "/v1/search"
			}
		}
		list, err := tvWeather.Search(r.Context(), base, r.URL.Query().Get("q"), shortLang(r))
		if err != nil {
			return nil, badErr(err)
		}
		return map[string]any{"places": list}, nil
	})
}

// shortLang is the interface language of the request (two letters).
func shortLang(r *http.Request) string {
	l := strings.ToLower(r.Header.Get("Accept-Language"))
	if len(l) >= 2 && l[0] >= 'a' && l[0] <= 'z' && l[1] >= 'a' && l[1] <= 'z' {
		return l[:2]
	}
	return "en"
}

// hdmiSettingsView is GET /api/system/hdmi's answer for the TV extras.
func (s *Server) hdmiExtrasView(c store.HDMIConsole) map[string]any {
	sv := c.Saver
	return map[string]any{
		"cec": map[string]any{"keys": !c.CEC.KeysOff, "wake": c.CEC.Wake, "standbyMinutes": c.CEC.StandbyMinutes},
		"saver": map[string]any{"clock": !sv.ClockOff, "clock12": sv.Clock12, "weather": !sv.WeatherOff, "qr": !sv.QROff, "place": sv.Place,
			"lat": sv.Lat, "lon": sv.Lon, "fahrenheit": sv.Fahrenheit, "weatherUrl": sv.WeatherURL},
	}
}

// hdmiExtrasUpdate is the part of PUT /api/system/hdmi for the TV extras.
type hdmiExtrasUpdate struct {
	CEC *struct {
		Keys           bool `json:"keys"`
		Wake           bool `json:"wake"`
		StandbyMinutes int  `json:"standbyMinutes"`
	} `json:"cec"`
	Saver *struct {
		Clock      bool    `json:"clock"`
		Clock12    bool    `json:"clock12"`
		Weather    bool    `json:"weather"`
		QR         bool    `json:"qr"`
		Place      string  `json:"place"`
		Lat        float64 `json:"lat"`
		Lon        float64 `json:"lon"`
		Fahrenheit bool    `json:"fahrenheit"`
		WeatherURL string  `json:"weatherUrl"`
	} `json:"saver"`
}

func (u hdmiExtrasUpdate) apply(c *store.HDMIConsole) error {
	if u.CEC != nil {
		if u.CEC.StandbyMinutes < 0 || u.CEC.StandbyMinutes > 24*60 {
			return badRequest("the standby delay must be between 0 and 1440 minutes")
		}
		c.CEC = store.HDMICEC{KeysOff: !u.CEC.Keys, Wake: u.CEC.Wake, StandbyMinutes: u.CEC.StandbyMinutes}
	}
	if u.Saver != nil {
		sv := u.Saver
		place := strings.TrimSpace(sv.Place)
		if len([]rune(place)) > 120 || strings.ContainsAny(place, "\n\r") {
			return badRequest("invalid place name")
		}
		if (sv.Lat != 0 || sv.Lon != 0) && !weather.ValidCoords(sv.Lat, sv.Lon) {
			return badRequest("invalid coordinates (latitude -90 to 90, longitude -180 to 180)")
		}
		wu := strings.TrimSpace(sv.WeatherURL)
		if err := weather.ValidBase(wu); err != nil {
			return badErr(err)
		}
		if place == "" && (sv.Lat != 0 || sv.Lon != 0) {
			place = strconv.FormatFloat(sv.Lat, 'f', 3, 64) + ", " + strconv.FormatFloat(sv.Lon, 'f', 3, 64)
		}
		c.Saver = store.HDMISaver{ClockOff: !sv.Clock, Clock12: sv.Clock12, WeatherOff: !sv.Weather, QROff: !sv.QR, Place: place,
			Lat: sv.Lat, Lon: sv.Lon, Fahrenheit: sv.Fahrenheit, WeatherURL: wu}
	}
	return nil
}
