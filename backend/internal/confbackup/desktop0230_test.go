package confbackup

import (
	"reflect"
	"testing"

	"strataos/internal/store"
)

// The desktop extras of 0.23 (icon groups, removed icons, widget options,
// top-bar items, wallpaper fit) travel with the other interface preferences.
func TestDesktopExtrasExported(t *testing.T) {
	src := testSource()
	u := src.State.Users[1]
	groups := []store.DesktopGroup{{ID: "family", Apps: []string{"notes", "lists"}}, {ID: "g1", Name: "Media", Apps: []string{"music"}}}
	u.DesktopGroups = &groups
	u.DesktopHidden = []string{"terminal"}
	u.WidgetOpts = map[string]store.WidgetOpt{"device": {Size: "l", Pinned: true}}
	u.TopBar = map[string]bool{"clock": true}
	u.WallpaperFit = "fit"
	cfg, _ := Build(src)
	var p *DesktopPrefs
	for i := range cfg.Desktop {
		if cfg.Desktop[i].User == u.Username {
			p = &cfg.Desktop[i]
		}
	}
	if p == nil {
		t.Fatal("no desktop preferences exported")
	}
	if p.Groups == nil || !reflect.DeepEqual(*p.Groups, groups) || !reflect.DeepEqual(p.Hidden, u.DesktopHidden) ||
		!reflect.DeepEqual(p.WidgetOpts, u.WidgetOpts) || !reflect.DeepEqual(p.TopBar, u.TopBar) || p.WallpaperFit != "fit" {
		t.Errorf("exported %+v", *p)
	}
	// A deep copy: the document outlives the store lock.
	groups[0].Apps[0] = "changed"
	if (*p.Groups)[0].Apps[0] != "notes" {
		t.Error("groups shared with the store")
	}
}
