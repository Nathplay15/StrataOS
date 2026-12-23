package papers

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"image/color"
	"image/jpeg"
	"io"
)

// Limits of a scan made on a phone.
const (
	MaxPages     = 40
	MaxPageBytes = 12 << 20
	MaxPagePx    = 8000
)

// JPEGSize checks that b is a JPEG picture the PDF can hold (grey or
// colour) and returns its size in pixels.
func JPEGSize(b []byte) (w, h int, gray bool, err error) {
	if len(b) > MaxPageBytes {
		return 0, 0, false, invalid("a page is too large (%d MB at most)", MaxPageBytes>>20)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return 0, 0, false, invalid("a page is not a JPEG picture")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxPagePx || cfg.Height > MaxPagePx {
		return 0, 0, false, invalid("a page is too large (%d pixels at most)", MaxPagePx)
	}
	switch cfg.ColorModel {
	case color.GrayModel:
		gray = true
	case color.YCbCrModel:
	default:
		return 0, 0, false, invalid("a page uses an unsupported colour model")
	}
	return cfg.Width, cfg.Height, gray, nil
}

// WritePDF makes a PDF of JPEG pages: one picture per page, the page as
// wide as an A4 sheet and as tall as the picture needs. The pictures are
// stored as they are (no recompression).
func WritePDF(out io.Writer, pages [][]byte) error {
	if len(pages) == 0 {
		return errors.New("no page")
	}
	if len(pages) > MaxPages {
		return invalid("too many pages (%d at most)", MaxPages)
	}
	w := bufio.NewWriter(out)
	var off int64
	var offsets []int64
	put := func(s string) {
		n, _ := w.WriteString(s)
		off += int64(n)
	}
	obj := func(body string) {
		offsets = append(offsets, off)
		put(fmt.Sprintf("%d 0 obj\n%s\nendobj\n", len(offsets), body))
	}
	put("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	// 1: catalog, 2: page tree, then 3 objects per page (page, content, image).
	n := len(pages)
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	kids := ""
	for i := range n {
		kids += fmt.Sprintf("%d 0 R ", 3+3*i)
	}
	obj(fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", n, kids))
	const pageW = 595.0 // A4 width in points
	for i, b := range pages {
		pw, ph, gray, err := JPEGSize(b)
		if err != nil {
			return err
		}
		hpt := pageW * float64(ph) / float64(pw)
		content, img := 4+3*i, 5+3*i
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /XObject << /Im%d %d 0 R >> >> /Contents %d 0 R >>",
			pageW, hpt, i, img, content))
		draw := fmt.Sprintf("q %.2f 0 0 %.2f 0 0 cm /Im%d Do Q", pageW, hpt, i)
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(draw), draw))
		cs := "/DeviceRGB"
		if gray {
			cs = "/DeviceGray"
		}
		offsets = append(offsets, off)
		put(fmt.Sprintf("%d 0 obj\n<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n",
			len(offsets), pw, ph, cs, len(b)))
		k, _ := w.Write(b)
		off += int64(k)
		put("\nendstream\nendobj\n")
	}
	xref := off
	put(fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1))
	for _, o := range offsets {
		put(fmt.Sprintf("%010d 00000 n \n", o))
	}
	put(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref))
	return w.Flush()
}

// ThumbOK checks a small JPEG preview sent with a paper.
func ThumbOK(b []byte) bool {
	if len(b) == 0 || len(b) > 512<<10 {
		return false
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
	return err == nil && cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 1024 && cfg.Height <= 1024
}
