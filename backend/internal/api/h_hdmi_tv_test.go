package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"strataos/internal/hdmi"
	"strataos/internal/store"
)

// The QR code of the screen saver opens the phone remote on the NAS's LAN
// address: no token, no password, nothing secret in it.
func TestTVRemoteURL(t *testing.T) {
	if got := tvRemoteURL([]string{"192.0.2.10", "198.51.100.4"}, "7070"); got != "http://192.0.2.10:7070/tv-remote" {
		t.Errorf("url %q", got)
	}
	if got := tvRemoteURL(nil, "7070"); got != "" {
		t.Errorf("no address: %q", got)
	}
	s := newTestServer(t)
	tok, err := hdmi.EnsureToken(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	s.httpPort = "7070"
	out := s.screensaver(t.Context())
	qr, _ := out["qr"].(string)
	if strings.Contains(qr, tok) || strings.ContainsAny(qr, "?#@") {
		t.Errorf("secret in the QR code: %q", qr)
	}
	if qr != "" && !strings.HasSuffix(qr, ":7070/tv-remote") {
		t.Errorf("qr %q", qr)
	}
	// Turned off: no QR code, no clock; no place: no weather (not asked).
	_ = s.store.Update(func(st *store.State) error {
		st.HDMI.Saver = store.HDMISaver{QROff: true, ClockOff: true}
		return nil
	})
	out = s.screensaver(t.Context())
	if out["qr"] != "" || out["clock"] != false || out["weather"] != nil {
		t.Errorf("extras off: %v", out)
	}
}

func TestKioskReports(t *testing.T) {
	h := newHubForTest()
	t0 := time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)
	if !h.kioskConnected(t0) {
		t.Error("first kiosk page: the menu starts")
	}
	if st := h.kioskReport(kioskMsg{State: "music", Now: &nowPlaying{Kind: "music", Title: "So What\x07", Artist: "Miles Davis", At: 30, Duration: 545}}, t0); st != "music" {
		t.Errorf("state change %q", st)
	}
	status := h.kioskStatus()
	now, _ := status["now"].(*nowPlaying)
	if status["connected"] != true || status["state"] != "music" || now == nil || now.Title != "So What" {
		t.Errorf("status %v %+v", status, now)
	}
	if st := h.kioskReport(kioskMsg{State: "hacked"}, t0); st != "" || h.kioskStatus()["state"] != "music" {
		t.Error("unknown state accepted")
	}
	// Standby: only after the screen saver ran the delay, once.
	h.kioskReport(kioskMsg{State: "saver"}, t0)
	if h.standbyDue(10*time.Minute, t0.Add(9*time.Minute)) {
		t.Error("standby too early")
	}
	if !h.standbyDue(10*time.Minute, t0.Add(11*time.Minute)) {
		t.Error("standby not due")
	}
	if h.standbyDue(10*time.Minute, t0.Add(30*time.Minute)) {
		t.Error("standby sent twice")
	}
	if h.standbyDue(0, t0.Add(30*time.Minute)) {
		t.Error("standby while off")
	}
	// Back to the menu, then a new screen saver: due again.
	h.kioskReport(kioskMsg{State: "menu"}, t0.Add(31*time.Minute))
	h.kioskReport(kioskMsg{State: "saver"}, t0.Add(32*time.Minute))
	if !h.standbyDue(10*time.Minute, t0.Add(43*time.Minute)) {
		t.Error("second screen saver: no standby")
	}
	// The page reloads at once: not a new start (the TV is not woken).
	h.kioskGone(t0.Add(44 * time.Minute))
	if h.kioskStatus()["connected"] != false {
		t.Error("still connected")
	}
	if h.kioskConnected(t0.Add(45 * time.Minute)) {
		t.Error("reload taken for a start")
	}
	h.kioskGone(t0.Add(46 * time.Minute))
	if !h.kioskConnected(t0.Add(2 * time.Hour)) {
		t.Error("start after a long time: not seen")
	}
}

func newHubForTest() *remoteHub {
	return &remoteHub{clients: map[*websocket.Conn]struct{}{}}
}

func TestHDMIExtrasSettings(t *testing.T) {
	s := newTestServer(t)
	s.hdmiRoutes()
	addTestUsers(s)
	admin := albumClient(t, s, "admin", "admin")
	body := map[string]any{"enabled": false, "cec": map[string]any{"keys": true, "wake": true, "standbyMinutes": 20},
		"saver": map[string]any{"clock": true, "clock12": true, "weather": true, "qr": false, "place": "Lyon", "lat": 45.75, "lon": 4.85, "fahrenheit": false}}
	if code, out := admin.do("PUT", "/api/system/hdmi", body); code != http.StatusOK {
		t.Fatalf("save: %d %v", code, out)
	}
	c := s.hdmiSettings()
	if c.CEC.KeysOff || !c.CEC.Wake || c.CEC.StandbyMinutes != 20 || c.Saver.Place != "Lyon" || !c.Saver.QROff || c.Saver.ClockOff || !c.Saver.Clock12 {
		t.Errorf("saved %+v", c)
	}
	// Saving the account only keeps the rest.
	if code, out := admin.do("PUT", "/api/system/hdmi", map[string]any{"enabled": false, "account": "", "remote": []string{}}); code != http.StatusOK {
		t.Fatalf("save account: %d %v", code, out)
	}
	if c := s.hdmiSettings(); !c.CEC.Wake || c.Saver.Place != "Lyon" || !c.Saver.Clock12 {
		t.Errorf("extras lost: %+v", c)
	}
	for _, bad := range []map[string]any{
		{"enabled": false, "cec": map[string]any{"standbyMinutes": -1}},
		{"enabled": false, "saver": map[string]any{"lat": 95, "lon": 4}},
		{"enabled": false, "saver": map[string]any{"weatherUrl": "file:///etc/passwd"}},
	} {
		if code, _ := admin.do("PUT", "/api/system/hdmi", bad); code != http.StatusBadRequest {
			t.Errorf("%v accepted: %d", bad, code)
		}
	}
	code, out := admin.do("GET", "/api/system/hdmi", nil)
	if code != http.StatusOK {
		t.Fatalf("get: %d", code)
	}
	cecv, _ := out["cec"].(map[string]any)
	if cecv["wake"] != true || cecv["standbyMinutes"] != float64(20) {
		t.Errorf("cec view %v", out["cec"])
	}
	if _, ok := out["cecStatus"].(map[string]any); !ok {
		t.Errorf("no CEC status: %v", out)
	}
}

// Without the tools or the hardware, the TV extras answer plainly.
func TestHDMIWithoutHardware(t *testing.T) {
	s := newTestServer(t)
	s.hdmiRoutes()
	addTestUsers(s)
	admin := albumClient(t, s, "admin", "admin")
	code, out := admin.do("GET", "/api/system/hdmi/bluetooth", nil)
	if code != http.StatusOK || out["devices"] == nil {
		t.Fatalf("bluetooth status: %d %v", code, out)
	}
	if out["adapter"] == true {
		t.Skip("this machine has a Bluetooth adapter")
	}
	if code, out := admin.do("POST", "/api/system/hdmi/bluetooth/scan", map[string]any{}); code != http.StatusConflict {
		t.Errorf("scan without an adapter: %d %v", code, out)
	}
	if code, _ := admin.do("POST", "/api/system/hdmi/bluetooth/pair", map[string]any{"mac": "11:22:33:44:55:66"}); code != http.StatusConflict {
		t.Errorf("pair without an adapter: %d", code)
	}
	if code, _ := admin.do("POST", "/api/system/hdmi/cec/test", map[string]any{"action": "wake"}); code != http.StatusConflict {
		t.Errorf("CEC without an adapter: %d", code)
	}
	user := albumClient(t, s, "bob", "user")
	if code, _ := user.do("GET", "/api/system/hdmi/bluetooth", nil); code != http.StatusForbidden {
		t.Errorf("member reads bluetooth: %d", code)
	}
}

// fakeOwnTone answers like OwnTone's JSON API: four songs, two of them in a
// share the TV account may not read.
func fakeOwnTone(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/search":
			if r.URL.Query().Get("expression") != "media_kind is music" {
				t.Errorf("expression %q", r.URL.Query().Get("expression"))
			}
			w.Write([]byte(`{"tracks":{"items":[
{"id":1,"title":"So What","artist":"Miles Davis","album":"Kind of Blue","album_id":"77","album_artist":"Miles Davis","album_artist_id":"5","track_number":1,"disc_number":1,"length_ms":545000,"path":"/srv/strata/main/Music/Kind of Blue/01.flac","data_kind":"file","media_kind":"music"},
{"id":2,"title":"Freddie Freeloader","artist":"Miles Davis","album":"Kind of Blue","album_id":"77","album_artist":"Miles Davis","album_artist_id":"5","track_number":2,"disc_number":1,"length_ms":589000,"path":"/srv/strata/main/Music/Kind of Blue/02.flac","data_kind":"file","media_kind":"music"},
{"id":3,"title":"Secret","artist":"Private","album":"Diary","album_id":"88","album_artist":"Private","album_artist_id":"6","track_number":1,"length_ms":1000,"path":"/srv/strata/main/Private/secret.mp3","data_kind":"file","media_kind":"music"},
{"id":4,"title":"Radio","artist":"Web","album":"Stream","album_id":"99","path":"http://radio.example/stream","data_kind":"url","media_kind":"music"}
],"total":4,"offset":0,"limit":1000}}`))
		case r.URL.Path == "/api/library/playlists":
			w.Write([]byte(`{"items":[{"id":10,"name":"Jazz","type":"plain"},{"id":11,"name":"Diary mix","type":"plain"},{"id":12,"name":"Folder","type":"folder"}]}`))
		case r.URL.Path == "/api/library/playlists/10/tracks":
			w.Write([]byte(`{"items":[{"id":2},{"id":3},{"id":1}]}`))
		case r.URL.Path == "/api/library/playlists/11/tracks":
			w.Write([]byte(`{"items":[{"id":3}]}`))
		case strings.HasPrefix(r.URL.Path, "/artwork/item/"):
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("\xff\xd8jpeg"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	oldBase, oldInst := owntoneBase, owntoneInstalled
	owntoneBase, owntoneInstalled = srv.URL, func() bool { return true }
	musicCache.Lock()
	musicCache.lib = nil
	musicCache.Unlock()
	t.Cleanup(func() {
		owntoneBase, owntoneInstalled = oldBase, oldInst
		musicCache.Lock()
		musicCache.lib = nil
		musicCache.Unlock()
	})
}

func TestTVMusicOnlyWhatTheAccountReads(t *testing.T) {
	fakeOwnTone(t)
	s := newTestServer(t)
	s.hdmiRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "tv", Role: "user"})
		st.Shares = append(st.Shares,
			&store.Share{Name: "Music", Path: "/srv/strata/main/Music", Permissions: map[string]string{"tv": "ro"}},
			&store.Share{Name: "Private", Path: "/srv/strata/main/Private", Permissions: map[string]string{"tv": "none"}})
		return nil
	})
	tv := albumClient(t, s, "tv", "user")
	w := tv.req("GET", "/api/tv/music", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("music: %d %s", w.Code, w.Body)
	}
	var lib struct {
		Installed, Reachable bool
		Albums               []tvAlbum
		Artists              []tvArtist
		Playlists            []tvPlaylist
	}
	_ = json.Unmarshal(w.Body.Bytes(), &lib)
	if !lib.Reachable || len(lib.Albums) != 1 || lib.Albums[0].Name != "Kind of Blue" || lib.Albums[0].Tracks != 2 {
		t.Fatalf("albums %+v", lib)
	}
	if len(lib.Artists) != 1 || lib.Artists[0].Name != "Miles Davis" || lib.Artists[0].Albums != 1 {
		t.Errorf("artists %+v", lib.Artists)
	}
	if len(lib.Playlists) != 1 || lib.Playlists[0].Name != "Jazz" || lib.Playlists[0].Tracks != 2 {
		t.Errorf("playlists %+v (the one of unreadable songs must not show)", lib.Playlists)
	}
	code, out := tv.do("GET", "/api/tv/music/tracks?playlist=10", nil)
	tracks, _ := out["tracks"].([]any)
	if code != http.StatusOK || len(tracks) != 2 || tracks[0].(map[string]any)["title"] != "Freddie Freeloader" {
		t.Errorf("playlist tracks: %d %v", code, out)
	}
	code, out = tv.do("GET", "/api/tv/music/tracks?album=88", nil)
	if tracks, _ := out["tracks"].([]any); code != http.StatusOK || len(tracks) != 0 {
		t.Errorf("unreadable album: %v", out)
	}
	if w := tv.req("GET", "/api/tv/music/cover/1", nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("cover: %d %v", w.Code, w.Header())
	}
	if w := tv.req("GET", "/api/tv/music/cover/3", nil); w.Code != http.StatusNotFound {
		t.Errorf("cover of an unreadable song: %d", w.Code)
	}
	if code, _ := tv.do("GET", "/api/tv/music/tracks", nil); code != http.StatusBadRequest {
		t.Errorf("tracks of nothing: %d", code)
	}
}

func TestTVMusicWithoutOwnTone(t *testing.T) {
	old := owntoneInstalled
	owntoneInstalled = func() bool { return false }
	t.Cleanup(func() { owntoneInstalled = old })
	s := newTestServer(t)
	s.hdmiRoutes()
	addTestUsers(s)
	code, out := albumClient(t, s, "tv", "user").do("GET", "/api/tv/music", nil)
	if code != http.StatusOK || out["installed"] != false || out["albums"] == nil {
		t.Errorf("music without OwnTone: %d %v", code, out)
	}
}

// The kiosk reaches the photos, the music and the screen saver, read-only.
func TestHDMIKioskMediaPaths(t *testing.T) {
	for p, ok := range map[string]bool{
		"/api/photos": true, "/api/photos/albums": true, "/api/photos/thumb": true,
		"/api/tv/music": true, "/api/tv/music/cover/3": true, "/api/hdmi/screensaver": true,
		"/api/photos/settings": false, "/api/photos/duplicates": false, "/api/files/download": false,
		"/api/photos/activity": true, "/api/journal/onthisday": true, "/api/journal/entries/j1/photo": true,
		"/api/news/tv": true, "/api/news/img": true,
		"/api/journal/entries/j1": false, "/api/journal/entries": false, "/api/journal/entries/a/b/photo": false, "/api/news": false,
		"/api/hdmi/now": false, "/api/system/hdmi/bluetooth": false, "/api/media/music/proxy/api/player": false,
	} {
		if hdmiKioskPathAllowed(p) != ok {
			t.Errorf("%s: allowed=%v", p, !ok)
		}
	}
}

func addTestUsers(s *Server) {
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"}, &store.User{Username: "tv", Role: "user"}, &store.User{Username: "bob", Role: "user"})
		return nil
	})
}

// The kiosk page's images and videos carry its token in a cookie: accepted
// from the loopback interface only, for the kiosk routes only.
func TestHDMIKioskCookie(t *testing.T) {
	s := newTestServer(t)
	tok, err := hdmi.EnsureToken(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	addTestUsers(s)
	_ = s.store.Update(func(st *store.State) error { st.HDMI.Account = "tv"; return nil })
	var who string
	h := s.authenticate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { who = userOf(r) }), false)
	call := func(path, ip, value string) int {
		who = ""
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = ip + ":4000"
		r.AddCookie(&http.Cookie{Name: hdmiKioskCookie, Value: value})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if who != "" {
			return 200
		}
		return w.Code
	}
	if c := call("/api/photos/thumb", "127.0.0.1", tok); c != 200 || who != "tv" {
		t.Errorf("thumbnail: %d %q", c, who)
	}
	if c := call("/api/files/download", "127.0.0.1", tok); c != http.StatusForbidden {
		t.Errorf("download: %d", c)
	}
	if c := call("/api/photos/thumb", "192.0.2.7", tok); c != http.StatusUnauthorized {
		t.Errorf("from the network: %d", c)
	}
	if c := call("/api/photos/thumb", "127.0.0.1", "wrong"); c != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", c)
	}
}

// The remote's volume keys (0.17.2): to the TV through HDMI-CEC when the NAS
// has an adapter, else to the menu; GET /api/hdmi/now says which.
func TestTVRemoteVolume(t *testing.T) {
	s := newTestServer(t)
	s.hdmiRoutes()
	addTestUsers(s)
	oldSock := hdmi.ControlSocket
	hdmi.ControlSocket = filepath.Join(t.TempDir(), "none.sock")
	t.Cleanup(func() { hdmi.ControlSocket = oldSock })
	oldDev, oldVol := tvVolumeDevice, cecVolume
	t.Cleanup(func() { tvVolumeDevice, cecVolume = oldDev, oldVol })
	sent := make(chan string, 4)
	cecVolume = func(_ context.Context, dev, key string) error { sent <- dev + " " + key; return nil }
	_ = s.store.Update(func(st *store.State) error {
		st.HDMI.Remote = []string{"bob"}
		return nil
	})
	bob, tv := albumClient(t, s, "bob", "user"), albumClient(t, s, "tv", "user")

	tvVolumeDevice = func() string { return "/dev/cec0" }
	if code, out := bob.do("GET", "/api/hdmi/now", nil); code != http.StatusOK || out["volume"] != "tv" {
		t.Fatalf("now with CEC: %d %v", code, out)
	}
	if code, out := bob.do("POST", "/api/hdmi/remote/key", map[string]any{"key": "volumeup"}); code != http.StatusOK {
		t.Fatalf("volume up: %d %v", code, out)
	}
	select {
	case got := <-sent:
		if got != "/dev/cec0 volumeup" {
			t.Errorf("sent %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("volume not sent to the TV")
	}
	if code, _ := tv.do("POST", "/api/hdmi/remote/key", map[string]any{"key": "mute"}); code != http.StatusForbidden {
		t.Errorf("account without the remote: %d", code)
	}

	tvVolumeDevice = func() string { return "" }
	if _, out := bob.do("GET", "/api/hdmi/now", nil); out["volume"] != "player" {
		t.Errorf("now without CEC: %v", out)
	}
	if code, _ := bob.do("POST", "/api/hdmi/remote/key", map[string]any{"key": "volumedown"}); code != http.StatusOK {
		t.Errorf("volume down without CEC: %d", code)
	}
	select {
	case got := <-sent:
		t.Errorf("sent over CEC without an adapter: %q", got)
	case <-time.After(200 * time.Millisecond):
	}
	if code, _ := bob.do("POST", "/api/hdmi/remote/key", map[string]any{"key": "volume"}); code != http.StatusBadRequest {
		t.Errorf("unknown key: %d", code)
	}
}
