// Package takeout imports the photos and videos of a Google Takeout archive
// (Google Photos): once the archive parts are extracted into a staging
// folder (with the confined extraction of package archive), Organize moves
// every photo and video into <dest>/<year>/<month>, dated from the JSON
// sidecar Google writes next to it (photoTakenTime), skips the duplicates
// (the same picture is in "Photos from 2021" and in each album) and never
// replaces a file already there. Everything happens inside an os.Root: no
// path or link of the archive can lead out of it.
//
// Since 0.21 nothing Google knew is lost and a stopped import goes on: the
// albums (folders with an album metadata JSON) and the favourites are kept
// in State for the caller to create them in Photos, the description, the
// position and the people of a photo go to an XMP sidecar ("IMG.jpg.xmp",
// read by Photos and by digiKam, darktable, Immich…), the photos in Google's
// bin are left out, and a photo already anywhere in the destination (same
// content, another name) is not imported twice. State is saved in the
// staging folder; each archive part is extracted into its own sub-folder.
package takeout

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// mediaExt: the photo and video types Google Photos stores.
var mediaExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".heic": true, ".heif": true, ".avif": true,
	".bmp": true, ".tif": true, ".tiff": true, ".dng": true, ".cr2": true, ".cr3": true, ".nef": true, ".arw": true, ".orf": true, ".rw2": true, ".raf": true,
	".mp4": true, ".m4v": true, ".mov": true, ".3gp": true, ".avi": true, ".mkv": true, ".webm": true, ".mpg": true, ".mpeg": true, ".mts": true, ".m2ts": true,
}

// IsMedia reports whether a file name is a photo or a video.
func IsMedia(name string) bool { return mediaExt[strings.ToLower(path.Ext(name))] }

// Sidecar is what the import reads from a Google Photos JSON file.
type Sidecar struct {
	Title       string
	Taken       time.Time
	Description string
	// Lat, Lon: the position Google shows (geoData), set by the camera or
	// by hand; 0, 0 when there is none.
	Lat, Lon  float64
	People    []string
	Favorite  bool
	Trashed   bool // in Google's bin when the archive was made
	HasPlace  bool
	hasCustom bool // a description, a place or people: worth an XMP sidecar
}

// ParseSidecar reads a Takeout JSON sidecar: its "title" (the original file
// name), the date the picture was taken (photoTakenTime, else
// creationTime), Unix seconds given as a string, and what Google adds: the
// description, the position, the people, favourite and bin.
func ParseSidecar(data []byte) (Sidecar, bool) {
	var v struct {
		Title          string `json:"title"`
		Description    string `json:"description"`
		PhotoTakenTime struct {
			Timestamp json.RawMessage `json:"timestamp"`
		} `json:"photoTakenTime"`
		CreationTime struct {
			Timestamp json.RawMessage `json:"timestamp"`
		} `json:"creationTime"`
		GeoData struct {
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
		} `json:"geoData"`
		People []struct {
			Name string `json:"name"`
		} `json:"people"`
		Favorited bool `json:"favorited"`
		Trashed   bool `json:"trashed"`
	}
	if json.Unmarshal(data, &v) != nil {
		return Sidecar{}, false
	}
	sc := Sidecar{Title: v.Title, Description: cleanText(v.Description, 2000), Favorite: v.Favorited, Trashed: v.Trashed}
	if la, lo := v.GeoData.Latitude, v.GeoData.Longitude; (la != 0 || lo != 0) && la >= -90 && la <= 90 && lo >= -180 && lo <= 180 {
		sc.Lat, sc.Lon, sc.HasPlace = la, lo, true
	}
	for _, p := range v.People {
		if n := cleanText(p.Name, 100); n != "" && len(sc.People) < 100 {
			sc.People = append(sc.People, n)
		}
	}
	sc.hasCustom = sc.Description != "" || sc.HasPlace || len(sc.People) > 0
	for _, raw := range []json.RawMessage{v.PhotoTakenTime.Timestamp, v.CreationTime.Timestamp} {
		if sec, ok := unixOf(raw); ok {
			sc.Taken = time.Unix(sec, 0).UTC()
			return sc, true
		}
	}
	return sc, false
}

// cleanText trims a text of the archive and drops control characters
// (new lines are kept).
func cleanText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// AlbumMeta reads the JSON Google writes in an album folder ("metadata.json",
// translated in some languages): a title and no picture date. The folders
// of the years ("Photos from 2019") are not albums.
func AlbumMeta(data []byte) (title, description string, ok bool) {
	var v struct {
		Title          string          `json:"title"`
		Description    string          `json:"description"`
		PhotoTakenTime json.RawMessage `json:"photoTakenTime"`
	}
	if json.Unmarshal(data, &v) != nil || len(v.PhotoTakenTime) > 0 {
		return "", "", false
	}
	title = cleanText(strings.ReplaceAll(v.Title, "\n", " "), 80)
	if title == "" || yearFolder.MatchString(title) {
		return "", "", false
	}
	return title, cleanText(v.Description, 2000), true
}

// yearFolder: the folders of all the photos of a year, in the languages of
// Google Takeout ("Photos from 2019", "Photos de 2019", "Fotos von 2019"…).
var yearFolder = regexp.MustCompile(`(?i)^((photos from|photos de|photos de l'année|fotos von|fotos aus|fotos aus dem jahr|fotos de|fotos del|fotos do ano|fotos do ano de|foto del|foto dal|foto dell'anno|foto's uit|foto’s uit|fotos uit|fotos van)\s+(19|20)\d\d|(19|20)\d\d\s*年(的)?照片|(19|20)\d\d)$`)

// unixOf reads a timestamp written "1600000000" or 1600000000; a date before
// 1900 or in the future is refused.
func unixOf(raw json.RawMessage) (int64, bool) {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	sec, err := strconv.ParseInt(s, 10, 64)
	if err != nil || sec <= -2208988800 || sec > time.Now().Add(48*time.Hour).Unix() || sec == 0 {
		return 0, false
	}
	return sec, true
}

var (
	// "IMG_1234(1).jpg": a second picture of the same name in the album.
	dupRe = regexp.MustCompile(`^(.*)\((\d+)\)(\.[^.]+)$`)
	// "IMG_1234-edited.jpg" (and its translations): the edited copy uses
	// the original's sidecar.
	editedRe = regexp.MustCompile(`(?i)-(edited|bearbeitet|modifié|modificato|editado|bewerkt|編輯|编辑)(\.[^.]+)$`)
)

// dirSidecars are the sidecars of one folder, by file name and by title.
type dirSidecars struct {
	byName  map[string]Sidecar
	byTitle map[string]Sidecar
}

// find returns the sidecar of a media file of the folder.
func (d dirSidecars) find(name string) (Sidecar, bool) {
	try := func(n string) (Sidecar, bool) {
		for _, c := range []string{n + ".json", n + ".supplemental-metadata.json"} {
			if s, ok := d.byName[c]; ok {
				return s, true
			}
		}
		// The sidecar name is cut at 51 characters by Google:
		// "a-long-name.jpg.supplemental-metad.json", "a-very-long-na.json".
		for jn, s := range d.byName {
			stem := strings.TrimSuffix(jn, ".json")
			if strings.HasPrefix(stem, n+".") && strings.HasPrefix(".supplemental-metadata", stem[len(n):]) {
				return s, true
			}
			if len(n)+5 > 51 && len(stem) >= 20 && strings.HasPrefix(n, stem) {
				return s, true
			}
		}
		if s, ok := d.byTitle[n]; ok {
			return s, true
		}
		return Sidecar{}, false
	}
	if s, ok := try(name); ok {
		return s, true
	}
	// "IMG(1).jpg" → "IMG.jpg(1).json" or the sidecar of "IMG.jpg".
	if m := dupRe.FindStringSubmatch(name); m != nil {
		orig := m[1] + m[3]
		for _, c := range []string{orig + "(" + m[2] + ").json", orig + ".supplemental-metadata(" + m[2] + ").json"} {
			if s, ok := d.byName[c]; ok {
				return s, true
			}
		}
		if s, ok := try(orig); ok {
			return s, true
		}
	}
	if m := editedRe.FindStringSubmatchIndex(name); m != nil {
		return try(name[:m[0]] + name[m[4]:m[5]])
	}
	return Sidecar{}, false
}

// Report counts what an import did.
type Report struct {
	Imported   int   `json:"imported"`
	Dated      int   `json:"dated"`      // dated from their sidecar
	Undated    int   `json:"undated"`    // no sidecar date: the file's own date
	Duplicates int   `json:"duplicates"` // same content already imported or in place
	Renamed    int   `json:"renamed"`    // another file of the same name was there
	Other      int   `json:"other"`      // not a photo or video (HTML, JSON…)
	Trashed    int   `json:"trashed"`    // in Google's bin: left out
	Described  int   `json:"described"`  // description, place or people kept in an XMP sidecar
	Bytes      int64 `json:"bytes"`
}

// State is what an import keeps between its runs (saved by the caller in
// the staging folder): the archive parts already extracted, and the albums
// and favourites found so far, as paths relative to the os.Root.
type State struct {
	Parts     map[string]bool   `json:"parts,omitempty"`
	Albums    map[string]*Album `json:"albums,omitempty"` // by folder of the archive
	Favorites []string          `json:"favorites,omitempty"`
	Report    Report            `json:"report"` // summed over the runs
}

// Album is a Google Photos album of the archive.
type Album struct {
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Items       []string `json:"items"`
}

func (st *State) init() {
	if st.Parts == nil {
		st.Parts = map[string]bool{}
	}
	if st.Albums == nil {
		st.Albums = map[string]*Album{}
	}
}

// Options of Organize.
type Options struct {
	// Created is called for each folder or file made in dest (owner).
	Created func(rel string, dir bool)
	// Progress receives the number of files looked at so far, of total.
	Progress func(done, total int)
	// Parts: staging holds one sub-folder per archive part; the folders of
	// the archive are the same across parts (a photo of part 1, its sidecar
	// in part 2).
	Parts bool
	// Save is called now and then and at the end, to keep State.
	Save func()
}

const maxSidecar = 1 << 20

// Organize moves the photos and videos found under staging into
// dest/<year>/<month> inside rt. staging is left with what was not moved.
// st (not nil) receives the albums and favourites; its Report is added to.
func Organize(ctx context.Context, rt *os.Root, staging, dest string, st *State, o Options) (Report, error) {
	var rep Report
	st.init()
	defer func() {
		st.Report.add(rep)
		if o.Save != nil {
			o.Save()
		}
	}()
	// logical: the folder in the archive, without the staging folder and
	// the part sub-folder.
	logical := func(dir string) string {
		r := strings.TrimPrefix(strings.TrimPrefix(dir, staging), "/")
		if o.Parts {
			if _, rest, ok := strings.Cut(r, "/"); ok {
				return rest
			}
			return ""
		}
		return r
	}
	type file struct{ dir, name, key string }
	var media []file
	sidecars := map[string]dirSidecars{}
	albums := map[string][2]string{} // logical folder → title, description
	err := fs.WalkDir(rt.FS(), staging, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p == path.Join(staging, stateFile) || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		dir, name := path.Dir(p), d.Name()
		key := logical(dir)
		switch {
		case IsMedia(name):
			media = append(media, file{dir, name, key})
		case strings.EqualFold(path.Ext(name), ".json"):
			ds, ok := sidecars[key]
			if !ok {
				ds = dirSidecars{byName: map[string]Sidecar{}, byTitle: map[string]Sidecar{}}
				sidecars[key] = ds
			}
			if info, err := d.Info(); err != nil || info.Size() > maxSidecar {
				return nil
			}
			if b, err := rt.ReadFile(p); err == nil {
				if sc, ok := ParseSidecar(b); ok {
					ds.byName[name] = sc
					if sc.Title != "" {
						if _, seen := ds.byTitle[sc.Title]; !seen {
							ds.byTitle[sc.Title] = sc
						}
					}
				} else if t, desc, ok := AlbumMeta(b); ok && key != "" {
					albums[key] = [2]string{t, desc}
				}
			}
		default:
			rep.Other++
		}
		return nil
	})
	if err != nil {
		return rep, err
	}
	sort.Slice(media, func(i, j int) bool {
		if media[i].key != media[j].key {
			return media[i].key < media[j].key
		}
		if media[i].name != media[j].name {
			return media[i].name < media[j].name
		}
		return media[i].dir < media[j].dir
	})
	have, err := existing(ctx, rt, dest, staging)
	if err != nil {
		return rep, err
	}
	seen := map[string]string{} // content hash → where it is
	made := map[string]bool{}
	mkdir := func(rel string) error {
		for _, p := range []string{path.Dir(rel), rel} {
			if made[p] {
				continue
			}
			if err := rt.Mkdir(p, 0o775); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
			if fi, err := rt.Lstat(p); err != nil || !fi.IsDir() {
				return fmt.Errorf("%s is not a folder", p)
			}
			if !made[p] && o.Created != nil {
				o.Created(p, true)
			}
			made[p] = true
		}
		return nil
	}
	// member records a photo of an album folder, and a favourite.
	member := func(m file, target string, sc Sidecar) {
		if a, ok := albums[m.key]; ok {
			al := st.Albums[m.key]
			if al == nil {
				al = &Album{Title: a[0], Description: a[1]}
				st.Albums[m.key] = al
			}
			if !slices.Contains(al.Items, target) {
				al.Items = append(al.Items, target)
			}
		}
		if sc.Favorite && !slices.Contains(st.Favorites, target) {
			st.Favorites = append(st.Favorites, target)
		}
	}
	// describe writes the XMP sidecar of a photo imported by this run; a
	// later copy (the album copy came first) may bring the description.
	imported := map[string]bool{}
	described := map[string]bool{}
	describe := func(target string, sc Sidecar, dated bool) {
		if !sc.hasCustom || !imported[target] || described[target] {
			return
		}
		if err := writeXMP(rt, target+".xmp", sc, dated); err == nil {
			described[target] = true
			rep.Described++
			if o.Created != nil {
				o.Created(target+".xmp", false)
			}
		}
	}
	for i, m := range media {
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		if o.Progress != nil {
			o.Progress(i, len(media))
		}
		if o.Save != nil && i > 0 && i%500 == 0 {
			o.Save()
		}
		src := path.Join(m.dir, m.name)
		info, err := rt.Lstat(src)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		sc, dated := sidecars[m.key].find(m.name)
		if sc.Trashed {
			rep.Trashed++
			_ = rt.Remove(src)
			continue
		}
		sum, err := hashFile(rt, src)
		if err != nil {
			return rep, err
		}
		if t, dup := seen[sum]; dup {
			rep.Duplicates++
			member(m, t, sc)
			describe(t, sc, dated)
			_ = rt.Remove(src)
			continue
		}
		if t := have.find(rt, info.Size(), sum); t != "" {
			seen[sum] = t
			rep.Duplicates++
			member(m, t, sc)
			_ = rt.Remove(src)
			continue
		}
		when := info.ModTime()
		if dated {
			when = sc.Taken
		}
		folder := path.Join(dest, fmt.Sprintf("%04d", when.Year()), fmt.Sprintf("%02d", int(when.Month())))
		if err := mkdir(folder); err != nil {
			return rep, err
		}
		target, dup, renamed, err := place(rt, src, folder, m.name, sum, info.Size())
		if err != nil {
			return rep, err
		}
		seen[sum] = target
		member(m, target, sc)
		if dup {
			rep.Duplicates++
			_ = rt.Remove(src)
			continue
		}
		if renamed {
			rep.Renamed++
		}
		if dated {
			rep.Dated++
			_ = rt.Chtimes(target, when, when)
		} else {
			rep.Undated++
		}
		rep.Imported++
		rep.Bytes += info.Size()
		if o.Created != nil {
			o.Created(target, false)
		}
		imported[target] = true
		describe(target, sc, dated)
	}
	if o.Progress != nil {
		o.Progress(len(media), len(media))
	}
	return rep, nil
}

func (r *Report) add(o Report) {
	r.Imported += o.Imported
	r.Dated += o.Dated
	r.Undated += o.Undated
	r.Duplicates += o.Duplicates
	r.Renamed += o.Renamed
	r.Other += o.Other
	r.Trashed += o.Trashed
	r.Described += o.Described
	r.Bytes += o.Bytes
}

// stateFile is where the caller keeps State in the staging folder.
const stateFile = "state.json"

// LoadState reads the State kept in a staging folder (an empty one when
// there is none).
func LoadState(rt *os.Root, staging string) *State {
	st := &State{}
	if f, err := rt.OpenFile(path.Join(staging, stateFile), os.O_RDONLY|syscall.O_NOFOLLOW, 0); err == nil {
		defer f.Close()
		if b, err := io.ReadAll(io.LimitReader(f, 64<<20)); err == nil {
			_ = json.Unmarshal(b, st)
		}
	}
	st.init()
	return st
}

// SaveState writes the State into the staging folder.
func SaveState(rt *os.Root, staging string, st *State) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := path.Join(staging, stateFile+".new")
	_ = rt.Remove(tmp)
	f, err := rt.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return rt.Rename(tmp, path.Join(staging, stateFile))
}

// destFiles are the photos and videos already in the destination, by size:
// a photo of the archive already there under another name (a phone backup,
// an earlier import) is not imported again.
type destFiles struct {
	bySize map[int64][]string
	sums   map[string]string // path → hash, computed when needed
}

func existing(ctx context.Context, rt *os.Root, dest, staging string) (destFiles, error) {
	d := destFiles{bySize: map[int64][]string{}, sums: map[string]string{}}
	err := fs.WalkDir(rt.FS(), dest, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e.IsDir() {
			if p != dest && (p == staging || strings.HasPrefix(e.Name(), ".") || e.Name() == "@eaDir" || e.Name() == "#recycle" || e.Name() == "#snapshot") {
				return fs.SkipDir
			}
			return nil
		}
		if !e.Type().IsRegular() || !IsMedia(e.Name()) {
			return nil
		}
		if info, err := e.Info(); err == nil && info.Size() > 0 {
			d.bySize[info.Size()] = append(d.bySize[info.Size()], p)
		}
		return nil
	})
	return d, err
}

// find returns a file of the destination with this size and content.
func (d destFiles) find(rt *os.Root, size int64, sum string) string {
	for _, p := range d.bySize[size] {
		h, ok := d.sums[p]
		if !ok {
			h, _ = hashFile(rt, p)
			d.sums[p] = h
		}
		if h == sum {
			return p
		}
	}
	return ""
}

// place moves src into folder under its name, or "name (2).ext"… when
// another file is there. A file of the same name, size and content there
// already is a duplicate (nothing moved). Nothing is ever replaced: the
// move is a hard link that fails when the name exists (a copy across
// file systems).
func place(rt *os.Root, src, folder, name, sum string, size int64) (target string, dup, renamed bool, err error) {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		target = path.Join(folder, n)
		if fi, err := rt.Lstat(target); err == nil {
			if fi.Mode().IsRegular() && fi.Size() == size {
				if s, err := hashFile(rt, target); err == nil && s == sum {
					return target, true, false, nil
				}
			}
			continue
		}
		err = rt.Link(src, target)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if errors.Is(err, syscall.EXDEV) || errors.Is(err, syscall.EPERM) {
			err = copyNew(rt, src, target)
			if errors.Is(err, fs.ErrExist) {
				continue
			}
		}
		if err != nil {
			return "", false, false, err
		}
		_ = rt.Remove(src)
		return target, false, i > 1, nil
	}
	return "", false, false, fmt.Errorf("too many files named %s in %s", name, folder)
}

func copyNew(rt *os.Root, src, dst string) error {
	in, err := rt.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := rt.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o664)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = rt.Remove(dst)
		return err
	}
	return out.Close()
}

func hashFile(rt *os.Root, rel string) (string, error) {
	f, err := rt.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
