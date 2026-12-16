package docker

import (
	"strings"
	"testing"
)

func TestPlaceDefaults(t *testing.T) {
	vars := []AppVar{
		{Key: "CONFIG_DIR", Type: "path", Default: "/srv/strata/apps/jellyfin/config"},
		{Key: "MEDIA_DIR", Type: "path", Default: "/srv/strata/media"},
		{Key: "DOWNLOADS_DIR", Type: "path", Default: "/srv/strata/downloads"},
		{Key: "ROOT_DIR", Type: "path", Default: "/srv/strata"},
		{Key: "WEB_PORT", Type: "port", Default: "8096"},
	}
	got := PlaceDefaults(vars, "/srv/strata/volume1")
	want := []string{"/srv/strata/volume1/apps/jellyfin/config", "/srv/strata/volume1/media", "/srv/strata/volume1/downloads", "/srv/strata", "8096"}
	for i, w := range want {
		if got[i].Default != w {
			t.Errorf("%s: %q, want %q", got[i].Key, got[i].Default, w)
		}
	}
	if vars[0].Default != "/srv/strata/apps/jellyfin/config" {
		t.Error("catalog modified")
	}
	if PlaceDefaults(vars, "")[0].Default != vars[0].Default {
		t.Error("moved without a volume")
	}
	// Every catalog default is placed on the volume, except the whole storage.
	for _, a := range Catalog {
		for _, v := range PlaceDefaults(a.Vars, "/srv/strata/v") {
			if v.Type == "path" && strings.HasPrefix(v.Default, "/srv/strata/") && !strings.HasPrefix(v.Default, "/srv/strata/v/") {
				t.Errorf("%s %s stays on the system disk: %s", a.ID, v.Key, v.Default)
			}
		}
	}
}

func TestMediaShareDefaults(t *testing.T) {
	vars := []AppVar{
		{Key: "CONFIG_DIR", Type: "path", Default: "/srv/strata/volume1/apps/jellyfin/config"},
		{Key: "MEDIA_DIR", Type: "path", Default: "/srv/strata/volume1/media"},
		{Key: "MUSIC_DIR", Type: "path", Default: "/srv/strata/media/music"},
		{Key: "TV_DIR", Type: "path", Default: "/srv/strata/volume1/media/tv"},
		{Key: "WEB_PORT", Type: "port", Default: "8096"},
	}
	shares := []MediaShare{{"Documents", "/srv/strata/volume1/Documents"}, {"Media", "/srv/strata/media/Media"}, {"Musique", "/srv/strata/volume1/Musique"}}
	got := MediaShareDefaults(vars, shares)
	want := []string{"/srv/strata/volume1/apps/jellyfin/config", "/srv/strata/media/Media", "/srv/strata/volume1/Musique", "/srv/strata/media/Media", "8096"}
	for i, v := range got {
		if v.Default != want[i] {
			t.Errorf("%s = %s, want %s", v.Key, v.Default, want[i])
		}
	}
	if vars[1].Default != "/srv/strata/volume1/media" {
		t.Fatal("input modified")
	}
	// No share of that kind: the catalog default stays.
	if g := MediaShareDefaults(vars, []MediaShare{{"Documents", "/x"}}); g[1].Default != "/srv/strata/volume1/media" {
		t.Fatalf("no media share: %s", g[1].Default)
	}
	for in, k := range map[string]string{"/srv/strata/media": "media", "/srv/strata/v1/media/movies": "movies", "/srv/strata/v1/apps/x": "", "/srv/strata/v1/media/other": "", "/srv/strata/a/b/media": ""} {
		if got := mediaKind(in); got != k {
			t.Errorf("mediaKind(%s) = %q, want %q", in, got, k)
		}
	}
}
