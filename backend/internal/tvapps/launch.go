package tvapps

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"strataos/internal/flatpak"
)

// Launch is what the HDMI runner is asked to start (sent by the daemon on
// its control socket, see hdmi.Control).
type Launch struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	URL  string `json:"url,omitempty"`
	// UserAgent replaces the browser's.
	UserAgent string `json:"userAgent,omitempty"`
	// Command of a native app.
	Command string `json:"command,omitempty"`
	// Package of an Android app ("" = the Android home screen).
	Package string `json:"package,omitempty"`
	// Widevine: the CDM folder given to Chromium ("" without protected video).
	Widevine string `json:"widevine,omitempty"`
	// Flatpak: the Flathub app's id; Keys its keyboard map ("kodi",
	// "retroarch", "" the usual one).
	Flatpak string `json:"flatpak,omitempty"`
	Keys    string `json:"keys,omitempty"`
}

// Check refuses a launch request that could not come from the catalog
// (the runner checks again what reaches a command line).
func (l *Launch) Check() error {
	if !idRe.MatchString(l.ID) && AndroidPackage(l.ID) == "" && FlatpakApp(l.ID) == "" {
		return errors.New("invalid app")
	}
	switch l.Kind {
	case KindWeb, KindServer:
		if checkURL(l.URL, l.Kind == KindServer) != nil {
			return errors.New("invalid app address")
		}
	case KindNative:
		if !slices.Contains(NativeCommands, l.Command) {
			return errors.New("invalid app command")
		}
	case KindAndroid:
		if l.Package != "" && !androidPkgRe.MatchString(l.Package) {
			return errors.New("invalid Android package")
		}
	case KindFlatpak:
		if !flatpak.ValidID(l.Flatpak) || l.ID != FlatpakPrefix+l.Flatpak || !slices.Contains(flatpak.KeyMaps, l.Keys) || l.URL != "" || l.Command != "" {
			return errors.New("invalid Flathub app")
		}
	default:
		return errors.New("invalid app kind")
	}
	if strings.ContainsAny(l.UserAgent, "\r\n\x00\"") || len(l.UserAgent) > 300 {
		return errors.New("invalid user agent")
	}
	if l.Widevine != "" && (!filepath.IsAbs(l.Widevine) || strings.ContainsAny(l.Widevine, "\r\n\x00\"")) {
		return errors.New("invalid Widevine folder")
	}
	return nil
}

// ProfileDir is the private browser profile of a service: each service
// keeps its own sign-in, across restarts, in the kiosk account's home.
func ProfileDir(home, id string) string {
	return filepath.Join(home, "apps", strings.ReplaceAll(id, ":", "_"))
}

// Command is a program started for an app: its arguments, and files to
// write in the profile first (relative to it).
type Command struct {
	Args  []string          `json:"args"`
	Files map[string]string `json:"files,omitempty"`
}

// IsFirefox reports whether the browser is Firefox (else Chromium-like).
func IsFirefox(browser string) bool { return strings.Contains(filepath.Base(browser), "firefox") }

// BrowserCommand builds the command of a web app or media server: the
// kiosk browser, full screen, its own profile per service, no secret on
// the command line (it is readable by everyone). The certificate checks
// stay on: these are real sites.
func BrowserCommand(browser, home string, l Launch) Command {
	profile := ProfileDir(home, l.ID)
	if IsFirefox(browser) {
		// Firefox: preferences in the profile's user.js; it downloads its
		// own Widevine from Google when protected video is turned on.
		var prefs []string
		if l.UserAgent != "" {
			ua, _ := json.Marshal(l.UserAgent)
			prefs = append(prefs, `user_pref("general.useragent.override", `+string(ua)+`);`)
		}
		drm := strconv.FormatBool(l.Widevine != "")
		prefs = append(prefs,
			`user_pref("media.eme.enabled", `+drm+`);`,
			`user_pref("media.gmp-widevinecdm.enabled", `+drm+`);`,
			`user_pref("media.gmp-widevinecdm.visible", `+drm+`);`,
			`user_pref("media.autoplay.default", 0);`,
			`user_pref("browser.shell.checkDefaultBrowser", false);`,
			`user_pref("browser.sessionstore.resume_from_crash", false);`)
		return Command{Args: []string{browser, "--kiosk", "--new-instance", "--profile", profile, l.URL},
			Files: map[string]string{"user.js": strings.Join(prefs, "\n") + "\n"}}
	}
	args := []string{browser, "--kiosk", "--no-first-run", "--no-default-browser-check", "--disable-infobars",
		"--noerrdialogs", "--disable-session-crashed-bubble", "--password-store=basic",
		"--autoplay-policy=no-user-gesture-required", "--user-data-dir=" + profile}
	if l.UserAgent != "" {
		args = append(args, "--user-agent="+l.UserAgent)
	}
	args = append(args, l.URL)
	cmd := Command{Args: args}
	if l.Widevine != "" {
		// Chromium loads a Widevine CDM installed "by the component
		// updater" from the folder this file names, in the profile.
		hint, _ := json.Marshal(map[string]string{"Path": l.Widevine})
		cmd.Files = map[string]string{"WidevineCdm/latest-component-updated-widevine-cdm": string(hint)}
	}
	return cmd
}

// NativeCommand builds the command of a native app, full screen without a
// window manager (Kodi standalone; RetroArch).
func NativeCommand(l Launch) Command {
	switch l.Command {
	case "kodi":
		return Command{Args: []string{"kodi", "--standalone", "-fs"}}
	case "retroarch":
		return Command{Args: []string{"retroarch", "--fullscreen"}}
	}
	return Command{Args: []string{l.Command}}
}

// flatpakScript starts a Flathub app on the TV, as the kiosk account: a
// sound server of its own while it runs (Flathub's apps play through
// PulseAudio; it is in the app's process group, so it ends with it), then
// the app itself, from the system installation. $1 is the app's id
// (checked), $2 "pulse" when PulseAudio is installed.
const flatpakScript = `if [ "$2" = pulse ]; then pulseaudio --daemonize=no --exit-idle-time=-1 --disallow-exit >/dev/null 2>&1 & sleep 1; fi
exec flatpak run --system "$1"`

// FlatpakCommand builds the command of a Flathub app: in a D-Bus session
// of its own when dbus-run-session is there (most apps want one), with a
// sound server when pulseaudio is.
func FlatpakCommand(l Launch, dbus, pulse bool) Command {
	p := ""
	if pulse {
		p = "pulse"
	}
	args := []string{"sh", "-c", flatpakScript, "strata-flatpak", l.Flatpak, p}
	if dbus {
		args = append([]string{"dbus-run-session", "--"}, args...)
	}
	return Command{Args: args}
}

// Keys: the remote's keys inside an app, as X keysyms sent with xdotool
// (browser apps), Kodi's own keyboard map, or Android key codes. "home"
// is never sent: it brings the TV menu back.
var (
	browserKeys = map[string]string{
		"up": "Up", "down": "Down", "left": "Left", "right": "Right", "ok": "Return", "back": "Escape",
		"play": "XF86AudioPlay", "pause": "XF86AudioPause", "playpause": "XF86AudioPlay", "stop": "XF86AudioStop",
		"next": "XF86AudioNext", "prev": "XF86AudioPrev", "rewind": "XF86AudioRewind", "forward": "XF86AudioForward",
	}
	// Kodi's keyboard: Backspace is Back (Escape goes to the previous
	// menu), space play/pause, x stop, . and , next/previous, r/f seek.
	kodiKeys = map[string]string{
		"up": "Up", "down": "Down", "left": "Left", "right": "Right", "ok": "Return", "back": "BackSpace",
		"play": "p", "pause": "space", "playpause": "space", "stop": "x",
		"next": "period", "prev": "comma", "rewind": "r", "forward": "f",
		"volumeup": "plus", "volumedown": "minus", "mute": "F8",
	}
	// RetroArch's keyboard: Enter confirms and Backspace goes back in its
	// menu, p pauses; F1 opens the menu during a game (Escape would quit).
	retroKeys = map[string]string{
		"up": "Up", "down": "Down", "left": "Left", "right": "Right", "ok": "Return", "back": "BackSpace",
		"play": "p", "pause": "p", "playpause": "p", "stop": "F1",
	}
	// Android KeyEvent codes.
	androidKeys = map[string]string{
		"up": "19", "down": "20", "left": "21", "right": "22", "ok": "23", "back": "4",
		"play": "126", "pause": "127", "playpause": "85", "stop": "86",
		"next": "87", "prev": "88", "rewind": "89", "forward": "90",
		"volumeup": "24", "volumedown": "25", "mute": "164",
	}
)

// KeyFor returns what a remote key becomes inside the app l.
func KeyFor(l *Launch, key string) string {
	if l.Kind == KindFlatpak && l.Keys == "kodi" {
		return Key(KindNative, key)
	}
	if (l.Kind == KindNative && l.Command == "retroarch") || (l.Kind == KindFlatpak && l.Keys == "retroarch") {
		if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
			return ""
		}
		return retroKeys[key]
	}
	return Key(l.Kind, key)
}

// Key returns what a remote key becomes inside an app of this kind ("" when
// it is not sent).
func Key(kind, key string) string {
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		if kind == KindAndroid {
			return strconv.Itoa(7 + int(key[0]-'0')) // KEYCODE_0 = 7
		}
		return key
	}
	switch kind {
	case KindNative:
		return kodiKeys[key]
	case KindAndroid:
		return androidKeys[key]
	}
	return browserKeys[key]
}
