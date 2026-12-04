// Package takeout imports the photos and videos of a Google Takeout archive
// (Google Photos): once the archive parts are extracted into a staging
// folder (with the confined extraction of package archive), Organize moves
// every photo and video into <dest>/<year>/<month>, dated from the JSON
// sidecar Google writes next to it (photoTakenTime), skips the duplicates
// (the same picture is in "Photos from 2021" and in each album) and never
// replaces a file already there. Everything happens inside an os.Root: no
// path or link of the archive can lead out of it.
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
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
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
	Title string
	Taken time.Time
}

// ParseSidecar reads a Takeout JSON sidecar: its "title" (the original file
// name) and the date the picture was taken (photoTakenTime, else
// creationTime), Unix seconds given as a string.
func ParseSidecar(data []byte) (Sidecar, bool) {
	var v struct {
		Title          string `json:"title"`
		PhotoTakenTime struct {
			Timestamp json.RawMessage `json:"timestamp"`
		} `json:"photoTakenTime"`
		CreationTime struct {
			Timestamp json.RawMessage `json:"timestamp"`
		} `json:"creationTime"`
	}
	if json.Unmarshal(data, &v) != nil {
		return Sidecar{}, false
	}
	for _, raw := range []json.RawMessage{v.PhotoTakenTime.Timestamp, v.CreationTime.Timestamp} {
		if sec, ok := unixOf(raw); ok {
			return Sidecar{Title: v.Title, Taken: time.Unix(sec, 0).UTC()}, true
		}
	}
	return Sidecar{Title: v.Title}, false
}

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
	Bytes      int64 `json:"bytes"`
}

// Options of Organize.
type Options struct {
	// Created is called for each folder or file made in dest (owner).
	Created func(rel string, dir bool)
	// Progress receives the number of files looked at so far, of total.
	Progress func(done, total int)
}

const maxSidecar = 1 << 20

// Organize moves the photos and videos found under staging into
// dest/<year>/<month> inside rt. staging is left with what was not moved.
func Organize(ctx context.Context, rt *os.Root, staging, dest string, o Options) (Report, error) {
	var rep Report
	type file struct{ dir, name string }
	var media []file
	sidecars := map[string]dirSidecars{}
	err := fs.WalkDir(rt.FS(), staging, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		dir, name := path.Dir(p), d.Name()
		switch {
		case IsMedia(name):
			media = append(media, file{dir, name})
		case strings.EqualFold(path.Ext(name), ".json"):
			ds, ok := sidecars[dir]
			if !ok {
				ds = dirSidecars{byName: map[string]Sidecar{}, byTitle: map[string]Sidecar{}}
				sidecars[dir] = ds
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
		if media[i].dir != media[j].dir {
			return media[i].dir < media[j].dir
		}
		return media[i].name < media[j].name
	})
	seen := map[string]string{} // content hash → where it went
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
	for i, m := range media {
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		if o.Progress != nil {
			o.Progress(i, len(media))
		}
		src := path.Join(m.dir, m.name)
		info, err := rt.Lstat(src)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		sum, err := hashFile(rt, src)
		if err != nil {
			return rep, err
		}
		if _, dup := seen[sum]; dup {
			rep.Duplicates++
			_ = rt.Remove(src)
			continue
		}
		when := info.ModTime()
		sc, dated := sidecars[m.dir].find(m.name)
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
	}
	if o.Progress != nil {
		o.Progress(len(media), len(media))
	}
	return rep, nil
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
