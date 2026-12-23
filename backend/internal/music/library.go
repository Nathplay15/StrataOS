// Package music is the family music library of the Music app: an index of
// the songs of the music folders (their tags read by a sandboxed ffprobe,
// else guessed from the file and folder names), album covers, and the
// playlists and favourites of each account.
//
// The index holds every song of the music folders; who may read a song is
// decided by the API at every request (share permissions and ACLs of the
// file), never by the index.
package music

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"strataos/internal/sys"
)

// audioExt are the song files the index takes.
var audioExt = map[string]bool{
	".mp3": true, ".m4a": true, ".aac": true, ".flac": true, ".ogg": true, ".oga": true, ".opus": true,
	".wav": true, ".wma": true, ".aif": true, ".aiff": true, ".alac": true, ".ape": true, ".wv": true, ".mka": true,
}

// IsAudio tells whether a file name is a song the index takes.
func IsAudio(name string) bool { return audioExt[strings.ToLower(filepath.Ext(name))] }

// Track is one song.
type Track struct {
	ID          string  `json:"id"`
	Path        string  `json:"path"`
	Mtime       int64   `json:"mtime"`
	Size        int64   `json:"size"`
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	Album       string  `json:"album"`
	AlbumArtist string  `json:"albumArtist,omitempty"`
	Genre       string  `json:"genre,omitempty"`
	Track       int     `json:"track,omitempty"`
	Disc        int     `json:"disc,omitempty"`
	Year        int     `json:"year,omitempty"`
	Duration    float64 `json:"duration"`
	// Pic: the file holds a cover picture.
	Pic bool `json:"pic,omitempty"`
	// Tagged: read by ffprobe (otherwise guessed from the names, read
	// again once ffprobe is there).
	Tagged bool `json:"tagged,omitempty"`
	// ProbeFailed: ffprobe could not read this version of the file.
	ProbeFailed bool `json:"probeFailed,omitempty"`
}

// AlbumID groups the songs of one album: same album artist (or artist) and
// album name; songs without an album name are grouped by folder.
func (t Track) AlbumID() string {
	if t.Album == "" {
		return hashID("dir\x00" + filepath.Dir(t.Path))
	}
	return hashID("album\x00" + fold(t.AlbumArtistOr()) + "\x00" + fold(t.Album))
}

// ArtistID groups the songs of one artist (the album artist).
func (t Track) ArtistID() string { return hashID("artist\x00" + fold(t.AlbumArtistOr())) }

// AlbumArtistOr is the album artist, else the artist.
func (t Track) AlbumArtistOr() string {
	if t.AlbumArtist != "" {
		return t.AlbumArtist
	}
	return t.Artist
}

// TrackID is the stable id of the song at path (playlists keep paths; the
// interface uses ids).
func TrackID(path string) string { return hashID("track\x00" + path) }

func hashID(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:8])
}

func fold(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// clean makes a tag value safe and short: valid UTF-8, no control
// characters, at most 300 characters.
func clean(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 300 {
		s = string([]rune(s)[:300])
	}
	return s
}

var leadNum = regexp.MustCompile(`^(\d{1,3})\s*[-._)]?\s+(.+)$`)

// numberOf reads "3", "3/12", "03" (0 if none).
func numberOf(s string) int {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 || n > 9999 {
		return 0
	}
	return n
}

var yearRe = regexp.MustCompile(`\b(1[0-9]{3}|20[0-9]{2})\b`)

// Guess fills the tags of a song from its names, for files without tags:
// "<Artist>/<Album>/01 - Title.mp3", "Artist - Title.mp3".
func Guess(t *Track, root string) {
	base := strings.TrimSuffix(filepath.Base(t.Path), filepath.Ext(t.Path))
	base = strings.ReplaceAll(base, "_", " ")
	if m := leadNum.FindStringSubmatch(base); m != nil && t.Track == 0 {
		t.Track, base = numberOf(m[1]), m[2]
	}
	if t.Title == "" {
		if a, b, ok := strings.Cut(base, " - "); ok && t.Artist == "" && strings.TrimSpace(a) != "" && strings.TrimSpace(b) != "" {
			t.Artist, t.Title = clean(a), clean(b)
		} else {
			t.Title = clean(base)
		}
	}
	rel, err := filepath.Rel(root, filepath.Dir(t.Path))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if t.Album == "" {
		t.Album = clean(parts[len(parts)-1])
	}
	if t.Artist == "" && len(parts) >= 2 {
		t.Artist = clean(parts[len(parts)-2])
	}
}

// ApplyProbe fills the tags of a song from the JSON of
// ffprobe -show_format -show_streams.
func ApplyProbe(t *Track, data []byte) error {
	var raw struct {
		Format struct {
			Duration string            `json:"duration"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
		Streams []struct {
			CodecType   string            `json:"codec_type"`
			Duration    string            `json:"duration"`
			Tags        map[string]string `json:"tags"`
			Disposition map[string]int    `json:"disposition"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("unreadable song information: %w", err)
	}
	tags := map[string]string{}
	audio := false
	for _, s := range raw.Streams {
		switch {
		case s.CodecType == "audio":
			if !audio {
				// Ogg and Opus keep their tags on the stream.
				for k, v := range s.Tags {
					tags[strings.ToLower(k)] = v
				}
				if t.Duration == 0 {
					t.Duration, _ = strconv.ParseFloat(s.Duration, 64)
				}
			}
			audio = true
		case s.CodecType == "video" && s.Disposition["attached_pic"] == 1:
			t.Pic = true
		}
	}
	if !audio {
		return fmt.Errorf("no sound in this file")
	}
	for k, v := range raw.Format.Tags {
		tags[strings.ToLower(k)] = v
	}
	if d, err := strconv.ParseFloat(raw.Format.Duration, 64); err == nil && d > 0 {
		t.Duration = d
	}
	if t.Duration < 0 || t.Duration != t.Duration || t.Duration > 1e7 {
		t.Duration = 0
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if v := clean(tags[k]); v != "" {
				return v
			}
		}
		return ""
	}
	t.Title = get("title")
	t.Artist = get("artist", "performer")
	t.Album = get("album")
	t.AlbumArtist = get("album_artist", "albumartist", "album artist")
	t.Genre = get("genre")
	t.Track = numberOf(get("track", "tracknumber"))
	t.Disc = numberOf(get("disc", "discnumber"))
	if m := yearRe.FindString(get("date", "year", "originaldate")); m != "" {
		t.Year, _ = strconv.Atoi(m)
	}
	return nil
}

// probeArgs: ffprobe reads the open file on its standard input only (the
// protocol whitelist keeps a crafted file from opening anything else).
var probeArgs = []string{"-n19", "ionice", "-c3", "ffprobe", "-v", "error", "-print_format", "json", "-show_format", "-show_streams", "-protocol_whitelist", "fd,pipe", "-i", "fd:"}

// For the tests.
var (
	canProbe = func() bool { return sys.Has("ffprobe") }
	probe    = func(ctx context.Context, path string) ([]byte, error) {
		f, _, err := sys.OpenRegularNoFollow(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		out, err := sys.RunOpts(ctx, sys.Opts{Sandbox: true, Input: f, Timeout: 30 * time.Second}, "nice", probeArgs...)
		return []byte(out), err
	}
)

// DisableTools turns off ffprobe and ffmpeg (tests of other packages:
// tags are then guessed from the names, covers come from folder pictures).
func DisableTools() {
	canProbe = func() bool { return false }
	canConvert = func() bool { return false }
}

// Index is the list of songs of the music folders.
type Index struct {
	mu      sync.RWMutex
	dir     string
	tracks  []Track
	byID    map[string]int
	updated time.Time
	running bool
	roots   []string
}

// NewIndex makes an index kept in dir (index.json), loading what was saved.
func NewIndex(dir string) *Index {
	x := &Index{dir: dir, byID: map[string]int{}}
	b, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		return x
	}
	var saved struct {
		Updated time.Time `json:"updated"`
		Roots   []string  `json:"roots"`
		Tracks  []Track   `json:"tracks"`
	}
	if json.Unmarshal(b, &saved) == nil {
		x.tracks, x.updated, x.roots = saved.Tracks, saved.Updated, saved.Roots
		x.reindex()
	}
	return x
}

func (x *Index) reindex() {
	x.byID = make(map[string]int, len(x.tracks))
	for i, t := range x.tracks {
		x.byID[t.ID] = i
	}
}

// Get returns a song by id.
func (x *Index) Get(id string) (Track, bool) {
	x.mu.RLock()
	defer x.mu.RUnlock()
	i, ok := x.byID[id]
	if !ok {
		return Track{}, false
	}
	return x.tracks[i], true
}

// List returns the songs accepted by allow (all of them for nil), in the
// order of the folders.
func (x *Index) List(allow func(string) bool) []Track {
	x.mu.RLock()
	defer x.mu.RUnlock()
	out := make([]Track, 0, len(x.tracks))
	for _, t := range x.tracks {
		if allow == nil || allow(t.Path) {
			out = append(out, t)
		}
	}
	return out
}

// Status says how the index is doing.
func (x *Index) Status() (count int, updated time.Time, running bool) {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return len(x.tracks), x.updated, x.running
}

// Running tells whether a scan is going on.
func (x *Index) Running() bool {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.running
}

func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "@eaDir" || name == "#recycle" || name == "#snapshot" || name == "lost+found"
}

// MaxTracks bounds the index (a library larger than this is cut).
const MaxTracks = 200000

// Scan walks the music folders and updates the index: tags are read only
// for new or changed files (and the ones guessed before ffprobe was
// installed). It runs at the lowest CPU and I/O priority and saves the
// index when something changed. It returns the number of songs.
func (x *Index) Scan(ctx context.Context, roots []string, logf func(string, ...any)) (n int, err error) {
	sys.InBackground(func() { n, err = x.scan(ctx, roots, logf) })
	return n, err
}

func (x *Index) scan(ctx context.Context, roots []string, logf func(string, ...any)) (int, error) {
	x.mu.Lock()
	if x.running {
		x.mu.Unlock()
		return 0, fmt.Errorf("the music library is already being scanned")
	}
	x.running = true
	old := make(map[string]Track, len(x.tracks))
	for _, t := range x.tracks {
		old[t.Path] = t
	}
	sameRoots := slices.Equal(x.roots, roots)
	x.mu.Unlock()
	defer func() {
		x.mu.Lock()
		x.running = false
		x.mu.Unlock()
	}()
	probing := canProbe()
	var tracks []Track
	added, changed := 0, !sameRoots
	seen := map[string]bool{}
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != root && skipDir(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || !IsAudio(p) || seen[p] || len(tracks) >= MaxTracks {
				return nil
			}
			seen[p] = true
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			t := Track{ID: TrackID(p), Path: p, Mtime: fi.ModTime().Unix(), Size: fi.Size()}
			if o, ok := old[p]; ok && o.Mtime == t.Mtime && o.Size == t.Size && (o.Tagged || o.ProbeFailed || !probing) {
				tracks = append(tracks, o)
				return nil
			}
			if probing {
				if out, err := probe(ctx, p); err == nil && ApplyProbe(&t, out) == nil {
					t.Tagged = true
				} else {
					t.ProbeFailed = ctx.Err() == nil
				}
			}
			Guess(&t, root)
			tracks = append(tracks, t)
			added++
			changed = true
			if added%500 == 0 {
				logf("%d songs read…", added)
			}
			return nil
		})
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	changed = changed || len(tracks) != len(old)
	x.mu.Lock()
	x.tracks, x.updated, x.roots = tracks, time.Now(), slices.Clone(roots)
	x.reindex()
	var saved []byte
	if changed {
		saved, _ = json.Marshal(map[string]any{"updated": x.updated, "roots": x.roots, "tracks": x.tracks})
	}
	x.mu.Unlock()
	if changed {
		if err := os.MkdirAll(x.dir, 0o700); err == nil {
			_ = sys.WriteFileAtomic(filepath.Join(x.dir, "index.json"), saved, 0o600)
		}
	}
	logf("%d songs, %d new or changed", len(tracks), added)
	return len(tracks), nil
}
