package api

// Favourite photos and videos (0.24): a heart on a photo or a video, kept
// per account on the server (store.User.PhotoFavorites), shown in Photos
// ("Favourites" in the side menu) and in Videos. An account marks only what
// it may open (its shares and ACLs, or an album shared with it), and its
// list is filtered again on every read: a favourite in a folder closed to
// it later disappears from its views. Renames and moves made through the
// NAS carry the favourites (fileMetaMoved), deletions drop them
// (fileMetaGone), and the photo index follows the files moved or deleted
// from a computer (photos.Index.OnFollow).

import (
	"net/http"
	"path/filepath"
	"slices"

	"strataos/internal/photos"
	"strataos/internal/store"
)

// maxFavBatch: the paths one request may add or remove.
const maxFavBatch = 1000

// myFavorites returns the account's favourite paths, as stored.
func (s *Server) myFavorites(user string) []string {
	var out []string
	s.store.Read(func(st *store.State) {
		if u := st.User(user); u != nil {
			out = slices.Clone(u.PhotoFavorites)
		}
	})
	return out
}

// favVisible returns a predicate telling whether the caller may open a
// photo or video: in the photo index and readable (or in an album shared
// with it), or in the video library it sees. Create it once per request.
func (s *Server) favVisible(r *http.Request) func(string) bool {
	allow := s.aclAllow(r)
	var videos map[string]bool
	return func(p string) bool {
		if _, ok := photos.Default.Get(p); ok && (allow(p) || s.sharedWithMe(r, p)) {
			return true
		}
		if videos == nil {
			videos = map[string]bool{}
			for _, it := range s.cinemaItems(r) {
				videos[it.Path] = true
			}
		}
		return videos[p]
	}
}

// visibleFavorites: the caller's favourites it may still open.
func (s *Server) visibleFavorites(r *http.Request) []string {
	visible := s.favVisible(r)
	out := []string{}
	for _, p := range s.myFavorites(userOf(r)) {
		if visible(p) {
			out = append(out, p)
		}
	}
	return out
}

// favoritesMoved carries every account's favourites after a rename or a
// move made by the NAS (a file, or a folder and what is inside).
func (s *Server) favoritesMoved(from, to string) {
	from, to = filepath.Clean(from), filepath.Clean(to)
	hit := false
	s.store.Read(func(st *store.State) { hit = st.FavoritesUnder(from) })
	if !hit {
		return
	}
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range st.Users {
			if l, ok := store.MoveFavorites(u.PhotoFavorites, from, to); ok {
				u.PhotoFavorites = l
			}
		}
		return nil
	})
}

// favoritesGone drops every account's favourites at p (deleted, or moved
// to the recycle bin).
func (s *Server) favoritesGone(paths ...string) {
	var hit []string
	s.store.Read(func(st *store.State) {
		for _, p := range paths {
			if st.FavoritesUnder(p) {
				hit = append(hit, filepath.Clean(p))
			}
		}
	})
	if len(hit) == 0 {
		return
	}
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range st.Users {
			for _, p := range hit {
				if l, ok := store.ForgetFavorites(u.PhotoFavorites, p); ok {
					u.PhotoFavorites = l
				}
			}
		}
		return nil
	})
}

// favoritesFollow applies what the photo index found after a scan.
func (s *Server) favoritesFollow(moved map[string]string, gone []string) {
	for from, to := range moved {
		s.favoritesMoved(from, to)
	}
	s.favoritesGone(gone...)
}

// favoriteFilter: the predicate of GET /api/photos?favorites=1 (nil when
// not asked). The favourite check comes first: it is a map lookup, and the
// album check only runs for favourites the account cannot read itself.
func (s *Server) favoriteFilter(r *http.Request) func(string) bool {
	if r.URL.Query().Get("favorites") == "" {
		return nil
	}
	fav := map[string]bool{}
	for _, p := range s.myFavorites(userOf(r)) {
		fav[p] = true
	}
	allow := s.aclAllow(r)
	return func(p string) bool { return fav[p] && (allow(p) || s.sharedWithMe(r, p)) }
}

func (s *Server) photoFavRoutes() {
	// GET /api/favorites: the caller's favourite photos and videos that it
	// may still open (paths), for the hearts of Photos and Videos.
	s.user("GET /api/favorites", func(r *http.Request) (any, error) {
		return map[string]any{"paths": s.visibleFavorites(r)}, nil
	})

	// PUT /api/favorites {paths, on}: add (on) or remove a selection. Adding
	// a file the caller may not open answers 404, like any other path of
	// another account: nothing is added.
	s.user("PUT /api/favorites", func(r *http.Request) (any, error) {
		var req struct {
			Paths []string `json:"paths"`
			On    bool     `json:"on"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Paths) == 0 || len(req.Paths) > maxFavBatch {
			return nil, badRequest("choose 1 to 1000 photos or videos")
		}
		paths := make([]string, 0, len(req.Paths))
		for _, p := range req.Paths {
			if p == "" || len(p) > 4096 || !filepath.IsAbs(p) {
				return nil, badRequest("invalid path")
			}
			paths = append(paths, filepath.Clean(p))
		}
		if req.On {
			visible := s.favVisible(r)
			for _, p := range paths {
				if !visible(p) {
					return nil, notFound("photo not found")
				}
			}
		}
		me := userOf(r)
		changed := 0
		err := s.store.Update(func(st *store.State) error {
			u := st.User(me)
			if u == nil {
				return notFound("account not found")
			}
			if req.On {
				missing := map[string]bool{}
				for _, p := range paths {
					if !slices.Contains(u.PhotoFavorites, p) {
						missing[p] = true
					}
				}
				if len(u.PhotoFavorites)+len(missing) > store.MaxPhotoFavorites {
					return badRequest("too many favourites")
				}
				u.PhotoFavorites, changed = store.AddFavorites(u.PhotoFavorites, paths)
			} else {
				u.PhotoFavorites, changed = store.RemoveFavorites(u.PhotoFavorites, paths)
			}
			if len(u.PhotoFavorites) == 0 {
				u.PhotoFavorites = nil
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"changed": changed, "paths": s.visibleFavorites(r)}, nil
	})
}
