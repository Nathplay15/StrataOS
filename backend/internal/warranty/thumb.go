package warranty

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	_ "image/gif" // decoders of the photos
	"image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"

	"strataos/internal/photos"
)

// ThumbSize is the longest side of the small copy of a photo, in pixels.
const ThumbSize = 480

// maxThumbPixels: larger pictures get no small copy (memory).
const maxThumbPixels = 80_000_000

// MakeThumb returns a small upright JPEG copy of a photo (JPEG, PNG or
// GIF; other formats have none).
func MakeThumb(src []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxThumbPixels {
		return nil, errors.New("picture too large")
	}
	if format == "jpeg" {
		// Turned upright from its EXIF orientation (phone photos).
		if up, err := photos.EditJPEG(src, photos.Edit{}); err == nil {
			src = up
		}
	}
	img, _, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	small := shrink(img, ThumbSize)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, small, &jpeg.Options{Quality: 82}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// shrink scales img down (box filter) so that its longest side is at most
// max pixels, on a white background (transparent PNG).
func shrink(img image.Image, max int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	nw, nh := w, h
	if w >= h && w > max {
		nw, nh = max, h*max/w
	} else if h > w && h > max {
		nw, nh = w*max/h, max
	}
	nw, nh = maxInt(nw, 1), maxInt(nh, 1)
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		y0, y1 := b.Min.Y+y*h/nh, b.Min.Y+(y+1)*h/nh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < nw; x++ {
			x0, x1 := b.Min.X+x*w/nw, b.Min.X+(x+1)*w/nw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, a, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := img.At(sx, sy).RGBA()
					r, g, bl, a = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca)
					n++
				}
			}
			// Premultiplied colours over white.
			wa := 0xffff*n - a
			out.SetRGBA(x, y, color.RGBA{
				R: uint8((r + wa) / n >> 8), G: uint8((g + wa) / n >> 8), B: uint8((bl + wa) / n >> 8), A: 0xff,
			})
		}
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (s *Store) thumbPath(id, fid string) string { return filepath.Join(s.filesDir(id), fid+".t") }

// SetThumb stores the small copy of a photo of an item.
func (s *Store) SetThumb(id, fid string, data []byte) error {
	if !idRe.MatchString(id) || !idRe.MatchString(fid) {
		return ErrNotFound
	}
	s.mu.RLock()
	_, ok := s.m[id]
	s.mu.RUnlock()
	if !ok {
		return ErrNotFound
	}
	p := s.thumbPath(id, fid)
	if err := os.WriteFile(p+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

// Thumb returns the small copy of a photo of an item w may read (nil when
// it has none).
func (s *Store) Thumb(w Who, id, fid string) ([]byte, error) {
	s.mu.RLock()
	it, err := s.get(w, id)
	found := false
	if err == nil {
		for _, f := range it.Files {
			found = found || f.ID == fid
		}
	}
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	b, err := os.ReadFile(s.thumbPath(id, fid))
	if err != nil {
		return nil, nil
	}
	return b, nil
}

// Cover is the first photo of an item that has a small copy.
func (s *Store) Cover(w Who, it *Item) []byte {
	for _, f := range it.Files {
		if f.Kind != KindPhoto {
			continue
		}
		if b, err := s.Thumb(w, it.ID, f.ID); err == nil && b != nil {
			return b
		}
	}
	return nil
}
