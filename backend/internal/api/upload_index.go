package api

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"strataos/internal/cinema"
	"strataos/internal/photos"
)

// After a web upload (Files, the photo import, the phone app), new videos
// appear in the video library and new photos in Photos within a minute,
// instead of waiting for a manual scan or the next periodic indexing. A
// batch of uploads gives one scan: each upload pushes the scan back.

// uploadScanDelay is how long after the last upload the scan starts.
var uploadScanDelay = 20 * time.Second

// soon runs a function once, delay after its last call.
type soon struct {
	mu sync.Mutex
	t  *time.Timer
}

func (d *soon) after(delay time.Duration, f func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.t != nil {
		d.t.Stop()
	}
	d.t = time.AfterFunc(delay, f)
}

// afterUpload looks at the files just stored (absolute paths) and schedules
// the scans they call for.
func (s *Server) afterUpload(files []string) {
	if len(files) == 0 {
		return
	}
	video, photo := uploadScans(files, s.cinemaRoots(), s.photoFolders())
	if video {
		s.scheduleCinemaScan()
	}
	if photo && photos.Installed() {
		s.schedulePhotoIndex()
	}
}

// uploadScans tells which scans uploaded files call for: a video in a share
// (the video library scans them all), a photo or video in a Photos folder.
func uploadScans(files, cinemaRoots, photoFolders []string) (video, photo bool) {
	for _, f := range files {
		f = filepath.Clean(f)
		if cinema.IsVideo(f) && under(cinemaRoots, f) {
			video = true
		}
		if photos.IsMedia(f) && under(photoFolders, f) {
			photo = true
		}
	}
	return video, photo
}

func (s *Server) cinemaRoots() []string {
	var out []string
	for _, r := range s.cinemaShares() {
		out = append(out, r.Abs)
	}
	return out
}

func (s *Server) scheduleCinemaScan() {
	s.cinemaSoon.after(uploadScanDelay, func() {
		if !s.cinemaScan(true) {
			s.scheduleCinemaScan() // a scan is running: the new files come after it
		}
	})
}

func (s *Server) schedulePhotoIndex() {
	s.photosSoon.after(uploadScanDelay, func() {
		if photos.Default.Running() {
			s.schedulePhotoIndex()
			return
		}
		if _, err := photos.Default.Scan(context.Background(), s.photoFolders(), func(string, ...any) {}); err != nil {
			slog.Warn("photo indexing after an upload", "err", err)
		}
	})
}
