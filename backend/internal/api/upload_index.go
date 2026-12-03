package api

import (
	"path/filepath"
	"sync"
	"time"

	"strataos/internal/cinema"
)

// After a web upload (Files, the phone app), new videos appear in the video
// library within a minute, instead of waiting for a manual scan. A batch of
// uploads gives one scan: each upload pushes the scan back.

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
	if uploadScans(files, s.cinemaRoots()) {
		s.scheduleCinemaScan()
	}
}

// uploadScans tells whether uploaded files call for a scan: a video in a
// share (the video library scans them all).
func uploadScans(files, cinemaRoots []string) (video bool) {
	for _, f := range files {
		f = filepath.Clean(f)
		if cinema.IsVideo(f) && under(cinemaRoots, f) {
			video = true
		}
	}
	return video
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
