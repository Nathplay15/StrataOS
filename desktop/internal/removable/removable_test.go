package removable

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func mkfile(t *testing.T, p string, n int, mt time.Time) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(p, mt, mt)
}

func TestFindCameras(t *testing.T) {
	media := t.TempDir()
	t0 := time.Date(2026, 7, 14, 12, 0, 0, 0, time.Local)
	mkfile(t, filepath.Join(media, "EOS_DIGITAL", "DCIM", "100CANON", "IMG_0001.JPG"), 10, t0)
	mkfile(t, filepath.Join(media, "EOS_DIGITAL", "DCIM", "100CANON", "MVI_0002.MOV"), 20, t0.Add(time.Hour))
	mkfile(t, filepath.Join(media, "EOS_DIGITAL", "DCIM", "100CANON", ".hidden.jpg"), 5, t0)
	mkfile(t, filepath.Join(media, "EOS_DIGITAL", "DCIM", "100CANON", "notes.txt"), 5, t0)
	mkfile(t, filepath.Join(media, "EOS_DIGITAL", "DCIM", "100CANON", "empty.jpg"), 0, t0)
	mkfile(t, filepath.Join(media, "EOS_DIGITAL", "DCIM", ".thumbnails", "x.jpg"), 5, t0)
	mkfile(t, filepath.Join(media, "Phone", "dcim", "Camera", "PXL_1.jpg"), 30, t0.AddDate(0, 1, 0))
	mkfile(t, filepath.Join(media, "USB_STICK", "Documents", "a.jpg"), 5, t0) // no DCIM: not a camera
	os.WriteFile(filepath.Join(media, "file"), nil, 0o644)

	l := Find([]string{media, filepath.Join(media, "missing")})
	if len(l) != 2 || l[0].Name != "EOS_DIGITAL" || l[0].Media != 2 || l[1].Name != "Phone" || l[1].Media != 1 {
		t.Fatalf("volumes: %+v", l)
	}
	files := List(l[0])
	if len(files) != 2 || files[0].Name != "IMG_0001.JPG" || files[1].Name != "MVI_0002.MOV" {
		t.Fatalf("media: %+v", files)
	}
	if MonthFolder("/srv/strata/Photos/", files[0].MTime) != "/srv/strata/Photos/2026/07" {
		t.Fatal(MonthFolder("/srv/strata/Photos/", files[0].MTime))
	}
	if Key(files[0]) == Key(files[1]) {
		t.Fatal("keys")
	}

	// The same camera keeps its ID when its folders' numbers grow; another
	// device does not share it.
	id := l[0].ID
	mkfile(t, filepath.Join(media, "EOS_DIGITAL", "DCIM", "101CANON", "IMG_0100.JPG"), 10, t0)
	if v, _ := Check(filepath.Join(media, "EOS_DIGITAL"), "EOS_DIGITAL"); v.ID != id {
		t.Fatal("ID changed with a new folder of the same camera")
	}
	if l[1].ID == id {
		t.Fatal("two devices with one ID")
	}
	for n, ok := range map[string]bool{"a.HEIC": true, "b.cr3": true, "c.mp4": true, "d.txt": false, ".e.jpg": false, "f": false} {
		if IsMedia(n) != ok {
			t.Errorf("IsMedia(%s)", n)
		}
	}
}
