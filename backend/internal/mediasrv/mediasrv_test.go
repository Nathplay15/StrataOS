package mediasrv

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAdvise(t *testing.T) {
	jf, px := Find("jellyfin"), Find("plex")
	for _, c := range []struct {
		d    *Def
		f    Facts
		mode string
		why  string
	}{
		{jf, Facts{Arch: "amd64", Suite: "trixie", Docker: true}, ModeNative, "native"},
		{jf, Facts{Arch: "arm64", Suite: "trixie"}, ModeNative, "native"},
		{jf, Facts{Arch: "amd64", Suite: "forky", Docker: true}, ModeContainer, "unsupported"},
		{jf, Facts{Arch: "riscv64", Suite: "trixie", Docker: true}, ModeContainer, "unsupported"},
		{jf, Facts{Arch: "riscv64", Suite: "trixie"}, "", "none"},
		{jf, Facts{Arch: "amd64", Suite: "trixie", Container: true}, ModeContainer, "installed"},
		{jf, Facts{Arch: "amd64", Suite: "trixie", Native: true, Container: true}, ModeNative, "installed"},
		{px, Facts{Arch: "amd64", Suite: "forky"}, ModeNative, "native"}, // one suite for every release
		{px, Facts{Arch: "armhf", Suite: "trixie", Docker: true}, ModeContainer, "unsupported"},
	} {
		if a := Advise(c.d, c.f); a.Mode != c.mode || a.Reason != c.why {
			t.Errorf("%s %+v: %+v", c.d.ID, c.f, a)
		}
	}
	if !px.Proprietary() || jf.Proprietary() {
		t.Error("Plex is proprietary, Jellyfin is not")
	}
	if Find("emby") != nil {
		t.Error("unknown server found")
	}
	if jf.DropIn() != "/etc/systemd/system/jellyfin.service.d/strataos.conf" {
		t.Error(jf.DropIn())
	}
}

func TestValidPath(t *testing.T) {
	for p, ok := range map[string]bool{
		"/srv/strata/v1/Films": true, "/srv/strata/v1/Mes films": true, "/srv/strata/v1/Vidéos": true, "/media": true,
		"": false, "relative": false, "/": false, "/srv/strata/v1/../x": false, "/srv/a:b": false, "/srv/$X": false,
		"/srv/a\"b": false, "/srv/a%n": false, "/srv/a\nb": false, "/etc": false, "/etc/jellyfin": false, "/var/lib/x": false, "/root/x": false,
	} {
		if (ValidPath(p) == nil) != ok {
			t.Errorf("%q: %v", p, ValidPath(p))
		}
	}
	if ValidateBinds([]Bind{{Src: "/srv/strata/a", Dst: "/media"}, {Src: "/srv/strata/b", Dst: "/media"}}) == nil {
		t.Error("two binds at one path accepted")
	}
}

func TestSandboxDropIn(t *testing.T) {
	jf := Find("jellyfin")
	got, err := SandboxDropIn(jf, []Bind{
		{Share: "Musique", Src: "/srv/strata/v1/Musique", Dst: "/srv/strata/v1/Musique"},
		{Share: "Mes films", Src: "/srv/strata/v1/Mes films", Dst: "/srv/strata/v1/Mes films", RW: true},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"AmbientCapabilities=CAP_DAC_READ_SEARCH CAP_DAC_OVERRIDE\n", "ProtectSystem=strict\n", "NoNewPrivileges=yes\n",
		"ReadWritePaths=-/var/lib/jellyfin -/etc/jellyfin -/var/cache/jellyfin -/var/log/jellyfin\n",
		"TemporaryFileSystem=/srv/strata:ro\n",
		"BindPaths=\"/srv/strata/v1/Mes films:/srv/strata/v1/Mes films\"\nBindReadOnlyPaths=/srv/strata/v1/Musique:/srv/strata/v1/Musique\n",
		"InaccessiblePaths=-/var/lib/strata -/etc/strata -/etc/shadow -/etc/gshadow -/root\n", "PrivateDevices=yes\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	got, _ = SandboxDropIn(Find("plex"), []Bind{{Src: "/srv/strata/v1/Media", Dst: "/media"}}, true)
	for _, want := range []string{"AmbientCapabilities=CAP_DAC_READ_SEARCH\n", "BindReadOnlyPaths=/srv/strata/v1/Media:/media\n", "DeviceAllow=char-drm rw\n", "SupplementaryGroups=render video\n", "ReadWritePaths=-/var/lib/plexmediaserver\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "PrivateDevices=yes") || strings.Contains(got, "CAP_DAC_OVERRIDE") {
		t.Error(got)
	}
	if _, err := SandboxDropIn(jf, []Bind{{Src: "/etc", Dst: "/x"}}, false); err == nil {
		t.Error("system folder accepted")
	}
}

func TestContainerOverride(t *testing.T) {
	got, err := ContainerOverride(Find("jellyfin"), []Bind{{Src: "/srv/strata/v1/Vidéos", Dst: "/srv/strata/v1/Vidéos"}, {Src: "/srv/strata/v1/Musique", Dst: "/srv/strata/v1/Musique", RW: true}})
	if err != nil {
		t.Fatal(err)
	}
	want := "services:\n  jellyfin:\n    volumes:\n      - type: bind\n        source: \"/srv/strata/v1/Musique\"\n        target: \"/srv/strata/v1/Musique\"\n        read_only: false\n      - type: bind\n        source: \"/srv/strata/v1/Vidéos\"\n        target: \"/srv/strata/v1/Vidéos\"\n        read_only: true\n"
	if !strings.HasSuffix(got, want) {
		t.Errorf("got\n%s", got)
	}
	if got, _ := ContainerOverride(Find("plex"), nil); got != "" {
		t.Error(got)
	}
}

func TestPlanLibraries(t *testing.T) {
	shares := []Share{{"Documents", "/srv/strata/v1/Documents"}, {"Photos", "/srv/strata/v1/Photos"}, {"Media", "/srv/strata/v1/Media"}, {"Musique", "/srv/strata/v1/Musique"}, {"Films", "/srv/strata/v2/Films"}}
	sub := func(p string) []string {
		if p == "/srv/strata/v1/Media" {
			return []string{"Séries", "Films", "Divers"}
		}
		return nil
	}
	got := PlanLibraries(shares, sub)
	want := []Library{
		{"Films", KindMovies, []string{"/srv/strata/v1/Media/Films"}, "Media"},
		{"Films (Films)", KindMovies, []string{"/srv/strata/v2/Films"}, "Films"},
		{"Séries", KindShows, []string{"/srv/strata/v1/Media/Séries"}, "Media"},
		{"Musique", KindMusic, []string{"/srv/strata/v1/Musique"}, "Musique"},
		{"Photos", KindPhotos, []string{"/srv/strata/v1/Photos"}, "Photos"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	got = PlanLibraries([]Share{{"Vidéos", "/srv/strata/v1/Vidéos"}}, sub)
	if len(got) != 1 || got[0].Kind != KindMixed || got[0].Name != "Vidéos" {
		t.Errorf("mixed: %+v", got)
	}
	binds := DefaultBinds(shares)
	if len(binds) != 4 || slices.ContainsFunc(binds, func(b Bind) bool { return b.Share == "Documents" || b.RW || b.Src != b.Dst }) {
		t.Errorf("binds %+v", binds)
	}
	mig := []Bind{{Src: "/srv/strata/v1/Media", Dst: "/media"}, {Src: "/srv/strata/v1/Media/Films", Dst: "/films"}}
	for p, want := range map[string]string{"/srv/strata/v1/Media/Séries": "/media/Séries", "/srv/strata/v1/Media/Films/A": "/films/A", "/srv/strata/v1/Media": "/media", "/srv/strata/v1/MediaX": ""} {
		if g := LibraryPath(mig, p); g != want {
			t.Errorf("%s → %q", p, g)
		}
	}
}

func TestPlanMigration(t *testing.T) {
	mounts := []Mount{{Source: "/srv/strata/v1/apps/jellyfin/config", Destination: "/config", RW: true}, {Source: "/srv/strata/v1/Media", Destination: "/media"}, {Source: "/srv/strata/v1/Musique", Destination: "/srv/strata/v1/Musique"}, {Source: "/srv/strata/v1/cache", Destination: "/cache", RW: true}}
	official := map[string]bool{"/srv/strata/v1/apps/jellyfin/config/config/system.xml": true, "/srv/strata/v1/apps/jellyfin/config/data": true, "/srv/strata/v1/apps/jellyfin/config/metadata": true}
	m, ok := PlanMigration(Find("jellyfin"), mounts, func(p string) bool { return official[p] })
	if !ok {
		t.Fatal("not ok")
	}
	wantCopies := []Copy{{"/srv/strata/v1/apps/jellyfin/config/config", "/etc/jellyfin"}, {"/srv/strata/v1/apps/jellyfin/config/data", "/var/lib/jellyfin/data"}, {"/srv/strata/v1/apps/jellyfin/config/metadata", "/var/lib/jellyfin/metadata"}}
	if !reflect.DeepEqual(m.Copies, wantCopies) {
		t.Errorf("copies %+v", m.Copies)
	}
	if !reflect.DeepEqual(m.Binds, []Bind{{Src: "/srv/strata/v1/Media", Dst: "/media"}, {Src: "/srv/strata/v1/Musique", Dst: "/srv/strata/v1/Musique"}}) {
		t.Errorf("binds %+v", m.Binds)
	}
	lsio := map[string]bool{"/srv/strata/v1/apps/jellyfin/config/data": true, "/srv/strata/v1/apps/jellyfin/config/data/data": true, "/srv/strata/v1/apps/jellyfin/config/data/plugins": true}
	m, _ = PlanMigration(Find("jellyfin"), mounts, func(p string) bool { return lsio[p] })
	if m.Copies[0].From != "/srv/strata/v1/apps/jellyfin/config" || m.Copies[1].From != "/srv/strata/v1/apps/jellyfin/config/data/data" || len(m.Copies) != 3 {
		t.Errorf("linuxserver copies %+v", m.Copies)
	}
	m, ok = PlanMigration(Find("plex"), []Mount{{Source: "/srv/strata/v1/apps/plex/config", Destination: "/config"}, {Source: "/srv/strata/v1/Media", Destination: "/media", RW: true}}, func(string) bool { return true })
	if !ok || m.Copies[0] != (Copy{"/srv/strata/v1/apps/plex/config/Library", "/var/lib/plexmediaserver/Library"}) || !m.Binds[0].RW {
		t.Errorf("plex %+v", m)
	}
	if _, ok := PlanMigration(Find("plex"), []Mount{{Source: "/var/lib/docker/volumes/x", Destination: "/config"}}, func(string) bool { return true }); ok {
		t.Error("named volume accepted")
	}
}

func TestPrefs(t *testing.T) {
	in := `<?xml version="1.0" encoding="utf-8"?>
<Preferences MachineIdentifier="m1" ProcessedMachineIdentifier="p1" TranscoderTempDirectory="/transcode" FriendlyName="Salon &amp; co"/>`
	p, err := ParsePrefs([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if p.Claimed() || p.Get("FriendlyName") != "Salon & co" {
		t.Errorf("%+v", p)
	}
	p = p.Set("PlexOnlineToken", "tok").FixContainerPaths()
	out := string(p.Bytes())
	if !strings.Contains(out, `FriendlyName="Salon &amp; co"`) || !strings.Contains(out, `PlexOnlineToken="tok"`) || strings.Contains(out, "Transcoder") {
		t.Error(out)
	}
	again, err := ParsePrefs([]byte(out))
	if err != nil || !again.Claimed() || again.Get("MachineIdentifier") != "m1" {
		t.Errorf("%v %+v", err, again)
	}
	if _, err := ParsePrefs([]byte("<Other/>")); err == nil {
		t.Error("wrong root accepted")
	}
}

func TestExchangeClaim(t *testing.T) {
	var gotClient string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/claim/exchange" {
			w.WriteHeader(404)
			return
		}
		gotClient = r.Header.Get("X-Plex-Client-Identifier")
		if r.URL.Query().Get("token") != "claim-abcdefghij0123456789" {
			w.WriteHeader(404)
			return
		}
		io.WriteString(w, `<?xml version="1.0"?><user email="x"><authentication-token>Tok_123-x</authentication-token></user>`)
	}))
	defer srv.Close()
	old := PlexTV
	PlexTV = srv.URL
	defer func() { PlexTV = old }()
	prefs := Prefs{}.Set("MachineIdentifier", "m1").Set("ProcessedMachineIdentifier", "p1")
	tok, err := ExchangeClaim(context.Background(), nil, prefs, "claim-abcdefghij0123456789")
	if err != nil || tok != "Tok_123-x" || gotClient != "p1" {
		t.Errorf("%q %v %q", tok, err, gotClient)
	}
	if _, err := ExchangeClaim(context.Background(), nil, prefs, "claim-zzzzzzzzzzzz"); err == nil || !strings.Contains(err.Error(), "4 minutes") {
		t.Error(err)
	}
	if _, err := ExchangeClaim(context.Background(), nil, prefs, "nope"); err == nil {
		t.Error("bad code accepted")
	}
	if _, err := ExchangeClaim(context.Background(), nil, Prefs{}, "claim-abcdefghij0123456789"); err == nil {
		t.Error("unstarted server accepted")
	}
}

// fakeJellyfin records the calls and answers like Jellyfin 10.10.
type fakeJellyfin struct {
	mu    sync.Mutex
	calls []string
	keys  []map[string]string
	libs  []VirtualFolder
	enc   map[string]any
	body  map[string]any
}

func (f *fakeJellyfin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.body = body
	authed := strings.Contains(r.Header.Get("Authorization"), `Token="`)
	switch r.Method + " " + r.URL.Path {
	case "GET /System/Info/Public":
		json.NewEncoder(w).Encode(map[string]any{"Version": "10.10.7", "StartupWizardCompleted": false})
	case "GET /Startup/User":
		json.NewEncoder(w).Encode(map[string]any{"Name": "root"})
	case "POST /Startup/Configuration", "POST /Startup/User", "POST /Startup/RemoteAccess", "POST /Startup/Complete":
		w.WriteHeader(204)
	case "POST /Users/AuthenticateByName":
		if body["Username"] == "admin" && body["Pw"] == "pw" {
			json.NewEncoder(w).Encode(map[string]any{"AccessToken": "user-token"})
			return
		}
		w.WriteHeader(401)
	case "GET /Auth/Keys":
		if !authed {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"Items": f.keys})
	case "POST /Auth/Keys":
		f.keys = append(f.keys, map[string]string{"AppName": r.URL.Query().Get("app"), "AccessToken": "api-key"})
		w.WriteHeader(204)
	case "GET /Library/VirtualFolders":
		json.NewEncoder(w).Encode(f.libs)
	case "POST /Library/VirtualFolders":
		q := r.URL.Query()
		var locs []string
		for _, pi := range body["LibraryOptions"].(map[string]any)["PathInfos"].([]any) {
			locs = append(locs, pi.(map[string]any)["Path"].(string))
		}
		f.libs = append(f.libs, VirtualFolder{Name: q.Get("name"), CollectionType: q.Get("collectionType"), Locations: locs})
		w.WriteHeader(204)
	case "GET /System/Configuration/encoding":
		json.NewEncoder(w).Encode(map[string]any{"EncoderAppPath": "/usr/lib/jellyfin-ffmpeg/ffmpeg", "HardwareAccelerationType": "none", "TranscodingTempPath": "/cache/transcodes"})
	case "POST /System/Configuration/encoding":
		f.enc = body
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
	}
}

func TestJellyfinSetup(t *testing.T) {
	f := &fakeJellyfin{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	ctx := context.Background()
	c := &Jellyfin{Base: srv.URL}
	if i, err := c.WaitReady(ctx, 0); err != nil || i.StartupWizardCompleted {
		t.Fatal(i, err)
	}
	if err := c.CompleteStartup(ctx, Startup{Culture: "fr-FR", Country: "FR", Admin: "admin", Password: "pw"}); err != nil {
		t.Fatal(err)
	}
	tok, err := c.Login(ctx, "admin", "pw")
	if err != nil {
		t.Fatal(err)
	}
	c.Token = tok
	key, err := c.EnsureAPIKey(ctx)
	if err != nil || key != "api-key" {
		t.Fatal(key, err)
	}
	if key, _ := c.EnsureAPIKey(ctx); key != "api-key" || len(f.keys) != 1 {
		t.Error("API key created twice")
	}
	c.Token = key
	plan := []Library{{"Films", KindMovies, []string{"/srv/strata/v1/Media/Films"}, "Media"}, {"Photos", KindPhotos, []string{"/srv/strata/v1/Photos"}, "Photos"}, {"Vidéos", KindMixed, []string{"/srv/strata/v1/Vidéos"}, "Vidéos"}}
	f.libs = []VirtualFolder{{Name: "films", Locations: []string{"/elsewhere"}}}
	id := func(p string) string { return p }
	miss := MissingLibraries(f.libs, plan, id)
	if len(miss) != 2 || miss[0].Name != "Photos" {
		t.Fatalf("missing %+v", miss)
	}
	for _, l := range miss {
		if err := c.AddLibrary(ctx, l.Name, l.Kind, l.Paths); err != nil {
			t.Fatal(err)
		}
	}
	if f.libs[1].CollectionType != "homevideos" || f.libs[2].CollectionType != "" || f.libs[2].Locations[0] != "/srv/strata/v1/Vidéos" {
		t.Errorf("libs %+v", f.libs)
	}
	if len(MissingLibraries(f.libs, plan, id)) != 0 {
		t.Error("libraries made again")
	}
	if err := c.SetHW(ctx, HW{Method: "qsv", Device: "/dev/dri/renderD128", Decode: []string{"H.264", "HEVC", "HEVC 10-bit", "AV1", "JPEG"}, HEVC: true, LowPower: true}); err != nil {
		t.Fatal(err)
	}
	e := f.enc
	if e["HardwareAccelerationType"] != "qsv" || e["VaapiDevice"] != "/dev/dri/renderD128" || e["EncoderAppPath"] != "/usr/lib/jellyfin-ffmpeg/ffmpeg" ||
		e["EnableDecodingColorDepth10Hevc"] != true || e["AllowHevcEncoding"] != true || e["EnableIntelLowPowerH264HwEncoder"] != true || e["TranscodingTempPath"] != "" {
		t.Errorf("encoding %+v", e)
	}
	if codecs := e["HardwareDecodingCodecs"].([]any); len(codecs) != 3 || codecs[0] != "h264" || codecs[2] != "av1" {
		t.Errorf("codecs %v", codecs)
	}
	if off := ApplyHW(map[string]any{"HardwareAccelerationType": "vaapi"}, HW{}); off["HardwareAccelerationType"] != "none" {
		t.Error(off)
	}
}

func TestLDAPConfig(t *testing.T) {
	c, err := LDAPConfig(LDAP{URI: "ldaps://ldap.example.test", BaseDN: "dc=example,dc=test", BindDN: "cn=ro", BindPassword: "s", Verify: true})
	if err != nil || c["LdapPort"] != 636 || c["UseSsl"] != true || c["SkipSslVerify"] != false || c["LdapServer"] != "ldap.example.test" {
		t.Errorf("%v %v", c, err)
	}
	c, _ = LDAPConfig(LDAP{URI: "ldap://192.0.2.5:1389", StartTLS: true})
	if c["LdapPort"] != 1389 || c["UseStartTls"] != true || c["SkipSslVerify"] != true {
		t.Error(c)
	}
	if _, err := LDAPConfig(LDAP{URI: "http://x"}); err == nil {
		t.Error("http accepted")
	}
}

func TestPlex(t *testing.T) {
	q := SectionQuery("Séries", KindShows, "fr-FR", []string{"/a", "/b"})
	if q.Get("type") != "show" || q.Get("agent") != "tv.plex.agents.series" || q.Get("scanner") != "Plex TV Series" || len(q["location"]) != 2 {
		t.Error(q)
	}
	if SectionQuery("Vidéos", KindMixed, "fr-FR", nil).Get("type") != "movie" {
		t.Error("mixed is a films library")
	}
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != "tok" {
			w.WriteHeader(401)
			return
		}
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.URL.RawQuery)
		if r.URL.Path == "/library/sections" && r.Method == "GET" {
			io.WriteString(w, `<MediaContainer size="1"><Directory title="Films" type="movie"><Location id="1" path="/srv/strata/v1/Media/Films"/></Directory></MediaContainer>`)
		}
	}))
	defer srv.Close()
	c := &Plex{Base: srv.URL, Token: "tok"}
	ctx := context.Background()
	if err := c.WaitReady(ctx, 0); err != nil {
		t.Fatal(err)
	}
	have, err := c.Sections(ctx)
	if err != nil || len(have) != 1 || have[0].Locations[0].Path != "/srv/strata/v1/Media/Films" {
		t.Fatal(have, err)
	}
	miss := MissingSections(have, []Library{{"Mes films", KindMovies, []string{"/srv/strata/v1/Media/Films"}, "Media"}, {"Musique", KindMusic, []string{"/srv/strata/v1/Musique"}, "Musique"}}, func(p string) string { return p })
	if len(miss) != 1 || miss[0].Name != "Musique" {
		t.Errorf("%+v", miss)
	}
	if err := c.AddSection(ctx, "Musique", KindMusic, "fr-FR", []string{"/srv/strata/v1/Musique"}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetHW(ctx, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(calls[len(calls)-1], "PUT /:/prefs HardwareAcceleratedCodecs=1") {
		t.Error(calls)
	}
	if (&Plex{Base: srv.URL, Token: "bad"}).SetHW(ctx, true) == nil {
		t.Error("bad token accepted")
	}
}

func TestCulture(t *testing.T) {
	for lang, want := range map[string][2]string{"fr": {"fr-FR", "FR"}, "pt": {"pt-BR", "BR"}, "zh": {"zh-CN", "CN"}, "": {"en-US", "US"}, "xx": {"en-US", "US"}} {
		if c, cc := Culture(lang); c != want[0] || cc != want[1] {
			t.Errorf("%s: %s %s", lang, c, cc)
		}
	}
}

// A request sent while Jellyfin restarts (connection refused) is sent again
// once it listens, instead of failing the setup.
func TestJellyfinRefusedWhileStarting(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close() // nothing listens: refused
	started := make(chan *http.Server, 1)
	go func() {
		time.Sleep(3 * time.Second)
		l, err := net.Listen("tcp", addr)
		if err != nil {
			started <- nil
			return
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"ServerName":"nas","StartupWizardCompleted":true}`))
		})}
		started <- srv
		srv.Serve(l)
	}()
	c := &Jellyfin{Base: "http://" + addr}
	i, err := c.Info(context.Background())
	if srv := <-started; srv != nil {
		defer srv.Close()
	} else {
		t.Skip("port taken again meanwhile")
	}
	if err != nil || i.ServerName != "nas" {
		t.Fatalf("info after a refused connection: %+v %v", i, err)
	}
}
