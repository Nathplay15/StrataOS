package api

// The music of the TV menu: the library of the OwnTone app (artists, albums,
// playlists), limited to the songs the account reading it may read (the TV
// account for the kiosk). The TV plays the files itself, through
// /api/files/play, with the same access check; OwnTone only lends its
// library and its covers.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/media"
)

// owntoneBase is the OwnTone JSON API (a variable so tests use a fake one),
// and owntoneInstalled tells whether the app is installed.
var (
	owntoneBase      = "http://" + media.OwnToneAddr
	owntoneInstalled = func() bool { return owntoneStack() != "" }
)

// flexID is an OwnTone id: a number for tracks and playlists, a string for
// albums and artists (persistent ids), kept as a string.
type flexID string

func (f *flexID) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexID(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = flexID(n.String())
	return nil
}

// otTrack is a track as OwnTone's JSON API gives it.
type otTrack struct {
	ID          flexID `json:"id"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	AlbumID     flexID `json:"album_id"`
	AlbumArtist string `json:"album_artist"`
	ArtistID    flexID `json:"album_artist_id"`
	Track       int    `json:"track_number"`
	Disc        int    `json:"disc_number"`
	LengthMS    int64  `json:"length_ms"`
	Year        int    `json:"year"`
	Path        string `json:"path"`
	DataKind    string `json:"data_kind"`
	MediaKind   string `json:"media_kind"`
}

// tvTrack is a song of the TV menu.
type tvTrack struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	AlbumID  string  `json:"albumId"`
	Track    int     `json:"track"`
	Disc     int     `json:"disc"`
	Duration float64 `json:"duration"`
	Path     string  `json:"path"`
}

type tvAlbum struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Artist string `json:"artist"`
	Year   int    `json:"year,omitempty"`
	Tracks int    `json:"tracks"`
	Cover  string `json:"cover"` // a track id: /api/tv/music/cover/<id>
}

type tvArtist struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Albums int    `json:"albums"`
	Cover  string `json:"cover"`
}

type tvPlaylist struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Tracks int    `json:"tracks"`
	Cover  string `json:"cover"`
}

// musicLib is OwnTone's library, read at most every two minutes.
type musicLib struct {
	tracks    []otTrack
	playlists []otPlaylist
}

type otPlaylist struct {
	ID     flexID
	Name   string
	Tracks []flexID
}

var musicCache struct {
	sync.Mutex
	lib  *musicLib
	read time.Time
}

func owntoneGet(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, owntoneBase+path, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("OwnTone answered %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out)
}

// readMusic reads the songs (files only) and the playlists of OwnTone.
func readMusic(ctx context.Context) (*musicLib, error) {
	musicCache.Lock()
	defer musicCache.Unlock()
	if musicCache.lib != nil && time.Since(musicCache.read) < 2*time.Minute {
		return musicCache.lib, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	lib := &musicLib{}
	const page = 1000
	for off := 0; off < 100000; off += page {
		var res struct {
			Tracks struct {
				Items []otTrack `json:"items"`
				Total int       `json:"total"`
			} `json:"tracks"`
		}
		q := "/api/search?type=tracks&expression=" + strings.ReplaceAll("media_kind is music", " ", "+") + "&limit=" + strconv.Itoa(page) + "&offset=" + strconv.Itoa(off)
		if err := owntoneGet(ctx, q, &res); err != nil {
			return nil, err
		}
		for _, t := range res.Tracks.Items {
			if t.DataKind == "" || t.DataKind == "file" {
				lib.tracks = append(lib.tracks, t)
			}
		}
		if len(res.Tracks.Items) < page || off+page >= res.Tracks.Total {
			break
		}
	}
	var pls struct {
		Items []struct {
			ID   flexID `json:"id"`
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"items"`
	}
	if err := owntoneGet(ctx, "/api/library/playlists", &pls); err == nil {
		for i, p := range pls.Items {
			if i >= 100 || p.Type == "folder" {
				continue
			}
			var tr struct {
				Items []otTrack `json:"items"`
			}
			if owntoneGet(ctx, "/api/library/playlists/"+string(p.ID)+"/tracks", &tr) != nil {
				continue
			}
			pl := otPlaylist{ID: p.ID, Name: p.Name}
			for _, t := range tr.Items {
				pl.Tracks = append(pl.Tracks, t.ID)
			}
			lib.playlists = append(lib.playlists, pl)
		}
	}
	musicCache.lib, musicCache.read = lib, time.Now()
	return lib, nil
}

func toTV(t otTrack) tvTrack {
	artist := t.Artist
	if artist == "" {
		artist = t.AlbumArtist
	}
	return tvTrack{ID: string(t.ID), Title: t.Title, Artist: artist, Album: t.Album, AlbumID: string(t.AlbumID),
		Track: t.Track, Disc: t.Disc, Duration: float64(t.LengthMS) / 1000, Path: t.Path}
}

// readableTracks are the songs of the library this account may read.
func (s *Server) readableTracks(r *http.Request, lib *musicLib) []otTrack {
	roots := s.readableRoots(r)
	var out []otTrack
	for _, t := range lib.tracks {
		p := filepath.Clean(t.Path)
		if t.Path != "" && p == t.Path && under(roots, p) {
			out = append(out, t)
		}
	}
	return out
}

// musicView groups the readable songs into albums, artists and playlists.
func musicView(tracks []otTrack, lib *musicLib) ([]tvAlbum, []tvArtist, []tvPlaylist) {
	albums := map[string]*tvAlbum{}
	artistAlbums := map[string]map[string]bool{}
	artists := map[string]*tvArtist{}
	byID := map[string]otTrack{}
	for _, t := range tracks {
		byID[string(t.ID)] = t
		aid := string(t.AlbumID)
		a := albums[aid]
		if a == nil {
			artist := t.AlbumArtist
			if artist == "" {
				artist = t.Artist
			}
			a = &tvAlbum{ID: aid, Name: t.Album, Artist: artist, Year: t.Year, Cover: string(t.ID)}
			albums[aid] = a
		}
		a.Tracks++
		rid := string(t.ArtistID)
		if rid == "" {
			continue
		}
		ar := artists[rid]
		if ar == nil {
			name := t.AlbumArtist
			if name == "" {
				name = t.Artist
			}
			ar = &tvArtist{ID: rid, Name: name, Cover: string(t.ID)}
			artists[rid] = ar
			artistAlbums[rid] = map[string]bool{}
		}
		artistAlbums[rid][aid] = true
	}
	al := make([]tvAlbum, 0, len(albums))
	for _, a := range albums {
		al = append(al, *a)
	}
	slices.SortFunc(al, func(a, b tvAlbum) int {
		if c := strings.Compare(strings.ToLower(a.Artist), strings.ToLower(b.Artist)); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	ar := make([]tvArtist, 0, len(artists))
	for id, a := range artists {
		a.Albums = len(artistAlbums[id])
		ar = append(ar, *a)
	}
	slices.SortFunc(ar, func(a, b tvArtist) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	pl := []tvPlaylist{}
	for _, p := range lib.playlists {
		v := tvPlaylist{ID: string(p.ID), Name: p.Name}
		for _, id := range p.Tracks {
			if _, ok := byID[string(id)]; ok {
				if v.Tracks == 0 {
					v.Cover = string(id)
				}
				v.Tracks++
			}
		}
		// A playlist of songs this account cannot read is not shown.
		if v.Tracks > 0 {
			pl = append(pl, v)
		}
	}
	return al, ar, pl
}

// tracksOf lists the readable songs of an album, an artist or a playlist,
// in playing order.
func tracksOf(tracks []otTrack, lib *musicLib, album, artist, playlist string) []tvTrack {
	out := []tvTrack{}
	if playlist != "" {
		byID := map[string]otTrack{}
		for _, t := range tracks {
			byID[string(t.ID)] = t
		}
		for _, p := range lib.playlists {
			if string(p.ID) != playlist {
				continue
			}
			for _, id := range p.Tracks {
				if t, ok := byID[string(id)]; ok {
					out = append(out, toTV(t))
				}
			}
		}
		return out
	}
	for _, t := range tracks {
		if (album != "" && string(t.AlbumID) == album) || (artist != "" && string(t.ArtistID) == artist) {
			out = append(out, toTV(t))
		}
	}
	slices.SortStableFunc(out, func(a, b tvTrack) int {
		if a.Album != b.Album {
			return strings.Compare(a.Album, b.Album)
		}
		if a.Disc != b.Disc {
			return a.Disc - b.Disc
		}
		return a.Track - b.Track
	})
	return out
}

func (s *Server) tvMediaRoutes() {
	s.user("GET /api/tv/music", func(r *http.Request) (any, error) {
		out := map[string]any{"installed": owntoneInstalled(), "reachable": false, "albums": []tvAlbum{}, "artists": []tvArtist{}, "playlists": []tvPlaylist{}}
		if out["installed"] != true {
			return out, nil
		}
		lib, err := readMusic(r.Context())
		if err != nil {
			return out, nil
		}
		al, ar, pl := musicView(s.readableTracks(r, lib), lib)
		out["reachable"], out["albums"], out["artists"], out["playlists"] = true, al, ar, pl
		return out, nil
	})
	s.user("GET /api/tv/music/tracks", func(r *http.Request) (any, error) {
		q := r.URL.Query()
		album, artist, playlist := q.Get("album"), q.Get("artist"), q.Get("playlist")
		if album == "" && artist == "" && playlist == "" {
			return nil, badRequest("choose an album, an artist or a playlist")
		}
		if !owntoneInstalled() {
			return nil, notFound("the OwnTone app is not installed")
		}
		lib, err := readMusic(r.Context())
		if err != nil {
			return nil, &Error{Status: http.StatusBadGateway, Msg: "the music server does not answer (is the OwnTone app running?)"}
		}
		return map[string]any{"tracks": tracksOf(s.readableTracks(r, lib), lib, album, artist, playlist)}, nil
	})
	// The cover of a song (OwnTone reads it from the file or the folder).
	s.userRaw("GET /api/tv/music/cover/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, err := strconv.ParseUint(id, 10, 64); err != nil || !owntoneInstalled() {
			writeErr(w, notFound("cover not found"))
			return
		}
		lib, err := readMusic(r.Context())
		if err != nil {
			writeErr(w, notFound("cover not found"))
			return
		}
		ok := false
		for _, t := range s.readableTracks(r, lib) {
			if string(t.ID) == id {
				ok = true
				break
			}
		}
		if !ok {
			writeErr(w, notFound("cover not found"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, owntoneBase+"/artwork/item/"+id+"?maxwidth=600&maxheight=600", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			writeErr(w, notFound("cover not found"))
			return
		}
		defer resp.Body.Close()
		ct := resp.Header.Get("Content-Type")
		if resp.StatusCode != http.StatusOK || (ct != "image/jpeg" && ct != "image/png") {
			writeErr(w, notFound("cover not found"))
			return
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		_, _ = io.Copy(w, io.LimitReader(resp.Body, 16<<20))
	})
}
