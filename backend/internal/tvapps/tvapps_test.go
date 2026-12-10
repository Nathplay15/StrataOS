package tvapps

import (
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

func TestCatalogValidation(t *testing.T) {
	ok := `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","url":"https://tube.example","color":"#112233","text":"#FFFFFF"}]}`
	if _, err := Parse([]byte(ok)); err != nil {
		t.Fatalf("valid catalog refused: %v", err)
	}
	bad := map[string]string{
		"no version":        `{"apps":[{"id":"tube","name":"Tube","kind":"web","url":"https://tube.example","color":"#112233","text":"#FFFFFF"}]}`,
		"unknown field":     `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","url":"https://tube.example","color":"#112233","text":"#FFFFFF","exec":"rm"}]}`,
		"http web app":      `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","url":"http://tube.example","color":"#112233","text":"#FFFFFF"}]}`,
		"javascript url":    `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","url":"javascript:alert(1)","color":"#112233","text":"#FFFFFF"}]}`,
		"quote in url":      `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","url":"https://tube.example/\"x","color":"#112233","text":"#FFFFFF"}]}`,
		"bad id":            `{"version":1,"apps":[{"id":"Tube App","name":"Tube","kind":"web","url":"https://tube.example","color":"#112233","text":"#FFFFFF"}]}`,
		"duplicate":         `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","url":"https://tube.example","color":"#112233","text":"#FFFFFF"},{"id":"tube","name":"Tube","kind":"web","url":"https://tube.example","color":"#112233","text":"#FFFFFF"}]}`,
		"bad colour":        `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","url":"https://tube.example","color":"red","text":"#FFFFFF"}]}`,
		"newline in agent":  `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","url":"https://tube.example","userAgent":"a\nb","color":"#112233","text":"#FFFFFF"}]}`,
		"unknown kind":      `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"shell","color":"#112233","text":"#FFFFFF"}]}`,
		"command with path": `{"version":1,"apps":[{"id":"kodi","name":"Kodi","kind":"native","command":"/bin/sh -c x","color":"#112233","text":"#FFFFFF"}]}`,
		"server no port":    `{"version":1,"apps":[{"id":"jf","name":"JF","kind":"server","store":"jellyfin","path":"/web/","color":"#112233","text":"#FFFFFF"}]}`,
		"native with url":   `{"version":1,"apps":[{"id":"kodi","name":"Kodi","kind":"native","command":"kodi","url":"https://x.example","color":"#112233","text":"#FFFFFF"}]}`,
		"bad country":       `{"version":1,"apps":[{"id":"tube","name":"Tube","kind":"web","url":"https://tube.example","countries":["France"],"color":"#112233","text":"#FFFFFF"}]}`,
		"empty":             `{"version":1,"apps":[]}`,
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
