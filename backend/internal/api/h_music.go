package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/docker"
	"strataos/internal/jobs"
	"strataos/internal/mediaplay"
	"strataos/internal/music"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// The Music app: the family music library (internal/music) read from the
// music folders, a web player, per-account playlists and favourites
// (private or shared with people or groups), and playback on the TVs and
// speakers of the home through the existing pieces: the casting of the
// Media app (/api/media/cast, Chromecast and DLNA) and the OwnTone
// multi-room server when it is installed.
//
// Every song is checked against the share permissions and ACLs of the
// account at every request: the index holds the whole library, an account
// only ever sees, plays or receives the covers of the songs it may read.

// musicHolder: the index and the playlists of one data folder, opened
// once (a package value rather than a Server field: tests make many
// servers).
type musicHolder struct {
	once  sync.Once
	index *music.Index
	lists *music.Lists
	err   error
}

var musicStores sync.Map // data dir → *musicHolder

func (s *Server) musicDir() string { return filepath.Join(s.dataDir, "music") }

func (s *Server) musicData() (*music.Index, *music.Lists, error) {
	v, _ := musicStores.LoadOrStore(s.dataDir, &musicHolder{})
	h := v.(*musicHolder)
	h.once.Do(func() {
		h.index = music.NewIndex(s.musicDir())
		h.lists, h.err = music.OpenLists(s.musicDir())
	})
	return h.index, h.lists, h.err
}

// musicGroupsOf returns the groups of an account (a variable for tests).
var musicGroupsOf = accounts.AllGroupNames

// musicGroups lists the groups playlists can be shared with (variable for tests).
var musicGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// musicFolders returns the shared folders of the library (names and
// paths): the ones the administrator chose, else the music folders of the
// Media app, else the shares named "Music", "Musique"…
func musicFolders(st *store.State) (names, paths []string) {
	pick := st.MusicApp.Shares
	if len(pick) == 0 {
		pick = st.Media.Music.Shares
	}
	if len(pick) == 0 {
		for _, n := range docker.MediaShareNames("music") {
			for _, sh := range st.Shares {
				if strings.EqualFold(strings.TrimSpace(sh.Name), n) && !slices.Contains(pick, sh.Name) {
					pick = append(pick, sh.Name)
				}
			}
		}
	}
	for _, n := range pick {
		if sh := st.Share(n); sh != nil && sh.Path != "" {
			names, paths = append(names, sh.Name), append(paths, sh.Path)
		}
	}
	return names, paths
}

func (s *Server) musicRoots() []string {
	var p []string
	s.store.Read(func(st *store.State) { _, p = musicFolders(st) })
	return p
}

// musicUserGone forgets the playlists and favourites of a deleted account.
func (s *Server) musicUserGone(name string) {
	if _, l, err := s.musicData(); err == nil {
		l.ForgetUser(name)
	}
}

// musicLoop refreshes the library in the background (lowest priority,
// only what changed is read again).
func (s *Server) musicLoop() {
	time.Sleep(3 * time.Minute)
	for {
		off := false
		s.store.Read(func(st *store.State) { off = st.MusicApp.Off })
		off = off || !s.appInstalled("music")
		if x, _, err := s.musicData(); err == nil && !off && !x.Running() && s.backgroundIndexing() {
			if roots := s.musicRoots(); len(roots) > 0 {
				if _, err := x.Scan(context.Background(), roots, func(string, ...any) {}); err != nil {
					slog.Warn("music library", "err", err)
				}
			}
		}
		time.Sleep(6 * time.Hour)
	}
}

// musicPreparing: a scan job is installing the media tools.
var musicPreparing sync.Mutex

// runMusicScan scans the library in a job; tools installs ffmpeg first
// when it is missing (the song names and covers are read with it).
func (s *Server) runMusicScan(user string, tools bool) (jobs.Snapshot, error) {
	x, _, err := s.musicData()
	if err != nil {
		return jobs.Snapshot{}, err
	}
	if x.Running() || !musicPreparing.TryLock() {
		return jobs.Snapshot{}, &Error{Status: http.StatusConflict, Msg: "The music library is already being scanned."}
	}
	musicPreparing.Unlock()
	return s.jobs.Start("music", "Music library scan", user, func(ctx context.Context, j *jobs.Job) error {
		if tools {
			musicPreparing.Lock()
			err := installPhotoTools(ctx, j)
			musicPreparing.Unlock()
			if err != nil {
				return err
			}
		}
		roots := s.musicRoots()
		if len(roots) == 0 {
			j.Logf("No music folder: create a shared folder named Music, or choose the folders in the settings of the app")
		}
		_, err := x.Scan(ctx, roots, j.Logf)
		return err
	}), nil
}

// musicCtx checks that the app is on and returns the library, the lists,
// the caller and what the caller may read.
func (s *Server) musicCtx(r *http.Request) (*music.Index, *music.Lists, music.Who, func(string) bool, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.MusicApp.Off })
	if off {
		return nil, nil, music.Who{}, nil, forbidden("The Music app is turned off by the administrator.")
	}
	x, l, err := s.musicData()
	if err != nil {
		return nil, nil, music.Who{}, nil, err
	}
	me := userOf(r)
	return x, l, music.Who{User: me, Groups: musicGroupsOf(me)}, s.aclAllow(r), nil
}

// musicErr turns the errors of the playlists into API errors.
func musicErr(err error) error {
	var ve *music.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, music.ErrNotFound):
		return notFound("playlist not found")
	case errors.Is(err, music.ErrReadOnly):
		return forbidden("This playlist is shared with you read only.")
	case errors.Is(err, music.ErrOwner):
		return forbidden("Only the owner of the playlist can do this.")
	case errors.Is(err, music.ErrConflict):
		return &Error{Status: http.StatusConflict, Msg: "This playlist was changed meanwhile (on another device or by someone else). Reload it to see the changes."}
	case errors.Is(err, music.ErrTooMany):
		return badRequest("Too many playlists on this account.")
	}
	return err
}

// trackView is a song as the interface gets it.
type trackView struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	AlbumID  string  `json:"albumId"`
	ArtistID string  `json:"artistId"`
	Track    int     `json:"track"`
	Disc     int     `json:"disc"`
	Year     int     `json:"year"`
	Genre    string  `json:"genre"`
	Duration float64 `json:"duration"`
	// Path: the file, for the cast and the file manager (the account may read it).
	Path     string `json:"path"`
	Favorite bool   `json:"favorite"`
}

func viewTrack(t music.Track, favs map[string]bool) trackView {
	return trackView{ID: t.ID, Title: t.Title, Artist: t.Artist, Album: t.Album, AlbumID: t.AlbumID(), ArtistID: t.ArtistID(),
		Track: t.Track, Disc: t.Disc, Year: t.Year, Genre: t.Genre, Duration: t.Duration, Path: t.Path, Favorite: favs[t.Path]}
}

func favSet(l *music.Lists, user string) map[string]bool {
	m := map[string]bool{}
	for _, p := range l.Favorites(user) {
		m[p] = true
	}
	return m
}

// playlistView is a playlist; Tracks only in the full view.
type playlistView struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Owner       string  `json:"owner"`
	Mine        bool    `json:"mine"`
	Shared      bool    `json:"shared"`
	CanEdit     bool    `json:"canEdit"`
	Count       int     `json:"count"`
	Duration    float64 `json:"duration"`
	// Hidden: songs of the playlist this account cannot read (or that are
	// gone): they are not listed.
	Hidden  int          `json:"hidden"`
	Cover   string       `json:"cover"`
	Updated time.Time    `json:"updated"`
	Rev     int          `json:"rev"`
	Share   *music.Share `json:"share,omitempty"`
	Tracks  []trackView  `json:"tracks,omitempty"`
}

// readable returns the songs of the paths the account may read, in order.
func readable(x *music.Index, allow func(string) bool, paths []string) (out []music.Track, hidden int) {
	for _, p := range paths {
		t, ok := x.Get(music.TrackID(p))
		if !ok || t.Path != p || !allow(p) {
			hidden++
			continue
		}
		out = append(out, t)
	}
	return out, hidden
}

func viewPlaylist(p music.Playlist, w music.Who, x *music.Index, allow func(string) bool, favs map[string]bool, full bool) playlistView {
	tracks, hidden := readable(x, allow, p.Tracks)
	v := playlistView{ID: p.ID, Name: p.Name, Description: p.Description, Owner: p.Owner, Mine: p.Owns(w), Shared: p.Shared(), CanEdit: p.CanEdit(w),
		Count: len(tracks), Hidden: hidden, Updated: p.Updated, Rev: p.Rev}
	for _, t := range tracks {
		v.Duration += t.Duration
	}
	if len(tracks) > 0 {
		v.Cover = tracks[0].ID
	}
	if p.Owns(w) {
		sh := p.Share
		sh.Users, sh.Groups = nonNil(sh.Users), nonNil(sh.Groups)
		v.Share = &sh
	}
	if full {
		v.Tracks = make([]trackView, 0, len(tracks))
		for _, t := range tracks {
			v.Tracks = append(v.Tracks, viewTrack(t, favs))
		}
	}
	return v
}

// pathsOf turns song ids into paths, each one readable by the account.
func pathsOf(x *music.Index, allow func(string) bool, ids []string) ([]string, error) {
	if len(ids) > music.MaxPlaylistSongs {
		return nil, badRequest("A playlist holds at most 5000 songs.")
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		t, ok := x.Get(id)
		if !ok || !allow(t.Path) {
			return nil, notFound("song not found")
		}
		out = append(out, t.Path)
	}
	return out, nil
}

// musicTrack finds a song the account may read.
func musicTrack(x *music.Index, allow func(string) bool, id string) (music.Track, error) {
	t, ok := x.Get(id)
	if !ok || !allow(t.Path) {
		return music.Track{}, notFound("song not found")
	}
	return t, nil
}

// browserAudio are the song types browsers play as they are (served
// without ffmpeg; the others are converted when ffmpeg is there).
var browserAudio = map[string]string{
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".flac": "audio/flac",
	".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg", ".wav": "audio/wav",
}

func (s *Server) musicRoutes() {
	// The library: albums and artists of the songs this account may read.
	s.user("GET /api/music", func(r *http.Request) (any, error) {
		x, _, _, allow, err := s.musicCtx(r)
		if err != nil {
			return nil, err
		}
		tracks := x.List(allow)
		albums, artists := music.Group(tracks)
		total, updated, running := x.Status()
		var folders []string
		s.store.Read(func(st *store.State) { folders, _ = musicFolders(st) })
		out := map[string]any{
			"albums": albums, "artists": artists, "genres": music.Genres(tracks), "dirs": music.Folders(tracks),
			"count": len(tracks), "scanning": running,
			"folders": nonNil(folders), "tags": mediaplay.Installed(), "speakers": owntoneInstalled() && s.musicAllowed(r),
		}
		if !updated.IsZero() {
			out["updated"] = updated
		}
		if isAdmin(r) {
			out["total"] = total
		}
		return out, nil
	})

	// Songs: of an album, an artist, the favourites, or a search.
	s.user("GET /api/music/tracks", func(r *http.Request) (any, error) {
		x, l, w, allow, err := s.musicCtx(r)
		if err != nil {
			return nil, err
		}
		q := r.URL.Query()
		album, artist, search, fav := q.Get("album"), q.Get("artist"), strings.TrimSpace(q.Get("q")), q.Get("favorites") == "1"
		_, byGenre := q["genre"]
		genre, dir := music.GenreKey(q.Get("genre")), q.Get("dir")
		if len(search) > 200 || len(genre) > 200 || len(dir) > 4096 {
			return nil, badRequest("search too long")
		}
		favs := favSet(l, w.User)
		var tracks []music.Track
		switch {
		case fav:
			tracks, _ = readable(x, allow, l.Favorites(w.User))
		case album != "" || artist != "":
			for _, t := range x.List(allow) {
				if (album != "" && t.AlbumID() == album) || (artist != "" && t.ArtistID() == artist) {
					tracks = append(tracks, t)
				}
			}
			music.SortAlbumOrder(tracks)
		case byGenre || dir != "":
			// A genre ("" = the songs without one) or a folder (its own songs).
			for _, t := range x.List(allow) {
				if (byGenre && music.GenreKey(t.Genre) == genre) || (dir != "" && filepath.Dir(t.Path) == dir) {
					tracks = append(tracks, t)
				}
			}
			music.SortAlbumOrder(tracks)
		default:
			for _, t := range x.List(allow) {
				if search == "" || music.Match(t, search) {
					tracks = append(tracks, t)
				}
			}
			slices.SortStableFunc(tracks, func(a, b music.Track) int {
				return strings.Compare(music.Fold(a.Title), music.Fold(b.Title))
			})
		}
		limit := min(max(qInt(r, "limit", 2000), 1), 5000)
		more := len(tracks) > limit
		if more {
			tracks = tracks[:limit]
		}
		out := make([]trackView, 0, len(tracks))
		for _, t := range tracks {
			out = append(out, viewTrack(t, favs))
		}
		return map[string]any{"tracks": out, "more": more}, nil
	})

	// The cover of a song (its folder picture or its own), for a song the
	// account may read.
	s.record("GET /api/music/cover/{id}", "user")
	s.userRaw("GET /api/music/cover/{id}", func(w http.ResponseWriter, r *http.Request) {
		x, _, _, allow, err := s.musicCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		t, err := musicTrack(x, allow, r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		// The folder picture is a file of its own: the account must be
		// allowed to read it too.
		if src := music.CoverSource(t); src == "" || !allow(src) {
			writeErr(w, notFound("no cover"))
			return
		}
		p, ct, err := music.Cover(r.Context(), t, filepath.Join(s.musicDir(), "covers"))
		if err != nil {
			writeErr(w, notFound("no cover"))
			return
		}
		f, fi, err := openNoFollow(p)
		if err != nil {
			writeErr(w, notFound("no cover"))
			return
		}
		defer f.Close()
		h := w.Header()
		h.Set("Content-Type", ct)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cache-Control", "private, max-age=86400")
		http.ServeContent(w, r, "", fi.ModTime(), f)
	})

	// Plays a song in the browser: the file itself when the browser reads
	// its type, converted on the fly otherwise (with ffmpeg).
	s.record("GET /api/music/play/{id}", "user")
	s.userRaw("GET /api/music/play/{id}", func(w http.ResponseWriter, r *http.Request) {
		x, _, _, allow, err := s.musicCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		t, err := musicTrack(x, allow, r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		// The same checks as the file manager (share permission), on top of
		// the ACL check of the song.
		tg, f, fi, err := s.openRead(r, t.Path)
		if err != nil {
			writeErr(w, err)
			return
		}
		defer f.Close()
		if mediaplay.Installed() {
			if err := mediaplay.ServeFile(w, r, f, tg.abs); err != nil && r.Context().Err() == nil {
				writeErr(w, convertErr(err))
			}
			return
		}
		ct, ok := browserAudio[strings.ToLower(filepath.Ext(tg.abs))]
		if !ok {
			writeErr(w, &Error{Status: http.StatusConflict, Msg: "This type of song needs the media tools: an administrator can install them from the settings of the Music app."})
			return
		}
		h := w.Header()
		h.Set("Content-Type", ct)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
		http.ServeContent(w, r, "", fi.ModTime(), f)
	})

	// Marks a song as a favourite (or not).
	s.user("PUT /api/music/favorites/{id}", func(r *http.Request) (any, error) {
		x, l, w, allow, err := s.musicCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			On bool `json:"on"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		t, err := musicTrack(x, allow, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if err := l.SetFavorite(w.User, t.Path, req.On); err != nil {
			return nil, musicErr(err)
		}
		return map[string]bool{"favorite": req.On}, nil
	})

	s.user("GET /api/music/playlists", func(r *http.Request) (any, error) {
		x, l, w, allow, err := s.musicCtx(r)
		if err != nil {
			return nil, err
		}
		out := []playlistView{}
		for _, p := range l.Playlists(w) {
			out = append(out, viewPlaylist(p, w, x, allow, nil, false))
		}
		return map[string]any{"playlists": out}, nil
	})

	s.user("POST /api/music/playlists", func(r *http.Request) (any, error) {
		x, l, w, allow, err := s.musicCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Name        string   `json:"name"`
			Description string   `json:"description"`
			Tracks      []string `json:"tracks"`
		}
		if err := decode(musicBody(r, 1<<20), &req); err != nil {
			return nil, err
		}
		paths, err := pathsOf(x, allow, req.Tracks)
		if err != nil {
			return nil, err
		}
		p, err := l.Create(w, music.Edit{Name: &req.Name, Description: &req.Description, Tracks: &paths})
		if err != nil {
			return nil, musicErr(err)
		}
		return viewPlaylist(p, w, x, allow, favSet(l, w.User), true), nil
	})

	s.user("GET /api/music/playlists/{id}", func(r *http.Request) (any, error) {
		x, l, w, allow, err := s.musicCtx(r)
		if err != nil {
			return nil, err
		}
		p, err := l.Get(r.PathValue("id"), w)
		if err != nil {
			return nil, musicErr(err)
		}
		return viewPlaylist(p, w, x, allow, favSet(l, w.User), true), nil
	})

	// Changes a playlist: name and description (owner), songs (whoever may
	// edit). The songs sent replace the ones the caller sees; the songs
	// the caller cannot read stay in the playlist.
	s.user("PUT /api/music/playlists/{id}", func(r *http.Request) (any, error) {
		x, l, w, allow, err := s.musicCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Name        *string   `json:"name"`
			Description *string   `json:"description"`
			Tracks      *[]string `json:"tracks"`
			Add         []string  `json:"add"`
			Rev         int       `json:"rev"`
		}
		if err := decode(musicBody(r, 1<<20), &req); err != nil {
			return nil, err
		}
		cur, err := l.Get(r.PathValue("id"), w)
		if err != nil {
			return nil, musicErr(err)
		}
		e := music.Edit{Name: req.Name, Description: req.Description, Rev: req.Rev}
		if req.Tracks != nil || len(req.Add) > 0 {
			var keep []string
			for _, p := range cur.Tracks {
				if t, ok := x.Get(music.TrackID(p)); ok && t.Path == p && allow(p) {
					keep = append(keep, p)
				}
			}
			if req.Tracks != nil {
				if keep, err = pathsOf(x, allow, *req.Tracks); err != nil {
					return nil, err
				}
			}
			add, err := pathsOf(x, allow, req.Add)
			if err != nil {
				return nil, err
			}
			for _, p := range add {
				if !slices.Contains(keep, p) {
					keep = append(keep, p)
				}
			}
			// The songs this account cannot see are kept, after its own.
			for _, p := range cur.Tracks {
				if t, ok := x.Get(music.TrackID(p)); !ok || t.Path != p || !allow(p) {
					keep = append(keep, p)
				}
			}
			e.Tracks = &keep
		}
		p, err := l.Update(cur.ID, w, e)
		if err != nil {
			return nil, musicErr(err)
		}
		return viewPlaylist(p, w, x, allow, favSet(l, w.User), true), nil
	})

	s.user("DELETE /api/music/playlists/{id}", func(r *http.Request) (any, error) {
		_, l, w, _, err := s.musicCtx(r)
		if err != nil {
			return nil, err
		}
		p, err := l.Get(r.PathValue("id"), w)
		if err != nil {
			return nil, musicErr(err)
		}
		if err := l.Delete(p.ID, w); err != nil {
			return nil, musicErr(err)
		}
		s.audit(r, "music", "Playlist "+strconv.Quote(p.Name)+" deleted")
		return nil, nil
	})

	// Shares a playlist with accounts and groups (replaces the list; empty:
	// private).
	s.user("PUT /api/music/playlists/{id}/share", func(r *http.Request) (any, error) {
		x, l, w, allow, err := s.musicCtx(r)
		if err != nil {
			return nil, err
		}
		var req music.Share
		if err := decode(musicBody(r, 64<<10), &req); err != nil {
			return nil, err
		}
		if len(req.Users) > music.MaxShare || len(req.Groups) > music.MaxShare {
			return nil, badRequest("Too many people and groups.")
		}
		if _, err := l.Get(r.PathValue("id"), w); err != nil {
			return nil, musicErr(err)
		}
		users, err := s.usersExist(req.Users)
		if err != nil {
			return nil, err
		}
		known := musicGroups()
		p, err := l.SetShare(r.PathValue("id"), w, music.Share{Users: users, Groups: req.Groups, Edit: req.Edit},
			func(string) bool { return true }, func(g string) bool { return slices.Contains(known, g) })
		if err != nil {
			return nil, musicErr(err)
		}
		who := slices.Clone(p.Share.Users)
		for _, g := range p.Share.Groups {
			who = append(who, "@"+g)
		}
		if len(who) == 0 {
			s.audit(r, "music", "Playlist "+strconv.Quote(p.Name)+" made private")
		} else {
			mode := "listen only"
			if p.Share.Edit {
				mode = "can edit"
			}
			s.audit(r, "music", fmt.Sprintf("Playlist %q shared with %s (%s)", p.Name, strings.Join(who, ", "), mode))
		}
		return viewPlaylist(p, w, x, allow, favSet(l, w.User), true), nil
	})

	// Who a playlist can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/music/people", func(r *http.Request) (any, error) {
		if _, _, _, _, err := s.musicCtx(r); err != nil {
			return nil, err
		}
		me := userOf(r)
		users := []string{}
		s.store.Read(func(st *store.State) {
			for _, u := range st.Users {
				if u.Username != me && !u.Disabled {
					users = append(users, u.Username)
				}
			}
		})
		slices.Sort(users)
		return map[string][]string{"users": users, "groups": nonNil(musicGroups())}, nil
	})

	// Plays songs on the speakers of the OwnTone app (AirPlay, Chromecast,
	// several rooms in sync): they replace its queue. The speakers are
	// chosen in Media → Music & speakers.
	s.user("POST /api/music/speakers", func(r *http.Request) (any, error) {
		x, _, _, allow, err := s.musicCtx(r)
		if err != nil {
			return nil, err
		}
		if !s.musicAllowed(r) {
			return nil, forbidden("Music control is reserved to administrators.")
		}
		var req struct {
			Tracks []string `json:"tracks"`
		}
		if err := decode(musicBody(r, 1<<20), &req); err != nil {
			return nil, err
		}
		if len(req.Tracks) == 0 || len(req.Tracks) > 500 {
			return nil, badRequest("choose 1 to 500 songs")
		}
		if !owntoneInstalled() {
			return nil, notFound("the OwnTone app is not installed")
		}
		paths, err := pathsOf(x, allow, req.Tracks)
		if err != nil {
			return nil, err
		}
		lib, err := readMusic(r.Context())
		if err != nil {
			return nil, &Error{Status: http.StatusBadGateway, Msg: "the music server does not answer (is the OwnTone app running?)"}
		}
		uris := owntoneURIs(lib, paths)
		if len(uris) == 0 {
			return nil, &Error{Status: http.StatusConflict, Msg: "The speakers' music server does not know these songs yet: add their folder to Media → Music & speakers, or wait for its scan."}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		u := owntoneBase + "/api/queue/items/add?clear=true&playback=start&uris=" + url.QueryEscape(strings.Join(uris, ","))
		req2, _ := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
		resp, err := http.DefaultClient.Do(req2)
		if err != nil {
			return nil, &Error{Status: http.StatusBadGateway, Msg: "the music server does not answer (is the OwnTone app running?)"}
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			return nil, &Error{Status: http.StatusBadGateway, Msg: fmt.Sprintf("OwnTone answered %d", resp.StatusCode)}
		}
		return map[string]int{"queued": len(uris), "missing": len(paths) - len(uris)}, nil
	})

	s.admin("POST /api/music/rescan", func(r *http.Request) (any, error) {
		if _, _, _, _, err := s.musicCtx(r); err != nil {
			return nil, err
		}
		var req struct {
			Tools bool `json:"tools"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		s.audit(r, "music", "Music library scan requested")
		return s.runMusicScan(userOf(r), req.Tools && !mediaplay.Installed())
	})

	s.admin("GET /api/music/settings", func(r *http.Request) (any, error) {
		return s.musicSettings(), nil
	})

	// Changes the settings: only the fields sent change.
	s.admin("PUT /api/music/settings", func(r *http.Request) (any, error) {
		var req store.MusicApp
		s.store.Read(func(st *store.State) { req = st.MusicApp; req.Shares = slices.Clone(st.MusicApp.Shares) })
		before := slices.Clone(req.Shares)
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Shares) > 50 {
			return nil, badRequest("too many folders")
		}
		paths := s.sharePaths()
		for _, n := range req.Shares {
			if paths[n] == "" {
				return nil, badRequest("unknown shared folder " + n)
			}
		}
		req.Shares = slices.Compact(req.Shares)
		if err := s.store.Update(func(st *store.State) error { st.MusicApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "music", "Music app turned off")
		} else {
			s.audit(r, "music", "Music app settings saved")
		}
		if !req.Off && !slices.Equal(before, req.Shares) {
			_, _ = s.runMusicScan(userOf(r), false)
		}
		return s.musicSettings(), nil
	})
}

// musicSettings is the administrator's view of the app.
func (s *Server) musicSettings() map[string]any {
	var set store.MusicApp
	var used, all []string
	s.store.Read(func(st *store.State) {
		set = st.MusicApp
		used, _ = musicFolders(st)
		for _, sh := range st.Shares {
			all = append(all, sh.Name)
		}
	})
	slices.Sort(all)
	count, playlists := 0, 0
	if x, l, err := s.musicData(); err == nil {
		count, _, _ = x.Status()
		if b := l.Export(); b != nil {
			playlists = len(b.Playlists)
		}
	}
	return map[string]any{"off": set.Off, "shares": nonNil(set.Shares), "folders": nonNil(used), "available": nonNil(all),
		"count": count, "playlists": playlists, "tags": mediaplay.Installed(), "toolsInstallable": photoToolsInstallable()}
}

// owntoneURIs maps song paths to the OwnTone library (same paths: the
// shares are mounted at their own path in its container).
func owntoneURIs(lib *musicLib, paths []string) []string {
	ids := make(map[string]string, len(lib.tracks))
	for _, t := range lib.tracks {
		ids[t.Path] = string(t.ID)
	}
	var out []string
	for _, p := range paths {
		if id, ok := ids[p]; ok {
			if _, err := strconv.ParseUint(id, 10, 64); err == nil {
				out = append(out, "library:track:"+id)
			}
		}
	}
	return out
}

// openNoFollow opens a cover file without following a final link.
func openNoFollow(p string) (*os.File, os.FileInfo, error) { return sys.OpenRegularNoFollow(p) }

// musicBody limits the body of a request (the playlists are small).
func musicBody(r *http.Request, n int64) *http.Request {
	r.Body = http.MaxBytesReader(nil, r.Body, n)
	return r
}
