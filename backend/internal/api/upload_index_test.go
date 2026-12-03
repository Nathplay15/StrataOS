package api

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"strataos/internal/store"
)

func TestUploadScans(t *testing.T) {
	shares := []string{"/srv/strata/volume1/Films", "/srv/strata/volume1/Photos"}
	photoFolders := []string{"/srv/strata/volume1/Photos"}
	for _, c := range []struct {
		files        []string
		video, photo bool
	}{
		{[]string{"/srv/strata/volume1/Films/Heat (1995).mkv"}, true, false},
		{[]string{"/srv/strata/volume1/Films/notes.txt"}, false, false},
		{[]string{"/srv/strata/volume1/Photos/IMG_1.JPG"}, false, true},
		{[]string{"/srv/strata/volume1/Photos/clip.mp4"}, true, true},
		{[]string{"/srv/strata/volume1/Other/clip.mp4"}, false, false},
		{[]string{"/srv/strata/volume1/PhotosOld/IMG_1.jpg"}, false, false},
		{nil, false, false},
	} {
		v, p := uploadScans(c.files, shares, photoFolders)
		if v != c.video || p != c.photo {
			t.Errorf("%v: video %v photo %v, want %v %v", c.files, v, p, c.video, c.photo)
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

// Photo folders offered by "Import photos": shown by their share name, only
// where the account may write.
func TestPhotoImportFolders(t *testing.T) {
	s := newTestServer(t)
	s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares,
			&store.Share{Name: "Photos", Path: "/srv/strata/v1/Photos", Permissions: map[string]string{"alice": "rw"}},
			&store.Share{Name: "Famille", Path: "/srv/strata/v1/Famille", Permissions: map[string]string{"alice": "ro"}})
		st.Photos.Folders = []string{"/srv/strata/v1/Photos/2024/Été", "/srv/strata/v1/Famille", "/srv/strata/v1/loose"}
		return nil
	})
	got := s.photoImportFolders("admin", true)
	want := []string{"Photos / 2024 / Été", "Famille", "loose"}
	if len(got) != 3 {
		t.Fatalf("admin: %v", got)
	}
	for i, w := range want {
		if got[i]["name"] != w {
			t.Errorf("admin %d: %q, want %q", i, got[i]["name"], w)
		}
	}
	got = s.photoImportFolders("alice", false)
	if len(got) != 1 || got[0]["path"] != "/srv/strata/v1/Photos/2024/Été" {
		t.Errorf("alice: %v", got)
	}
}

func TestShareNameRule(t *testing.T) {
	for _, n := range []string{"Vidéos", "Photos de famille", "Música", "照片", "Docs-2024_v1.0", "A"} {
		if !shareNameRe.MatchString(n) {
			t.Errorf("%q refused", n)
		}
	}
	for _, n := range []string{"", " lead", "-x", "a/b", "Mes photos!", "x$", strings.Repeat("a", 64)} {
		if shareNameRe.MatchString(n) {
			t.Errorf("%q accepted", n)
		}
	}
}
