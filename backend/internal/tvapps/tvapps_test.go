package tvapps

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestBuiltinCatalog(t *testing.T) {
	c := Builtin()
	for _, id := range []string{"netflix", "primevideo", "disneyplus", "crunchyroll", "youtube", "twitch", "arte", "francetv", "jellyfin", "plex", "emby", "kodi", "android"} {
		if c.Find(id) == nil {
			t.Errorf("%s missing from the catalog", id)
		}
	}
	if yt := c.Find("youtube"); !strings.HasSuffix(yt.URL, "/tv") || yt.UserAgent == "" || yt.DRM {
		t.Errorf("YouTube: TV interface with a TV user agent, no DRM: %+v", yt)
	}
	for _, id := range []string{"netflix", "primevideo", "disneyplus"} {
		if !c.Find(id).DRM {
			t.Errorf("%s needs Widevine", id)
		}
	}
	if c.Find("nope") != nil {
		t.Error("unknown app found")
	}
}

// Every entry of the shipped catalog: unique ids, https addresses, known
// groups, countries and notes, and the sections the store shows.
func TestCatalogEntries(t *testing.T) {
	c := Builtin()
	if len(c.Apps) < 80 {
		t.Errorf("only %d apps", len(c.Apps))
	}
	if c.Version < 2026121001 {
		t.Errorf("version %d", c.Version)
	}
	ids, names := map[string]bool{}, map[string]bool{}
	groups := map[string]int{}
	for _, a := range c.Apps {
		if ids[a.ID] || names[a.Name] {
			t.Errorf("%s twice", a.ID)
		}
		ids[a.ID], names[a.Name] = true, true
		groups[a.Group]++
		if a.Kind == KindWeb && !strings.HasPrefix(a.URL, "https://") {
			t.Errorf("%s: %q", a.ID, a.URL)
		}
		if (a.Group == "servers") != (a.Kind == KindServer) || (a.Group == "native") != (a.Kind == KindNative) || (a.Group == "android") != (a.Kind == KindAndroid) {
			t.Errorf("%s: kind %s in group %s", a.ID, a.Kind, a.Group)
		}
		if a.Group == "games" && !a.Gamepad {
			t.Errorf("%s: a cloud game needs a gamepad", a.ID)
		}
		if slices.Contains(a.Notes, "geo") && len(a.Countries) == 0 {
			t.Errorf("%s: only in its countries, but which?", a.ID)
		}
	}
	for _, g := range Groups {
		if groups[g] == 0 {
			t.Errorf("group %s is empty", g)
		}
	}
	for _, id := range []string{"canalplus", "appletv", "geforcenow", "xboxcloud"} {
		if !slices.Contains(c.Find(id).Notes, "linux") {
			t.Errorf("%s may refuse Linux browsers: say it", id)
		}
	}
	// Gone services stay out (closed or merged).
	for _, id := range []string{"salto", "ocs", "hulu", "freevee", "eurosport"} {
		if c.Find(id) != nil {
			t.Errorf("%s is gone", id)
		}
	}
}

func TestSorted(t *testing.T) {
	c := Builtin()
	order := func(p []Placed) []string {
		var ids []string
		for _, x := range p {
			ids = append(ids, x.App.ID)
		}
		return ids
	}
	fr := Sorted(c, Preferred("FR", "en"))
	if len(fr) != len(c.Apps) {
		t.Fatalf("%d of %d apps", len(fr), len(c.Apps))
	}
	ids := order(fr)
	pos := func(id string) int { return slices.Index(ids, id) }
	// French services first in their group, then worldwide, then others.
	if !(pos("canalplus") < pos("netflix") && pos("francetv") < pos("france24") && pos("netflix") < pos("auvio")) {
		t.Errorf("France: %v", ids[:20])
	}
	for _, p := range fr {
		if p.Other != (Rank(p.App, []string{"FR"}) == 2) {
			t.Errorf("%s other=%v", p.App.ID, p.Other)
		}
	}
	if i := slices.IndexFunc(fr, func(p Placed) bool { return p.Other }); i < 0 || slices.ContainsFunc(fr[i:], func(p Placed) bool { return !p.Other }) {
		t.Error("the other countries come last")
	}
	if !fr[pos("iplayer")].Other || fr[pos("youtube")].Other || fr[pos("jellyfin")].Other {
		t.Error("iPlayer is from another country, YouTube and Jellyfin are not")
	}
	// Groups in order among the fitting ones.
	last := -1
	for _, p := range fr {
		if p.Other {
			break
		}
		g := slices.Index(Groups, p.App.Group)
		if g < last {
			t.Fatalf("%s out of its group", p.App.ID)
		}
		last = g
	}
	// The United Kingdom: iPlayer fits, France.tv does not.
	gb := Sorted(c, Preferred("GB", "fr"))
	ig := slices.IndexFunc(gb, func(p Placed) bool { return p.App.ID == "iplayer" })
	ft := slices.IndexFunc(gb, func(p Placed) bool { return p.App.ID == "francetv" })
	if gb[ig].Other || !gb[ft].Other {
		t.Error("United Kingdom")
	}
	// No country known: the language's countries.
	if p := Preferred("", "nl"); !slices.Equal(p, []string{"NL", "BE"}) {
		t.Errorf("Dutch %v", p)
	}
	if p := Preferred("", "xx"); p != nil {
		t.Errorf("unknown language %v", p)
	}
}

func TestMatches(t *testing.T) {
	for _, c := range []struct {
		name, q string
		want    bool
	}{{"L'Équipe", "equipe", true}, {"RTÉ Player", "rte", true}, {"Netflix", "NET", true}, {"Netflix", "", true}, {"Netflix", "prime", false}, {"ZDF", " zd ", true}} {
		if Matches(c.name, c.q) != c.want {
			t.Errorf("Matches(%q, %q)", c.name, c.q)
		}
	}
}

func TestCountryOfTimezone(t *testing.T) {
	tab := "# comment\nFR\t+4852+00220\tEurope/Paris\nBE\t+5050+00420\tEurope/Brussels\nCH\t+4723+00832\tEurope/Zurich\n"
	for tz, want := range map[string]string{"Europe/Paris": "FR", "Europe/Brussels": "BE", "Europe/Zurich": "CH", "UTC": "", "": "", "Etc/GMT+2": ""} {
		if got := CountryOfTimezone(tz, strings.NewReader(tab)); got != want {
			t.Errorf("%q: %q, want %q", tz, got, want)
		}
	}
	if _, err := os.Stat(ZoneTab); err == nil && Country("Europe/Lisbon") != "PT" {
		t.Error("Lisbon is in Portugal")
	}
}

func TestCatalogValidation(t *testing.T) {
	ok := `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","group":"video","url":"https://tube.example","color":"#112233","text":"#FFFFFF"}]}`
	if _, err := Parse([]byte(ok)); err != nil {
		t.Fatalf("valid catalog refused: %v", err)
	}
	bad := map[string]string{
		"no version":        `{"apps":[{"id":"tube","name":"Tube","kind":"web","group":"video","url":"https://tube.example","color":"#112233","text":"#FFFFFF"}]}`,
		"unknown field":     `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","group":"video","url":"https://tube.example","color":"#112233","text":"#FFFFFF","exec":"rm"}]}`,
		"http web app":      `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","group":"video","url":"http://tube.example","color":"#112233","text":"#FFFFFF"}]}`,
		"javascript url":    `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","group":"video","url":"javascript:alert(1)","color":"#112233","text":"#FFFFFF"}]}`,
		"quote in url":      `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","group":"video","url":"https://tube.example/\"x","color":"#112233","text":"#FFFFFF"}]}`,
		"bad id":            `{"version":1,"apps":[{"id":"Tube App","name":"Tube","kind":"web","group":"video","url":"https://tube.example","color":"#112233","text":"#FFFFFF"}]}`,
		"duplicate":         `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","group":"video","url":"https://tube.example","color":"#112233","text":"#FFFFFF"},{"id":"tube","name":"Tube","kind":"web","group":"video","url":"https://tube.example","color":"#112233","text":"#FFFFFF"}]}`,
		"bad colour":        `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","group":"video","url":"https://tube.example","color":"red","text":"#FFFFFF"}]}`,
		"newline in agent":  `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","group":"video","url":"https://tube.example","userAgent":"a\nb","color":"#112233","text":"#FFFFFF"}]}`,
		"unknown kind":      `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"shell","group":"video","color":"#112233","text":"#FFFFFF"}]}`,
		"command with path": `{"version":1,"apps":[{"id":"kodi","name":"Kodi","kind":"native","group":"native","command":"/bin/sh -c x","color":"#112233","text":"#FFFFFF"}]}`,
		"server no port":    `{"version":1,"apps":[{"id":"jf","name":"JF","kind":"server","group":"servers","store":"jellyfin","path":"/web/","color":"#112233","text":"#FFFFFF"}]}`,
		"other program":     `{"version":1,"apps":[{"id":"off","name":"Off","kind":"native","group":"native","command":"poweroff","color":"#112233","text":"#FFFFFF"}]}`,
		"native with url":   `{"version":1,"apps":[{"id":"kodi","name":"Kodi","kind":"native","group":"native","command":"kodi","url":"https://x.example","color":"#112233","text":"#FFFFFF"}]}`,
		"bad country":       `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","group":"video","url":"https://tube.example","countries":["France"],"color":"#112233","text":"#FFFFFF"}]}`,
		"empty":             `{"version":1,"apps":[]}`,
		"no group":          `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","url":"https://tube.example","color":"#112233","text":"#FFFFFF"}]}`,
		"unknown group":     `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","group":"misc","url":"https://tube.example","color":"#112233","text":"#FFFFFF"}]}`,
		"unknown note":      `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","group":"video","url":"https://tube.example","notes":["free"],"color":"#112233","text":"#FFFFFF"}]}`,
		"two androids":      `{"version":1,"apps":[{"id":"droid","name":"Droid","kind":"android","group":"android","color":"#112233","text":"#FFFFFF"}]}`,
	}
	for name, b := range bad {
		if _, err := Parse([]byte(b)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAddress(t *testing.T) {
	c := Builtin()
	jf, plex, nf := c.Find("jellyfin"), c.Find("plex"), c.Find("netflix")
	if got := jf.Address(8097, ""); got != "http://127.0.0.1:8097/web/" {
		t.Errorf("Jellyfin on the NAS: %q", got)
	}
	if got := jf.Address(0, "http://192.0.2.20:8096"); got != "http://192.0.2.20:8096/web/" {
		t.Errorf("Jellyfin elsewhere: %q", got)
	}
	if got := jf.Address(0, ""); got != "" {
		t.Errorf("Jellyfin without an address must ask for one: %q", got)
	}
	if got := plex.Address(0, ""); got != "https://app.plex.tv/desktop/" {
		t.Errorf("Plex without a server: its web app, %q", got)
	}
	if got := nf.Address(0, ""); got != "https://www.netflix.com/browse" {
		t.Errorf("Netflix %q", got)
	}
	for raw, want := range map[string]string{"192.0.2.20:8096": "http://192.0.2.20:8096", "https://media.example/": "https://media.example", " http://192.0.2.5:32400 ": "http://192.0.2.5:32400"} {
		if got, err := ServerURL(raw); err != nil || got != want {
			t.Errorf("ServerURL(%q) = %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"ftp://x.example", "http://user:pw@192.0.2.1", "http://x.example/?a=1", "javascript:alert(1)", "http://a b"} {
		if _, err := ServerURL(raw); err == nil {
			t.Errorf("ServerURL(%q) accepted", raw)
		}
	}
}

func TestBrowserCommand(t *testing.T) {
	yt := Builtin().Find("youtube")
	l := Launch{ID: yt.ID, Kind: yt.Kind, URL: yt.URL, UserAgent: yt.UserAgent}
	cmd := BrowserCommand("/usr/bin/chromium", "/var/lib/strata-kiosk", l)
	a := cmd.Args
	if a[0] != "/usr/bin/chromium" || a[len(a)-1] != "https://www.youtube.com/tv" || !slices.Contains(a, "--kiosk") ||
		!slices.Contains(a, "--user-data-dir=/var/lib/strata-kiosk/apps/youtube") || !slices.Contains(a, "--user-agent="+yt.UserAgent) {
		t.Errorf("chromium %q", a)
	}
	// Real sites: the certificate checks stay on; no Widevine hint without it.
	if slices.Contains(a, "--ignore-certificate-errors") || len(cmd.Files) != 0 {
		t.Errorf("chromium %q %v", a, cmd.Files)
	}
	nf := Launch{ID: "netflix", Kind: KindWeb, URL: "https://www.netflix.com/browse", Widevine: "/usr/local/lib/strata/widevine/WidevineCdm"}
	cmd = BrowserCommand("/usr/bin/chromium", "/var/lib/strata-kiosk", nf)
	if h := cmd.Files["WidevineCdm/latest-component-updated-widevine-cdm"]; h != `{"Path":"/usr/local/lib/strata/widevine/WidevineCdm"}` {
		t.Errorf("Widevine hint %q", h)
	}
	if slices.ContainsFunc(cmd.Args, func(s string) bool { return strings.HasPrefix(s, "--user-agent") }) {
		t.Error("user agent without one in the catalog")
	}
	// Firefox: profile and preferences, the agent in user.js.
	cmd = BrowserCommand("/usr/bin/firefox", "/home/k", l)
	if strings.Join(cmd.Args, " ") != "/usr/bin/firefox --kiosk --new-instance --profile /home/k/apps/youtube https://www.youtube.com/tv" {
		t.Errorf("firefox %q", cmd.Args)
	}
	uj := cmd.Files["user.js"]
	if !strings.Contains(uj, `"general.useragent.override", "Mozilla/5.0 (SMART-TV`) || !strings.Contains(uj, `"media.gmp-widevinecdm.enabled", false`) {
		t.Errorf("user.js %s", uj)
	}
	cmd = BrowserCommand("/usr/bin/firefox", "/home/k", nf)
	if !strings.Contains(cmd.Files["user.js"], `"media.eme.enabled", true`) {
		t.Errorf("firefox with Widevine: %s", cmd.Files["user.js"])
	}
	// An Android entry gets a folder name without a colon.
	if got := ProfileDir("/h", "android:org.fdroid.fdroid"); got != "/h/apps/android_org.fdroid.fdroid" {
		t.Errorf("profile %q", got)
	}
}

func TestNativeAndCheck(t *testing.T) {
	if got := NativeCommand(Launch{ID: "kodi", Kind: KindNative, Command: "kodi"}).Args; strings.Join(got, " ") != "kodi --standalone -fs" {
		t.Errorf("kodi %q", got)
	}
	if got := NativeCommand(Launch{ID: "retroarch", Kind: KindNative, Command: "retroarch"}).Args; strings.Join(got, " ") != "retroarch --fullscreen" {
		t.Errorf("retroarch %q", got)
	}
	ra := &Launch{ID: "retroarch", Kind: KindNative, Command: "retroarch"}
	if KeyFor(ra, "ok") != "Return" || KeyFor(ra, "back") != "BackSpace" || KeyFor(ra, "playpause") != "p" || KeyFor(ra, "5") != "" || KeyFor(&Launch{Kind: KindNative, Command: "kodi"}, "back") != "BackSpace" {
		t.Error("RetroArch keys")
	}
	good := []Launch{
		{ID: "netflix", Kind: KindWeb, URL: "https://www.netflix.com/browse"},
		{ID: "jellyfin", Kind: KindServer, URL: "http://127.0.0.1:8096/web/"},
		{ID: "kodi", Kind: KindNative, Command: "kodi"},
		{ID: "android", Kind: KindAndroid},
		{ID: "android:org.fdroid.fdroid", Kind: KindAndroid, Package: "org.fdroid.fdroid"},
	}
	for _, l := range good {
		if err := l.Check(); err != nil {
			t.Errorf("%+v: %v", l, err)
		}
	}
	bad := []Launch{
		{ID: "netflix", Kind: KindWeb, URL: "http://www.netflix.com"},
		{ID: "x", Kind: KindWeb, URL: "https://x.example"},
		{ID: "kodi", Kind: KindNative, Command: "sh -c reboot"},
		{ID: "kodi", Kind: KindNative, Command: "reboot"},
		{ID: "android", Kind: KindAndroid, Package: "com.x; reboot"},
		{ID: "netflix", Kind: KindWeb, URL: "https://www.netflix.com", UserAgent: "a\"b"},
		{ID: "netflix", Kind: KindWeb, URL: "https://www.netflix.com", Widevine: "relative/dir"},
		{ID: "netflix", Kind: "shell"},
	}
	for _, l := range bad {
		if l.Check() == nil {
			t.Errorf("%+v accepted", l)
		}
	}
	if AndroidPackage("android:org.fdroid.fdroid") != "org.fdroid.fdroid" || AndroidPackage("android:../x") != "" || AndroidPackage("netflix") != "" {
		t.Error("AndroidPackage")
	}
}

func TestKeys(t *testing.T) {
	cases := []struct{ kind, key, want string }{
		{KindWeb, "up", "Up"}, {KindWeb, "ok", "Return"}, {KindWeb, "back", "Escape"}, {KindWeb, "playpause", "XF86AudioPlay"},
		{KindServer, "left", "Left"}, {KindWeb, "5", "5"}, {KindWeb, "home", ""}, {KindWeb, "rm -rf", ""},
		{KindNative, "back", "BackSpace"}, {KindNative, "playpause", "space"}, {KindNative, "stop", "x"},
		{KindAndroid, "back", "4"}, {KindAndroid, "ok", "23"}, {KindAndroid, "0", "7"}, {KindAndroid, "9", "16"}, {KindAndroid, "home", ""},
	}
	for _, c := range cases {
		if got := Key(c.kind, c.key); got != c.want {
			t.Errorf("Key(%s, %s) = %q, want %q", c.kind, c.key, got, c.want)
		}
	}
}

// Flathub apps (0.19.1): row ids, the launch check, the command and keys.
func TestFlatpakLaunch(t *testing.T) {
	if FlatpakApp("flatpak:org.videolan.VLC") != "org.videolan.VLC" || FlatpakApp("flatpak:vlc") != "" || FlatpakApp("org.videolan.VLC") != "" || FlatpakApp("flatpak:-x.y.z") != "" {
		t.Error("FlatpakApp")
	}
	if !Builtin().ValidRowID("flatpak:tv.kodi.Kodi") {
		t.Error("a Flathub app is a valid row entry")
	}
	good := Launch{ID: "flatpak:tv.kodi.Kodi", Name: "Kodi", Kind: KindFlatpak, Flatpak: "tv.kodi.Kodi", Keys: "kodi"}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Launch{
		{ID: "flatpak:tv.kodi.Kodi", Kind: KindFlatpak, Flatpak: "org.videolan.VLC"},
		{ID: "flatpak:tv.kodi.Kodi", Kind: KindFlatpak, Flatpak: "tv.kodi.Kodi", Keys: "xdotool"},
		{ID: "flatpak:tv.kodi.Kodi", Kind: KindFlatpak, Flatpak: "tv.kodi.Kodi", Command: "kodi"},
		{ID: "flatpak:x", Kind: KindFlatpak, Flatpak: "x"},
	} {
		if bad.Check() == nil {
			t.Errorf("accepted: %+v", bad)
		}
	}
	c := FlatpakCommand(good, true, true)
	if c.Args[0] != "dbus-run-session" || c.Args[len(c.Args)-2] != "tv.kodi.Kodi" || c.Args[len(c.Args)-1] != "pulse" || !strings.Contains(c.Args[4], `exec flatpak run --system "$1"`) {
		t.Errorf("%q", c.Args)
	}
	if c := FlatpakCommand(good, false, false); c.Args[0] != "sh" || c.Args[len(c.Args)-1] != "" {
		t.Errorf("%q", c.Args)
	}
	if KeyFor(&good, "back") != "BackSpace" || KeyFor(&good, "pause") != "space" {
		t.Error("Kodi's keys")
	}
	vlc := Launch{Kind: KindFlatpak}
	if KeyFor(&vlc, "back") != "Escape" || KeyFor(&vlc, "ok") != "Return" {
		t.Error("the usual keys")
	}
	ra := Launch{Kind: KindFlatpak, Keys: "retroarch"}
	if KeyFor(&ra, "stop") != "F1" || KeyFor(&ra, "5") != "" {
		t.Error("RetroArch's keys")
	}
}
