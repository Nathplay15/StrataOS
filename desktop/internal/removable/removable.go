// Package removable finds the phones, cameras and memory cards plugged
// into the computer: mounted volumes with a DCIM folder (the camera file
// system standard), and the photos and videos on them.
package removable

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Volume is a mounted volume holding photos.
type Volume struct {
	ID    string `json:"id"`    // stable across plug-ins (see volumeID)
	Path  string `json:"path"`  // where it is mounted
	Name  string `json:"name"`  // its label
	Media int    `json:"media"` // photos and videos in DCIM (counted up to maxCount)
}

const maxCount = 100000

// Find lists the volumes with a DCIM folder among the mount points below
// the given roots (each root's direct children are volumes).
func Find(roots []string) []Volume {
	var out []Volume
	seen := map[string]bool{}
	for _, r := range roots {
		ents, err := os.ReadDir(r)
		if err != nil {
			continue
		}
		for _, e := range ents {
			p := filepath.Join(r, e.Name())
			if seen[p] {
				continue
			}
			seen[p] = true
			if v, ok := Check(p, e.Name()); ok {
				out = append(out, v)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Check tells whether the volume at p holds a DCIM folder.
func Check(p, name string) (Volume, bool) {
	dcim := dcimOf(p)
	if dcim == "" {
		return Volume{}, false
	}
	n := 0
	_ = Walk(dcim, func(string, fs.FileInfo) bool { n++; return n < maxCount })
	return Volume{ID: volumeID(name, dcim), Path: p, Name: name, Media: n}, true
}

// dcimOf finds the DCIM folder at the top of a volume (any case).
func dcimOf(p string) string {
	ents, err := os.ReadDir(p)
	if err != nil {
		return ""
	}
	for _, e := range ents {
		if strings.EqualFold(e.Name(), "DCIM") && e.IsDir() {
			return filepath.Join(p, e.Name())
		}
	}
	return ""
}

// volumeID identifies a device without asking the system for serial
// numbers: its label and the camera folders of DCIM (100CANON, 100APPLE…),
// which a device keeps. Two cards of one camera with the same label are
// one device, which is what the user means by "this camera".
func volumeID(name, dcim string) string {
	h := sha256.New()
	h.Write([]byte(strings.ToLower(name)))
	ents, _ := os.ReadDir(dcim)
	var dirs []string
	for _, e := range ents {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			// Keep the maker part (100CANON → CANON): the number grows with use.
			dirs = append(dirs, strings.ToUpper(strings.TrimLeft(e.Name(), "0123456789")))
		}
	}
	sort.Strings(dirs)
	dirs = compact(dirs)
	h.Write([]byte(strings.Join(dirs, "/")))
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func compact(l []string) []string {
	out := l[:0]
	for i, s := range l {
		if i == 0 || s != l[i-1] {
			out = append(out, s)
		}
	}
	return out
}

var mediaExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".heic": true, ".heif": true, ".png": true, ".gif": true, ".webp": true, ".dng": true,
	".cr2": true, ".cr3": true, ".nef": true, ".arw": true, ".orf": true, ".rw2": true, ".raf": true, ".srw": true, ".pef": true,
	".mp4": true, ".mov": true, ".m4v": true, ".3gp": true, ".avi": true, ".mts": true, ".m2ts": true,
}

// IsMedia tells whether a file name is a photo or a video.
func IsMedia(name string) bool {
	return !strings.HasPrefix(name, ".") && mediaExt[strings.ToLower(filepath.Ext(name))]
}

// Walk calls f for each photo and video below dir (f returns false to stop).
func Walk(dir string, f func(p string, fi fs.FileInfo) bool) error {
	stop := false
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || stop {
			if d != nil && d.IsDir() && p != dir {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && p != dir {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !IsMedia(d.Name()) {
			return nil
		}
		fi, err := d.Info()
		if err != nil || fi.Size() == 0 {
			return nil
		}
		if !f(p, fi) {
			stop = true
		}
		return nil
	})
}

// Media is a photo or video to import.
type Media struct {
	Path  string
	Name  string
	Size  int64
	MTime time.Time
}

// MonthFolder is where a photo goes: <dest>/<year>/<month>, by the date
// the camera wrote it (the file's date: cameras set it when shooting).
func MonthFolder(dest string, t time.Time) string {
	t = t.Local()
	return strings.TrimRight(dest, "/") + "/" + t.Format("2006") + "/" + t.Format("01")
}

// Key identifies a file of a device across imports.
func Key(m Media) string {
	return m.Name + "|" + strconv.FormatInt(m.Size, 10) + "|" + strconv.FormatInt(m.MTime.Unix(), 10)
}

// List gathers the photos and videos of a volume, oldest first.
func List(v Volume) []Media {
	dcim := dcimOf(v.Path)
	if dcim == "" {
		return nil
	}
	var out []Media
	_ = Walk(dcim, func(p string, fi fs.FileInfo) bool {
		out = append(out, Media{Path: p, Name: fi.Name(), Size: fi.Size(), MTime: fi.ModTime()})
		return true
	})
	sort.Slice(out, func(i, j int) bool { return out[i].MTime.Before(out[j].MTime) })
	return out
}
