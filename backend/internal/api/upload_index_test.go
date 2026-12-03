package api

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestUploadScans(t *testing.T) {
	shares := []string{"/srv/strata/volume1/Films", "/srv/strata/volume1/Photos"}
	for _, c := range []struct {
		files []string
		video bool
	}{
		{[]string{"/srv/strata/volume1/Films/Heat (1995).mkv"}, true},
		{[]string{"/srv/strata/volume1/Films/notes.txt"}, false},
		{[]string{"/srv/strata/volume1/Photos/clip.mp4"}, true},
		{[]string{"/srv/strata/volume1/Other/clip.mp4"}, false},
		{nil, false},
	} {
		if v := uploadScans(c.files, shares); v != c.video {
			t.Errorf("%v: video %v, want %v", c.files, v, c.video)
		}
	}
}

// A batch of uploads gives one scan, after the last one.
func TestSoonRunsOnceAfterTheLastCall(t *testing.T) {
	var d soon
	var n atomic.Int32
	for range 5 {
		d.after(30*time.Millisecond, func() { n.Add(1) })
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(120 * time.Millisecond)
	if n.Load() != 1 {
		t.Fatalf("ran %d times, want 1", n.Load())
	}
}
