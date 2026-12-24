package takeout

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
		rep, err := Organize(context.Background(), rt, staging, "Photos", &State{}, Options{})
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

func TestParseSidecarExtras(t *testing.T) {
	sc, ok := ParseSidecar([]byte(`{"title":"a.jpg","description":" Grand-mère\u0007 à Nice ","photoTakenTime":{"timestamp":"1561975200"},
		"geoData":{"latitude":43.7,"longitude":7.26,"altitude":10},"people":[{"name":"Léa"},{"name":""}],"favorited":true}`))
	if !ok || sc.Description != "Grand-mère à Nice" || !sc.HasPlace || sc.Lat != 43.7 || len(sc.People) != 1 || !sc.Favorite || sc.Trashed || !sc.hasCustom {
		t.Fatalf("%+v %v", sc, ok)
	}
	sc, _ = ParseSidecar([]byte(`{"title":"b.jpg","photoTakenTime":{"timestamp":"1561975200"},"geoData":{"latitude":0,"longitude":0},"trashed":true}`))
	if sc.HasPlace || sc.hasCustom || !sc.Trashed {
		t.Fatalf("%+v", sc)
	}
	if _, _, ok := AlbumMeta([]byte(`{"title":"Photos from 2019"}`)); ok {
		t.Error("year folder taken for an album")
	}
	for _, y := range []string{"Photos de 2020", "Fotos von 2018", "Foto's uit 2011", "2015 年的照片", "2014"} {
		if _, _, ok := AlbumMeta([]byte(`{"title":"` + y + `"}`)); ok {
			t.Errorf("%s taken for an album", y)
		}
	}
	if ti, d, ok := AlbumMeta([]byte(`{"title":"Holidays 2019","description":"Brittany","access":"protected"}`)); !ok || ti != "Holidays 2019" || d != "Brittany" {
		t.Errorf("album: %q %q %v", ti, d, ok)
	}
	if _, _, ok := AlbumMeta([]byte(`{"title":"IMG.jpg","photoTakenTime":{"timestamp":"1"}}`)); ok {
		t.Error("photo sidecar taken for an album")
	}
}

func TestXMPCoord(t *testing.T) {
	for _, v := range []float64{43.7, -33.8688, 0.5, -0.0001, 179.99} {
		s := xmpCoord(v, 'N', 'S')
		got, ok := ParseXMPCoord(s)
		if !ok || got-v > 1e-6 || v-got > 1e-6 {
			t.Errorf("%v → %s → %v", v, s, got)
		}
	}
	for s, want := range map[string]float64{"48,51,24N": 48.856666, "2.35": 2.35, "-2.35": -2.35, "122,25.2W": -122.42} {
		if got, ok := ParseXMPCoord(s); !ok || got-want > 1e-5 || want-got > 1e-5 {
			t.Errorf("%s: %v", s, got)
		}
	}
	for _, bad := range []string{"", "N", "abc", "10,75N"} {
		if _, ok := ParseXMPCoord(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	x := string(XMP(Sidecar{Description: "a <b> & c", People: []string{"Léa"}, Lat: 43.7, Lon: -7.5, HasPlace: true, Favorite: true, Taken: time.Unix(1561975200, 0)}, true))
	for _, want := range []string{"a &lt;b&gt; &amp; c", "<rdf:li>Léa</rdf:li>", "<exif:GPSLatitude>43,42.000000N<", "<exif:GPSLongitude>7,30.000000W<", "<xmp:Rating>5<", "2019-07-01T10:00:00Z"} {
		if !strings.Contains(x, want) {
			t.Errorf("XMP lacks %q:\n%s", want, x)
		}
	}
}

// A Takeout in parts, the way 0.21 runs it: each part in its own folder,
// a photo in part 1 with its sidecar in part 2, an album with its
// metadata, a favourite, a photo in Google's bin, a photo already in the
// destination under another name, a description and a place kept in an
// XMP sidecar, the State saved and read back.
func TestOrganizePartsAlbumsResume(t *testing.T) {
	dir := t.TempDir()
	share := filepath.Join(dir, "share")
	os.MkdirAll(filepath.Join(share, "Photos", "Phone"), 0o755)
	os.WriteFile(filepath.Join(share, "Photos", "Phone", "20190701_120000.jpg"), []byte("already here"), 0o644)
	gp := "Takeout/Google Photos/"
	parts := []map[string]string{{
		gp + "Photos from 2019/IMG_1.jpg":      "photo one",
		gp + "Photos from 2019/IMG_2.jpg":      "already here", // on the NAS as 20190701_120000.jpg
		gp + "Photos from 2019/IMG_2.jpg.json": `{"title":"IMG_2.jpg","photoTakenTime":{"timestamp":"1561975200"}}`,
		gp + "Holidays/IMG_1.jpg":              "photo one",
		gp + "Holidays/metadata.json":          `{"title":"Holidays in Brittany","description":"Summer"}`,
		gp + "Bin/IMG_9.jpg":                   "deleted",
		gp + "Bin/IMG_9.jpg.json":              `{"title":"IMG_9.jpg","photoTakenTime":{"timestamp":"1561975200"},"trashed":true}`,
	}, {
		gp + "Photos from 2019/IMG_1.jpg.supplemental-metadata.json": `{"title":"IMG_1.jpg","description":"At the beach","photoTakenTime":{"timestamp":"1561975200"},"geoData":{"latitude":48.2,"longitude":-4.5},"favorited":true}`,
		gp + "Holidays/IMG_1.jpg.json":                               `{"title":"IMG_1.jpg","photoTakenTime":{"timestamp":"1561975200"},"favorited":true}`,
		gp + "Holidays/VID_3.mp4":                                    "video",
		gp + "Holidays/VID_3.mp4.json":                               `{"title":"VID_3.mp4","photoTakenTime":{"timestamp":"1609459200"}}`,
	}}
	rt, err := os.OpenRoot(share)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	staging := "Photos/.strata-takeout"
	rt.MkdirAll(staging, 0o700)
	for i, files := range parts {
		p := filepath.Join(dir, "part.zip")
		writeZip(t, p, files)
		f, _ := os.Open(p)
		sub := filepath.Join(staging, "p"+string(rune('1'+i)))
		rt.Mkdir(sub, 0o700)
		if _, err := archive.Extract(context.Background(), f, "part.zip", rt, sub, nil, archive.Limits{MaxFiles: 100, MaxBytes: 1 << 20}, nil); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	st := LoadState(rt, staging)
	st.Parts["a"] = true
	saves := 0
	rep, err := Organize(context.Background(), rt, staging, "Photos", st, Options{Parts: true, Save: func() {
		saves++
		if err := SaveState(rt, staging, st); err != nil {
			t.Fatal(err)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Imported != 2 || rep.Duplicates != 2 || rep.Trashed != 1 || rep.Dated != 2 || rep.Described != 1 || saves == 0 {
		t.Fatalf("report: %+v saves %d", rep, saves)
	}
	one := "Photos/2019/07/IMG_1.jpg"
	if fi, err := rt.Stat(one); err != nil || fi.ModTime().Unix() != 1561975200 {
		t.Fatalf("IMG_1 dated from the sidecar of the other part: %v %v", err, fi)
	}
	x, err := rt.ReadFile(one + ".xmp")
	if err != nil || !strings.Contains(string(x), "At the beach") || !strings.Contains(string(x), "GPSLatitude>48,12") {
		t.Fatalf("xmp: %v %s", err, x)
	}
	if _, err := rt.Stat("Photos/2019/07/IMG_2.jpg"); err == nil {
		t.Fatal("photo already on the NAS imported again")
	}
	if _, err := rt.Stat("Photos/2019/07/IMG_9.jpg"); err == nil {
		t.Fatal("photo of the bin imported")
	}
	back := LoadState(rt, staging)
	al := back.Albums[gp+"Holidays"]
	if len(back.Albums) != 1 || al == nil || al.Title != "Holidays in Brittany" || al.Description != "Summer" || len(al.Items) != 2 ||
		!slices.Contains(al.Items, one) || !slices.Contains(al.Items, "Photos/2021/01/VID_3.mp4") {
		t.Fatalf("albums: %+v", back.Albums)
	}
	if len(back.Favorites) != 1 || back.Favorites[0] != one || !back.Parts["a"] || back.Report.Imported != 2 {
		t.Fatalf("state: %+v", back)
	}
}
