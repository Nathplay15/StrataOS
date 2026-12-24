package photos

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"strataos/internal/takeout"
)

// The position of an XMP sidecar (a Google Photos import) is read when the
// picture has none; a link named like a sidecar is not followed.
func TestXMPGPS(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "IMG_1.jpg")
	os.WriteFile(p, []byte("x"), 0o644)
	if _, _, ok := xmpGPS(p); ok {
		t.Fatal("no sidecar")
	}
	os.WriteFile(p+".xmp", takeout.XMP(takeout.Sidecar{Lat: 48.2, Lon: -4.5, HasPlace: true, Taken: time.Unix(1, 0)}, false), 0o644)
	la, lo, ok := xmpGPS(p)
	if !ok || la < 48.19 || la > 48.21 || lo > -4.49 || lo < -4.51 {
		t.Fatalf("%v %v %v", la, lo, ok)
	}
	os.WriteFile(filepath.Join(dir, "b.jpg.xmp"), []byte(`<rdf:Description exif:GPSLatitude="43,42.0N" exif:GPSLongitude="7,15.6E"/>`), 0o644)
	if la, lo, ok := xmpGPS(filepath.Join(dir, "b.jpg")); !ok || la < 43.69 || lo < 7.25 {
		t.Fatalf("attributes: %v %v %v", la, lo, ok)
	}
	os.Symlink(p+".xmp", filepath.Join(dir, "c.jpg.xmp"))
	if _, _, ok := xmpGPS(filepath.Join(dir, "c.jpg")); ok {
		t.Fatal("link followed")
	}
}
