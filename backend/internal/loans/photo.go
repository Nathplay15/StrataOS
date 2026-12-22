package loans

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	_ "image/gif" // decoders of the photos
	"image/jpeg"
	_ "image/png"

	"strataos/internal/photos"
)

// Sizes of the stored copies of a photo (longest side, in pixels).
const (
	PhotoSize = 1280
	ThumbSize = 360
	// maxPixels: larger pictures are refused (memory of a small NAS).
	maxPixels = 60_000_000
)

// ErrPhotoFormat: the picture is not a JPEG, PNG or GIF.
var ErrPhotoFormat = errors.New("this picture cannot be read: use a JPEG or PNG photo")

// photoSem lets one photo be decoded at a time (a phone photo takes some
// 50 MB of memory while it is turned into the stored copies).
var photoSem = make(chan struct{}, 1)

// MakePhoto turns a picture sent by the browser into the stored photo and
// its small copy: upright (EXIF orientation), shrunk, JPEG, without its
// metadata (no place or camera kept).
func MakePhoto(src []byte) (photo, thumb []byte, err error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return nil, nil, ErrPhotoFormat
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxPixels || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, nil, errors.New("this picture is too large")
	}
	photoSem <- struct{}{}
	defer func() { <-photoSem }()
	if format == "jpeg" {
		if up, err := photos.EditJPEG(src, photos.Edit{}); err == nil {
			src = up
		}
	}
	img, _, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, nil, ErrPhotoFormat
	}
	big := shrink(img, PhotoSize)
	small := shrink(big, ThumbSize)
	var a, b bytes.Buffer
	if err := jpeg.Encode(&a, big, &jpeg.Options{Quality: 84}); err != nil {
		return nil, nil, err
	}
	if err := jpeg.Encode(&b, small, &jpeg.Options{Quality: 80}); err != nil {
		return nil, nil, err
	}
	return a.Bytes(), b.Bytes(), nil
}

// shrink scales img down so that its longest side is at most max pixels
// (an average of up to 4×4 samples per pixel), on a white background
// (transparent PNG).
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
		sy := maxInt((y1-y0)/4, 1)
		for x := 0; x < nw; x++ {
			x0, x1 := b.Min.X+x*w/nw, b.Min.X+(x+1)*w/nw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			sx := maxInt((x1-x0)/4, 1)
			var r, g, bl, a, n uint64
			for yy := y0; yy < y1; yy += sy {
				for xx := x0; xx < x1; xx += sx {
					cr, cg, cb, ca := img.At(xx, yy).RGBA()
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
