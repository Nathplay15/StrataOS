package photos

import (
	"io"
	"regexp"

	"strataos/internal/sys"
	"strataos/internal/takeout"
)

// The position of an XMP sidecar ("IMG.jpg.xmp": Google Photos imports,
// digiKam, darktable), as an element or as an attribute.
var xmpLatRe = regexp.MustCompile(`exif:GPSLatitude(?:>|=")\s*([0-9.,\-]+[NSns]?)`)
var xmpLonRe = regexp.MustCompile(`exif:GPSLongitude(?:>|=")\s*([0-9.,\-]+[EWew]?)`)

// xmpGPS reads the position of the sidecar of a picture, if there is one.
func xmpGPS(p string) (float64, float64, bool) {
	f, _, err := sys.OpenRegularNoFollow(p + ".xmp")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 256<<10))
	if err != nil {
		return 0, 0, false
	}
	la, lo := xmpLatRe.FindSubmatch(b), xmpLonRe.FindSubmatch(b)
	if la == nil || lo == nil {
		return 0, 0, false
	}
	lat, ok1 := takeout.ParseXMPCoord(string(la[1]))
	lon, ok2 := takeout.ParseXMPCoord(string(lo[1]))
	if !ok1 || !ok2 || !validGPS(lat, lon) {
		return 0, 0, false
	}
	return lat, lon, true
}
