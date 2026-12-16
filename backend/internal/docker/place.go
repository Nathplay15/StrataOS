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

// MediaShare is a shared folder offered as the default of an app's media folder.
type MediaShare struct{ Name, Path string }

// mediaNames are the share names (lower case, any language of the
// interface) that hold each kind of media folder of the catalog, in order
// of preference. "media" covers a whole library (Jellyfin, Plex…).
var mediaNames = map[string][]string{
	"media":      {"media", "médias", "medias", "videos", "vidéos", "films", "movies", "multimedia", "multimédia"},
	"movies":     {"movies", "films", "videos", "vidéos", "media", "médias"},
	"tv":         {"tv", "series", "séries", "shows", "media", "médias"},
	"music":      {"music", "musique", "musica", "música", "musik", "muziek", "音乐"},
	"photos":     {"photos", "pictures", "images", "fotos", "foto", "foto's", "照片"},
	"books":      {"books", "livres", "ebooks", "libros", "bücher", "libri", "livros", "boeken"},
	"audiobooks": {"audiobooks", "livres audio", "hörbücher"},
	"podcasts":   {"podcasts"},
}

// MediaShareDefaults points the media folders of the catalog defaults
// (/srv/strata/media, /srv/strata/media/movies…) at the existing shared
// folder of that kind ("Media", "Vidéos", "Music"…) when there is one, so a
// media server opens the library people already filled instead of a new
// empty folder. Call it after PlaceDefaults. vars is not modified.
func MediaShareDefaults(vars []AppVar, shares []MediaShare) []AppVar {
	out := make([]AppVar, len(vars))
	copy(out, vars)
	byName := map[string]string{}
	for _, s := range shares {
		k := strings.ToLower(strings.TrimSpace(s.Name))
		if _, ok := byName[k]; !ok {
			byName[k] = s.Path
		}
	}
	for i, v := range vars {
		if v.Type != "path" {
			continue
		}
		kind := mediaKind(v.Default)
		if kind == "" {
			continue
		}
		for _, n := range mediaNames[kind] {
			if p, ok := byName[n]; ok {
				out[i].Default = p
				break
			}
		}
	}
	return out
}

// mediaKind is the kind of a catalog media folder default: "media" for
// …/media, "movies" for …/media/movies ("" for any other folder).
func mediaKind(def string) string {
	rest, ok := strings.CutPrefix(def, storageRoot+"/")
	if !ok {
		return ""
	}
	parts := strings.Split(rest, "/")
	// /srv/strata/media… or /srv/strata/<volume>/media… (placed).
	if parts[0] != "media" {
		if len(parts) < 2 || parts[1] != "media" {
			return ""
		}
		parts = parts[1:]
	}
	switch len(parts) {
	case 1:
		return "media"
	case 2:
		if _, ok := mediaNames[parts[1]]; ok {
			return parts[1]
		}
	}
	return ""
}
