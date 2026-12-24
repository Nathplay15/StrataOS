package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"strataos/internal/store"
)

// Desktop mode preferences of the signed-in user: the positions of the
// desktop icons, kept on the NAS so they follow the user between browsers.

const (
	maxDesktopIcons  = 500
	maxDesktopCell   = 200 // columns and rows
	maxDesktopGroups = 50
	maxGroupName     = 40 // characters
)

var desktopGroupRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

var desktopIconRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,95}$`)

// desktopPrefs is the body of GET/PUT /api/me/desktop. In a PUT, absent
// fields keep their saved value.
type desktopPrefs struct {
	Icons *map[string][2]int `json:"icons,omitempty"`
	// Widgets: in a PUT, null goes back to the default widgets.
	Widgets   json.RawMessage `json:"widgets,omitempty"`
	Wallpaper *string         `json:"wallpaper,omitempty"`
	Accent    *string         `json:"accent,omitempty"`
	// UIMode: "desktop", "classic" or "" (by screen size).
	UIMode *string `json:"uiMode,omitempty"`
	// Groups of icons: in a PUT, null goes back to the default group.
	Groups json.RawMessage `json:"groups,omitempty"`
	// Hidden: icons removed from the desktop.
	Hidden *[]string `json:"hidden,omitempty"`
	// WidgetOpts: size and pin of the widgets, by id.
	WidgetOpts *map[string]store.WidgetOpt `json:"widgetOpts,omitempty"`
	// Bar: optional top-bar items shown or hidden (desktopBarItems).
	Bar *map[string]bool `json:"bar,omitempty"`
	// WallpaperFit: "" (fill), "fit" or "center", for an uploaded image.
	WallpaperFit *string `json:"wallpaperFit,omitempty"`
	// Read only: an uploaded wallpaper exists, and its version (for caches).
	CustomWallpaper int64 `json:"customWallpaper,omitempty"`
}

// desktopWidgets are the widgets the desktop mode knows (frontend/src/desktop/widgets.tsx).
var desktopWidgets = map[string]bool{
	"start": true, "device": true, "activity": true, "photos": true, "status": true, "resources": true, "storage": true, "apps": true, "network": true, "docker": true,
	"vms": true, "ups": true, "backups": true, "temps": true, "notifications": true,
}

// builtinWallpapers are the wallpapers drawn by the interface (frontend/src/desktop/wallpapers.ts).
var builtinWallpapers = map[string]bool{"aurora": true, "dusk": true, "ocean": true, "forest": true, "graphite": true, "strata": true,
	"mist": true, "dunes": true, "lagoon": true}

// desktopBarItems are the optional items of the top bar (frontend/src/desktop/topbar.ts).
var desktopBarItems = map[string]bool{"clock": true, "gauges": true, "storage": true, "widgets": true, "player": true}

var accentRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// validUIMode checks the style of the interface ("" = by screen size).
func validUIMode(m string) error {
	if m != "" && m != "desktop" && m != "classic" {
		return fmt.Errorf("unknown interface style %q", m)
	}
	return nil
}

// validDesktopWidgets checks a widget list: known ids, each at most once.
func validDesktopWidgets(w []string) error {
	seen := map[string]bool{}
	for _, id := range w {
		if !desktopWidgets[id] {
			return fmt.Errorf("unknown widget %q", id)
		}
		if seen[id] {
			return fmt.Errorf("widget %s listed twice", id)
		}
		seen[id] = true
	}
	return nil
}

// validAppearance checks a wallpaper id and an accent colour ("" = default).
func validAppearance(wallpaper, accent string, hasCustom bool) error {
	if wallpaper != "" && !builtinWallpapers[wallpaper] && (wallpaper != "custom" || !hasCustom) {
		return fmt.Errorf("unknown wallpaper %q", wallpaper)
	}
	if accent != "" && !accentRe.MatchString(accent) {
		return fmt.Errorf("invalid accent colour %q", accent)
	}
	return nil
}

// validDesktopGroups checks icon groups: bounded, unique ids, plain names,
// and each icon in one group at most.
func validDesktopGroups(groups []store.DesktopGroup) error {
	if len(groups) > maxDesktopGroups {
		return fmt.Errorf("too many icon groups")
	}
	ids, apps := map[string]bool{}, map[string]bool{}
	for _, g := range groups {
		if !desktopGroupRe.MatchString(g.ID) {
			return fmt.Errorf("invalid group id %q", g.ID)
		}
		if ids[g.ID] {
			return fmt.Errorf("group %s listed twice", g.ID)
		}
		ids[g.ID] = true
		if utf8.RuneCountInString(g.Name) > maxGroupName || strings.TrimSpace(g.Name) != g.Name || strings.IndexFunc(g.Name, unicode.IsControl) >= 0 {
			return fmt.Errorf("invalid group name %q", g.Name)
		}
		for _, a := range g.Apps {
			if !desktopIconRe.MatchString(a) || strings.HasPrefix(a, "group:") {
				return fmt.Errorf("invalid icon id %q", a)
			}
			if apps[a] {
				return fmt.Errorf("icon %s is in two groups", a)
			}
			apps[a] = true
		}
	}
	if len(apps) > maxDesktopIcons {
		return fmt.Errorf("too many desktop icons")
	}
	return nil
}

// validDesktopExtras checks the removed icons, the widget options, the
// top-bar items and the wallpaper fit.
func validDesktopExtras(hidden []string, opts map[string]store.WidgetOpt, bar map[string]bool, fit string) error {
	if len(hidden) > maxDesktopIcons {
		return fmt.Errorf("too many desktop icons")
	}
	seen := map[string]bool{}
	for _, id := range hidden {
		if !desktopIconRe.MatchString(id) || seen[id] {
			return fmt.Errorf("invalid icon id %q", id)
		}
		seen[id] = true
	}
	for id, o := range opts {
		if !desktopWidgets[id] {
			return fmt.Errorf("unknown widget %q", id)
		}
		if o.Size != "" && o.Size != "m" && o.Size != "l" {
			return fmt.Errorf("invalid widget size %q", o.Size)
		}
	}
	for k := range bar {
		if !desktopBarItems[k] {
			return fmt.Errorf("unknown top bar item %q", k)
		}
	}
	if fit != "" && fit != "fit" && fit != "center" {
		return fmt.Errorf("invalid wallpaper fit %q", fit)
	}
	return nil
}

// validDesktopIcons checks the icon layout sent by the browser: known shape,
// bounded size, and no two icons in the same cell.
func validDesktopIcons(icons map[string][2]int) error {
	if len(icons) > maxDesktopIcons {
		return fmt.Errorf("too many desktop icons")
	}
	used := map[[2]int]string{}
	for id, c := range icons {
		if !desktopIconRe.MatchString(id) {
			return fmt.Errorf("invalid icon id %q", id)
		}
		if c[0] < 0 || c[1] < 0 || c[0] >= maxDesktopCell || c[1] >= maxDesktopCell {
			return fmt.Errorf("icon %s outside the grid", id)
		}
		if other, ok := used[c]; ok {
			return fmt.Errorf("icons %s and %s share a cell", other, id)
		}
		used[c] = id
	}
	return nil
}

func (s *Server) desktopRoutes() {
	s.user("GET /api/me/desktop", func(r *http.Request) (any, error) {
		icons := map[string][2]int{}
		p := desktopPrefs{Icons: &icons}
		wall, accent, mode, fit := "", "", "", ""
		hidden, opts, bar := []string{}, map[string]store.WidgetOpt{}, map[string]bool{}
		p.Groups = json.RawMessage("null")
		s.store.Read(func(st *store.State) {
			if u := st.User(userOf(r)); u != nil {
				for k, v := range u.Desktop {
					icons[k] = v
				}
				p.Widgets = json.RawMessage("null")
				if u.DesktopWidgets != nil {
					p.Widgets, _ = json.Marshal(append([]string{}, (*u.DesktopWidgets)...))
				}
				if u.DesktopGroups != nil {
					g := append([]store.DesktopGroup{}, (*u.DesktopGroups)...)
					for i := range g {
						g[i].Apps = append([]string{}, g[i].Apps...)
					}
					p.Groups, _ = json.Marshal(g)
				}
				hidden = append(hidden, u.DesktopHidden...)
				for k, v := range u.WidgetOpts {
					opts[k] = v
				}
				for k, v := range u.TopBar {
					bar[k] = v
				}
				wall, accent, mode, fit = u.Wallpaper, u.Accent, u.UIMode, u.WallpaperFit
			}
		})
		p.Wallpaper, p.Accent, p.UIMode, p.WallpaperFit = &wall, &accent, &mode, &fit
		p.Hidden, p.WidgetOpts, p.Bar = &hidden, &opts, &bar
		if fi, err := os.Stat(s.wallpaperPath(userOf(r))); err == nil {
			p.CustomWallpaper = fi.ModTime().Unix()
		}
		return p, nil
	})
	s.user("PUT /api/me/desktop", func(r *http.Request) (any, error) {
		r.Body = io.NopCloser(io.LimitReader(r.Body, 64<<10))
		var req desktopPrefs
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Icons != nil {
			if err := validDesktopIcons(*req.Icons); err != nil {
				return nil, badErr(err)
			}
		}
		var widgets *[]string
		if len(req.Widgets) > 0 {
			if err := json.Unmarshal(req.Widgets, &widgets); err != nil {
				return nil, badRequest("invalid widget list")
			}
			if widgets != nil {
				if err := validDesktopWidgets(*widgets); err != nil {
					return nil, badErr(err)
				}
			}
		}
		var groups *[]store.DesktopGroup
		if len(req.Groups) > 0 {
			if err := json.Unmarshal(req.Groups, &groups); err != nil {
				return nil, badRequest("invalid icon groups")
			}
			if groups != nil {
				if err := validDesktopGroups(*groups); err != nil {
					return nil, badErr(err)
				}
			}
		}
		var hidden []string
		if req.Hidden != nil {
			hidden = *req.Hidden
		}
		var opts map[string]store.WidgetOpt
		if req.WidgetOpts != nil {
			opts = *req.WidgetOpts
		}
		var bar map[string]bool
		if req.Bar != nil {
			bar = *req.Bar
		}
		if err := validDesktopExtras(hidden, opts, bar, deref(req.WallpaperFit)); err != nil {
			return nil, badErr(err)
		}
		_, err := os.Stat(s.wallpaperPath(userOf(r)))
		if err := validAppearance(deref(req.Wallpaper), deref(req.Accent), err == nil); err != nil {
			return nil, badErr(err)
		}
		if err := validUIMode(deref(req.UIMode)); err != nil {
			return nil, badErr(err)
		}
		return nil, s.store.Update(func(st *store.State) error {
			u := st.User(userOf(r))
			if u == nil {
				return notFound("user not found")
			}
			if req.Icons != nil {
				u.Desktop = *req.Icons
				if len(u.Desktop) == 0 {
					u.Desktop = nil
				}
			}
			if len(req.Widgets) > 0 {
				u.DesktopWidgets = widgets
				if widgets != nil && *widgets == nil {
					u.DesktopWidgets = &[]string{}
				}
			}
			if req.Wallpaper != nil {
				u.Wallpaper = *req.Wallpaper
			}
			if req.Accent != nil {
				u.Accent = *req.Accent
			}
			if req.UIMode != nil {
				u.UIMode = *req.UIMode
			}
			if len(req.Groups) > 0 {
				u.DesktopGroups = groups
				if groups != nil && *groups == nil {
					u.DesktopGroups = &[]store.DesktopGroup{}
				}
			}
			if req.Hidden != nil {
				u.DesktopHidden = nil
				if len(hidden) > 0 {
					u.DesktopHidden = hidden
				}
			}
			if req.WidgetOpts != nil {
				u.WidgetOpts = nil
				for k, o := range opts {
					if o != (store.WidgetOpt{}) {
						if u.WidgetOpts == nil {
							u.WidgetOpts = map[string]store.WidgetOpt{}
						}
						u.WidgetOpts[k] = o
					}
				}
			}
			if req.Bar != nil {
				u.TopBar = nil
				if len(bar) > 0 {
					u.TopBar = bar
				}
			}
			if req.WallpaperFit != nil {
				u.WallpaperFit = *req.WallpaperFit
			}
			return nil
		})
	})
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
