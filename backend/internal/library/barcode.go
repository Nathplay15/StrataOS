package library

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif" // decoders of the photos of a barcode
	_ "image/jpeg"
	_ "image/png"
	"math"
)

// Reading the barcode of a book (EAN-13, its ISBN), a game or a film
// (EAN-13, EAN-8, UPC-A) on a photo taken with a phone, for the browsers
// that cannot read it themselves (no BarcodeDetector, as on iPhones). The
// photo is scanned along many lines, across and down, both ways; a code
// is the one whose guards, digits and check digit all agree.

// ErrNoBarcode: no barcode could be read on the photo.
var ErrNoBarcode = errors.New("no barcode found on the photo: take it closer, straight on and well lit")

// maxScanPixels: larger pictures are refused (memory of a small NAS).
const maxScanPixels = 60_000_000

// scanSem lets one photo be read at a time.
var scanSem = make(chan struct{}, 1)

// ReadBarcode finds the barcode on a photo (JPEG, PNG or GIF) and returns
// its digits (EAN-13 or EAN-8; a UPC-A as its EAN-13).
func ReadBarcode(src []byte) (string, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return "", errors.New("this picture cannot be read: use a JPEG or PNG photo")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxScanPixels {
		return "", errors.New("this picture is too large")
	}
	scanSem <- struct{}{}
	defer func() { <-scanSem }()
	img, _, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return "", errors.New("this picture cannot be read: use a JPEG or PNG photo")
	}
	if c := DecodeImage(img); c != "" {
		return c, nil
	}
	return "", ErrNoBarcode
}

// gray is a luminance picture, shrunk to scanSize at most.
type gray struct {
	w, h int
	p    []uint8
}

const scanSize = 1600

func toGray(img image.Image) *gray {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	step := 1
	for w/step > scanSize || h/step > scanSize {
		step++
	}
	g := &gray{w: w / step, h: h / step}
	g.p = make([]uint8, g.w*g.h)
	for y := range g.h {
		for x := range g.w {
			r, gg, bb, _ := img.At(b.Min.X+x*step, b.Min.Y+y*step).RGBA()
			g.p[y*g.w+x] = uint8((299*r + 587*gg + 114*bb) / 1000 >> 8)
		}
	}
	return g
}

// DecodeImage returns the barcode found on img ("" none).
func DecodeImage(img image.Image) string {
	g := toGray(img)
	votes := map[string]int{}
	best, bestN := "", 0
	add := func(line []uint8) {
		for _, rev := range []bool{false, true} {
			l := line
			if rev {
				l = reversed(line)
			}
			if c := decodeLine(l); c != "" {
				votes[c]++
				if votes[c] > bestN {
					best, bestN = c, votes[c]
				}
			}
		}
	}
	const lines = 48
	row := make([]uint8, g.w)
	for i := 1; i < lines; i++ {
		y := g.h * i / lines
		copy(row, g.p[y*g.w:(y+1)*g.w])
		add(row)
	}
	col := make([]uint8, g.h)
	for i := 1; i < lines; i++ {
		x := g.w * i / lines
		for y := range g.h {
			col[y] = g.p[y*g.w+x]
		}
		add(col)
	}
	return best
}

func reversed(in []uint8) []uint8 {
	out := make([]uint8, len(in))
	for i, v := range in {
		out[len(in)-1-i] = v
	}
	return out
}

// runs binarizes a scan line (a threshold that follows the light along
// the line) and returns the widths of its runs, the first being dark.
func runs(line []uint8) []float64 {
	n := len(line)
	if n < 60 {
		return nil
	}
	// Prefix sums for a moving average.
	sum := make([]int, n+1)
	for i, v := range line {
		sum[i+1] = sum[i] + int(v)
	}
	win := max(n/12, 8)
	lo, hi := 255, 0
	for _, v := range line {
		lo, hi = min(lo, int(v)), max(hi, int(v))
	}
	if hi-lo < 40 {
		return nil // no contrast
	}
	dark := make([]bool, n)
	for i := range n {
		a, b := max(0, i-win), min(n, i+win+1)
		mean := (sum[b] - sum[a]) / (b - a)
		// Flat white or flat black areas: the mean alone would split noise.
		th := (mean + (lo+hi)/2) / 2
		dark[i] = int(line[i]) < th
	}
	var out []float64
	i := 0
	for i < n && !dark[i] {
		i++
	}
	for i < n {
		j := i
		for j < n && dark[j] == dark[i] {
			j++
		}
		out = append(out, float64(j-i))
		i = j
	}
	return out
}

// lWidths are the run widths (in modules) of the L code of each digit; a
// G code is the same reversed, an R code the same.
var lWidths = [10][4]float64{
	{3, 2, 1, 1}, {2, 2, 2, 1}, {2, 1, 2, 2}, {1, 4, 1, 1}, {1, 1, 3, 2},
	{1, 2, 3, 1}, {1, 1, 1, 4}, {1, 3, 1, 2}, {1, 2, 1, 3}, {3, 1, 1, 2},
}

// firstDigit: the L/G pattern of the left half (1 = G) gives the first
// digit of an EAN-13.
var firstDigit = map[int]int{
	0b000000: 0, 0b001011: 1, 0b001101: 2, 0b001110: 3, 0b010011: 4,
	0b011001: 5, 0b011100: 6, 0b010101: 7, 0b010110: 8, 0b011010: 9,
}

// digit decodes 4 runs; g reports a G code. ok is false when no digit is
// close enough.
func digit(r []float64, allowG bool) (d int, g bool, ok bool) {
	s := r[0] + r[1] + r[2] + r[3]
	if s <= 0 {
		return 0, false, false
	}
	best := math.MaxFloat64
	second := math.MaxFloat64
	for n := range 10 {
		for _, rev := range []bool{false, true} {
			if rev && !allowG {
				continue
			}
			var e float64
			for k := range 4 {
				w := lWidths[n][k]
				if rev {
					w = lWidths[n][3-k]
				}
				e += math.Abs(r[k]*7/s - w)
			}
			if e < best {
				second = best
				best, d, g = e, n, rev
			} else if e < second {
				second = e
			}
		}
	}
	// Close to a pattern, and clearly closer than to any other.
	return d, g, best < 1.6 && second-best > 0.25
}

// guard checks that runs are each about one module wide.
func guard(r []float64, module float64) bool {
	for _, w := range r {
		if w < module*0.4 || w > module*2.0 {
			return false
		}
	}
	return true
}

// decodeLine finds an EAN-13 (or UPC-A) or EAN-8 on the runs of a line.
func decodeLine(line []uint8) string {
	rs := runs(line)
	// Runs start dark: every even index is a bar.
	for i := 0; i+3 <= len(rs); i += 2 {
		if c := ean13At(rs, i); c != "" {
			return c
		}
		if c := ean8At(rs, i); c != "" {
			return c
		}
	}
	return ""
}

// quiet reports whether the space before the start (or after the end) is
// wide enough to be the quiet zone of a barcode (or the line's edge).
func quiet(rs []float64, i int, module float64) bool {
	if i < 0 || i >= len(rs) {
		return true
	}
	return rs[i] >= module*3
}

func ean13At(rs []float64, i int) string {
	const n = 59 // 3 + 6×4 + 5 + 6×4 + 3
	if i+n > len(rs) {
		return ""
	}
	r := rs[i : i+n]
	var total float64
	for _, w := range r {
		total += w
	}
	module := total / 95
	if module < 0.8 || !guard(r[0:3], module) || !guard(r[27:32], module) || !guard(r[56:59], module) {
		return ""
	}
	if !quiet(rs, i-1, module) || !quiet(rs, i+n, module) {
		return ""
	}
	var digits [13]byte
	parity := 0
	for k := range 6 {
		d, g, ok := digit(r[3+4*k:7+4*k], true)
		if !ok {
			return ""
		}
		digits[1+k] = byte('0' + d)
		if g {
			parity |= 1 << (5 - k)
		}
	}
	first, ok := firstDigit[parity]
	if !ok {
		return ""
	}
	digits[0] = byte('0' + first)
	for k := range 6 {
		d, _, ok := digit(r[32+4*k:36+4*k], false)
		if !ok {
			return ""
		}
		digits[7+k] = byte('0' + d)
	}
	c := string(digits[:])
	if !validEAN(c) {
		return ""
	}
	return c
}

func ean8At(rs []float64, i int) string {
	const n = 43 // 3 + 4×4 + 5 + 4×4 + 3
	if i+n > len(rs) {
		return ""
	}
	r := rs[i : i+n]
	var total float64
	for _, w := range r {
		total += w
	}
	module := total / 67
	if module < 0.8 || !guard(r[0:3], module) || !guard(r[19:24], module) || !guard(r[40:43], module) {
		return ""
	}
	if !quiet(rs, i-1, module) || !quiet(rs, i+n, module) {
		return ""
	}
	var digits [8]byte
	for k := range 4 {
		d, _, ok := digit(r[3+4*k:7+4*k], false)
		if !ok {
			return ""
		}
		digits[k] = byte('0' + d)
	}
	for k := range 4 {
		d, _, ok := digit(r[24+4*k:28+4*k], false)
		if !ok {
			return ""
		}
		digits[4+k] = byte('0' + d)
	}
	c := string(digits[:])
	if !validEAN(c) {
		return ""
	}
	return c
}
