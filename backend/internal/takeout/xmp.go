package takeout

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"os"
	"syscall"
	"time"
)

// writeXMP writes what Google Photos knew of a picture and a file cannot
// always hold (a description typed in Google Photos, a place set by hand,
// the people recognised) into an XMP sidecar next to it ("IMG.jpg.xmp", the
// name digiKam, darktable and Immich read). An existing sidecar is kept.
func writeXMP(rt *os.Root, rel string, sc Sidecar, dated bool) error {
	f, err := rt.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o664)
	if err != nil {
		return err
	}
	if _, err := f.Write(XMP(sc, dated)); err != nil {
		f.Close()
		_ = rt.Remove(rel)
		return err
	}
	return f.Close()
}

// XMP renders the sidecar of a picture.
func XMP(sc Sidecar, dated bool) []byte {
	esc := func(s string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	var b bytes.Buffer
	b.WriteString(`<?xpacket begin="` + "\ufeff" + `" id="W5M0MpCehiHzreSzNTczkc9d"?>` + "\n")
	b.WriteString(`<x:xmpmeta xmlns:x="adobe:ns:meta/">` + "\n")
	b.WriteString(` <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` + "\n")
	b.WriteString(`  <rdf:Description rdf:about=""` +
		` xmlns:dc="http://purl.org/dc/elements/1.1/"` +
		` xmlns:exif="http://ns.adobe.com/exif/1.0/"` +
		` xmlns:xmp="http://ns.adobe.com/xap/1.0/"` +
		` xmlns:photoshop="http://ns.adobe.com/photoshop/1.0/">` + "\n")
	if dated {
		fmt.Fprintf(&b, "   <exif:DateTimeOriginal>%s</exif:DateTimeOriginal>\n", sc.Taken.UTC().Format(time.RFC3339))
		fmt.Fprintf(&b, "   <photoshop:DateCreated>%s</photoshop:DateCreated>\n", sc.Taken.UTC().Format(time.RFC3339))
	}
	if sc.Description != "" {
		fmt.Fprintf(&b, "   <dc:description>\n    <rdf:Alt>\n     <rdf:li xml:lang=\"x-default\">%s</rdf:li>\n    </rdf:Alt>\n   </dc:description>\n", esc(sc.Description))
	}
	if len(sc.People) > 0 {
		b.WriteString("   <dc:subject>\n    <rdf:Bag>\n")
		for _, p := range sc.People {
			fmt.Fprintf(&b, "     <rdf:li>%s</rdf:li>\n", esc(p))
		}
		b.WriteString("    </rdf:Bag>\n   </dc:subject>\n")
	}
	if sc.HasPlace {
		fmt.Fprintf(&b, "   <exif:GPSLatitude>%s</exif:GPSLatitude>\n", xmpCoord(sc.Lat, 'N', 'S'))
		fmt.Fprintf(&b, "   <exif:GPSLongitude>%s</exif:GPSLongitude>\n", xmpCoord(sc.Lon, 'E', 'W'))
	}
	if sc.Favorite {
		b.WriteString("   <xmp:Rating>5</xmp:Rating>\n")
	}
	b.WriteString("  </rdf:Description>\n </rdf:RDF>\n</x:xmpmeta>\n<?xpacket end=\"w\"?>\n")
	return b.Bytes()
}

// xmpCoord writes a coordinate the XMP way: "48,51.4012N".
func xmpCoord(v float64, pos, neg byte) string {
	ref := pos
	if v < 0 {
		ref, v = neg, -v
	}
	deg := math.Floor(v)
	return fmt.Sprintf("%d,%.6f%c", int(deg), (v-deg)*60, ref)
}

// ParseXMPCoord reads a coordinate written "48,51.4012N" (or
// "48,51,24N", or a plain signed decimal).
func ParseXMPCoord(s string) (float64, bool) {
	if s == "" {
		return 0, false
	}
	sign := 1.0
	switch s[len(s)-1] {
	case 'S', 's', 'W', 'w':
		sign, s = -1, s[:len(s)-1]
	case 'N', 'n', 'E', 'e':
		s = s[:len(s)-1]
	}
	var d, m, sec float64
	switch n, _ := fmt.Sscanf(s, "%g,%g,%g", &d, &m, &sec); n {
	case 1, 2, 3:
	default:
		return 0, false
	}
	if d < 0 {
		sign, d = -sign, -d
	}
	if m < 0 || m >= 60 || sec < 0 || sec >= 60 {
		return 0, false
	}
	return sign * (d + m/60 + sec/3600), true
}
