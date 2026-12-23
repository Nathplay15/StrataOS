package music

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/sys"
)

// ErrNoCover: the song has no cover (no picture in the file, none in its
// folder).
var ErrNoCover = errors.New("no cover")

// coverNames are the pictures of a folder taken as the album cover.
var coverNames = []string{"cover", "folder", "front", "album", "albumart", "albumartsmall", "pochette"}

// maxCoverFile bounds a folder picture read for a cover.
const maxCoverFile = 20 << 20

// WorkDir holds the private folder of one ffmpeg run (not under the data
// folder, which the sandbox account cannot traverse).
var WorkDir = "/var/cache/strata/music"

// For the tests.
var (
	canConvert = func() bool { return sys.Has("ffmpeg") }
	convert    = func(ctx context.Context, in *os.File, out string, embedded bool) error {
		dir, err := sys.SandboxWorkDir(WorkDir, "work-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		tmp := filepath.Join(dir, "cover.jpg")
		if _, err := in.Seek(0, io.SeekStart); err != nil {
			return err
		}
		args := []string{"-n19", "ionice", "-c3", "ffmpeg", "-loglevel", "error", "-y", "-protocol_whitelist", "fd,file", "-i", "fd:"}
		if embedded {
			args = append(args, "-an", "-map", "0:v:0")
		}
		args = append(args, "-frames:v", "1", "-vf", "scale='min(600,iw)':-2", tmp)
		if _, err := sys.RunOpts(ctx, sys.Opts{Sandbox: true, Input: in, Dir: dir, Env: sys.SandboxEnv(dir), Timeout: time.Minute}, "nice", args...); err != nil {
			return err
		}
		b, err := os.ReadFile(tmp)
		if err != nil {
			return err
		}
		if http.DetectContentType(b) != "image/jpeg" {
			return ErrNoCover
		}
		return sys.WriteFileAtomic(out, b, 0o600)
	}
)

var (
	coverSem = make(chan struct{}, 2)
	// noCover remembers the songs without a cover (path and version), so a
	// grid of albums does not run ffmpeg again on every display.
	noCover sync.Map // key → time
)

// folderCover finds the picture of the album folder of a song.
func folderCover(songPath string) string {
	ents, err := os.ReadDir(filepath.Dir(songPath))
	if err != nil {
		return ""
	}
	best, rank := "", len(coverNames)
	var single string
	pics := 0
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" {
			continue
		}
		pics++
		single = e.Name()
		base := strings.ToLower(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))
		for i, n := range coverNames {
			if base == n && i < rank {
				best, rank = e.Name(), i
			}
		}
	}
	if best == "" && pics == 1 {
		best = single
	}
	if best == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(songPath), best)
}

// CoverSource is the file the cover of a song is read from: the picture of
// its folder, else the song itself ("" when it has none). The caller checks
// that the account may read it.
func CoverSource(t Track) string {
	if f := folderCover(t.Path); f != "" {
		return f
	}
	if t.Pic {
		return t.Path
	}
	return ""
}

// Cover returns a picture for the song (a JPEG made in cacheDir, or the
// folder picture itself when ffmpeg is missing) and its type.
func Cover(ctx context.Context, t Track, cacheDir string) (string, string, error) {
	folder := folderCover(t.Path)
	src, embedded := folder, false
	var mtime int64
	if folder != "" {
		if fi, err := os.Stat(folder); err == nil {
			mtime = fi.ModTime().Unix()
		}
	} else if t.Pic {
		src, embedded, mtime = t.Path, true, t.Mtime
	} else {
		return "", "", ErrNoCover
	}
	key := src + "\x00" + strconv.FormatInt(mtime, 10)
	if when, ok := noCover.Load(key); ok && time.Since(when.(time.Time)) < 6*time.Hour {
		return "", "", ErrNoCover
	}
	h := sha1.Sum([]byte(key))
	name := hex.EncodeToString(h[:])
	out := filepath.Join(cacheDir, name[:2], name+".jpg")
	if _, err := os.Stat(out); err == nil {
		return out, "image/jpeg", nil
	}
	// Opened without following a final link: a picture swapped for a link
	// to another file is not read.
	f, fi, err := sys.OpenRegularNoFollow(src)
	if err != nil {
		return "", "", ErrNoCover
	}
	defer f.Close()
	if !canConvert() {
		if embedded || fi.Size() > maxCoverFile {
			return "", "", ErrNoCover
		}
		head := make([]byte, 512)
		n, _ := io.ReadFull(f, head)
		ct := http.DetectContentType(head[:n])
		if ct != "image/jpeg" && ct != "image/png" {
			return "", "", ErrNoCover
		}
		return src, ct, nil
	}
	if fi.Size() > maxCoverFile && !embedded {
		return "", "", ErrNoCover
	}
	select {
	case coverSem <- struct{}{}:
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
	defer func() { <-coverSem }()
	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		return "", "", err
	}
	if err := convert(ctx, f, out, embedded); err != nil {
		if ctx.Err() == nil {
			noCover.Store(key, time.Now())
		}
		return "", "", ErrNoCover
	}
	return out, "image/jpeg", nil
}
