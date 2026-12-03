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
