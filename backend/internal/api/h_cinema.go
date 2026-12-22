package api

// Cinema library: the videos of the shares, matched with TMDB for their
// poster, synopsis, actors and rating (internal/cinema). The library and
// the posters are cached in the data directory; the TMDB key lives in its
// own file and is never returned by the API.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"strataos/internal/cinema"
	"strataos/internal/store"
)

func (s *Server) cinemaPaths() (state, key, posters string) {
	return filepath.Join(s.dataDir, "cinema.json"), filepath.Join(s.dataDir, "cinema.key"), filepath.Join(s.dataDir, "cinema-posters")
}

// cinemaShares are the shares scanned for videos: every share that lives on
// a mounted volume (shares are folders of volumes), as scan roots (absolute
// path on disk + path as the files API spells it).
func (s *Server) cinemaShares() []cinema.Root {
	var paths []string
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			if sh.Path != "" {
				paths = append(paths, sh.Path)
			}
		}
	})
	var out []cinema.Root
	seen := map[string]bool{}
	for _, p := range paths {
		// A share root replaced by a symlink is skipped, like in the files API.
		if seen[p] || !s.pathOnVolume(p) {
			continue
		}
		if real, err := filepath.EvalSymlinks(p); err != nil || real != p {
			continue
		}
		seen[p] = true
		out = append(out, cinema.Root{Abs: p, API: p})
	}
	return out
}

var cinemaScanMu sync.Mutex

const (
	maxPositions    = 500 // resume points kept per account
	maxListsPerUser = 50  // watch lists an account may own
)

// cinemaRunning is the scan in progress of this process: the persisted
// Running flag of a daemon that stopped mid-scan means nothing.
var cinemaRunning atomic.Bool

// cachedTrailer is a trailer answer kept a few minutes (poster hover fires
// often, the TMDB key is rate limited).
type cachedTrailer struct {
	res map[string]any
	exp time.Time
}

// cinemaScanState loads the state, runs f on it and saves it back.
func (s *Server) cinemaScanState(f func(*cinema.State)) {
	statePath, _, _ := s.cinemaPaths()
	st := cinema.LoadState(statePath)
	f(&st)
	_ = cinema.SaveState(statePath, st)
}

// cinemaScan runs in the background: scan the shares, match TMDB, cache the
// posters, save the library. It reports false when a scan was already
// running. auto (the scan after an upload) keeps the TMDB matches already
// known, so only the new works are looked up.
func (s *Server) cinemaScan(auto bool) bool {
	if !cinemaScanMu.TryLock() {
		return false // one scan at a time
	}
	defer cinemaScanMu.Unlock()
	cinemaRunning.Store(true)
	defer cinemaRunning.Store(false)
	_, keyPath, posterDir := s.cinemaPaths()
	s.cinemaScanState(func(st *cinema.State) { st.Running = true })
	defer s.cinemaScanState(func(st *cinema.State) { st.Running = false; st.Checked = time.Now() })
	cl := &cinema.Client{Key: cinema.LoadKey(keyPath)}
	var known map[string]cinema.Item
	if auto {
		statePath, _, _ := s.cinemaPaths()
		prev := cinema.LoadState(statePath)
		known = make(map[string]cinema.Item, len(prev.Items))
		for _, it := range prev.Items {
			known[it.Path] = it
		}
	}
	items := cinema.BuildLibraryKnown(context.Background(), s.cinemaShares(), cl, posterDir, 6, known, func(f string, a ...any) {
		s.store.Log("info", "cinema", "", fmt.Sprintf(f, a...))
	})
	s.cinemaScanState(func(st *cinema.State) { st.Scanned = len(items); st.Items = items })
	return true
}

// cinemaMaxAge is the age limit of an account: the strictest family profile
// an administrator applied to it (0 = none).
func (s *Server) cinemaMaxAge(user string) int {
	maxAge := 0
	s.store.Read(func(st *store.State) {
		for _, p := range st.Media.Profiles {
			if p.MaxAge > 0 && slices.Contains(p.Accounts, user) && (maxAge == 0 || p.MaxAge < maxAge) {
				maxAge = p.MaxAge
			}
		}
	})
	return maxAge
}

// cinemaAllowed reports whether a video fits an age limit: certified for
// that age or younger; without a certification, only when there is no limit.
func cinemaAllowed(it cinema.Item, maxAge int) bool {
	return maxAge == 0 || (it.Rated && it.Age <= maxAge)
}

// cinemaItems are the videos of the library the caller may see: those of
// the shares it can read, within its age limit.
func (s *Server) cinemaItems(r *http.Request) []cinema.Item {
	statePath, _, _ := s.cinemaPaths()
	allow := s.aclAllow(r)
	maxAge := s.cinemaMaxAge(userOf(r))
	// The TV menu also follows the profile in use (a kids profile).
	prof := s.kioskProfile(r)
	out := []cinema.Item{}
	for _, it := range cinema.LoadState(statePath).Items {
		if allow(it.Path) && cinemaAllowed(it, maxAge) && tvKidsAllowed(it, prof) {
			out = append(out, it)
		}
	}
	return out
}

func (s *Server) cinemaRoutes() {
	statePath, keyPath, posterDir := s.cinemaPaths()
	// A scan interrupted by a stop or a crash left Running set: clear it.
	if st := cinema.LoadState(statePath); st.Running && !cinemaRunning.Load() {
		s.cinemaScanState(func(st *cinema.State) { st.Running = false })
	}

	s.user("GET /api/cinema", func(r *http.Request) (any, error) {
		st := cinema.LoadState(statePath)
		items := s.cinemaItems(r)
		visible := map[string]bool{}
		for _, it := range items {
			visible[it.Path] = true
		}
		pos := map[string]store.PlayPos{}
		prof := s.kioskProfile(r)
		maxAge := s.cinemaMaxAge(userOf(r))
		s.store.Read(func(st *store.State) {
			// The TV menu: the positions of the profile in use, if any.
			from := st.Media.Positions[userOf(r)]
			if prof != nil {
				from = st.TVProfiles.Positions[prof.ID]
			}
			for p, v := range from {
				if visible[p] {
					pos[p] = v
				}
			}
		})
		if prof != nil && prof.Kids && (maxAge == 0 || prof.MaxAge < maxAge) {
			maxAge = prof.MaxAge
		}
		return struct {
			KeySet    bool                     `json:"keySet"`
			Running   bool                     `json:"running"`
			Checked   time.Time                `json:"checked,omitzero"`
			Scanned   int                      `json:"scanned"`
			Items     []cinema.Item            `json:"items"`
			Positions map[string]store.PlayPos `json:"positions"`
			Remote    bool                     `json:"remote"` // may drive the TV menu
			MaxAge    int                      `json:"maxAge,omitempty"`
		}{cinema.LoadKey(keyPath) != "", cinemaRunning.Load(), st.Checked, st.Scanned, items, pos,
			hdmiInstalled() && !s.hdmiSettings().Off && s.hdmiRemoteAllowed(r), maxAge}, nil
	})

	// PUT /api/cinema/position records where the signed-in account stopped
	// a video; a video seen past 95% counts as finished and loses its entry.
	s.user("PUT /api/cinema/position", func(r *http.Request) (any, error) {
		var req struct {
			Path     string  `json:"path"`
			At       float64 `json:"at"`
			Duration float64 `json:"duration"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Path == "" || len(req.Path) > 4096 || req.Duration <= 0 || req.At < 0 || req.At > req.Duration*1.5 {
			return nil, badRequest("invalid position")
		}
		known := false
		for _, it := range s.cinemaItems(r) {
			if it.Path == req.Path {
				known = true
				break
			}
		}
		if !known {
			return nil, notFound("video not in the library")
		}
		u := userOf(r)
		// The TV menu records the positions of the profile in use (none:
		// nothing is recorded, the TV account's own positions stay as they are).
		var prof *store.TVProfile
		if isKiosk(r) {
			if prof = s.tvActiveProfile(); prof == nil {
				return nil, forbidden("choose a profile on the TV first")
			}
		}
		return nil, s.store.Update(func(st *store.State) error {
			all := &st.Media.Positions
			if prof != nil {
				all, u = &st.TVProfiles.Positions, prof.ID
			}
			if *all == nil {
				*all = map[string]map[string]store.PlayPos{}
			}
			m := (*all)[u]
			if m == nil {
				m = map[string]store.PlayPos{}
				(*all)[u] = m
			}
			if req.At >= req.Duration*0.95 {
				delete(m, req.Path) // finished
			} else {
				m[req.Path] = store.PlayPos{At: req.At, Duration: req.Duration, Updated: time.Now()}
				// At most maxPositions per account: the oldest go.
				for len(m) > maxPositions {
					oldest, at := "", time.Now()
					for p, v := range m {
						if v.Updated.Before(at) {
							oldest, at = p, v.Updated
						}
					}
					delete(m, oldest)
				}
			}
			if len(m) == 0 {
				delete(*all, u)
			}
			return nil
		})
	})

	s.admin("PUT /api/cinema/settings", func(r *http.Request) (any, error) {
		var req struct {
			TMDBKey string `json:"tmdbKey"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		key := req.TMDBKey
		if key == "********" || key == "" {
			key = cinema.LoadKey(keyPath)
		}
		if len(key) > 64 {
			return nil, badRequest("the TMDB key is too long")
		}
		if err := cinema.SaveKey(keyPath, key); err != nil {
			return nil, err
		}
		s.audit(r, "cinema", "TMDB key saved")
		return map[string]any{"keySet": key != ""}, nil
	})

	// ---- Family profiles: age limits applied by the server ----
	s.user("GET /api/cinema/profiles", func(r *http.Request) (any, error) {
		var out []store.MediaProfile
		s.store.Read(func(st *store.State) { out = slices.Clone(st.Media.Profiles) })
		if out == nil {
			out = []store.MediaProfile{}
		}
		for i := range out {
			out[i].MaxRating = 0
			if !isAdmin(r) {
				out[i].Accounts = nil // who is limited is the administrators' business
			}
		}
		return out, nil
	})
	profileReq := func(r *http.Request) (store.MediaProfile, error) {
		var req struct {
			Name     string   `json:"name"`
			MaxAge   int      `json:"maxAge"`
			Accounts []string `json:"accounts"`
		}
		if err := decode(r, &req); err != nil {
			return store.MediaProfile{}, err
		}
		name := strings.TrimSpace(req.Name)
		if name == "" || len(name) > 64 {
			return store.MediaProfile{}, badRequest("the profile name must have 1 to 64 characters")
		}
		if req.MaxAge < 0 || req.MaxAge > 18 {
			return store.MediaProfile{}, badRequest("the age limit must be between 0 and 18")
		}
		accounts, err := s.usersExist(req.Accounts)
		if err != nil {
			return store.MediaProfile{}, err
		}
		return store.MediaProfile{Name: name, MaxAge: req.MaxAge, Accounts: accounts}, nil
	}
	s.admin("POST /api/cinema/profiles", func(r *http.Request) (any, error) {
		p, err := profileReq(r)
		if err != nil {
			return nil, err
		}
		p.ID = newLinkID()[:12]
		s.audit(r, "cinema", "family profile created: "+p.Name)
		return nil, s.store.Update(func(st *store.State) error {
			if len(st.Media.Profiles) >= 20 {
				return badRequest("too many profiles")
			}
			st.Media.Profiles = append(st.Media.Profiles, p)
			return nil
		})
	})
	s.admin("PUT /api/cinema/profiles/{id}", func(r *http.Request) (any, error) {
		p, err := profileReq(r)
		if err != nil {
			return nil, err
		}
		id := r.PathValue("id")
		s.audit(r, "cinema", "family profile changed: "+p.Name)
		return nil, s.store.Update(func(st *store.State) error {
			for i := range st.Media.Profiles {
				if st.Media.Profiles[i].ID == id {
					p.ID = id
					st.Media.Profiles[i] = p
					return nil
				}
			}
			return notFound("profile not found")
		})
	})
	s.admin("DELETE /api/cinema/profiles/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		return nil, s.store.Update(func(st *store.State) error {
			st.Media.Profiles = slices.DeleteFunc(st.Media.Profiles, func(p store.MediaProfile) bool { return p.ID == id })
			return nil
		})
	})

	// ---- Watch-together lists (shared between accounts) ----
	type listItemView struct {
		Path string `json:"path"`
		cinema.Item
	}
	type listView struct {
		ID      string         `json:"id"`
		Name    string         `json:"name"`
		Owner   string         `json:"owner"`
		Mine    bool           `json:"mine"`
		With    []string       `json:"with,omitempty"`
		Created time.Time      `json:"created"`
		Items   []listItemView `json:"items"`
	}
	// listsOf returns the lists the account may see, with their items
	// resolved against the library.
	listsOf := func(r *http.Request) []listView {
		u := userOf(r)
		byPath := map[string]cinema.Item{}
		for _, it := range s.cinemaItems(r) {
			byPath[it.Path] = it
		}
		out := []listView{}
		s.store.Read(func(st *store.State) {
			for _, l := range st.Media.WatchLists {
				if l.Owner != u && !slices.Contains(l.With, u) {
					continue
				}
				v := listView{ID: l.ID, Name: l.Name, Owner: l.Owner, Mine: l.Owner == u, With: l.With, Created: l.Created, Items: []listItemView{}}
				for _, p := range l.Items {
					if it, ok := byPath[p]; ok {
						v.Items = append(v.Items, listItemView{Path: p, Item: it})
					}
				}
				out = append(out, v)
			}
		})
		return out
	}
	// visibleVideos is the part of the library the caller may see (list
	// entries are checked against it: no garbage, no probing of other
	// shares). Computed outside of store locks.
	visibleVideos := func(r *http.Request) map[string]bool {
		out := map[string]bool{}
		for _, it := range s.cinemaItems(r) {
			out[it.Path] = true
		}
		return out
	}

	s.user("GET /api/cinema/lists", func(r *http.Request) (any, error) {
		return listsOf(r), nil
	})
	s.user("POST /api/cinema/lists", func(r *http.Request) (any, error) {
		var req struct {
			Name string `json:"name"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		name := strings.TrimSpace(req.Name)
		if name == "" || len(name) > 64 {
			return nil, badRequest("the list name must have 1 to 64 characters")
		}
		u := userOf(r)
		l := store.WatchList{ID: newLinkID()[:12], Name: name, Owner: u, Created: time.Now()}
		return nil, s.store.Update(func(st *store.State) error {
			mine := 0
			for _, x := range st.Media.WatchLists {
				if x.Owner == u {
					mine++
				}
			}
			if mine >= maxListsPerUser || len(st.Media.WatchLists) >= 5000 {
				return badRequest("too many lists")
			}
			st.Media.WatchLists = append(st.Media.WatchLists, l)
			return nil
		})
	})
	s.user("PUT /api/cinema/lists/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		var req struct {
			Name  *string  `json:"name"`
			Items []string `json:"items"`
			With  []string `json:"with"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		u := userOf(r)
		with, err := s.usersExist(req.With)
		if err != nil {
			return nil, err
		}
		visible := visibleVideos(r)
		return nil, s.store.Update(func(st *store.State) error {
			for i := range st.Media.WatchLists {
				l := &st.Media.WatchLists[i]
				if l.ID != id {
					continue
				}
				owner := l.Owner == u
				member := slices.Contains(l.With, u)
				if !owner && !member {
					return forbidden("not in this list")
				}
				if req.Name != nil {
					if !owner {
						return forbidden("only the owner renames the list")
					}
					name := strings.TrimSpace(*req.Name)
					if name == "" || len(name) > 64 {
						return badRequest("the list name must have 1 to 64 characters")
					}
					l.Name = name
				}
				if req.Items != nil {
					if len(req.Items) > 500 {
						return badRequest("at most 500 videos per list")
					}
					seen := map[string]bool{}
					items := make([]string, 0, len(req.Items))
					// Entries this account cannot see (added by another member) stay.
					for _, p := range l.Items {
						if !visible[p] && !seen[p] {
							seen[p] = true
							items = append(items, p)
						}
					}
					for _, p := range req.Items {
						if p == "" || seen[p] || !visible[p] {
							continue
						}
						seen[p] = true
						items = append(items, p)
					}
					if len(items) > 500 {
						return badRequest("at most 500 videos per list")
					}
					l.Items = items
				}
				if req.With != nil {
					if !owner {
						return forbidden("only the owner shares the list")
					}
					l.With = with
				}
				return nil
			}
			return notFound("list not found")
		})
	})
	s.user("DELETE /api/cinema/lists/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		u := userOf(r)
		return nil, s.store.Update(func(st *store.State) error {
			for i := range st.Media.WatchLists {
				if st.Media.WatchLists[i].ID == id {
					if st.Media.WatchLists[i].Owner != u {
						return forbidden("only the owner deletes the list")
					}
					st.Media.WatchLists = slices.Delete(st.Media.WatchLists, i, i+1)
					return nil
				}
			}
			return notFound("list not found")
		})
	})

	s.admin("POST /api/cinema/scan", func(r *http.Request) (any, error) {
		if cinemaRunning.Load() {
			return map[string]any{"started": false, "running": true}, nil
		}
		go s.cinemaScan(false)
		return map[string]any{"started": true}, nil
	})

	// YouTube trailer of a TMDB id, cached a few minutes: played on poster
	// hover in the cinema page. key is "" when the record has no video.
	var trailerMu sync.Mutex
	trailers := map[string]cachedTrailer{}
	s.user("GET /api/cinema/trailer", func(r *http.Request) (any, error) {
		kind := r.URL.Query().Get("kind")
		if kind != "movie" && kind != "tv" {
			return nil, badRequest("invalid kind")
		}
		id, err := strconv.Atoi(r.URL.Query().Get("id"))
		if err != nil || id <= 0 {
			return nil, badRequest("invalid id")
		}
		known := false
		for _, it := range s.cinemaItems(r) {
			if it.TMDB == id {
				known = true
				break
			}
		}
		if !known {
			return nil, notFound("no trailer")
		}
		key := cinema.LoadKey(keyPath)
		if key == "" {
			return nil, &Error{Status: http.StatusConflict, Msg: "no TMDB API key"}
		}
		ck := kind + ":" + strconv.Itoa(id)
		trailerMu.Lock()
		c, ok := trailers[ck]
		trailerMu.Unlock()
		if ok && time.Now().Before(c.exp) {
			return c.res, nil
		}
		v, err := (&cinema.Client{Key: key}).Trailer(r.Context(), kind, id)
		if err != nil {
			return nil, &Error{Status: http.StatusBadGateway, Msg: err.Error()}
		}
		res := map[string]any{"key": v.Key, "name": v.Name}
		trailerMu.Lock()
		now := time.Now()
		for k, c := range trailers { // expired answers go; the cache stays small
			if now.After(c.exp) || len(trailers) >= 1000 {
				delete(trailers, k)
			}
		}
		trailers[ck] = cachedTrailer{res: res, exp: now.Add(10 * time.Minute)}
		trailerMu.Unlock()
		return res, nil
	})

	// Poster of a TMDB id, served from the local cache (filled by the scan).
	s.userRaw("GET /api/cinema/poster/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || id <= 0 {
			writeErr(w, badRequest("invalid id"))
			return
		}
		// Only posters of items the caller may see (share, ACLs, age),
		// cache hit or not.
		var poster string
		for _, it := range s.cinemaItems(r) {
			if it.TMDB == id {
				poster = it.Poster
				break
			}
		}
		if poster == "" {
			writeErr(w, notFound("no poster"))
			return
		}
		p := filepath.Join(posterDir, cinema.PosterFile(id))
		if _, err := os.Stat(p); err != nil {
			cl := &cinema.Client{Key: cinema.LoadKey(keyPath)}
			b, err := cl.Poster(r.Context(), poster)
			if err != nil {
				writeErr(w, &Error{Status: http.StatusBadGateway, Msg: err.Error()})
				return
			}
			_ = os.MkdirAll(posterDir, 0o755)
			_ = os.WriteFile(p, b, 0o644)
		}
		f, err := os.Open(p)
		if err != nil {
			writeErr(w, notFound("no poster"))
			return
		}
		defer f.Close()
		info, _ := f.Stat()
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	})
}
