package takeout

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"strataos/internal/archive"
)

func TestParseSidecar(t *testing.T) {
	sc, ok := ParseSidecar([]byte(`{"title":"IMG_1.jpg","photoTakenTime":{"timestamp":"1561975200","formatted":"1 juil. 2019"},"creationTime":{"timestamp":"1600000000"}}`))
	if !ok || sc.Title != "IMG_1.jpg" || !sc.Taken.Equal(time.Unix(1561975200, 0)) {
		t.Fatalf("%+v %v", sc, ok)
	}
	// No taken time: the creation time.
	sc, ok = ParseSidecar([]byte(`{"title":"a.mp4","creationTime":{"timestamp":1600000000}}`))
	if !ok || sc.Taken.Unix() != 1600000000 {
		t.Fatalf("creation: %+v %v", sc, ok)
	}
	for _, bad := range []string{`{}`, `not json`, `{"photoTakenTime":{"timestamp":"0"}}`, `{"photoTakenTime":{"timestamp":"99999999999"}}`, `{"photoTakenTime":{"timestamp":"abc"}}`} {
		if _, ok := ParseSidecar([]byte(bad)); ok {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestFindSidecar(t *testing.T) {
	at := func(y int) Sidecar { return Sidecar{Taken: time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC)} }
	d := dirSidecars{byName: map[string]Sidecar{
		"a.jpg.json":                       at(2001),
		"b.jpg.supplemental-metadata.json": at(2002),
		"c.jpg.supplemental-metad.json":    at(2003),
		"d.jpg(1).json":                    at(2004),
		"e.jpg.json":                       at(2005),
		"a-very-long-file-name-from-a-camera-app-ab.json": at(2006),
	}, byTitle: map[string]Sidecar{"f.heic": at(2007)}}
	for name, year := range map[string]int{
		"a.jpg": 2001, "b.jpg": 2002, "c.jpg": 2003, "d(1).jpg": 2004, "e-edited.jpg": 2005, "e-modifié.jpg": 2005,
		"a-very-long-file-name-from-a-camera-app-abcdefgh.jpg": 2006, "f.heic": 2007,
	} {
		sc, ok := d.find(name)
		if !ok || sc.Taken.Year() != year {
			t.Errorf("%s: %v %v", name, sc.Taken, ok)
		}
	}
	if _, ok := d.find("unknown.jpg"); ok {
		t.Error("unknown found")
	}
}

// writeZip builds a Takeout-like archive.
func writeZip(t *testing.T, p string, files map[string]string) {
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	zw.Close()
	f.Close()
}

// A crafted Takeout in two parts: dates from the sidecars, the album copy
// counted as a duplicate, a "../" entry refused, an existing file never
// replaced, a second run imports nothing new.
func TestImportTakeout(t *testing.T) {
	dir := t.TempDir()
	share := filepath.Join(dir, "share")
	os.MkdirAll(filepath.Join(share, "Photos", "2019", "07"), 0o755)
	// Already there with another content: kept, the import gets "IMG_2 (2).jpg".
	os.WriteFile(filepath.Join(share, "Photos", "2019", "07", "IMG_2.jpg"), []byte("mine"), 0o644)
	p1, p2 := filepath.Join(dir, "takeout-001.zip"), filepath.Join(dir, "takeout-002.zip")
	writeZip(t, p1, map[string]string{
		"Takeout/Google Photos/Photos from 2019/IMG_1.jpg":                            "photo one",
		"Takeout/Google Photos/Photos from 2019/IMG_1.jpg.supplemental-metadata.json": `{"title":"IMG_1.jpg","photoTakenTime":{"timestamp":"1561975200"}}`,
		"Takeout/Google Photos/Photos from 2019/IMG_2.jpg":                            "photo two",
		"Takeout/Google Photos/Photos from 2019/IMG_2.jpg.json":                       `{"title":"IMG_2.jpg","photoTakenTime":{"timestamp":"1562000000"}}`,
		"Takeout/Google Photos/Photos from 2019/metadata.json":                        `{"title":"Photos from 2019"}`,
		"../../escape.jpg":             "evil",
		"Takeout/archive_browser.html": "<html>",
	})
	writeZip(t, p2, map[string]string{
		"Takeout/Google Photos/Holidays/IMG_1.jpg":      "photo one", // album copy
		"Takeout/Google Photos/Holidays/IMG_1.jpg.json": `{"title":"IMG_1.jpg","photoTakenTime":{"timestamp":"1561975200"}}`,
		"Takeout/Google Photos/Holidays/VID_3.mp4":      "video three",
		"Takeout/Google Photos/Holidays/VID_3.mp4.json": `{"title":"VID_3.mp4","photoTakenTime":{"timestamp":"1609459200"}}`,
		"Takeout/Google Photos/Holidays/no-sidecar.png": "png",
	})
	run := func() Report {
		rt, err := os.OpenRoot(share)
		if err != nil {
			t.Fatal(err)
		}
		defer rt.Close()
		staging := "Photos/.strata-takeout-test"
		if err := rt.MkdirAll(staging, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{p1, p2} {
			f, _ := os.Open(p)
			st, err := archive.Extract(context.Background(), f, filepath.Base(p), rt, staging, nil, archive.Limits{MaxFiles: 1000, MaxBytes: 1 << 30}, nil)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Base(p) == "takeout-001.zip" && st.Skipped != 1 {
				t.Fatalf("the ../ entry must be refused: %+v", st)
			}
		}
		rep, err := Organize(context.Background(), rt, staging, "Photos", Options{})
		if err != nil {
			t.Fatal(err)
		}
		rt.RemoveAll(staging)
		return rep
	}
	rep := run()
	if rep.Imported != 4 || rep.Duplicates != 1 || rep.Dated != 3 || rep.Undated != 1 || rep.Renamed != 1 || rep.Other != 1 {
		t.Fatalf("report: %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.jpg")); err == nil {
		t.Fatal("escaped the folder")
	}
	one := filepath.Join(share, "Photos", "2019", "07", "IMG_1.jpg")
	st, err := os.Stat(one)
	if err != nil || st.ModTime().Unix() != 1561975200 {
		t.Fatalf("IMG_1: %v %v", err, st)
	}
	if b, _ := os.ReadFile(filepath.Join(share, "Photos", "2019", "07", "IMG_2.jpg")); string(b) != "mine" {
		t.Fatal("existing file replaced")
	}
	if b, _ := os.ReadFile(filepath.Join(share, "Photos", "2019", "07", "IMG_2 (2).jpg")); string(b) != "photo two" {
		t.Fatal("renamed import missing")
	}
	if _, err := os.Stat(filepath.Join(share, "Photos", "2021", "01", "VID_3.mp4")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(share, "Photos", ".strata-takeout-test")); err == nil {
		t.Fatal("staging left")
	}
	// Again: everything is already there.
	rep = run()
	if rep.Imported != 0 || rep.Duplicates != 5 {
		t.Fatalf("second run: %+v", rep)
	}
}
