package ftsearch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A video is found by the words of its transcript; a media without one
// stays out; a new transcript is picked up; a transcript replaced by a link
// is not followed.
func TestMediaTranscriptIndexed(t *testing.T) {
	dir := t.TempDir()
	Dir = dir
	defer func() { Dir = "/var/lib/strata/fulltext" }()
	x := newIndex()
	root := filepath.Join(dir, "videos")
	os.MkdirAll(root, 0o755)
	os.WriteFile(filepath.Join(root, "holiday.mp4"), []byte("not really a video"), 0o644)
	os.WriteFile(filepath.Join(root, "holiday.transcript.txt"), []byte("we walked along the lighthouse at sunset"), 0o644)
	os.WriteFile(filepath.Join(root, "silent.mkv"), []byte("video"), 0o644)
	if _, err := x.Scan(context.Background(), []string{root}, nil); err != nil {
		t.Fatal(err)
	}
	hits := x.Search([]string{"lighthouse"}, 10)
	found := map[string]bool{}
	for _, h := range hits {
		found[filepath.Base(h.Path)] = true
	}
	if !found["holiday.mp4"] {
		t.Fatalf("video not found by its transcript: %+v", hits)
	}
	if found["silent.mkv"] {
		t.Fatal("media without transcript indexed")
	}
	// A transcript written later is picked up.
	os.WriteFile(filepath.Join(root, "silent.transcript.txt"), []byte("the zebra crossing"), 0o644)
	future := time.Now().Add(2 * time.Second)
	os.Chtimes(filepath.Join(root, "silent.transcript.txt"), future, future)
	x.Scan(context.Background(), []string{root}, nil)
	hits = x.Search([]string{"zebra"}, 10)
	ok := false
	for _, h := range hits {
		ok = ok || filepath.Base(h.Path) == "silent.mkv"
	}
	if !ok {
		t.Fatalf("new transcript not indexed: %+v", hits)
	}
	// A link in place of the transcript is never read.
	secret := filepath.Join(dir, "secret.txt")
	os.WriteFile(secret, []byte("password hunter2"), 0o644)
	os.WriteFile(filepath.Join(root, "trap.mp3"), []byte("audio"), 0o644)
	os.Symlink(secret, filepath.Join(root, "trap.transcript.txt"))
	x.Scan(context.Background(), []string{root}, nil)
	if len(x.Search([]string{"hunter2"}, 10)) != 0 {
		t.Fatal("link followed")
	}
}
