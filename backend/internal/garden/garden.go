// Package garden keeps the plants and the garden journal of the Plants and
// garden app: house plants and garden plants owned by an account, private
// or shared with people or groups (to look at, or to look after them too),
// with photos, their care (watering, feeding, repotting) and its next date,
// and journal entries (what was sown, planted, harvested…), alone or about
// one plant.
//
// Everything but the photos is one JSON file; the photos are files beside
// it, with a small copy for the lists:
//
//	<dir>/garden.json
//	<dir>/photos/<photo id>     the photo
//	<dir>/photos/<photo id>.t   its small copy (JPEG), when one could be made
//
// The folder is readable by root only: the API checks who may read (or
// change) each plant and entry. The texts are plain text, never HTML.
package garden

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Limits.
const (
	MaxName      = 100  // characters of a plant's name, kind or place
	MaxNotes     = 4000 // characters of a plant's notes
	MaxText      = 5000 // characters of a journal entry
	MaxPlants    = 500  // plants an account owns
	MaxEntries   = 5000 // journal entries an account writes
	MaxPlantPics = 8
	MaxEntryPics = 4
	MaxShare     = 100 // accounts and groups something is shared with
	MaxHistory   = 20  // dates kept of each care
	MaxEveryDays = 365
	MaxRepotMo   = 120
	MaxVeggies   = 100
	// MaxBody is the largest JSON body of a request.
	MaxBody = 256 << 10
	// MaxFile is the largest garden.json read or written.
	MaxFile = 32 << 20
)

// DateLayout is the layout of the dates (days, without time).
const DateLayout = "2006-01-02"

var (
	ErrNotFound = errors.New("not found")
	ErrReadOnly = errors.New("shared read only")
	ErrOwner    = errors.New("owner only")
	ErrConflict = errors.New("changed meanwhile")
	ErrQuota    = errors.New("no more space")
	ErrTooMany  = errors.New("too many")
	ErrNotImage = errors.New("not a photo")
)

// Share says who has a plant (or a journal entry), besides its owner.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	// Edit: they look after it too (record waterings, change it, add
	// photos); otherwise they only see it.
	Edit bool `json:"edit,omitempty"`
}

// Photo is a photo of a plant or of a journal entry.
type Photo struct {
	ID    string    `json:"id"`
	Type  string    `json:"type"`
	Size  int64     `json:"size"`
	Added time.Time `json:"added"`
	By    string    `json:"by"`
}

// Care is a recurring care of a plant.
type Care struct {
	// Every: the interval (days; months for repotting). 0: not planned.
	Every int `json:"every"`
	// Last: when it was last done (YYYY-MM-DD, "" never said).
	Last   string `json:"last"`
	LastBy string `json:"lastBy,omitempty"`
	// History: the last dates it was done, newest first.
	History []string `json:"history,omitempty"`
}

// Plant is a house or garden plant.
type Plant struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	Name  string `json:"name"`
	// Kind: the species or variety, as people say it ("Monstera", "Basil").
	Kind string `json:"kind"`
	// Place: where it lives ("Living room", "Balcony", "Vegetable garden").
	Place string `json:"place"`
	Notes string `json:"notes"`
	Water Care   `json:"water"`
	Feed  Care   `json:"feed"`
	// Repot: Every is in months.
	Repot Care `json:"repot"`
	// NoRemind: no reminder for this plant.
	NoRemind  bool      `json:"noRemind,omitempty"`
	Photos    []Photo   `json:"photos"`
	Share     Share     `json:"share"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
	Rev       int       `json:"rev"`
}

// Entry is a journal entry: a note of the day, about one plant or the
// garden as a whole.
type Entry struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	Date  string `json:"date"`
	Text  string `json:"text"`
	// Plant: the plant it is about ("" the garden). An entry about a plant
	// is seen by everyone who sees the plant; another one by its Share.
	Plant   string    `json:"plant"`
	Photos  []Photo   `json:"photos"`
	Share   Share     `json:"share"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// Prefs are the choices of an account.
type Prefs struct {
	// Veggies: the vegetables of the account's garden (ids of the
	// interface's built-in calendar).
	Veggies []string `json:"veggies"`
	// NoRemind: no reminder at all for this account.
	NoRemind bool `json:"noRemind,omitempty"`
	// Reminded: the day the last reminder was sent (one a day at most).
	Reminded string `json:"reminded,omitempty"`
}

// Data is the content of garden.json.
type Data struct {
	Plants  []*Plant          `json:"plants"`
	Entries []*Entry          `json:"entries"`
	Prefs   map[string]*Prefs `json:"prefs"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

func (sh *Share) has(w Who) bool {
	if w.User != "" && slices.Contains(sh.Users, w.User) {
		return true
	}
	for _, g := range sh.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

func (sh Share) clone() Share {
	return Share{Users: slices.Clone(sh.Users), Groups: slices.Clone(sh.Groups), Edit: sh.Edit}
}

// Owns tells whether w owns the plant.
func (p *Plant) Owns(w Who) bool { return p.Owner == w.User }

// CanRead tells whether w may see the plant.
func (p *Plant) CanRead(w Who) bool { return p.Owns(w) || p.Share.has(w) }

// CanEdit tells whether w may look after the plant.
func (p *Plant) CanEdit(w Who) bool { return p.Owns(w) || (p.Share.Edit && p.Share.has(w)) }

// Shared tells whether anyone but the owner has the plant.
func (p *Plant) Shared() bool { return len(p.Share.Users)+len(p.Share.Groups) > 0 }

func (c Care) clone() Care { c.History = slices.Clone(c.History); return c }

func (p *Plant) clone() Plant {
	c := *p
	c.Water, c.Feed, c.Repot = p.Water.clone(), p.Feed.clone(), p.Repot.clone()
	c.Photos = slices.Clone(p.Photos)
	c.Share = p.Share.clone()
	return c
}

func (e *Entry) clone() Entry {
	c := *e
	c.Photos = slices.Clone(e.Photos)
	c.Share = e.Share.clone()
	return c
}

/* ---------- Store ---------- */

// Store holds the garden of the NAS.
type Store struct {
	dir string
	mu  sync.Mutex
	d   Data
	// thumbs makes the small copies of the photos (nil: none are made).
	thumbs func(src []byte) ([]byte, error)
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

// ValidID tells whether id looks like an id of this package.
func ValidID(id string) bool { return idRe.MatchString(id) }

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open loads the garden of dir (created if missing).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "photos"), 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, thumbs: MakeThumb}
	f, err := os.Open(filepath.Join(dir, "garden.json"))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		defer f.Close()
		if err := json.NewDecoder(io.LimitReader(f, MaxFile)).Decode(&s.d); err != nil {
			return nil, fmt.Errorf("garden: %w", err)
		}
	}
	s.d.Plants = slices.DeleteFunc(s.d.Plants, func(p *Plant) bool { return p == nil || !idRe.MatchString(p.ID) })
	s.d.Entries = slices.DeleteFunc(s.d.Entries, func(e *Entry) bool { return e == nil || !idRe.MatchString(e.ID) })
	if s.d.Prefs == nil {
		s.d.Prefs = map[string]*Prefs{}
	}
	return s, nil
}

// Dir is the folder of the garden.
func (s *Store) Dir() string { return s.dir }

// saveLocked writes garden.json (s.mu held).
func (s *Store) saveLocked() error {
	b, err := json.Marshal(&s.d)
	if err != nil {
		return err
	}
	if len(b) > MaxFile {
		return ErrTooMany
	}
	path := filepath.Join(s.dir, "garden.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// change runs fn on the data and saves it; the data is put back as it was
// when fn or the save fails.
func (s *Store) change(fn func(d *Data) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := s.snapshot()
	if err := fn(&s.d); err != nil {
		s.d = keep
		return err
	}
	if err := s.saveLocked(); err != nil {
		s.d = keep
		return err
	}
	return nil
}

// snapshot is a deep copy of the data (s.mu held).
func (s *Store) snapshot() Data {
	out := Data{Prefs: map[string]*Prefs{}}
	for _, p := range s.d.Plants {
		c := p.clone()
		out.Plants = append(out.Plants, &c)
	}
	for _, e := range s.d.Entries {
		c := e.clone()
		out.Entries = append(out.Entries, &c)
	}
	for u, p := range s.d.Prefs {
		c := *p
		c.Veggies = slices.Clone(p.Veggies)
		out.Prefs[u] = &c
	}
	return out
}

func (d *Data) plant(id string) *Plant {
	for _, p := range d.Plants {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (d *Data) entry(id string) *Entry {
	for _, e := range d.Entries {
		if e.ID == id {
			return e
		}
	}
	return nil
}

/* ---------- Validation ---------- */

// ValidationError is a refused input, said for people. Msg is a server
// text (frontend/src/i18n/server.ts) whose {0} is Arg.
type ValidationError struct {
	Msg string
	Arg string
}

func (e *ValidationError) Error() string { return strings.ReplaceAll(e.Msg, "{0}", e.Arg) }

func invalid(msg string, arg ...any) error {
	e := &ValidationError{Msg: msg}
	if len(arg) > 0 {
		e.Arg = fmt.Sprint(arg[0])
	}
	return e
}

// CleanText removes control characters (keeping line breaks when multiline),
// invalid UTF-8 and surrounding spaces.
func CleanText(s string, multiline bool) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' && multiline:
			return r
		case r == '\t' || r == '\n' || r == '\r':
			if multiline && r == '\r' {
				return '\n'
			}
			return ' '
		case r == '\u2028' || r == '\u2029':
			if multiline {
				return '\n'
			}
			return ' '
		case unicode.IsControl(r) || r == '\ufeff' || unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

func cleanField(s string, max int, multiline bool, tooLong string) (string, error) {
	s = CleanText(s, multiline)
	if utf8.RuneCountInString(s) > max {
		return "", invalid(tooLong, max)
	}
	return s, nil
}

// CheckDate accepts "" or a day (YYYY-MM-DD) from 1900 to tomorrow (the
// browser may be a few hours ahead of the NAS).
func CheckDate(s string, now time.Time) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	t, err := time.ParseInLocation(DateLayout, s, time.Local)
	if err != nil || t.Year() < 1900 {
		return "", invalid("Invalid date.")
	}
	if t.After(day(now).AddDate(0, 0, 1)) {
		return "", invalid("This date is in the future.")
	}
	return t.Format(DateLayout), nil
}

// day is the start of the day of t, in the NAS's time zone.
func day(t time.Time) time.Time {
	t = t.In(time.Local)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
}

// Today is the day of now (YYYY-MM-DD).
func Today(now time.Time) string { return day(now).Format(DateLayout) }

/* ---------- Care dates ---------- */

// Next is the day the care is due next ("" when it is not planned). A care
// never done is due at once.
func (c Care) Next(months bool, now time.Time) string {
	if c.Every <= 0 {
		return ""
	}
	if c.Last == "" {
		return Today(now)
	}
	t, err := time.ParseInLocation(DateLayout, c.Last, time.Local)
	if err != nil {
		return Today(now)
	}
	if months {
		return AddMonths(t, c.Every).Format(DateLayout)
	}
	return t.AddDate(0, 0, c.Every).Format(DateLayout)
}

// AddMonths adds n months to t, keeping the day when the month has it (the
// 31st of January + 1 month is the 28th or 29th of February).
func AddMonths(t time.Time, n int) time.Time {
	y, m, d := t.Date()
	first := time.Date(y, m+time.Month(n), 1, 0, 0, 0, 0, t.Location())
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(d, last), 0, 0, 0, 0, t.Location())
}

// Due tells whether the care is due on the day of now (or late).
func (c Care) Due(months bool, now time.Time) bool {
	n := c.Next(months, now)
	return n != "" && n <= Today(now)
}

// CareKind names a care.
type CareKind string

const (
	Water CareKind = "water"
	Feed  CareKind = "feed"
	Repot CareKind = "repot"
)

// Kinds are the cares, in the order they are shown.
var Kinds = []CareKind{Water, Feed, Repot}

func (p *Plant) care(k CareKind) *Care {
	switch k {
	case Water:
		return &p.Water
	case Feed:
		return &p.Feed
	case Repot:
		return &p.Repot
	}
	return nil
}

// DueCares lists the cares of the plant due on the day of now.
func (p *Plant) DueCares(now time.Time) []CareKind {
	out := []CareKind{}
	for _, k := range Kinds {
		if p.care(k).Due(k == Repot, now) {
			out = append(out, k)
		}
	}
	return out
}

/* ---------- Plants ---------- */

// PlantInput is a change of a plant (nil: unchanged).
type PlantInput struct {
	Name       *string `json:"name"`
	Kind       *string `json:"kind"`
	Place      *string `json:"place"`
	Notes      *string `json:"notes"`
	WaterEvery *int    `json:"waterEvery"`
	WaterLast  *string `json:"waterLast"`
	FeedEvery  *int    `json:"feedEvery"`
	FeedLast   *string `json:"feedLast"`
	RepotEvery *int    `json:"repotEvery"`
	RepotLast  *string `json:"repotLast"`
	NoRemind   *bool   `json:"noRemind"`
}

func (in PlantInput) apply(p *Plant, now time.Time) error {
	var err error
	if in.Name != nil {
		if p.Name, err = cleanField(*in.Name, MaxName, false, "The name is too long ({0} characters at most)."); err != nil {
			return err
		}
		if p.Name == "" {
			return invalid("The plant needs a name.")
		}
	}
	if in.Kind != nil {
		if p.Kind, err = cleanField(*in.Kind, MaxName, false, "The kind of plant is too long ({0} characters at most)."); err != nil {
			return err
		}
	}
	if in.Place != nil {
		if p.Place, err = cleanField(*in.Place, MaxName, false, "The place is too long ({0} characters at most)."); err != nil {
			return err
		}
	}
	if in.Notes != nil {
		if p.Notes, err = cleanField(*in.Notes, MaxNotes, true, "The notes are too long ({0} characters at most)."); err != nil {
			return err
		}
	}
	for _, c := range []struct {
		every *int
		last  *string
		dst   *Care
		max   int
	}{{in.WaterEvery, in.WaterLast, &p.Water, MaxEveryDays}, {in.FeedEvery, in.FeedLast, &p.Feed, MaxEveryDays}, {in.RepotEvery, in.RepotLast, &p.Repot, MaxRepotMo}} {
		if c.every != nil {
			if *c.every < 0 || *c.every > c.max {
				return invalid("The interval is out of range (0 to {0}).", c.max)
			}
			c.dst.Every = *c.every
		}
		if c.last != nil {
			d, err := CheckDate(*c.last, now)
			if err != nil {
				return err
			}
			if d != c.dst.Last {
				c.dst.Last = d
				c.dst.LastBy = ""
				if d != "" && !slices.Contains(c.dst.History, d) {
					c.dst.History = trimHistory(append([]string{d}, c.dst.History...))
				}
			}
		}
	}
	if in.NoRemind != nil {
		p.NoRemind = *in.NoRemind
	}
	return nil
}

func trimHistory(h []string) []string {
	sort.Sort(sort.Reverse(sort.StringSlice(h)))
	if len(h) > MaxHistory {
		h = h[:MaxHistory]
	}
	return h
}

func (d *Data) owned(user string) (plants, entries int) {
	for _, p := range d.Plants {
		if p.Owner == user {
			plants++
		}
	}
	for _, e := range d.Entries {
		if e.Owner == user {
			entries++
		}
	}
	return
}

// CreatePlant adds a plant owned by w. A care given an interval but no last
// date starts today (the plant was just looked after).
func (s *Store) CreatePlant(w Who, in PlantInput, now time.Time) (Plant, error) {
	if in.Name == nil {
		return Plant{}, invalid("The plant needs a name.")
	}
	t := now.UTC().Truncate(time.Second)
	p := &Plant{ID: newID(), Owner: w.User, Photos: []Photo{}, Share: Share{Users: []string{}, Groups: []string{}},
		Created: t, Updated: t, UpdatedBy: w.User, Rev: 1}
	if err := in.apply(p, now); err != nil {
		return Plant{}, err
	}
	for _, k := range Kinds {
		if c := p.care(k); c.Every > 0 && c.Last == "" {
			c.Last, c.History = Today(now), []string{Today(now)}
		}
	}
	err := s.change(func(d *Data) error {
		if n, _ := d.owned(w.User); n >= MaxPlants {
			return ErrTooMany
		}
		d.Plants = append(d.Plants, p)
		return nil
	})
	if err != nil {
		return Plant{}, err
	}
	return p.clone(), nil
}

func (d *Data) readPlant(w Who, id string) (*Plant, error) {
	p := d.plant(id)
	if p == nil || !p.CanRead(w) {
		return nil, ErrNotFound
	}
	return p, nil
}

func (d *Data) editPlant(w Who, id string) (*Plant, error) {
	p, err := d.readPlant(w, id)
	if err == nil && !p.CanEdit(w) {
		err = ErrReadOnly
	}
	return p, err
}

// Plant returns a plant w may see.
func (s *Store) Plant(w Who, id string) (Plant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.d.readPlant(w, id)
	if err != nil {
		return Plant{}, err
	}
	return p.clone(), nil
}

// Plants returns the plants w may see, by place then name.
func (s *Store) Plants(w Who) []Plant {
	s.mu.Lock()
	out := []Plant{}
	for _, p := range s.d.Plants {
		if p.CanRead(w) {
			out = append(out, p.clone())
		}
	}
	s.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		a, b := Fold(out[i].Place), Fold(out[j].Place)
		if a != b {
			return a < b
		}
		if a, b = Fold(out[i].Name), Fold(out[j].Name); a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// UpdatePlant changes a plant w looks after. baseRev is the revision the
// change starts from (0: whatever it is now); a plant changed meanwhile
// answers ErrConflict.
func (s *Store) UpdatePlant(w Who, id string, baseRev int, in PlantInput, now time.Time) (Plant, error) {
	var out Plant
	err := s.change(func(d *Data) error {
		p, err := d.editPlant(w, id)
		if err != nil {
			return err
		}
		if baseRev != 0 && baseRev != p.Rev {
			return ErrConflict
		}
		n := p.clone()
		if err := in.apply(&n, now); err != nil {
			return err
		}
		n.Rev++
		n.Updated = now.UTC().Truncate(time.Second)
		n.UpdatedBy = w.User
		*p = n
		out = n.clone()
		return nil
	})
	return out, err
}

// MarkDone records a care of a plant w looks after, done on date ("": today).
func (s *Store) MarkDone(w Who, id string, k CareKind, date string, now time.Time) (Plant, error) {
	if !slices.Contains(Kinds, k) {
		return Plant{}, invalid("Unknown care.")
	}
	if date == "" {
		date = Today(now)
	}
	date, err := CheckDate(date, now)
	if err != nil {
		return Plant{}, err
	}
	var out Plant
	err = s.change(func(d *Data) error {
		p, err := d.editPlant(w, id)
		if err != nil {
			return err
		}
		c := p.care(k)
		if !slices.Contains(c.History, date) {
			c.History = trimHistory(append([]string{date}, c.History...))
		}
		if date >= c.Last {
			c.Last, c.LastBy = date, w.User
		}
		p.Rev++
		p.Updated = now.UTC().Truncate(time.Second)
		p.UpdatedBy = w.User
		out = p.clone()
		return nil
	})
	return out, err
}

// UndoDone removes the last record of a care (a tap by mistake): the date
// before it becomes the last one again.
func (s *Store) UndoDone(w Who, id string, k CareKind, now time.Time) (Plant, error) {
	if !slices.Contains(Kinds, k) {
		return Plant{}, invalid("Unknown care.")
	}
	var out Plant
	err := s.change(func(d *Data) error {
		p, err := d.editPlant(w, id)
		if err != nil {
			return err
		}
		c := p.care(k)
		if len(c.History) == 0 {
			return nil
		}
		c.History = c.History[1:]
		c.Last, c.LastBy = "", ""
		if len(c.History) > 0 {
			c.Last = c.History[0]
		}
		p.Rev++
		p.Updated = now.UTC().Truncate(time.Second)
		p.UpdatedBy = w.User
		out = p.clone()
		return nil
	})
	if err == nil && out.ID == "" {
		return s.Plant(w, id)
	}
	return out, err
}

func cleanShare(sh Share, owner string) (Share, error) {
	users := dedupe(slices.DeleteFunc(slices.Clone(sh.Users), func(u string) bool { return u == owner }))
	groups := dedupe(sh.Groups)
	if len(users)+len(groups) > MaxShare {
		return Share{}, invalid("Shared with too many accounts and groups ({0} at most).", MaxShare)
	}
	return Share{Users: users, Groups: groups, Edit: sh.Edit && len(users)+len(groups) > 0}, nil
}

func dedupe(in []string) []string {
	out := []string{}
	for _, x := range in {
		x = strings.TrimSpace(x)
		if x != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// SharePlant changes who has a plant (its owner only).
func (s *Store) SharePlant(w Who, id string, sh Share) (Plant, error) {
	var out Plant
	err := s.change(func(d *Data) error {
		p, err := d.readPlant(w, id)
		if err != nil {
			return err
		}
		if !p.Owns(w) {
			return ErrOwner
		}
		if p.Share, err = cleanShare(sh, p.Owner); err != nil {
			return err
		}
		out = p.clone()
		return nil
	})
	return out, err
}

// DeletePlant removes a plant and its photos (its owner only). The journal
// entries about it stay with their authors, now about the garden, private.
func (s *Store) DeletePlant(w Who, id string) error {
	var gone []Photo
	err := s.change(func(d *Data) error {
		p, err := d.readPlant(w, id)
		if err != nil {
			return err
		}
		if !p.Owns(w) {
			return ErrOwner
		}
		gone = p.Photos
		d.Plants = slices.DeleteFunc(d.Plants, func(x *Plant) bool { return x.ID == id })
		for _, e := range d.Entries {
			if e.Plant == id {
				e.Plant = ""
				e.Share = Share{Users: []string{}, Groups: []string{}}
			}
		}
		return nil
	})
	if err == nil {
		s.removePhotoFiles(gone)
	}
	return err
}

// Places lists the places of the plants w may see, sorted.
func (s *Store) Places(w Who) []string {
	seen := map[string]string{}
	for _, p := range s.Plants(w) {
		if f := Fold(p.Place); f != "" {
			if _, ok := seen[f]; !ok {
				seen[f] = p.Place
			}
		}
	}
	out := make([]string, 0, len(seen))
	for _, p := range seen {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return Fold(out[i]) < Fold(out[j]) })
	return out
}

/* ---------- Journal ---------- */

// CanRead tells whether w may read the entry (p: its plant, nil none).
func (e *Entry) CanRead(w Who, p *Plant) bool {
	if e.Owner == w.User {
		return true
	}
	if e.Plant != "" {
		return p != nil && p.CanRead(w)
	}
	return e.Share.has(w)
}

// CanDelete: its author, or the owner of its plant.
func (e *Entry) CanDelete(w Who, p *Plant) bool {
	return e.Owner == w.User || (p != nil && p.Owns(w))
}

func (d *Data) readEntry(w Who, id string) (*Entry, *Plant, error) {
	e := d.entry(id)
	if e == nil {
		return nil, nil, ErrNotFound
	}
	var p *Plant
	if e.Plant != "" {
		p = d.plant(e.Plant)
	}
	if !e.CanRead(w, p) {
		return nil, nil, ErrNotFound
	}
	return e, p, nil
}

// EntryInput is a change of a journal entry (nil: unchanged).
type EntryInput struct {
	Date  *string `json:"date"`
	Text  *string `json:"text"`
	Plant *string `json:"plant"`
}

func (in EntryInput) apply(d *Data, w Who, e *Entry, now time.Time) error {
	if in.Date != nil {
		dt, err := CheckDate(*in.Date, now)
		if err != nil {
			return err
		}
		if dt == "" {
			dt = Today(now)
		}
		e.Date = dt
	}
	if in.Text != nil {
		t, err := cleanField(*in.Text, MaxText, true, "The text is too long ({0} characters at most).")
		if err != nil {
			return err
		}
		e.Text = t
	}
	if in.Plant != nil && *in.Plant != e.Plant {
		if *in.Plant != "" {
			// Written about a plant: one the author may see.
			if _, err := d.readPlant(w, *in.Plant); err != nil {
				return err
			}
		}
		e.Plant = *in.Plant
	}
	return nil
}

// CreateEntry adds a journal entry written by w.
func (s *Store) CreateEntry(w Who, in EntryInput, now time.Time) (Entry, error) {
	t := now.UTC().Truncate(time.Second)
	e := &Entry{ID: newID(), Owner: w.User, Date: Today(now), Photos: []Photo{}, Share: Share{Users: []string{}, Groups: []string{}}, Created: t, Updated: t}
	var out Entry
	err := s.change(func(d *Data) error {
		if err := in.apply(d, w, e, now); err != nil {
			return err
		}
		if _, n := d.owned(w.User); n >= MaxEntries {
			return ErrTooMany
		}
		d.Entries = append(d.Entries, e)
		out = e.clone()
		return nil
	})
	return out, err
}

// UpdateEntry changes an entry (its author only).
func (s *Store) UpdateEntry(w Who, id string, in EntryInput, now time.Time) (Entry, error) {
	var out Entry
	err := s.change(func(d *Data) error {
		e, _, err := d.readEntry(w, id)
		if err != nil {
			return err
		}
		if e.Owner != w.User {
			return ErrOwner
		}
		if err := in.apply(d, w, e, now); err != nil {
			return err
		}
		e.Updated = now.UTC().Truncate(time.Second)
		out = e.clone()
		return nil
	})
	return out, err
}

// ShareEntry changes who reads an entry about the garden (its author only;
// an entry about a plant is read by those who see the plant).
func (s *Store) ShareEntry(w Who, id string, sh Share) (Entry, error) {
	var out Entry
	err := s.change(func(d *Data) error {
		e, _, err := d.readEntry(w, id)
		if err != nil {
			return err
		}
		if e.Owner != w.User {
			return ErrOwner
		}
		if e.Share, err = cleanShare(sh, e.Owner); err != nil {
			return err
		}
		e.Share.Edit = false
		out = e.clone()
		return nil
	})
	return out, err
}

// DeleteEntry removes an entry and its photos.
func (s *Store) DeleteEntry(w Who, id string) error {
	var gone []Photo
	err := s.change(func(d *Data) error {
		e, p, err := d.readEntry(w, id)
		if err != nil {
			return err
		}
		if !e.CanDelete(w, p) {
			return ErrOwner
		}
		gone = e.Photos
		d.Entries = slices.DeleteFunc(d.Entries, func(x *Entry) bool { return x.ID == id })
		return nil
	})
	if err == nil {
		s.removePhotoFiles(gone)
	}
	return err
}

// Entry returns an entry w may read.
func (s *Store) Entry(w Who, id string) (Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, _, err := s.d.readEntry(w, id)
	if err != nil {
		return Entry{}, err
	}
	return e.clone(), nil
}

// Journal returns the entries w may read, newest first; plant != "" keeps
// those about that plant.
func (s *Store) Journal(w Who, plant string) []Entry {
	s.mu.Lock()
	out := []Entry{}
	for _, e := range s.d.Entries {
		if plant != "" && e.Plant != plant {
			continue
		}
		var p *Plant
		if e.Plant != "" {
			p = s.d.plant(e.Plant)
		}
		if e.CanRead(w, p) {
			out = append(out, e.clone())
		}
	}
	s.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date > out[j].Date
		}
		return out[i].Created.After(out[j].Created)
	})
	return out
}

/* ---------- Preferences ---------- */

var veggieRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// GetPrefs returns the choices of user.
func (s *Store) GetPrefs(user string) Prefs {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Prefs{Veggies: []string{}}
	if p := s.d.Prefs[user]; p != nil {
		out = *p
		out.Veggies = append([]string{}, p.Veggies...)
	}
	return out
}

// SetPrefs changes the choices of user (nil: unchanged).
func (s *Store) SetPrefs(user string, veggies *[]string, noRemind *bool) (Prefs, error) {
	if veggies != nil {
		v := dedupe(*veggies)
		if len(v) > MaxVeggies {
			return Prefs{}, invalid("Too many vegetables ({0} at most).", MaxVeggies)
		}
		for _, x := range v {
			if !veggieRe.MatchString(x) {
				return Prefs{}, invalid("Unknown vegetable.")
			}
		}
		veggies = &v
	}
	err := s.change(func(d *Data) error {
		p := d.Prefs[user]
		if p == nil {
			p = &Prefs{Veggies: []string{}}
			d.Prefs[user] = p
		}
		if veggies != nil {
			p.Veggies = *veggies
		}
		if noRemind != nil {
			p.NoRemind = *noRemind
		}
		return nil
	})
	if err != nil {
		return Prefs{}, err
	}
	return s.GetPrefs(user), nil
}

/* ---------- Reminders ---------- */

// Reminder is what one account has to do today.
type Reminder struct {
	User string
	// Items: one per plant, with the cares due ("Basil": water, feed).
	Items []ReminderItem
}

// ReminderItem is a plant with its cares due.
type ReminderItem struct {
	Plant string
	Name  string
	Cares []CareKind
}

// Reminders works out, once a day per account, the plants it looks after
// that need care today (or are late), and marks the day as reminded.
// accounts are the active accounts; groupsOf gives their groups. Accounts
// with nothing to do are not marked (a plant may become due later today).
func (s *Store) Reminders(now time.Time, accounts []string, groupsOf func(string) []string) []Reminder {
	today := Today(now)
	var out []Reminder
	_ = s.change(func(d *Data) error {
		for _, u := range accounts {
			pr := d.Prefs[u]
			if pr != nil && (pr.NoRemind || pr.Reminded == today) {
				continue
			}
			w := Who{User: u, Groups: groupsOf(u)}
			rm := Reminder{User: u}
			for _, p := range d.Plants {
				if p.NoRemind || !p.CanEdit(w) {
					continue
				}
				if due := p.DueCares(now); len(due) > 0 {
					rm.Items = append(rm.Items, ReminderItem{Plant: p.ID, Name: p.Name, Cares: due})
				}
			}
			if len(rm.Items) == 0 {
				continue
			}
			if pr == nil {
				pr = &Prefs{Veggies: []string{}}
				d.Prefs[u] = pr
			}
			pr.Reminded = today
			sort.SliceStable(rm.Items, func(i, j int) bool { return Fold(rm.Items[i].Name) < Fold(rm.Items[j].Name) })
			out = append(out, rm)
		}
		if len(out) == 0 {
			return ErrNotFound // nothing to save
		}
		return nil
	})
	return out
}

/* ---------- Accounts ---------- */

// ForgetUser removes the plants and entries of a deleted account (with
// their photos), its choices, and the account from the others' sharing.
func (s *Store) ForgetUser(user string) {
	var gone []Photo
	_ = s.change(func(d *Data) error {
		mine := map[string]bool{}
		d.Plants = slices.DeleteFunc(d.Plants, func(p *Plant) bool {
			if p.Owner == user {
				mine[p.ID] = true
				gone = append(gone, p.Photos...)
				return true
			}
			return false
		})
		d.Entries = slices.DeleteFunc(d.Entries, func(e *Entry) bool {
			if e.Owner == user {
				gone = append(gone, e.Photos...)
				return true
			}
			return false
		})
		for _, e := range d.Entries {
			if mine[e.Plant] {
				e.Plant, e.Share = "", Share{Users: []string{}, Groups: []string{}}
			}
			e.Share.Users = slices.DeleteFunc(e.Share.Users, func(u string) bool { return u == user })
		}
		for _, p := range d.Plants {
			p.Share.Users = slices.DeleteFunc(p.Share.Users, func(u string) bool { return u == user })
			if !p.Shared() {
				p.Share.Edit = false
			}
		}
		delete(d.Prefs, user)
		return nil
	})
	s.removePhotoFiles(gone)
}

// Usage is the space taken by the photos of user's plants and entries.
func (s *Store) Usage(user string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, p := range s.d.Plants {
		if p.Owner == user {
			for _, ph := range p.Photos {
				n += ph.Size
			}
		}
	}
	for _, e := range s.d.Entries {
		if e.Owner == user {
			for _, ph := range e.Photos {
				n += ph.Size
			}
		}
	}
	return n
}

// Count is the number of plants and journal entries on the NAS.
func (s *Store) Count() (plants, entries int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.d.Plants), len(s.d.Entries)
}

/* ---------- Search ---------- */

// Fold lowers a text and removes its accents, for sorting and searching.
func Fold(s string) string {
	return strings.ToLower(removeAccents(s))
}

var foldT = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

func removeAccents(s string) string {
	out, _, err := transform.String(foldT, s)
	if err != nil {
		return s
	}
	return out
}
