package camfaces

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"strataos/internal/detect"
)

func setup(t *testing.T) {
	t.Helper()
	old := Dir
	t.Cleanup(func() { Dir = old })
	Dir = filepath.Join(t.TempDir(), "faces")
}

// emb is a face embedding pointing mostly along axis i.
func emb(i int, noise int8) []int8 {
	e := make([]int8, detect.FaceDim)
	e[i] = 120
	e[(i+1)%detect.FaceDim] = noise
	return e
}

func picture() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := range 240 {
		for x := range 320 {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 80, 255})
		}
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

func face(i int, noise int8) detect.Face {
	return detect.Face{Box: detect.Box{X: 0.4, Y: 0.2, W: 0.2, H: 0.3}, Score: 0.9, Emb: emb(i, noise)}
}

func TestSimilarity(t *testing.T) {
	a, b := toBytes(emb(3, 0)), toBytes(emb(3, 30))
	if s := Similarity(a, a); s < 0.999 {
		t.Fatalf("same: %f", s)
	}
	if s := Similarity(a, b); s < Threshold {
		t.Fatalf("close: %f", s)
	}
	if s := Similarity(a, toBytes(emb(9, 0))); s > 0.1 {
		t.Fatalf("other: %f", s)
	}
	if Similarity(a, a[:3]) != -1 {
		t.Fatal("sizes differ")
	}
}

func TestLearnNameRecognizeForget(t *testing.T) {
	setup(t)
	now := time.Now()
	pic := picture()
	id, err := Identify("door", now, []detect.Face{face(1, 0)}, pic, true)
	if err != nil || len(id.Known) != 0 || len(id.Unknown) != 1 {
		t.Fatalf("first time: unknown (%+v, %v)", id, err)
	}
	u := id.Unknown[0]
	// A check does not learn.
	if c, _ := Identify("door", now, []detect.Face{face(7, 0)}, pic, false); len(c.Unknown) != 1 || c.Unknown[0] != "new" {
		t.Fatalf("check: %+v", c)
	}
	if _, n := Count(); n != 1 {
		t.Fatal("a check records nothing")
	}
	if th, err := Thumb(u); err != nil || th[0] != 0xff {
		t.Fatalf("thumbnail: %v", err)
	}
	// Seen again: the same unknown entry, counted.
	id2, _ := Identify("garden", now.Add(time.Minute), []detect.Face{face(1, 20)}, pic, true)
	if len(id2.Unknown) != 1 || id2.Unknown[0] != u {
		t.Fatalf("same face: same entry (%+v)", id2)
	}
	people, unknown := List()
	if len(people) != 0 || len(unknown) != 1 || unknown[0].Count != 2 {
		t.Fatalf("list %+v %+v", people, unknown)
	}
	pid, err := Name(u, " Alice ")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Thumb(pid); err != nil {
		t.Fatal("the person keeps the picture")
	}
	id3, _ := Identify("door", now.Add(2*time.Minute), []detect.Face{face(1, 10), face(50, 0)}, pic, true)
	if len(id3.Known) != 1 || id3.Known[0] != "Alice" || len(id3.Unknown) != 1 {
		t.Fatalf("Alice recognized, a stranger not: %+v", id3)
	}
	// A second face named Alice (any case) joins her.
	if pid2, err := Name(id3.Unknown[0], "alice"); err != nil || pid2 != pid {
		t.Fatalf("joins the same person: %s %v", pid2, err)
	}
	if err := Rename(pid, "Alice B."); err != nil {
		t.Fatal(err)
	}
	if _, err := Name("nope", "x"); err != ErrNotFound {
		t.Fatal("unknown id")
	}
	if _, err := Name(u, ""); err == nil {
		t.Fatal("empty name")
	}
	// Forgetting the garden removes only its samples; the door ones stay.
	if err := ForgetCamera("garden"); err != nil {
		t.Fatal(err)
	}
	people, _ = List()
	if len(people) != 1 || people[0].Samples != 2 {
		t.Fatalf("door samples kept: %+v", people)
	}
	if err := ForgetCamera("door"); err != nil {
		t.Fatal(err)
	}
	people, unknown = List()
	if len(people) != 0 || len(unknown) != 0 {
		t.Fatalf("nothing left from the door: %+v %+v", people, unknown)
	}
	if _, err := Thumb(pid); err == nil {
		t.Fatal("picture deleted with the person")
	}
}

func TestDeleteWipeAndFiles(t *testing.T) {
	setup(t)
	id, _ := Identify("door", time.Now(), []detect.Face{face(2, 0)}, picture(), true)
	fi, err := os.Stat(Dir)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder root only: %v %v", fi, err)
	}
	if fi, _ := os.Stat(filepath.Join(Dir, "faces.json")); fi.Mode().Perm() != 0o600 {
		t.Fatal("file root only")
	}
	if err := Delete(id.Unknown[0]); err != nil {
		t.Fatal(err)
	}
	if Delete("missing") != ErrNotFound {
		t.Fatal("missing id")
	}
	_, _ = Identify("door", time.Now(), []detect.Face{face(3, 0)}, picture(), true)
	if err := Wipe(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Dir); !os.IsNotExist(err) {
		t.Fatal("everything deleted")
	}
	if p, u := Count(); p+u != 0 {
		t.Fatal("empty after the wipe")
	}
}

func TestUnknownPruned(t *testing.T) {
	setup(t)
	old := time.Now().Add(-40 * 24 * time.Hour)
	_, _ = Identify("door", old, []detect.Face{face(4, 0)}, picture(), true)
	_, _ = Identify("door", time.Now(), []detect.Face{face(60, 0)}, picture(), true)
	if _, u := Count(); u != 1 {
		t.Fatalf("faces older than %d days pruned: %d", UnknownDays, u)
	}
	for i := range MaxUnknown + 5 {
		_, _ = Identify("door", time.Now(), []detect.Face{face(i%detect.FaceDim, int8(i))}, picture(), true)
	}
	if _, u := Count(); u > MaxUnknown {
		t.Fatalf("at most %d unknown faces: %d", MaxUnknown, u)
	}
}

func TestThumbIDChecked(t *testing.T) {
	setup(t)
	for _, id := range []string{"../faces.json", "", "ABCDEF0123456789"} {
		if _, err := Thumb(id); err == nil {
			t.Errorf("%q served", id)
		}
	}
}
