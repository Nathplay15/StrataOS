package storage

import "testing"

func TestVolumeMountpoint(t *testing.T) {
	for p, want := range map[string]string{
		"/srv/strata/main":           "/srv/strata/main",
		"/srv/strata/main/Photos":    "/srv/strata/main",
		"/srv/strata/main/a/b/c":     "/srv/strata/main",
		"/srv/strata/volume10/Docs":  "/srv/strata/volume10",
		"/srv/strata":                "",
		"/srv/strata/":               "",
		"/srv/other/main":            "",
		"/etc/passwd":                "",
		"/srv/strata/../etc":         "",
		"/srv/strata/main/../backup": "/srv/strata/backup",
	} {
		if got := VolumeMountpoint(MountRoot, p); got != want {
			t.Errorf("VolumeMountpoint(%q) = %q, want %q", p, got, want)
		}
	}
}
