package api

// The HDMI output: plugged to a TV, the NAS shows its cinema menu
// full-screen there — a kiosk browser on the local /hdmi page, kept on the
// connected display by strataos-hdmi.service ("strata hdmi"). The kiosk
// signs in read-only with a random token of the NAS, accepted from the
// loopback interface only.

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"strataos/internal/bluetooth"
	"strataos/internal/cec"
	"strataos/internal/hdmi"
	"strataos/internal/store"
	"strataos/internal/sys"
)

const (
	hdmiUnit        = "strataos-hdmi.service"
	hdmiUnitFile    = "/usr/lib/systemd/system/strataos-hdmi.service"
	hdmiTokenPrefix = "hdmi:"
	// hdmiKioskCookie holds the kiosk token for the images and videos of
	// the kiosk page (set by the page itself, path /api).
	hdmiKioskCookie = "strata_kiosk"
)

func hdmiInstalled() bool {
	_, err := os.Stat(hdmiUnitFile)
	return err == nil
}

func (s *Server) hdmiSettings() store.HDMIConsole {
	var c store.HDMIConsole
	s.store.Read(func(st *store.State) { c = st.HDMI })
	return c
}

func setHDMI(on bool) error {
	if on {
		_, err := sys.Run("systemctl", "enable", "--now", hdmiUnit)
		return err
	}
	_, err := sys.Run("systemctl", "disable", "--now", hdmiUnit)
	return err
}

// remoteHub broadcasts remote-control keys to the connected kiosk pages
// (the PWA drives the menu shown on the TV).
type remoteHub struct {
	mu      sync.Mutex
	clients map[*websocket.Conn]struct{}

	// What the kiosk page reports (h_hdmi_tv.go).
	kiosks      int         // kiosk pages connected
	lastGone    time.Time   // when the last one went away
	state       string      // menu | playing | music | photos | saver
	since       time.Time   // in this state since
	now         *nowPlaying // what plays
	standbySent bool        // the TV was put in standby during this screen saver
}

func (h *remoteHub) add(c *websocket.Conn) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *remoteHub) remove(c *websocket.Conn) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

func (h *remoteHub) broadcast(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = c.Write(ctx, websocket.MessageText, []byte(key))
		cancel()
	}
}

var hdmiRemoteHub = &remoteHub{clients: map[*websocket.Conn]struct{}{}}

// remoteKeys are the keys a remote may send to the TV menu (the phone
// remote, and the TV's own remote through HDMI-CEC).
var remoteKeys = map[string]bool{"up": true, "down": true, "left": true, "right": true, "ok": true, "back": true, "home": true,
	"play": true, "pause": true, "playpause": true, "stop": true, "next": true, "prev": true, "rewind": true, "forward": true,
	"0": true, "1": true, "2": true, "3": true, "4": true, "5": true, "6": true, "7": true, "8": true, "9": true,
	"volumeup": true, "volumedown": true, "mute": true}

// hdmiRemoteWS is the kiosk page's listening channel, from the loopback
// interface only. The kiosk browser has no session cookie: its first message
// is the kiosk token (never in the address, which may be logged).
func (s *Server) hdmiRemoteWS(w http.ResponseWriter, r *http.Request) {
	want := hdmi.Token(s.dataDir)
	if want == "" || !net.ParseIP(clientIP(r)).IsLoopback() {
		writeErr(w, errUnauthorized)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(256)
	actx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	_, msg, err := c.Read(actx)
	cancel()
	if err != nil || subtle.ConstantTimeCompare(msg, []byte(want)) != 1 {
		s.guardFail(clientIP(r), "hdmi kiosk", "")
		c.Close(websocket.StatusPolicyViolation, "unauthorized")
		return
	}
	hdmiRemoteHub.add(c)
	defer hdmiRemoteHub.remove(c)
	if hdmiRemoteHub.kioskConnected(time.Now()) {
		s.cecWake("menu")
	}
	defer hdmiRemoteHub.kioskGone(time.Now())
	// The page reports what it does: the phone remote shows it, a video
	// may switch the TV on, a long screen saver may put it in standby.
	c.SetReadLimit(4096)
	for {
		_, msg, err := c.Read(r.Context())
		if err != nil {
			return
		}
		var m kioskMsg
		if json.Unmarshal(msg, &m) != nil {
			continue
		}
		if m.Check {
			// Up to a minute and a half: the channel keeps being read.
			go s.kioskAppMsg(r.Context(), c, m)
			continue
		}
		if m.Launch != "" || m.Row != nil {
			s.kioskAppMsg(r.Context(), c, m)
			continue
		}
		if st := hdmiRemoteHub.kioskReport(m, time.Now()); st == "playing" || st == "music" {
			s.cecWake(st)
		}
	}
}

// hdmiRemoteAllowed: administrators, and the accounts they allowed.
func (s *Server) hdmiRemoteAllowed(r *http.Request) bool {
	if isAdmin(r) {
		return true
	}
	if ss := sessionFrom(r.Context()); ss != nil && hasScope(ss.Scopes, hdmiKioskScope) {
		return false
	}
	return slices.Contains(s.hdmiSettings().Remote, userOf(r))
}

func (s *Server) hdmiRoutes() {
	s.hdmiTVRoutes()
	s.tvMediaRoutes()
	s.hdmiAppsRoutes()
	s.hdmiComponentsRoutes()
	s.hdmiFlatpakRoutes()
	s.tvProfilesRoutes()
	s.tvDetectRoutes()
	s.record("GET /api/hdmi/remote", "public")
	s.mux.Handle("GET /api/hdmi/remote", http.HandlerFunc(s.hdmiRemoteWS))
	// A signed-in user (e.g. the PWA) sends one key to the TV menu.
	s.user("POST /api/hdmi/remote/key", func(r *http.Request) (any, error) {
		var req struct {
			Key string `json:"key"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if !s.hdmiRemoteAllowed(r) {
			return nil, forbidden("the TV remote is not allowed for this account")
		}
		key := strings.ToLower(strings.TrimSpace(req.Key))
		if !remoteKeys[key] {
			return nil, badRequest("invalid key")
		}
		if volumeKey(key) {
			remoteVolume(key)
		} else {
			remoteKey(key)
		}
		return map[string]any{"sent": true}, nil
	})
	s.admin("GET /api/system/hdmi", func(r *http.Request) (any, error) {
		c := s.hdmiSettings()
		d, ok := hdmi.Connected()
		var display any
		if ok {
			display = map[string]any{"connector": d.Connector, "mode": d.Mode}
		}
		out := map[string]any{
			"enabled":   !c.Off,
			"display":   display,
			"installed": hdmiInstalled(),
			"active":    unitState("is-active", hdmiUnit) == "active",
			"browser":   hdmi.Browser() != "",
			"xorg":      hdmi.XorgPath() != "",
			"account":   c.Account,
			"remote":    append([]string{}, c.Remote...),
			"cecStatus": cecStatus(r.Context()),
			"tools":     cec.Installed() && bluetooth.Installed(),
			"bluetooth": map[string]any{"installed": bluetooth.Installed(), "adapter": bluetooth.HasAdapter()},
		}
		for k, v := range s.hdmiExtrasView(c) {
			out[k] = v
		}
		return out, nil
	})
	// Saves the HDMI menu settings; the parts absent from the request are
	// kept (each card of the settings saves its own).
	s.admin("PUT /api/system/hdmi", func(r *http.Request) (any, error) {
		var req struct {
			Enabled *bool     `json:"enabled"`
			Account *string   `json:"account"`
			Remote  *[]string `json:"remote"`
			hdmiExtrasUpdate
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		cur := s.hdmiSettings()
		if err := req.hdmiExtrasUpdate.apply(&cur); err != nil {
			return nil, err
		}
		if req.Account != nil {
			cur.Account = strings.TrimSpace(*req.Account)
			if cur.Account != "" {
				if _, err := s.usersExist([]string{cur.Account}); err != nil {
					return nil, err
				}
			}
		}
		if req.Remote != nil {
			with, err := s.usersExist(*req.Remote)
			if err != nil {
				return nil, err
			}
			cur.Remote = with
		}
		if req.Enabled != nil {
			cur.Off, cur.Decided = !*req.Enabled, true
		}
		if err := s.store.Update(func(st *store.State) error {
			st.HDMI = cur
			return nil
		}); err != nil {
			return nil, err
		}
		if req.Resolution != nil {
			// The runner reads it when the menu starts; it starts again
			// in the new mode.
			if err := hdmi.WriteResolution(s.dataDir, cur.Resolution); err != nil {
				slog.Warn("tv: resolution", "err", err)
			}
			_, _ = hdmi.Send(hdmi.Request{Op: "display"})
		}
		enabled := !cur.Off
		if req.Enabled != nil && hdmiInstalled() {
			on := unitState("is-enabled", hdmiUnit) == "enabled"
			active := unitState("is-active", hdmiUnit) == "active"
			if enabled != on || (enabled && !active) {
				if err := setHDMI(enabled); err != nil {
					return nil, err
				}
			}
		}
		if req.Enabled != nil {
			s.audit(r, "system", map[bool]string{true: "HDMI menu enabled", false: "HDMI menu disabled"}[enabled])
		} else {
			s.audit(r, "system", "HDMI menu settings saved")
		}
		return map[string]any{"enabled": enabled}, nil
	})
}

// hdmiKioskScope marks the session of the kiosk browser.
const hdmiKioskScope = "hdmi-kiosk"

// hdmiKioskPaths are the only routes the kiosk may call (GET): the cinema
// library and its posters and trailers, the photos (timeline, albums,
// thumbnails) and the music library of the TV, the playback of videos and
// songs, and the screen saver.
var hdmiKioskPaths = []string{"/api/cinema", "/api/cinema/lists", "/api/cinema/profiles", "/api/media/night", "/api/cinema/trailer", "/api/cinema/poster/",
	"/api/files/probe", "/api/files/play", "/api/files/subtitle",
	"/api/photos", "/api/photos/albums", "/api/photos/thumb", "/api/tv/", "/api/hdmi/screensaver",
	// The rows of the TV home from the family apps (each checks the TV
	// account's rights): family albums, journal, news.
	"/api/photos/activity", "/api/journal/onthisday", "/api/news/tv", "/api/news/img"}

// hdmiKioskWrites are the only changes the kiosk may make: choose the
// profile of the TV, and record where that profile stopped a video.
var hdmiKioskWrites = []string{"POST /api/tv/profile", "PUT /api/cinema/position", "POST /api/tv/bluetooth/scan", "POST /api/tv/bluetooth/pair"}

func hdmiKioskWriteAllowed(method, p string) bool {
	return slices.Contains(hdmiKioskWrites, method+" "+p)
}

func hdmiKioskPathAllowed(p string) bool {
	// The photo of a journal memory shown in the "on this day" row (not the
	// memory itself).
	if rest, ok := strings.CutPrefix(p, "/api/journal/entries/"); ok {
		if id, ok := strings.CutSuffix(rest, "/photo"); ok && id != "" && !strings.Contains(id, "/") {
			return true
		}
	}
	for _, a := range hdmiKioskPaths {
		if p == a || (strings.HasSuffix(a, "/") && strings.HasPrefix(p, a)) {
			return true
		}
	}
	return false
}

// hdmiKioskAuth authenticates the kiosk browser of the HDMI output: the token
// is a random secret of the NAS (dataDir/hdmi.token), accepted from the
// loopback interface only. The session acts as the account chosen for the TV
// (Settings → Console screen), never as an administrator, for GET requests
// to the cinema and video playback routes only.
func (s *Server) hdmiKioskAuth(w http.ResponseWriter, r *http.Request, next http.Handler, adminOnly bool, tok string) {
	ip := clientIP(r)
	want := hdmi.Token(s.dataDir)
	if want == "" || !net.ParseIP(ip).IsLoopback() || subtle.ConstantTimeCompare([]byte(tok), []byte(want)) != 1 {
		s.guardFail(ip, "hdmi kiosk", "")
		writeErr(w, errUnauthorized)
		return
	}
	write := r.Method != http.MethodGet && r.Method != http.MethodHead
	if adminOnly || (write && !hdmiKioskWriteAllowed(r.Method, r.URL.Path)) || (!write && !hdmiKioskPathAllowed(r.URL.Path)) {
		writeErr(w, errForbidden)
		return
	}
	acct := s.hdmiSettings().Account
	known := false
	s.store.Read(func(st *store.State) { known = acct != "" && st.User(acct) != nil })
	if !known && hdmiKioskOpenPath(r.Method, r.URL.Path) {
		// The welcome screen and the pairing of a remote, before the TV
		// mode is set up: no account, nothing of anyone's.
		acct = ""
	} else if !known {
		writeErr(w, &Error{Status: http.StatusForbidden, Msg: "no account is chosen for the TV (Settings, Console screen)"})
		return
	}
	ss := &session{User: acct, Role: "user", Expires: time.Now().Add(24 * time.Hour), Created: time.Now(), IP: ip, Scopes: []string{hdmiKioskScope}}
	ctx := context.WithValue(r.Context(), ctxKey{}, ss)
	next.ServeHTTP(w, r.WithContext(ctx))
}
