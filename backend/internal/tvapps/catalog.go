// Package tvapps is the catalog of the apps of the TV home screen (0.17):
// streaming services opened full screen in the kiosk browser, the media
// servers of the NAS (Jellyfin, Plex, Emby), Kodi and the Android apps of
// Waydroid. It validates the catalog shipped in the repository, decides
// the address an app opens, and builds the command the HDMI runner starts
// for it (browser profile per service, user agent, Kodi), with the keys of
// the remote it sends inside the app.
//
// No logo is shipped: the TV draws a tile with the service's name and
// colour, so nothing here is a trademark image.
package tvapps

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Kinds of apps.
const (
	KindWeb     = "web"     // a web service, full screen in the browser
	KindServer  = "server"  // a media server (on the NAS or elsewhere)
	KindNative  = "native"  // a program of the NAS (Kodi)
	KindAndroid = "android" // the Android apps of Waydroid (experimental)
)

// App is one entry of the catalog.
type App struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// URL: the address opened (web); for a server, the address used when
	// neither the NAS runs it nor an address was given (Plex's web app).
	URL string `json:"url,omitempty"`
	// UserAgent replaces the browser's (YouTube's TV interface needs a TV).
	UserAgent string `json:"userAgent,omitempty"`
	// DRM: the service plays protected video only (Widevine).
	DRM bool `json:"drm,omitempty"`
	// Countries where the service is offered ("" = everywhere).
	Countries []string `json:"countries,omitempty"`
	// Store: the app of the NAS Store that runs this server; Port and Path
	// its default web port and the page of its web interface.
	Store string `json:"store,omitempty"`
	Port  int    `json:"port,omitempty"`
	Path  string `json:"path,omitempty"`
	// Command: the program of a native app.
	Command string `json:"command,omitempty"`
	// Color and Text: the tile drawn for it (#RRGGBB).
	Color string `json:"color"`
	Text  string `json:"text"`
}

// Catalog is the versioned list of apps.
type Catalog struct {
	Version int   `json:"version"`
	Apps    []App `json:"apps"`
}

//go:embed catalog.json
var catalogJSON []byte

var (
	idRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}$`)
	colorRe  = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	countryR = regexp.MustCompile(`^[A-Z]{2}$`)
	cmdRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,40}$`)
	pathRe   = regexp.MustCompile(`^/[A-Za-z0-9._/#-]*$`)
)

// Parse reads and validates a catalog.
func Parse(b []byte) (*Catalog, error) {
	var c Catalog
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("TV app catalog: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate checks every entry: a catalog error must never reach the
// command line of the kiosk.
func (c *Catalog) Validate() error {
	if c.Version < 1 {
		return errors.New("TV app catalog: no version")
	}
	if len(c.Apps) == 0 {
		return errors.New("TV app catalog: no app")
	}
	seen := map[string]bool{}
	for i, a := range c.Apps {
		where := fmt.Sprintf("TV app catalog: app %d (%s)", i, a.ID)
		if !idRe.MatchString(a.ID) {
			return fmt.Errorf("%s: invalid id", where)
		}
		if seen[a.ID] {
			return fmt.Errorf("%s: duplicate id", where)
		}
		seen[a.ID] = true
		if strings.TrimSpace(a.Name) == "" || len(a.Name) > 40 {
			return fmt.Errorf("%s: invalid name", where)
		}
		if !colorRe.MatchString(a.Color) || !colorRe.MatchString(a.Text) {
			return fmt.Errorf("%s: invalid colours", where)
		}
		if strings.ContainsAny(a.UserAgent, "\r\n\x00\"") || len(a.UserAgent) > 300 {
			return fmt.Errorf("%s: invalid user agent", where)
		}
		for _, cc := range a.Countries {
			if !countryR.MatchString(cc) {
				return fmt.Errorf("%s: invalid country %q", where, cc)
			}
		}
		switch a.Kind {
		case KindWeb:
			if err := checkURL(a.URL, false); err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
		case KindServer:
			if !idRe.MatchString(a.Store) || a.Port < 1 || a.Port > 65535 || !pathRe.MatchString(a.Path) {
				return fmt.Errorf("%s: invalid server fields", where)
			}
			if a.URL != "" {
				if err := checkURL(a.URL, false); err != nil {
					return fmt.Errorf("%s: %w", where, err)
				}
			}
		case KindNative:
			if !cmdRe.MatchString(a.Command) {
				return fmt.Errorf("%s: invalid command", where)
			}
		case KindAndroid:
		default:
			return fmt.Errorf("%s: unknown kind %q", where, a.Kind)
		}
		if a.Kind != KindWeb && a.Kind != KindServer && (a.URL != "" || a.UserAgent != "" || a.DRM) {
			return fmt.Errorf("%s: address, user agent or DRM on an app that is not web", where)
		}
	}
	return nil
}

// checkURL accepts an https address (http too when local is set: a media
// server on the home network).
func checkURL(raw string, local bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || strings.ContainsAny(raw, " \r\n\"'\\") {
		return fmt.Errorf("invalid address %q", raw)
	}
	if u.Scheme != "https" && !(local && u.Scheme == "http") {
		return fmt.Errorf("invalid address %q: https only", raw)
	}
	return nil
}

var builtin *Catalog

// Builtin is the catalog shipped with StrataOS (validated by the tests).
func Builtin() *Catalog {
	if builtin == nil {
		c, err := Parse(catalogJSON)
		if err != nil {
			panic(err)
		}
		builtin = c
	}
	return builtin
}

// Find returns the app with this id (nil if none).
func (c *Catalog) Find(id string) *App {
	for i := range c.Apps {
		if c.Apps[i].ID == id {
			return &c.Apps[i]
		}
	}
	return nil
}

// androidPkgRe is an Android package name (com.example.app).
var androidPkgRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)

// AndroidPrefix marks the row entry of one Android app ("android:org.fdroid.fdroid").
const AndroidPrefix = "android:"

// AndroidPackage returns the package of an Android row entry ("" if the
// id is not one, or is not a valid package name).
func AndroidPackage(id string) string {
	p, ok := strings.CutPrefix(id, AndroidPrefix)
	if !ok || len(p) > 150 || !androidPkgRe.MatchString(p) {
		return ""
	}
	return p
}

// ValidRowID: an app of the catalog, or one Android app.
func (c *Catalog) ValidRowID(id string) bool {
	return c.Find(id) != nil || AndroidPackage(id) != ""
}

// ServerURL checks the address of a media server given by an
// administrator (http allowed: a server on the home network) and returns
// it without a trailing slash.
func ServerURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	if len(raw) > 300 {
		return "", errors.New("invalid server address")
	}
	if err := checkURL(raw, true); err != nil {
		return "", errors.New("invalid server address: e.g. http://192.0.2.20:8096")
	}
	u, _ := url.Parse(raw)
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("invalid server address: e.g. http://192.0.2.20:8096")
	}
	return strings.TrimRight(raw, "/"), nil
}

// Address is where an app opens: the web service; for a media server the
// one the NAS runs (localPort, from its Store app), else the address the
// administrator gave, else the service's own web app (Plex). "" when a
// server address is still needed.
func (a *App) Address(localPort int, server string) string {
	switch a.Kind {
	case KindWeb:
		return a.URL
	case KindServer:
		if localPort > 0 {
			return fmt.Sprintf("http://127.0.0.1:%d%s", localPort, a.Path)
		}
		if server != "" {
			return server + a.Path
		}
		return a.URL
	}
	return ""
}
