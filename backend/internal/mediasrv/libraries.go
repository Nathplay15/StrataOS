package mediasrv

import (
	"path/filepath"
	"slices"
	"strings"
)

// Library kinds (Jellyfin's collection types; Plex sections map to them).
const (
	KindMovies = "movies"
	KindShows  = "tvshows"
	KindMusic  = "music"
	KindPhotos = "photos"
	KindMixed  = "mixed" // films and series together (a whole "Media" share)
)

var kindOrder = []string{KindMovies, KindShows, KindMusic, KindPhotos, KindMixed}

// names of shares and folders by kind, lower case, in the languages of the
// interface ("media" means a whole library to look into).
var kindNames = map[string][]string{
	KindMovies: {"movies", "films", "film", "películas", "peliculas", "filme", "filmes", "filmy", "电影"},
	KindShows:  {"tv", "series", "séries", "tv shows", "shows", "serien", "serie", "seriale", "電視劇", "电视剧"},
	KindMusic:  {"music", "musique", "musica", "música", "musik", "muziek", "muzyka", "音乐"},
	KindPhotos: {"photos", "pictures", "images", "fotos", "foto", "foto's", "zdjęcia", "照片"},
	"media":    {"media", "médias", "medias", "videos", "vidéos", "vídeos", "multimedia", "multimédia", "mediathek"},
}

func kindOfName(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, k := range append(slices.Clone(kindOrder), "media") {
		if slices.Contains(kindNames[k], n) {
			return k
		}
	}
	return ""
}

// Share is a shared folder of the NAS.
type Share struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Library is a library to create in the media server.
type Library struct {
	Name  string   `json:"name"`
	Kind  string   `json:"kind"`
	Paths []string `json:"paths"`
	Share string   `json:"share"` // the shared folder it is in
}

// PlanLibraries makes the libraries of the media shares: a share named for
// one kind ("Films", "Musique", "Photos") is one library of that kind; a
// whole "Media" share gives one library per subfolder named for a kind
// ("Media/Films", "Media/Séries"), or a single mixed library when none is.
// subdirs lists the subfolders of a share. Names are the folders' own
// (already in the family's language).
func PlanLibraries(shares []Share, subdirs func(path string) []string) []Library {
	var out []Library
	for _, s := range shares {
		switch k := kindOfName(s.Name); k {
		case "":
			continue
		case "media":
			var found []Library
			if subdirs != nil {
				for _, d := range subdirs(s.Path) {
					if sk := kindOfName(d); sk != "" && sk != "media" {
						found = append(found, Library{Name: d, Kind: sk, Paths: []string{filepath.Join(s.Path, d)}, Share: s.Name})
					}
				}
			}
			if len(found) == 0 {
				found = []Library{{Name: s.Name, Kind: KindMixed, Paths: []string{s.Path}, Share: s.Name}}
			}
			out = append(out, found...)
		default:
			out = append(out, Library{Name: s.Name, Kind: k, Paths: []string{s.Path}, Share: s.Name})
		}
	}
	slices.SortStableFunc(out, func(a, b Library) int {
		return slices.Index(kindOrder, a.Kind) - slices.Index(kindOrder, b.Kind)
	})
	// Two libraries cannot share a name.
	seen := map[string]int{}
	for i := range out {
		key := strings.ToLower(out[i].Name)
		seen[key]++
		if seen[key] > 1 {
			out[i].Name = out[i].Name + " (" + out[i].Share + ")"
		}
	}
	return out
}

// MediaShares keeps the shares a media server needs: those of a media kind.
func MediaShares(shares []Share) []Share {
	var out []Share
	for _, s := range shares {
		if kindOfName(s.Name) != "" {
			out = append(out, s)
		}
	}
	return out
}

// DefaultBinds gives the media shares to a server read-only, each at its
// own path.
func DefaultBinds(shares []Share) []Bind {
	var out []Bind
	for _, s := range MediaShares(shares) {
		if ValidPath(s.Path) == nil {
			out = append(out, Bind{Share: s.Name, Src: s.Path, Dst: s.Path})
		}
	}
	return out
}

// LibraryPath maps a folder of the NAS to the path the server sees it at
// through binds ("" when no bind holds it).
func LibraryPath(binds []Bind, p string) string {
	best := -1
	for i, b := range binds {
		if p == b.Src || strings.HasPrefix(p, b.Src+"/") {
			if best < 0 || len(b.Src) > len(binds[best].Src) {
				best = i
			}
		}
	}
	if best < 0 {
		return ""
	}
	return binds[best].Dst + strings.TrimPrefix(p, binds[best].Src)
}
