package music

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Fold lowers a text and removes its accents, for searching.
func Fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		out = s
	}
	return strings.ToLower(out)
}

// Album is a group of songs, as the interface lists it.
type Album struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Artist   string  `json:"artist"`
	ArtistID string  `json:"artistId"`
	Year     int     `json:"year,omitempty"`
	Tracks   int     `json:"tracks"`
	Duration float64 `json:"duration"`
	// Cover: id of the song whose cover stands for the album.
	Cover string `json:"cover"`
}

// Artist is an album artist with the number of their albums and songs.
type Artist struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Albums int    `json:"albums"`
	Tracks int    `json:"tracks"`
	Cover  string `json:"cover"`
}

// Group makes the albums and artists of the songs given (the ones the
// account may read), sorted by name.
func Group(tracks []Track) ([]Album, []Artist) {
	albums := map[string]*Album{}
	artists := map[string]*Artist{}
	artistAlbums := map[string]map[string]bool{}
	pic := map[string]bool{}
	for _, t := range tracks {
		if t.Pic {
			pic[t.ID] = true
		}
	}
	for _, t := range tracks {
		aid := t.AlbumID()
		a := albums[aid]
		if a == nil {
			a = &Album{ID: aid, Name: t.Album, Artist: t.AlbumArtistOr(), ArtistID: t.ArtistID(), Cover: t.ID}
			albums[aid] = a
		}
		a.Tracks++
		a.Duration += t.Duration
		if t.Year > a.Year {
			a.Year = t.Year
		}
		// The cover of the first song of the album (by disc and number),
		// or of a song that has a picture of its own.
		if t.Pic && !pic[a.Cover] {
			a.Cover = t.ID
		}
		rid := t.ArtistID()
		ar := artists[rid]
		if ar == nil {
			ar = &Artist{ID: rid, Name: t.AlbumArtistOr(), Cover: t.ID}
			artists[rid] = ar
			artistAlbums[rid] = map[string]bool{}
		}
		ar.Tracks++
		artistAlbums[rid][aid] = true
	}
	al := make([]Album, 0, len(albums))
	for _, a := range albums {
		al = append(al, *a)
	}
	slices.SortFunc(al, func(a, b Album) int {
		return cmp.Or(cmp.Compare(fold(a.Artist), fold(b.Artist)), cmp.Compare(a.Year, b.Year), cmp.Compare(fold(a.Name), fold(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	ar := make([]Artist, 0, len(artists))
	for id, a := range artists {
		a.Albums = len(artistAlbums[id])
		ar = append(ar, *a)
	}
	slices.SortFunc(ar, func(a, b Artist) int { return cmp.Or(cmp.Compare(fold(a.Name), fold(b.Name)), cmp.Compare(a.ID, b.ID)) })
	return al, ar
}

// SortAlbumOrder sorts songs in playing order: album, disc, number, name.
func SortAlbumOrder(tracks []Track) {
	slices.SortStableFunc(tracks, func(a, b Track) int {
		return cmp.Or(cmp.Compare(fold(a.Album), fold(b.Album)), cmp.Compare(a.Disc, b.Disc), cmp.Compare(a.Track, b.Track), cmp.Compare(fold(a.Title), fold(b.Title)), cmp.Compare(a.Path, b.Path))
	})
}

// Match tells whether a song matches every word of a search (title,
// artist, album, genre), case and accents ignored.
func Match(t Track, query string) bool {
	hay := Fold(t.Title + " " + t.Artist + " " + t.AlbumArtist + " " + t.Album + " " + t.Genre)
	for _, w := range strings.Fields(Fold(query)) {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// Genre is a genre tag with the number of its songs and albums.
type Genre struct {
	Name   string `json:"name"`
	Tracks int    `json:"tracks"`
	Albums int    `json:"albums"`
	Cover  string `json:"cover"`
}

// GenreKey is how songs are grouped by genre: case and spaces ignored.
func GenreKey(s string) string { return fold(s) }

// Genres makes the genres of the songs given (songs without a genre are
// left out), sorted by name.
func Genres(tracks []Track) []Genre {
	byKey := map[string]*Genre{}
	albums := map[string]map[string]bool{}
	for _, t := range tracks {
		k := GenreKey(t.Genre)
		if k == "" {
			continue
		}
		g := byKey[k]
		if g == nil {
			g = &Genre{Name: strings.TrimSpace(t.Genre), Cover: t.ID}
			byKey[k] = g
			albums[k] = map[string]bool{}
		}
		g.Tracks++
		albums[k][t.AlbumID()] = true
		if t.Pic {
			g.Cover = t.ID
		}
	}
	out := make([]Genre, 0, len(byKey))
	for k, g := range byKey {
		g.Albums = len(albums[k])
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b Genre) int {
		return cmp.Or(cmp.Compare(Fold(a.Name), Fold(b.Name)), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// Folder is a folder that holds songs directly, with their number.
type Folder struct {
	Path   string `json:"path"`
	Tracks int    `json:"tracks"`
	Cover  string `json:"cover"`
}

// Folders lists the folders holding the songs given, sorted by path.
func Folders(tracks []Track) []Folder {
	byDir := map[string]*Folder{}
	for _, t := range tracks {
		d := filepath.Dir(t.Path)
		f := byDir[d]
		if f == nil {
			f = &Folder{Path: d, Cover: t.ID}
			byDir[d] = f
		}
		f.Tracks++
		if t.Pic {
			f.Cover = t.ID
		}
	}
	out := make([]Folder, 0, len(byDir))
	for _, f := range byDir {
		out = append(out, *f)
	}
	slices.SortFunc(out, func(a, b Folder) int { return cmp.Compare(Fold(a.Path), Fold(b.Path)) })
	return out
}
