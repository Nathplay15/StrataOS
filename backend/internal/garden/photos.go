package garden

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	_ "image/gif" // decoders of the photos
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"strataos/internal/photos"
)

// PhotoTypes are the photo formats kept (never SVG: it can hold scripts).
var PhotoTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true, "image/gif": true}

// Of says what a photo belongs to.
type Of string

const (
	OfPlant Of = "plant"
	OfEntry Of = "entry"
)

func (s *Store) photoPath(pid string) string { return filepath.Join(s.dir, "photos", pid) }

// photosOf finds the photos of a plant or an entry w may read (s.mu held);
// edit also checks that w may add or remove its photos.
func (s *Store) photosOf(w Who, of Of, id string, edit bool) (*[]Photo, string, int, error) {
	switch of {
	case OfPlant:
		p, err := s.d.readPlant(w, id)
		if err == nil && edit && !p.CanEdit(w) {
			err = ErrReadOnly
		}
		if err != nil {
			return nil, "", 0, err
		}
		return &p.Photos, p.Owner, MaxPlantPics, nil
	case OfEntry:
		e, _, err := s.d.readEntry(w, id)
		if err == nil && edit && e.Owner != w.User {
			err = ErrOwner
		}
		if err != nil {
			return nil, "", 0, err
		}
		return &e.Photos, e.Owner, MaxEntryPics, nil
	}
	return nil, "", 0, ErrNotFound
}

// PhotoOwner is the account whose space a new photo of a plant or an entry
// w may change takes.
func (s *Store) PhotoOwner(w Who, of Of, id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, owner, _, err := s.photosOf(w, of, id, true)
	return owner, err
}

// AddPhoto stores a photo of a plant (or entry) w may change. ctype is the
// type found from the content (one of PhotoTypes); at most max bytes are
// read. quota checks the space of the owner.
func (s *Store) AddPhoto(w Who, of Of, id, ctype string, rd io.Reader, max int64, quota func(add int64) error) (Photo, error) {
	if !PhotoTypes[ctype] {
		return Photo{}, ErrNotImage
	}
	s.mu.Lock()
	list, _, limit, err := s.photosOf(w, of, id, true)
	if err == nil && len(*list) >= limit {
		err = invalid("There are already {0} photos here.", limit)
	}
	s.mu.Unlock()
	if err != nil {
		return Photo{}, err
	}
	p := Photo{ID: newID(), Type: ctype, Added: time.Now().UTC().Truncate(time.Second), By: w.User}
	path := s.photoPath(p.ID)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Photo{}, err
	}
	n, err := io.Copy(f, io.LimitReader(rd, max+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = invalid("The photo is too large ({0} MB at most).", max>>20)
	}
	if err == nil && n == 0 {
		err = invalid("The photo is empty.")
	}
	if err == nil && quota != nil {
		err = quota(n)
	}
	if err != nil {
		_ = os.Remove(path)
		return Photo{}, err
	}
	p.Size = n
	err = s.change(func(d *Data) error {
		list, _, limit, err := s.photosOf(w, of, id, true)
		if err != nil {
			return err
		}
		if len(*list) >= limit {
			return invalid("There are already {0} photos here.", limit)
		}
		*list = append(*list, p)
		return nil
	})
	if err != nil {
		_ = os.Remove(path)
		return Photo{}, err
	}
	s.makeThumb(p)
	return p, nil
}

// thumbs: small copies made at once (each decodes a whole photo).
var thumbSlots = make(chan struct{}, 2)

// makeThumb writes the small copy of a photo (JPEG, PNG or GIF), when it
// can be made; the lists show the photo itself otherwise.
func (s *Store) makeThumb(p Photo) {
	if s.thumbs == nil || p.Type == "image/webp" {
		return
	}
	thumbSlots <- struct{}{}
	defer func() { <-thumbSlots }()
	src, err := os.ReadFile(s.photoPath(p.ID))
	if err != nil {
		return
	}
	small, err := s.thumbs(src)
	if err != nil {
		return
	}
	tmp := s.photoPath(p.ID) + ".t.tmp"
	if os.WriteFile(tmp, small, 0o600) == nil {
		_ = os.Rename(tmp, s.photoPath(p.ID)+".t")
	}
}

// OpenPhoto opens a photo of a plant or an entry w may read; thumb asks for
// its small copy (a JPEG; the photo itself when it has none).
func (s *Store) OpenPhoto(w Who, of Of, id, pid string, thumb bool) (*os.File, Photo, error) {
	s.mu.Lock()
	list, _, _, err := s.photosOf(w, of, id, false)
	var p Photo
	if err == nil {
		i := slices.IndexFunc(*list, func(x Photo) bool { return x.ID == pid })
		if i < 0 {
			err = ErrNotFound
		} else {
			p = (*list)[i]
		}
	}
	s.mu.Unlock()
	if err != nil {
		return nil, Photo{}, err
	}
	if thumb {
		if f, err := os.Open(s.photoPath(p.ID) + ".t"); err == nil {
			p.Type = "image/jpeg"
			return f, p, nil
		}
	}
	f, err := os.Open(s.photoPath(p.ID))
	if err != nil {
		return nil, Photo{}, ErrNotFound
	}
	return f, p, nil
}

// RemovePhoto deletes a photo of a plant or an entry w may change.
func (s *Store) RemovePhoto(w Who, of Of, id, pid string) error {
	var gone Photo
	err := s.change(func(d *Data) error {
		list, _, _, err := s.photosOf(w, of, id, true)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(*list, func(x Photo) bool { return x.ID == pid })
		if i < 0 {
			return ErrNotFound
		}
		gone = (*list)[i]
		*list = slices.Delete(*list, i, i+1)
		return nil
	})
	if err == nil {
		s.removePhotoFiles([]Photo{gone})
	}
	return err
}

// SetCover makes a photo the first one (the one in the lists) of a plant w
// looks after.
func (s *Store) SetCover(w Who, id, pid string) (Plant, error) {
	var out Plant
	err := s.change(func(d *Data) error {
		p, err := d.editPlant(w, id)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(p.Photos, func(x Photo) bool { return x.ID == pid })
		if i < 0 {
			return ErrNotFound
		}
		ph := p.Photos[i]
		p.Photos = append([]Photo{ph}, slices.Delete(p.Photos, i, i+1)...)
		out = p.clone()
		return nil
	})
	return out, err
}

func (s *Store) removePhotoFiles(list []Photo) {
	for _, p := range list {
		if !idRe.MatchString(p.ID) {
			continue
		}
		_ = os.Remove(s.photoPath(p.ID))
		_ = os.Remove(s.photoPath(p.ID) + ".t")
	}
}

/* ---------- Small copies ---------- */

// ThumbSize is the longest side of the small copy of a photo, in pixels.
const ThumbSize = 480

// maxThumbPixels: larger pictures get no small copy (memory).
const maxThumbPixels = 60_000_000

// MakeThumb returns a small upright JPEG copy of a photo (JPEG, PNG or GIF).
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
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, shrink(img, ThumbSize), &jpeg.Options{Quality: 80}); err != nil {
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
			// At most 4×4 samples a pixel: enough for a small copy, and
			// fast on a large photo.
			sy0, sx0 := maxInt((y1-y0)/4, 1), maxInt((x1-x0)/4, 1)
			for sy := y0; sy < y1; sy += sy0 {
				for sx := x0; sx < x1; sx += sx0 {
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
