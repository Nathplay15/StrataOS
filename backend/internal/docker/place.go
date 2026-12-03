package docker

import (
	pathpkg "path"
	"strings"
)

// storageRoot is where data volumes are mounted (/srv/strata/<volume>);
// the folder itself is on the system disk.
const storageRoot = "/srv/strata"

// placedRoots are the first folders of the catalog defaults that hold app
// data or media (/srv/strata/apps/<id>/…, /srv/strata/media/…,
// /srv/strata/downloads): directly under /srv/strata they would sit on the
// system disk, so they are moved onto a data volume. "/srv/strata" itself
// (a folder to expose or back up: all the volumes) stays.
var placedRoots = map[string]bool{"apps": true, "media": true, "downloads": true}

// PlaceDefaults returns vars with their default folders moved onto the
// data volume mounted at root (/srv/strata/<volume>): /srv/strata/apps/x
// becomes root/apps/x. With no data volume (root ""), vars are returned
// as they are. vars is not modified.
func PlaceDefaults(vars []AppVar, root string) []AppVar {
	out := make([]AppVar, len(vars))
	copy(out, vars)
	if root == "" || !strings.HasPrefix(root, storageRoot+"/") {
		return out
	}
	for i, v := range out {
		if v.Type != "path" || !strings.HasPrefix(v.Default, storageRoot+"/") {
			continue
		}
		rest := strings.TrimPrefix(v.Default, storageRoot+"/")
		first, _, _ := strings.Cut(rest, "/")
		if placedRoots[first] {
			out[i].Default = pathpkg.Join(root, rest)
		}
	}
	return out
}
