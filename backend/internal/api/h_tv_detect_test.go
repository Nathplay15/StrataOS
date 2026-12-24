package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"strataos/internal/hdmi"
	"strataos/internal/store"
	"strataos/internal/tvdetect"
)

// Before the TV mode is set up, the kiosk reaches its welcome screen and
// the pairing of a remote only; nothing of anyone's.
func TestKioskWithoutAccount(t *testing.T) {
	s := newTestServer(t)
	tok, err := hdmi.EnsureToken(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	addTestUsers(s)
	var who string
	reached := false
	h := s.authenticate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { who, reached = userOf(r), isKiosk(r) }), false)
	call := func(method, path, ip string) int {
		who, reached = "", false
		r := httptest.NewRequest(method, path, nil)
		r.RemoteAddr = ip + ":4000"
		r.Header.Set("Authorization", "Bearer "+hdmiTokenPrefix+tok)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if reached {
			return 200
		}
		return w.Code
	}
	for _, p := range [][2]string{{"GET", "/api/tv/setup"}, {"GET", "/api/tv/bluetooth"}, {"POST", "/api/tv/bluetooth/scan"}, {"POST", "/api/tv/bluetooth/pair"}} {
		if c := call(p[0], p[1], "127.0.0.1"); c != 200 || who != "" {
			t.Errorf("%s %s without account: %d %q", p[0], p[1], c, who)
		}
		if c := call(p[0], p[1], "192.0.2.7"); c != http.StatusUnauthorized {
			t.Errorf("%s %s from the network: %d", p[0], p[1], c)
		}
	}
	for _, p := range [][2]string{{"GET", "/api/cinema"}, {"GET", "/api/tv/folders"}, {"GET", "/api/photos"}, {"POST", "/api/tv/profile"}} {
		if c := call(p[0], p[1], "127.0.0.1"); c != http.StatusForbidden {
			t.Errorf("%s %s without account: %d", p[0], p[1], c)
		}
	}
	// Never the administrator's pairing routes.
	if c := call("POST", "/api/system/hdmi/bluetooth/pair", "127.0.0.1"); c != http.StatusForbidden {
		t.Errorf("admin pairing from the kiosk: %d", c)
	}
	_ = s.store.Update(func(st *store.State) error { st.HDMI.Account = "tv"; return nil })
	if c := call("GET", "/api/tv/folders", "127.0.0.1"); c != 200 || who != "tv" {
		t.Errorf("folders with the TV account: %d %q", c, who)
	}
	if c := call("POST", "/api/tv/bluetooth/scan", "127.0.0.1"); c != 200 || who != "tv" {
		t.Errorf("scan with the TV account: %d %q", c, who)
	}
}

// The TV's own routes answer the kiosk only; pairing from the TV can be
// turned off.
func TestTVRoutesKioskOnly(t *testing.T) {
	s := newTestServer(t)
	s.hdmiRoutes()
	addTestUsers(s)
	bob := albumClient(t, s, "bob", "user")
	for _, p := range [][2]string{{"GET", "/api/tv/setup"}, {"GET", "/api/tv/bluetooth"}, {"POST", "/api/tv/bluetooth/scan"}, {"POST", "/api/tv/bluetooth/pair"}} {
		if code, _ := bob.do(p[0], p[1], map[string]any{"mac": "AA:BB:CC:DD:EE:FF"}); code != http.StatusNotFound {
			t.Errorf("%s %s by an account: %d", p[0], p[1], code)
		}
	}
	kiosk := func(r *http.Request) *http.Request {
		ss := &session{User: "", Role: "user", Expires: time.Now().Add(time.Hour), Scopes: []string{hdmiKioskScope}}
		return r.WithContext(context.WithValue(r.Context(), ctxKey{}, ss))
	}
	r := kiosk(httptest.NewRequest("POST", "/api/tv/bluetooth/pair", nil))
	if err := s.btStartPair(r, "not a mac"); err == nil {
		t.Error("invalid address accepted")
	}
	_ = s.store.Update(func(st *store.State) error { st.HDMI.NoPairFromTV = true; return nil })
	if code, out := bob.do("GET", "/api/tv/bluetooth", nil); code != http.StatusNotFound {
		t.Errorf("still an account: %d %v", code, out)
	}
}

func TestTVSetupAndSettings(t *testing.T) {
	s := newTestServer(t)
	s.hdmiRoutes()
	addTestUsers(s)
	admin := albumClient(t, s, "admin", "admin")
	if code, _ := admin.do("POST", "/api/system/hdmi/setup", map[string]any{"account": ""}); code != http.StatusBadRequest {
		t.Errorf("no account: %d", code)
	}
	if code, _ := admin.do("POST", "/api/system/hdmi/setup", map[string]any{"account": "nobody"}); code != http.StatusBadRequest {
		t.Errorf("unknown account: %d", code)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.HDMI.Off, st.HDMI.CEC.KeysOff, st.HDMI.RemoteKeysOff = true, true, true
		return nil
	})
	if code, out := admin.do("POST", "/api/system/hdmi/setup", map[string]any{"account": "tv"}); code != http.StatusOK || out["setUp"] != true {
		t.Fatalf("setup: %d %v", code, out)
	}
	c := s.hdmiSettings()
	if c.Account != "tv" || c.Off || !c.Decided || c.CEC.KeysOff || c.RemoteKeysOff {
		t.Errorf("after setup: %+v", c)
	}
	if code, _ := albumClient(t, s, "bob", "user").do("POST", "/api/system/hdmi/setup", map[string]any{"account": "bob"}); code != http.StatusForbidden {
		t.Errorf("setup by an account: %d", code)
	}
	// The resolution, pairing from the TV and the remotes read by the NAS.
	if code, _ := admin.do("PUT", "/api/system/hdmi", map[string]any{"resolution": "1920x1080i"}); code != http.StatusBadRequest {
		t.Errorf("interlaced resolution: %d", code)
	}
	if code, _ := admin.do("PUT", "/api/system/hdmi", map[string]any{"resolution": "1280x720", "pairFromTv": false, "remoteKeys": false}); code != http.StatusOK {
		t.Fatalf("save: %d", code)
	}
	c = s.hdmiSettings()
	if c.Resolution != "1280x720" || !c.NoPairFromTV || !c.RemoteKeysOff || c.Account != "tv" {
		t.Errorf("saved: %+v", c)
	}
	if hdmi.ReadResolution(s.dataDir) != "1280x720" {
		t.Error("the runner does not get the resolution")
	}
	_, out := admin.do("GET", "/api/system/hdmi", nil)
	if out["resolution"] != "1280x720" || out["pairFromTv"] != false || out["remoteKeys"] != false {
		t.Errorf("view: %v", out)
	}
	if code, out := admin.do("GET", "/api/system/hdmi/detect", nil); code != http.StatusOK || out["setUp"] != true || out["remote"] == nil {
		t.Errorf("detect: %d %v", code, out)
	}
}

// A TV is announced once to the administrators, only while the TV mode
// waits for its setup.
func TestTVAnnounce(t *testing.T) {
	s := newTestServer(t)
	root := t.TempDir()
	old := hdmi.DRMRoot
	hdmi.DRMRoot = root
	t.Cleanup(func() { hdmi.DRMRoot = old })
	d := filepath.Join(root, "card0-HDMI-A-1")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "status"), []byte("connected\n"), 0o644)
	os.WriteFile(filepath.Join(d, "modes"), []byte("3840x2160\n1920x1080\n"), 0o644)
	s.tvAnnounce(s.hdmiSettings())
	if a := s.hdmiSettings().Announced; len(a) != 1 || a[0] != "card0-HDMI-A-1||" {
		t.Fatalf("announced: %v", a)
	}
	s.tvAnnounce(s.hdmiSettings())
	if a := s.hdmiSettings().Announced; len(a) != 1 {
		t.Errorf("announced twice: %v", a)
	}
	// Set up already: not announced.
	_ = s.store.Update(func(st *store.State) error { st.HDMI.Account, st.HDMI.Announced = "tv", nil; return nil })
	s.tvAnnounce(s.hdmiSettings())
	if a := s.hdmiSettings().Announced; len(a) != 0 {
		t.Errorf("announced when set up: %v", a)
	}
	sc := s.tvScreen()
	if sc["connected"] != true || sc["mode"] != "1920x1080" || sc["preferred"] != "3840x2160" {
		t.Errorf("screen: %v", sc)
	}
}

func TestScreenLabelAndRemoteWay(t *testing.T) {
	if l := screenLabel(hdmi.ScreenInfo{Maker: "Samsung", Name: "SAMSUNG", Inches: 55}); l != `Samsung 55"` {
		t.Errorf("label %q", l)
	}
	if l := screenLabel(hdmi.ScreenInfo{Maker: "LG", Name: "LG TV SSCR2"}); l != "LG LG TV SSCR2" {
		t.Errorf("label %q", l)
	}
	if l := screenLabel(hdmi.ScreenInfo{}); l != "TV" {
		t.Errorf("label %q", l)
	}
	ir := tvdetect.Device{Kind: tvdetect.KindIR}
	bt := tvdetect.Device{Kind: tvdetect.KindRemote}
	for _, c := range []struct {
		cec  bool
		sum  tvdetect.Summary
		want string
	}{
		{true, tvdetect.Summary{Remotes: []tvdetect.Device{ir}}, "cec"},
		{false, tvdetect.Summary{Remotes: []tvdetect.Device{bt, ir}}, "ir"},
		{false, tvdetect.Summary{Remotes: []tvdetect.Device{bt}}, "remote"},
		{false, tvdetect.Summary{Gamepads: []tvdetect.Device{{}}, Keyboards: []tvdetect.Device{{}}}, "gamepad"},
		{false, tvdetect.Summary{Keyboards: []tvdetect.Device{{}}}, "keyboard"},
		{false, tvdetect.Summary{}, "phone"},
	} {
		if got := tvRemoteWay(c.cec, c.sum); got != c.want {
			t.Errorf("%v %+v: %q, want %q", c.cec, c.sum, got, c.want)
		}
	}
}

// One reader per remote while the menu runs; none when it is off.
func TestRemoteWatchers(t *testing.T) {
	w := &tvInputWatchers{stop: map[string]context.CancelFunc{}}
	var mu sync.Mutex
	running := map[string]bool{}
	oldFn, oldKey := tvWatchFn, tvInputKey
	t.Cleanup(func() { tvWatchFn, tvInputKey = oldFn, oldKey })
	keys := make(chan string, 4)
	tvInputKey = func(k string) { keys <- k }
	tvWatchFn = func(ctx context.Context, ev string, key func(string)) error {
		mu.Lock()
		running[ev] = true
		mu.Unlock()
		key("ok")
		<-ctx.Done()
		mu.Lock()
		delete(running, ev)
		mu.Unlock()
		return ctx.Err()
	}
	list := []tvdetect.Device{{Kind: tvdetect.KindIR, Event: "event9"}, {Kind: tvdetect.KindKeyboard, Event: "event0"}, {Kind: tvdetect.KindRemote, Event: "event7"}}
	w.sync(true, list)
	w.sync(true, list)
	if w.count() != 2 {
		t.Errorf("readers: %d", w.count())
	}
	for range 2 {
		select {
		case k := <-keys:
			if k != "ok" {
				t.Errorf("key %q", k)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no key")
		}
	}
	w.sync(true, list[:2])
	if w.count() != 1 {
		t.Errorf("remote gone: %d", w.count())
	}
	w.sync(false, list)
	if w.count() != 0 {
		t.Errorf("menu off: %d", w.count())
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(running)
		mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("readers still running: %v", running)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTVFolders(t *testing.T) {
	for name, k := range map[string]string{"a.MKV": "video", "b.flac": "audio", "c.JPG": "image", "d.heic": "", "g.svg": "", "h.webp": "image", "e.pdf": "", "f": ""} {
		if tvMediaKind(name) != k {
			t.Errorf("%s: %q", name, tvMediaKind(name))
		}
	}
	s := newTestServer(t)
	s.hdmiRoutes()
	addTestUsers(s)
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares,
			&store.Share{Name: "Videos", Path: "/srv/strata/main/Videos", Permissions: map[string]string{"tv": "ro"}},
			&store.Share{Name: "Private", Path: "/srv/strata/main/Private", Permissions: map[string]string{"tv": "none"}},
			&store.Share{Name: "Other", Path: "/srv/strata/main/Other"})
		return nil
	})
	tv := albumClient(t, s, "tv", "user")
	code, out := tv.do("GET", "/api/tv/folders", nil)
	ents, _ := out["entries"].([]any)
	if code != http.StatusOK || len(ents) != 1 || ents[0].(map[string]any)["name"] != "Videos" {
		t.Fatalf("shares of the TV: %d %v", code, out)
	}
	if code, _ := tv.do("GET", "/api/tv/folders?path=/srv/strata/main/Private", nil); code == http.StatusOK {
		t.Error("closed share listed")
	}
	if code, _ := tv.do("GET", "/api/tv/folders?path=/etc", nil); code == http.StatusOK {
		t.Error("outside the storage listed")
	}
	for _, p := range []string{"/srv/strata/main/Videos/a.svg", "/srv/strata/main/Videos/notes.txt", "/srv/strata/main/Private/a.jpg", "/etc/a.jpg"} {
		if w := tv.req("GET", "/api/tv/picture?path="+p, nil); w.Code == http.StatusOK {
			t.Errorf("picture %s served", p)
		}
	}
}
