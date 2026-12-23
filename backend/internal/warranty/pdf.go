package warranty

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"golang.org/x/text/encoding/charmap"
)

// A small PDF writer, enough for the inventory list: text in the standard
// Helvetica fonts (no font file to embed, Western European characters),
// lines, grey boxes and JPEG pictures. A4 portrait, coordinates in points
// from the top left corner.

const (
	pageW = 595.28
	pageH = 841.89
)

type pdfImage struct {
	jpeg []byte
	w, h int
}

type pdfPage struct {
	buf    bytes.Buffer
	images []int // indexes in pdfDoc.images used by the page
}

type pdfDoc struct {
	pages  []*pdfPage
	images []pdfImage
}

func (d *pdfDoc) newPage() *pdfPage {
	p := &pdfPage{}
	d.pages = append(d.pages, p)
	return p
}

// addImage registers a JPEG picture (RGB) and returns its index.
func (d *pdfDoc) addImage(jpeg []byte, w, h int) int {
	d.images = append(d.images, pdfImage{jpeg: jpeg, w: w, h: h})
	return len(d.images) - 1
}

// pdfText encodes a text in Windows-1252 (what the standard fonts show),
// characters it lacks become "?", and escapes it for a PDF string.
func pdfText(s string) string {
	var b strings.Builder
	enc := charmap.Windows1252.NewEncoder()
	for _, r := range s {
		var c byte = '?'
		if r < 0x80 {
			c = byte(r)
		} else if x, err := enc.Bytes([]byte(string(r))); err == nil && len(x) == 1 {
			c = x[0]
		}
		switch c {
		case '\\', '(', ')':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\n', '\r', '\t':
			b.WriteByte(' ')
		default:
			if c < 0x20 {
				c = ' '
			}
			b.WriteByte(c)
		}
	}
	return b.String()
}

// Encodable reports whether the standard fonts can show every character
// of s.
func Encodable(s string) bool {
	enc := charmap.Windows1252.NewEncoder()
	for _, r := range s {
		if r < 0x80 {
			continue
		}
		if x, err := enc.Bytes([]byte(string(r))); err != nil || len(x) != 1 {
			return false
		}
	}
	return true
}

func f2(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

// text writes s at (x, y) (y: the baseline from the top).
func (p *pdfPage) text(x, y, size float64, bold bool, gray float64, s string) {
	font := "F1"
	if bold {
		font = "F2"
	}
	fmt.Fprintf(&p.buf, "BT %s g /%s %s Tf %s %s Td (%s) Tj ET\n", f2(gray), font, f2(size), f2(x), f2(pageH-y), pdfText(s))
}

// line draws a line.
func (p *pdfPage) line(x1, y1, x2, y2, width, gray float64) {
	fmt.Fprintf(&p.buf, "%s G %s w %s %s m %s %s l S\n", f2(gray), f2(width), f2(x1), f2(pageH-y1), f2(x2), f2(pageH-y2))
}

// box fills a rectangle (top left x, y).
func (p *pdfPage) box(x, y, w, h, gray float64) {
	fmt.Fprintf(&p.buf, "%s g %s %s %s %s re f\n", f2(gray), f2(x), f2(pageH-y-h), f2(w), f2(h))
}

// image draws picture i in the box (top left x, y), keeping its ratio.
func (p *pdfPage) image(d *pdfDoc, i int, x, y, w, h float64) {
	im := d.images[i]
	r := min(w/float64(im.w), h/float64(im.h))
	dw, dh := float64(im.w)*r, float64(im.h)*r
	x += (w - dw) / 2
	y += (h - dh) / 2
	p.images = append(p.images, i)
	fmt.Fprintf(&p.buf, "q %s 0 0 %s %s %s cm /Im%d Do Q\n", f2(dw), f2(dh), f2(x), f2(pageH-y-dh), i)
}

// write produces the document.
func (d *pdfDoc) write(w io.Writer, title string) error {
	var out bytes.Buffer
	var offsets []int
	obj := func(body string) int {
		offsets = append(offsets, out.Len())
		n := len(offsets)
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", n, body)
		return n
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	// 1 catalog, 2 pages, 3 and 4 fonts, 5 info: written first, the page
	// objects follow.
	nPages := len(d.pages)
	firstImage := 6
	firstPage := firstImage + len(d.images)
	kids := make([]string, nPages)
	for i := range d.pages {
		kids[i] = fmt.Sprintf("%d 0 R", firstPage+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), nPages))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	obj(fmt.Sprintf("<< /Title (%s) /Producer (StrataOS) >>", pdfText(title)))
	for _, im := range d.images {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n",
			len(offsets), im.w, im.h, len(im.jpeg))
		out.Write(im.jpeg)
		out.WriteString("\nendstream\nendobj\n")
	}
	for i, p := range d.pages {
		var xo strings.Builder
		seen := map[int]bool{}
		for _, k := range p.images {
			if !seen[k] {
				seen[k] = true
				fmt.Fprintf(&xo, " /Im%d %d 0 R", k, firstImage+k)
			}
		}
		res := "<< /Font << /F1 3 0 R /F2 4 0 R >>"
		if xo.Len() > 0 {
			res += " /XObject <<" + xo.String() + " >>"
		}
		res += " >>"
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %s %s] /Resources %s /Contents %d 0 R >>", f2(pageW), f2(pageH), res, firstPage+2*i+1))
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n<< /Length %d >>\nstream\n", len(offsets), p.buf.Len())
		out.Write(p.buf.Bytes())
		out.WriteString("endstream\nendobj\n")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	_, err := w.Write(out.Bytes())
	return err
}

// Widths of the characters 32 to 126 of Helvetica and Helvetica-Bold
// (thousandths of the font size); other characters use the width of their
// letter without accent, else 556.
var helvW = [95]int{
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
}

var helvBoldW = [95]int{
	278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
	975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
	333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
	611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584,
}

// textWidth is the width of s in points.
func textWidth(s string, size float64, bold bool) float64 {
	tab := &helvW
	if bold {
		tab = &helvBoldW
	}
	total := 0
	for _, r := range s {
		if r >= 0x80 {
			if f := []rune(Fold(string(r))); len(f) == 1 && f[0] < 0x80 {
				r = f[0]
			}
		}
		if r >= 32 && r <= 126 {
			total += tab[r-32]
		} else {
			total += 556
		}
	}
	return float64(total) * size / 1000
}

// fit shortens s with "…" to fit in width points.
func fit(s string, width, size float64, bold bool) string {
	if textWidth(s, size, bold) <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && textWidth(string(r)+"…", size, bold) > width {
		r = r[:len(r)-1]
	}
	return strings.TrimSpace(string(r)) + "…"
}

// wrap cuts s in lines of at most width points (at most max lines, the
// last one shortened with "…").
func wrap(s string, width, size float64, bold bool, max int) []string {
	var lines []string
	cur := ""
	words := strings.Fields(s)
	for i, w := range words {
		next := w
		if cur != "" {
			next = cur + " " + w
		}
		if textWidth(next, size, bold) <= width || cur == "" {
			cur = next
			continue
		}
		lines = append(lines, cur)
		cur = w
		if len(lines) == max-1 {
			cur = strings.Join(words[i:], " ")
			break
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	if len(lines) > max {
		lines = lines[:max]
	}
	for i, l := range lines {
		if textWidth(l, size, bold) > width {
			lines[i] = fit(l, width, size, bold)
		}
	}
	return lines
}
