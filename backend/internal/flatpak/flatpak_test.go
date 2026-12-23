package flatpak

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The shipped key is Flathub's: its fingerprint is the pinned one.
func TestShippedKey(t *testing.T) {
	fprs := Fingerprints(Key)
	if len(fprs) != 1 || fprs[0] != KeyFingerprint {
		t.Fatalf("fingerprints of flathub.gpg: %v", fprs)
	}
	if hasKey(Key, "0000000000000000000000000000000000000000") {
		t.Error("an unknown fingerprint matched")
	}
	if Fingerprints([]byte("garbage")) != nil {
		t.Error("garbage has no key")
	}
}

func TestValidID(t *testing.T) {
	for _, id := range []string{"org.videolan.VLC", "com.moonlight_stream.Moonlight", "tv.kodi.Kodi", "org.DolphinEmu.dolphin-emu"} {
		if !ValidID(id) {
			t.Errorf("%s refused", id)
		}
	}
	for _, id := range []string{"", "vlc", "org.vlc", "-org.a.b", "org.a.b;rm", "org.a.b c", "org.a..b", "org.a.b/../c", "--system.a.b", "org.videolan.VLC.Debug", "org.videolan.VLC.Locale"} {
		if ValidID(id) {
			t.Errorf("%q accepted", id)
		}
	}
}

func TestArgs(t *testing.T) {
	a := strings.Join(InstallArgs("org.videolan.VLC"), " ")
	if !strings.Contains(a, " --system ") || !strings.Contains(a, " flathub app/org.videolan.VLC/") || !strings.HasSuffix(a, "/stable") {
		t.Errorf("install: %s", a)
	}
	if r := RemoteAddArgs("/tmp/k"); !slices.Contains(r, "--gpg-import=/tmp/k") || r[len(r)-1] != RemoteURL || r[len(r)-2] != Remote {
		t.Errorf("remote-add: %v", r)
	}
	if r := RemoteFixArgs("/tmp/k"); !slices.Contains(r, "--gpg-verify") || !slices.Contains(r, "--url="+RemoteURL) || r[len(r)-1] != Remote {
		t.Errorf("remote-modify: %v", r)
	}
	if u := UpdateArgs(""); u[len(u)-1] != "-y" {
		t.Errorf("update all: %v", u)
	}
	if archOf("amd64") != "x86_64" || archOf("arm64") != "aarch64" || archOf("arm") != "" {
		t.Error("arch names")
	}
}

func TestParseList(t *testing.T) {
	out := "org.videolan.VLC\tVLC\t3.0.21\tflathub\tstable\n" +
		"ai.example.thing\tThing\x1b[31m\t1\tother-origin\tstable\n" +
		"bad id\tX\t1\tflathub\tstable\nshort\n"
	l := ParseList(out)
	if len(l) != 2 || l[0] != (Installed{ID: "org.videolan.VLC", Name: "VLC", Version: "3.0.21", Origin: "flathub"}) || l[1].Name != "Thing[31m" || l[1].Origin != "other-origin" {
		t.Errorf("%+v", l)
	}
	u := ParseUpdates("org.videolan.VLC\t3.0.22\tflathub\nai.example.thing\t2\tother-origin\n")
	if len(u) != 1 || u[0].ID != "org.videolan.VLC" || u[0].Version != "3.0.22" {
		t.Errorf("%+v", u)
	}
}

func TestParseRefs(t *testing.T) {
	out := "app.xemu.xemu/x86_64/stable\tflathub\nai.example.x/x86_64/stable\tother\norg.freedesktop.Platform/x86_64/25.08\tflathub\n-bad/x86_64/stable\tflathub\nruntime/org.gtk.Gtk3theme.Adwaita/x86_64/3.22\tflathub\n"
	if r := ParseRefs(out); !slices.Equal(r, []string{"app.xemu.xemu/x86_64/stable", "org.freedesktop.Platform/x86_64/25.08", "runtime/org.gtk.Gtk3theme.Adwaita/x86_64/3.22"}) {
		t.Errorf("%v", r)
	}
}

func TestCheckRemote(t *testing.T) {
	good := "[core]\nrepo_version=1\n\n[remote \"flathub\"]\nurl=https://dl.flathub.org/repo/\nxa.title=Flathub\ngpg-verify=true\ngpg-verify-summary=true\n"
	if st := checkRemote([]byte(good), Key); !st.Verified || !st.Present || st.Problem != "" {
		t.Errorf("good: %+v", st)
	}
	cases := map[string]string{
		"missing":  "[core]\nrepo_version=1\n",
		"url":      strings.Replace(good, "https://dl.flathub.org/repo/", "http://evil.example/repo/", 1),
		"gpg":      strings.Replace(good, "gpg-verify=true\n", "gpg-verify=false\n", 1),
		"disabled": good + "disabled=true\n",
	}
	for want, cfg := range cases {
		if st := checkRemote([]byte(cfg), Key); st.Verified || st.Problem != want {
			t.Errorf("%s: %+v", want, st)
		}
	}
	if st := checkRemote([]byte(good), nil); st.Verified || st.Problem != "key" {
		t.Errorf("no key: %+v", st)
	}
	// Through the files.
	dir := t.TempDir()
	old := RepoDir
	RepoDir = dir
	defer func() { RepoDir = old }()
	if st := CheckRemote(); st.Problem != "missing" {
		t.Errorf("no repo: %+v", st)
	}
	_ = os.WriteFile(filepath.Join(dir, "config"), []byte(good), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "flathub.trustedkeys.gpg"), Key, 0o644)
	if st := CheckRemote(); !st.Verified {
		t.Errorf("repo: %+v", st)
	}
}

func TestPermissions(t *testing.T) {
	meta := `[Application]
name=com.example.Game

[Context]
shared=ipc;network;
sockets=x11;pulseaudio;wayland;
devices=dri;input;
features=bluetooth;
filesystems=xdg-music:ro;xdg-run/pipewire-0;xdg-config/MangoHud:ro;

[Session Bus Policy]
org.freedesktop.ScreenSaver=talk
`
	p := ParsePermissions([]byte(meta))
	if p.Weak || !slices.Equal(p.Items, []string{"internet", "sound", "gamepads", "bluetooth", "files-own"}) {
		t.Errorf("%+v", p)
	}
	weak := `[Context]
devices=all;
filesystems=host;!home;
[Session Bus Policy]
org.freedesktop.Flatpak=talk
[System Bus Policy]
org.freedesktop.UDisks2=talk
`
	p = ParsePermissions([]byte(weak))
	if !p.Weak || !slices.Equal(p.Items, []string{"devices", "files-all", "services", "programs"}) {
		t.Errorf("%+v", p)
	}
	if p := ParsePermissions([]byte("[Context]\nfilesystems=home;/mnt;\nsockets=session-bus;\n")); !p.Weak || !slices.Equal(p.Items, []string{"files-home", "files-all", "programs"}) {
		t.Errorf("%+v", p)
	}
	if p := ParsePermissions(nil); p.Weak || len(p.Items) != 0 || p.Items == nil {
		t.Errorf("%+v", p)
	}
}

func TestCuratedList(t *testing.T) {
	l := List()
	if len(l) < 10 {
		t.Fatalf("only %d apps", len(l))
	}
	// What the brief names, by kind of use.
	for _, id := range []string{"tv.kodi.Kodi", "org.videolan.VLC", "com.moonlight_stream.Moonlight", "com.valvesoftware.SteamLink", "org.libretro.RetroArch", "com.spotify.Client", "org.mozilla.firefox", "tv.plex.PlexHTPC"} {
		if Find(id) == nil {
			t.Errorf("%s missing", id)
		}
	}
	for _, id := range []string{"com.spotify.Client", "com.valvesoftware.SteamLink", "tv.plex.PlexHTPC"} {
		if !Proprietary(Find(id).License) {
			t.Errorf("%s is closed source", id)
		}
	}
	for _, a := range l {
		if Proprietary(a.License) && a.Kids {
			t.Errorf("%s: no closed-source app is proposed for children", a.ID)
		}
		if a.Shelf == "games" && !a.Gamepad {
			t.Errorf("%s: a game needs a gamepad", a.ID)
		}
	}
	// A browser or a streaming client never reaches a kids profile.
	for _, id := range []string{"org.mozilla.firefox", "com.valvesoftware.SteamLink", "tv.kodi.Kodi", "org.videolan.VLC"} {
		if KidsOK(id) {
			t.Errorf("%s is not for kids profiles", id)
		}
	}
	if !KidsOK("net.supertuxkart.SuperTuxKart") || KidsOK("org.example.not.curated") {
		t.Error("kids")
	}
	if !Proprietary("LicenseRef-proprietary=https://www.spotify.com/") || Proprietary("GPL-3.0-or-later") || !Proprietary("proprietary") {
		t.Error("Proprietary")
	}
	if _, err := parseCurated([]byte(`{"apps":[{"id":"org.a.b","name":"A","shelf":"nope","license":"MIT","color":"#000000","text":"#FFFFFF"}]}`)); err == nil {
		t.Error("unknown shelf accepted")
	}
	if _, err := parseCurated([]byte(`{"apps":[{"id":"org.a.b","name":"A","shelf":"video","license":"MIT","color":"#000000","text":"#FFFFFF","extra":1}]}`)); err == nil {
		t.Error("unknown field accepted")
	}
}

const sampleAppstream = `<?xml version="1.0" encoding="UTF-8"?>
<components version="0.8" origin="flatpak">
  <component type="desktop-application">
    <id>org.videolan.VLC</id>
    <name xml:lang="fr">VLC fr</name>
    <name>VLC</name>
    <summary>VLC media player, the open-source multimedia player</summary>
    <project_license>GPL-2.0+</project_license>
    <description><p><name>not this</name></p></description>
  </component>
  <component type="desktop">
    <id>com.spotify.Client.desktop</id>
    <name>Spotify</name>
    <summary>Online music streaming service</summary>
    <project_license>LicenseRef-proprietary=https://www.spotify.com/</project_license>
  </component>
  <component type="runtime">
    <id>org.freedesktop.Platform</id>
    <name>Freedesktop Platform</name>
  </component>
  <component type="desktop-application">
    <id>bad id</id>
    <name>Bad</name>
  </component>
  <component type="desktop-application">
    <id>io.github.example.Lecteur</id>
    <name>Lecteur vidéo</name>
    <summary>Plays films</summary>
    <project_license>MIT</project_license>
  </component>
</components>`

func TestAppstream(t *testing.T) {
	m, err := ParseAppstream(strings.NewReader(sampleAppstream))
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 3 || m["org.videolan.VLC"].Name != "VLC" || m["org.videolan.VLC"].License != "GPL-2.0+" || m["com.spotify.Client"].Summary != "Online music streaming service" {
		t.Fatalf("%+v", m)
	}
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	_, _ = w.Write([]byte(sampleAppstream))
	_ = w.Close()
	gzBytes := slices.Clone(gz.Bytes())
	m2, err := ParseAppstream(&gz)
	if err != nil || len(m2) != 3 {
		t.Fatalf("gzip: %v %d", err, len(m2))
	}
	if r := Search(m, "vidéo", 10); len(r) != 2 || r[0].ID != "io.github.example.Lecteur" {
		t.Errorf("accents: %+v", r)
	}
	if r := Search(m, "player", 10); len(r) != 1 || r[0].ID != "org.videolan.VLC" {
		t.Errorf("summary: %+v", r)
	}
	if r := Search(m, "  ", 10); len(r) != 0 {
		t.Error("empty search")
	}
	if r := Search(m, "o", 1); len(r) != 1 {
		t.Error("limit")
	}

	// Through the remote's folder.
	dir := t.TempDir()
	old := AppstreamDir
	AppstreamDir = dir
	defer func() { AppstreamDir = old }()
	c := &Catalog{}
	if apps, _ := c.Apps(); len(apps) != 0 {
		t.Error("no data yet")
	}
	act := filepath.Join(dir, Arch(), "active")
	_ = os.MkdirAll(act, 0o755)
	_ = os.WriteFile(filepath.Join(act, "appstream.xml.gz"), gzBytes, 0o644)
	if i, ok := c.Find("com.spotify.Client"); !ok || !Proprietary(i.License) {
		t.Errorf("%+v %v", i, ok)
	}
}

// On a machine with Flathub's real AppStream data (a developer's), every
// curated app exists for this architecture and its license agrees.
func TestCuratedAgainstFlathub(t *testing.T) {
	p := filepath.Join("/var/lib/flatpak/appstream/flathub", Arch(), "active", "appstream.xml.gz")
	f, err := os.Open(p)
	if err != nil {
		t.Skip("no Flathub AppStream data here")
	}
	defer f.Close()
	m, err := ParseAppstream(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range List() {
		i, ok := m[a.ID]
		if !ok {
			t.Errorf("%s is not on Flathub (%s)", a.ID, Arch())
			continue
		}
		if Proprietary(i.License) != Proprietary(a.License) {
			t.Errorf("%s: Flathub says %q, the list %q", a.ID, i.License, a.License)
		}
	}
}
