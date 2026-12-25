package store

import (
	"path/filepath"
	"slices"
	"strings"
)

// Favourite photos and videos (0.24): each account keeps its own list of
// absolute file paths (User.PhotoFavorites). The API checks that a path may
// be opened before adding it and filters the list again on every read; the
// list follows renames and moves made through the NAS and forgets deleted
// files (api/h_photos_fav.go).

// MaxPhotoFavorites is the number of favourites an account may keep.
const MaxPhotoFavorites = 20000

// cleanFavPath: an absolute, clean path ("" refused).
func cleanFavPath(p string) string {
	if p == "" || !strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) {
		return ""
	}
	return filepath.Clean(p)
}

// AddFavorites adds paths missing from list (at most MaxPhotoFavorites in
// all); it returns the new list and how many were added.
func AddFavorites(list, paths []string) ([]string, int) {
	have := make(map[string]bool, len(list))
	for _, p := range list {
		have[p] = true
	}
	n := 0
	for _, p := range paths {
		p = cleanFavPath(p)
		if p == "" || have[p] || len(list) >= MaxPhotoFavorites {
			continue
		}
		have[p] = true
		list = append(list, p)
		n++
	}
	return list, n
}

// RemoveFavorites drops paths from list; it returns the new list and how
// many were dropped.
func RemoveFavorites(list, paths []string) ([]string, int) {
	drop := make(map[string]bool, len(paths))
	for _, p := range paths {
		if c := cleanFavPath(p); c != "" {
			drop[c] = true
		}
	}
	n := len(list)
	list = slices.DeleteFunc(list, func(p string) bool { return drop[p] })
	return list, n - len(list)
}

// MoveFavorites carries the favourites at from (a file, or a folder and
// everything inside it) to to. It reports whether something changed.
func MoveFavorites(list []string, from, to string) ([]string, bool) {
	from, to = cleanFavPath(from), cleanFavPath(to)
	if from == "" || to == "" || from == to {
		return list, false
	}
	changed := false
	seen := map[string]bool{}
	out := list[:0:0]
	for _, p := range list {
		if p == from || strings.HasPrefix(p, from+"/") {
			p = to + strings.TrimPrefix(p, from)
			changed = true
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if !changed {
		return list, false
	}
	return out, true
}

// ForgetFavorites drops the favourites at p (a file, or a folder and
// everything inside it). It reports whether something changed.
func ForgetFavorites(list []string, p string) ([]string, bool) {
	p = cleanFavPath(p)
	if p == "" || p == "/" {
		return list, false
	}
	n := len(list)
	list = slices.DeleteFunc(list, func(x string) bool { return x == p || strings.HasPrefix(x, p+"/") })
	return list, len(list) != n
}

// FavoritesUnder reports whether some account has a favourite at p or
// inside it (a cheap check before an update of the store).
func (st *State) FavoritesUnder(p string) bool {
	p = cleanFavPath(p)
	if p == "" {
		return false
	}
	for _, u := range st.Users {
		for _, x := range u.PhotoFavorites {
			if x == p || strings.HasPrefix(x, p+"/") {
				return true
			}
		}
	}
	return false
}
