// Package camfaces is the face recognition of the surveillance cameras
// (0.21): opt-in, per camera, 100 % on the NAS. The faces found by the
// local detection (internal/detect: YuNet and SFace) are compared with the
// people the administrator named; the faces not recognized are kept a
// while as "unknown" so they can be named. Everything lives in one folder
// (/var/lib/strata/faces, root only, 0700): the embeddings and names in
// faces.json, a small picture per face in thumbs/. The folder is not part
// of the configuration backup nor of the system disk backup, nothing reads
// it but the Surveillance app, and it is deleted when face recognition is
// turned off. The faces of a camera go when it is turned off for that
// camera or the camera is removed.
package camfaces

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/detect"
	"strataos/internal/sys"
)

// Dir is where the face data lives (a variable for tests).
var Dir = "/var/lib/strata/faces"

// Threshold is the cosine similarity of two SFace embeddings above which
// they are the same person (SFace's own threshold is 0.363; a bit above it
// for camera pictures, often worse than photos).
const Threshold = 0.40

// Limits: unknown faces kept, their age, samples per person and per
// unknown face.
const (
	MaxUnknown        = 60
	UnknownDays       = 30
	MaxSamples        = 20
	maxUnknownSamples = 5
	maxPeople         = 100
)

// PhotoCamera is the camera of the faces taught from an uploaded photo.
const PhotoCamera = "photo"

// Sample is one face embedding of a person, with the camera it came from.
type Sample struct {
	Camera string    `json:"camera"`
	At     time.Time `json:"at"`
	Emb    []byte    `json:"emb"` // int8 values
}

// Person is someone the administrator named.
type Person struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Samples   []Sample  `json:"samples"`
	LastSeen  time.Time `json:"lastSeen,omitzero"`
	CreatedAt time.Time `json:"createdAt"`
}

// Unknown is a face seen and not recognized (the same face seen again is
// counted on the same entry).
type Unknown struct {
	ID      string    `json:"id"`
	Camera  string    `json:"camera"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
	Count   int       `json:"count"`
	Samples []Sample  `json:"samples"`
}

type data struct {
	People  []*Person  `json:"people"`
	Unknown []*Unknown `json:"unknown"`
}

var mu sync.Mutex

func file() string { return filepath.Join(Dir, "faces.json") }

func thumb(id string) string { return filepath.Join(Dir, "thumbs", id+".jpg") }

func load() data {
	var d data
	if b, err := os.ReadFile(file()); err == nil {
		_ = json.Unmarshal(b, &d)
	}
	return d
}

func save(d data) error {
	if err := os.MkdirAll(filepath.Join(Dir, "thumbs"), 0o700); err != nil {
		return err
	}
	_ = os.Chmod(Dir, 0o700)
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return sys.WriteFileAtomic(file(), b, 0o600)
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func toBytes(e []int8) []byte {
	b := make([]byte, len(e))
	for i, v := range e {
		b[i] = byte(v)
	}
	return b
}

// Similarity is the cosine similarity of two quantized embeddings.
func Similarity(a, b []byte) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return -1
	}
	var dot, na, nb float64
	for i := range a {
		x, y := float64(int8(a[i])), float64(int8(b[i]))
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return -1
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

func best(samples []Sample, emb []byte) float64 {
	b := -1.0
	for _, s := range samples {
		b = max(b, Similarity(s.Emb, emb))
	}
	return b
}

// Identified is the outcome of one picture: the people recognized and the
// faces not recognized (with the ids of their unknown entries).
type Identified struct {
	Known   []string `json:"known"`
	Unknown []string `json:"unknown"`
}

// Identify compares the faces of a picture with the people named, records
// the unknown ones (with a small picture each; learn false: nothing is
// recorded, for a check) and returns who was seen.
func Identify(camera string, at time.Time, faces []detect.Face, picture []byte, learn bool) (Identified, error) {
	out := Identified{Known: []string{}, Unknown: []string{}}
	if len(faces) == 0 {
		return out, nil
	}
	mu.Lock()
	defer mu.Unlock()
	d := load()
	prune(&d, at)
	var img image.Image
	for _, f := range faces {
		emb := toBytes(f.Emb)
		var who *Person
		sim := Threshold
		for _, p := range d.People {
			if s := best(p.Samples, emb); s >= sim {
				who, sim = p, s
			}
		}
		if who != nil {
			who.LastSeen = at
			if !slices.Contains(out.Known, who.Name) {
				out.Known = append(out.Known, who.Name)
			}
			continue
		}
		var u *Unknown
		sim = Threshold
		for _, x := range d.Unknown {
			if s := best(x.Samples, emb); s >= sim {
				u, sim = x, s
			}
		}
		if !learn {
			id := "new"
			if u != nil {
				id = u.ID
			}
			out.Unknown = append(out.Unknown, id)
			continue
		}
		if u == nil {
			u = &Unknown{ID: newID(), Camera: camera, First: at}
			d.Unknown = append(d.Unknown, u)
			if img == nil {
				img, _ = jpeg.Decode(bytes.NewReader(picture))
			}
			if img != nil {
				if err := os.MkdirAll(filepath.Join(Dir, "thumbs"), 0o700); err == nil {
					_ = os.WriteFile(thumb(u.ID), Thumbnail(img, f.Box), 0o600)
				}
			}
		}
		u.Last = at
		u.Count++
		if len(u.Samples) < maxUnknownSamples {
			u.Samples = append(u.Samples, Sample{Camera: camera, At: at, Emb: emb})
		}
		if !slices.Contains(out.Unknown, u.ID) {
			out.Unknown = append(out.Unknown, u.ID)
		}
	}
	if !learn {
		return out, nil
	}
	// The oldest unknown faces go first when there are too many.
	if len(d.Unknown) > MaxUnknown {
		slices.SortFunc(d.Unknown, func(a, b *Unknown) int { return b.Last.Compare(a.Last) })
		for _, u := range d.Unknown[MaxUnknown:] {
			_ = os.Remove(thumb(u.ID))
		}
		d.Unknown = d.Unknown[:MaxUnknown]
	}
	return out, save(d)
}

func prune(d *data, now time.Time) {
	d.Unknown = slices.DeleteFunc(d.Unknown, func(u *Unknown) bool {
		if now.Sub(u.Last) > UnknownDays*24*time.Hour {
			_ = os.Remove(thumb(u.ID))
			return true
		}
		return false
	})
}

// Thumbnail cuts the face (with a margin) out of the picture, at most
// 160 pixels wide, as JPEG.
func Thumbnail(img image.Image, b detect.Box) []byte {
	r := img.Bounds()
	w, h := float64(r.Dx()), float64(r.Dy())
	x0 := r.Min.X + int(max(0, (b.X-b.W*0.25)*w))
	y0 := r.Min.Y + int(max(0, (b.Y-b.H*0.25)*h))
	x1 := r.Min.X + int(min(1, (b.X+b.W*1.25))*w)
	y1 := r.Min.Y + int(min(1, (b.Y+b.H*1.25))*h)
	if x1-x0 < 2 || y1-y0 < 2 {
		return nil
	}
	cw, ch := x1-x0, y1-y0
	scale := max(1, (cw+159)/160)
	out := image.NewRGBA(image.Rect(0, 0, max(1, cw/scale), max(1, ch/scale)))
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			var rs, gs, bs, n uint32
			for dy := range scale {
				for dx := range scale {
					cr, cg, cb, _ := img.At(x0+x*scale+dx, y0+y*scale+dy).RGBA()
					rs, gs, bs, n = rs+cr, gs+cg, bs+cb, n+1
				}
			}
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = uint8(rs/n>>8), uint8(gs/n>>8), uint8(bs/n>>8), 255
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, out, &jpeg.Options{Quality: 82})
	return buf.Bytes()
}

// PersonView and UnknownView are what the interface shows.
type PersonView struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Samples   int        `json:"samples"`
	Cameras   []string   `json:"cameras"`
	LastSeen  *time.Time `json:"lastSeen,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

type UnknownView struct {
	ID     string    `json:"id"`
	Camera string    `json:"camera"`
	First  time.Time `json:"first"`
	Last   time.Time `json:"last"`
	Count  int       `json:"count"`
}

// List returns the people (by name) and the unknown faces (newest first).
func List() ([]PersonView, []UnknownView) {
	mu.Lock()
	d := load()
	mu.Unlock()
	people, unknown := []PersonView{}, []UnknownView{}
	for _, p := range d.People {
		v := PersonView{ID: p.ID, Name: p.Name, Samples: len(p.Samples), Cameras: []string{}, CreatedAt: p.CreatedAt}
		if !p.LastSeen.IsZero() {
			t := p.LastSeen
			v.LastSeen = &t
		}
		for _, s := range p.Samples {
			if !slices.Contains(v.Cameras, s.Camera) {
				v.Cameras = append(v.Cameras, s.Camera)
			}
		}
		people = append(people, v)
	}
	slices.SortFunc(people, func(a, b PersonView) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	for _, u := range d.Unknown {
		unknown = append(unknown, UnknownView{ID: u.ID, Camera: u.Camera, First: u.First, Last: u.Last, Count: u.Count})
	}
	slices.SortFunc(unknown, func(a, b UnknownView) int { return b.Last.Compare(a.Last) })
	return people, unknown
}

// ErrNotFound: no such person or face.
var ErrNotFound = errors.New("not found")

// ValidName checks a person's name.
func ValidName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 60 || strings.ContainsFunc(name, func(c rune) bool { return c < 0x20 || c == 0x7f }) {
		return "", errors.New("the name must have 1 to 60 characters")
	}
	return name, nil
}

// Name gives a name to an unknown face: it joins the person of that name
// (any case), or becomes a new person. Returns the person's id.
func Name(unknownID, name string) (string, error) {
	name, err := ValidName(name)
	if err != nil {
		return "", err
	}
	mu.Lock()
	defer mu.Unlock()
	d := load()
	i := slices.IndexFunc(d.Unknown, func(u *Unknown) bool { return u.ID == unknownID })
	if i < 0 {
		return "", ErrNotFound
	}
	u := d.Unknown[i]
	d.Unknown = slices.Delete(d.Unknown, i, i+1)
	var p *Person
	for _, x := range d.People {
		if strings.EqualFold(x.Name, name) {
			p = x
		}
	}
	if p == nil {
		if len(d.People) >= maxPeople {
			return "", errors.New("at most 100 people")
		}
		p = &Person{ID: newID(), Name: name, CreatedAt: time.Now()}
		d.People = append(d.People, p)
		_ = os.Rename(thumb(u.ID), thumb(p.ID))
	} else {
		_ = os.Remove(thumb(u.ID))
	}
	p.Samples = append(p.Samples, u.Samples...)
	if len(p.Samples) > MaxSamples {
		p.Samples = p.Samples[len(p.Samples)-MaxSamples:]
	}
	p.LastSeen = u.Last
	return p.ID, save(d)
}

// Rename changes a person's name.
func Rename(id, name string) error {
	name, err := ValidName(name)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	d := load()
	for _, p := range d.People {
		if p.ID != id && strings.EqualFold(p.Name, name) {
			return errors.New("someone already has this name")
		}
	}
	for _, p := range d.People {
		if p.ID == id {
			p.Name = name
			return save(d)
		}
	}
	return ErrNotFound
}

// Delete forgets a person or an unknown face (its embeddings and picture).
func Delete(id string) error {
	mu.Lock()
	defer mu.Unlock()
	d := load()
	n := len(d.People) + len(d.Unknown)
	d.People = slices.DeleteFunc(d.People, func(p *Person) bool { return p.ID == id })
	d.Unknown = slices.DeleteFunc(d.Unknown, func(u *Unknown) bool { return u.ID == id })
	if len(d.People)+len(d.Unknown) == n {
		return ErrNotFound
	}
	_ = os.Remove(thumb(id))
	return save(d)
}

// ForgetCamera deletes what was learned from a camera: its unknown faces
// and the samples of people taken from it (a person left without any
// sample is deleted).
func ForgetCamera(camera string) error {
	mu.Lock()
	defer mu.Unlock()
	if _, err := os.Stat(file()); err != nil {
		return nil
	}
	d := load()
	d.Unknown = slices.DeleteFunc(d.Unknown, func(u *Unknown) bool {
		u.Samples = slices.DeleteFunc(u.Samples, func(s Sample) bool { return s.Camera == camera })
		if u.Camera == camera || len(u.Samples) == 0 {
			_ = os.Remove(thumb(u.ID))
			return true
		}
		return false
	})
	d.People = slices.DeleteFunc(d.People, func(p *Person) bool {
		p.Samples = slices.DeleteFunc(p.Samples, func(s Sample) bool { return s.Camera == camera })
		if len(p.Samples) == 0 {
			_ = os.Remove(thumb(p.ID))
			return true
		}
		return false
	})
	return save(d)
}

// Wipe deletes every face, name and picture.
func Wipe() error {
	mu.Lock()
	defer mu.Unlock()
	return os.RemoveAll(Dir)
}

// Thumb returns the small picture of a person or an unknown face.
func Thumb(id string) ([]byte, error) {
	if len(id) != 16 || strings.Trim(id, "0123456789abcdef") != "" {
		return nil, ErrNotFound
	}
	b, err := os.ReadFile(thumb(id))
	if err != nil || len(b) == 0 {
		return nil, ErrNotFound
	}
	return b, nil
}

// Count is the number of people and unknown faces kept.
func Count() (people, unknown int) {
	mu.Lock()
	d := load()
	mu.Unlock()
	return len(d.People), len(d.Unknown)
}
