// Package journal keeps the entries of the Journal app ("Journal et
// souvenirs"): a few words about a day, a place and photos of the Photos
// app, written by one account and private or shared (read only) with
// people or groups of the NAS.
//
// Every entry is one file, <dir>/<id>.json, readable by root only: entries
// are reached through the API, which checks who may read each one. The
// photos are paths of the photo index, never copies: the API checks on
// every request that the author can still read them.
package journal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Limits of an entry.
const (
	MaxTitle   = 200     // characters
	MaxText    = 100_000 // bytes
	MaxPlace   = 120     // characters
	MaxPhotos  = 100     // photos per entry
	MaxPath    = 4096
	MaxShare   = 100 // accounts and groups an entry is shared with
	MaxEntries = 20000
	// MaxPerUser: entries of one account.
	MaxPerUser = 10000
)

var (
	ErrNotFound = errors.New("entry not found")
	ErrOwner    = errors.New("only the author can change this entry")
	ErrTooMany  = errors.New("too many entries")
)

// ValidationError is an invalid field (shown to the user as is).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// Place is where the memory happened: a name, and a position when known
// (a town of the offline list, or the GPS position of a photo).
type Place struct {
	Name string  `json:"name,omitempty"`
	Geo  bool    `json:"geo,omitempty"`
	Lat  float64 `json:"lat,omitempty"`
	Lon  float64 `json:"lon,omitempty"`
}

// Share: who else may read an entry (nobody: private).
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
}

// Entry is one memory.
type Entry struct {
	ID      string    `json:"id"`
	Owner   string    `json:"owner"`
	Title   string    `json:"title"`
	Text    string    `json:"text"`
	Day     string    `json:"day"` // YYYY-MM-DD, the day the memory is about
	Place   Place     `json:"place,omitzero"`
	Photos  []string  `json:"photos"`
	Share   Share     `json:"share"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns: the author.
func (e *Entry) Owns(w Who) bool { return e.Owner == w.User }

// CanRead: the author, and the people and groups it is shared with.
func (e *Entry) CanRead(w Who) bool {
	if w.User == "" {
		return false
	}
	if e.Owns(w) || slices.Contains(e.Share.Users, w.User) {
		return true
	}
	return slices.ContainsFunc(e.Share.Groups, func(g string) bool { return slices.Contains(w.Groups, g) })
}

// Shared: someone else may read it.
func (e *Entry) Shared() bool { return len(e.Share.Users)+len(e.Share.Groups) > 0 }

// Date is the day of the entry (midnight UTC).
func (e *Entry) Date() time.Time {
	t, _ := time.Parse(time.DateOnly, e.Day)
	return t
}

func (e *Entry) clone() Entry {
	c := *e
	c.Photos = slices.Clone(e.Photos)
	c.Share.Users = slices.Clone(e.Share.Users)
	c.Share.Groups = slices.Clone(e.Share.Groups)
	if c.Photos == nil {
		c.Photos = []string{}
	}
	if c.Share.Users == nil {
		c.Share.Users = []string{}
	}
	if c.Share.Groups == nil {
		c.Share.Groups = []string{}
	}
	return c
}

// Store holds the entries of a data folder.
type Store struct {
	dir     string
	mu      sync.RWMutex
	entries map[string]*Entry
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open loads (or creates) the entries of dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, entries: map[string]*Entry{}}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !idRe.MatchString(id) || !f.Type().IsRegular() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			continue
		}
		var e Entry
		if json.Unmarshal(b, &e) != nil || e.ID != id || e.Owner == "" {
			continue
		}
		s.entries[id] = &e
	}
	return s, nil
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".json") }

func (s *Store) save(e *Entry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".tmp-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o600)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), s.path(e.ID))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// Input is what the author writes.
type Input struct {
	Title  string   `json:"title"`
	Text   string   `json:"text"`
	Day    string   `json:"day"`
	Place  Place    `json:"place"`
	Photos []string `json:"photos"`
}

// bidi and other format characters could reorder what others read: they
// go, with the control characters (new lines and tabs stay in the text).
func cleanText(s string, lines bool) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case lines && (r == '\n' || r == '\t'):
			return r
		case !lines && (r == '\n' || r == '\t' || r == '\r'):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r) && r != '‍':
			return -1
		}
		return r
	}, s)
}

// CleanLine is a one-line field, trimmed.
func CleanLine(s string) string { return strings.TrimSpace(cleanText(s, false)) }

// ValidDay checks a YYYY-MM-DD day.
func ValidDay(d string) bool {
	t, err := time.Parse(time.DateOnly, d)
	return err == nil && t.Year() >= 1800 && t.Year() <= 2200
}

// Clean validates and normalizes the input.
func (in *Input) Clean() error {
	in.Title = CleanLine(in.Title)
	if utf8.RuneCountInString(in.Title) > MaxTitle {
		return invalid("The title is too long (%d characters at most).", MaxTitle)
	}
	in.Text = strings.TrimRight(cleanText(in.Text, true), " \n\t")
	if len(in.Text) > MaxText {
		return invalid("The text is too long.")
	}
	if !ValidDay(in.Day) {
		return invalid("Choose the day of this memory.")
	}
	in.Place.Name = CleanLine(in.Place.Name)
	if utf8.RuneCountInString(in.Place.Name) > MaxPlace {
		return invalid("The place name is too long (%d characters at most).", MaxPlace)
	}
	if in.Place.Geo {
		la, lo := in.Place.Lat, in.Place.Lon
		if math.IsNaN(la) || math.IsNaN(lo) || la < -90 || la > 90 || lo < -180 || lo > 180 {
			return invalid("Invalid position.")
		}
	} else {
		in.Place.Lat, in.Place.Lon = 0, 0
	}
	if len(in.Photos) > MaxPhotos {
		return invalid("Too many photos (%d at most per memory).", MaxPhotos)
	}
	var ph []string
	for _, p := range in.Photos {
		if p == "" || len(p) > MaxPath || !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
			return invalid("Invalid photo.")
		}
		p = filepath.Clean(p)
		if !slices.Contains(ph, p) {
			ph = append(ph, p)
		}
	}
	in.Photos = ph
	if in.Title == "" && strings.TrimSpace(in.Text) == "" && len(in.Photos) == 0 {
		return invalid("Write a few words or add a photo.")
	}
	return nil
}

func (in Input) apply(e *Entry) {
	e.Title, e.Text, e.Day, e.Place = in.Title, in.Text, in.Day, in.Place
	e.Photos = slices.Clone(in.Photos)
	if e.Photos == nil {
		e.Photos = []string{}
	}
}

// CleanShare removes duplicates, empty names and the author, and checks the size.
func CleanShare(sh Share, owner string) (Share, error) {
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Share{}, invalid("Shared with too many people or groups.")
	}
	clean := func(in []string, skip string) []string {
		out := []string{}
		for _, x := range in {
			x = strings.TrimSpace(x)
			if x != "" && x != skip && !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
		slices.Sort(out)
		return out
	}
	return Share{Users: clean(sh.Users, owner), Groups: clean(sh.Groups, "")}, nil
}

// Create adds an entry written by w (in must be Clean).
func (s *Store) Create(w Who, in Input, sh Share) (Entry, error) {
	if w.User == "" {
		return Entry{}, ErrNotFound
	}
	sh, err := CleanShare(sh, w.User)
	if err != nil {
		return Entry{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.entries) >= MaxEntries || s.countLocked(w.User) >= MaxPerUser {
		return Entry{}, ErrTooMany
	}
	now := time.Now().UTC().Truncate(time.Second)
	e := &Entry{ID: newID(), Owner: w.User, Share: sh, Created: now, Updated: now}
	in.apply(e)
	if err := s.save(e); err != nil {
		return Entry{}, err
	}
	s.entries[e.ID] = e
	return e.clone(), nil
}

func (s *Store) countLocked(user string) int {
	n := 0
	for _, e := range s.entries {
		if e.Owner == user {
			n++
		}
	}
	return n
}

// Get returns an entry w may read (another's private entry: not found).
func (s *Store) Get(w Who, id string) (Entry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[id]
	if !ok || !e.CanRead(w) {
		return Entry{}, ErrNotFound
	}
	return e.clone(), nil
}

// owned returns an entry of w for a change: not found when w cannot read
// it, refused when w only reads it.
func (s *Store) owned(w Who, id string) (*Entry, error) {
	e, ok := s.entries[id]
	if !ok || !e.CanRead(w) {
		return nil, ErrNotFound
	}
	if !e.Owns(w) {
		return nil, ErrOwner
	}
	return e, nil
}

// Update replaces the text, day, place and photos (author only; in must be Clean).
func (s *Store) Update(w Who, id string, in Input) (Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := s.owned(w, id)
	if err != nil {
		return Entry{}, err
	}
	n := e.clone()
	in.apply(&n)
	n.Updated = time.Now().UTC().Truncate(time.Second)
	if err := s.save(&n); err != nil {
		return Entry{}, err
	}
	*e = n
	return n.clone(), nil
}

// SetShare replaces who else may read the entry (author only).
func (s *Store) SetShare(w Who, id string, sh Share) (Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := s.owned(w, id)
	if err != nil {
		return Entry{}, err
	}
	sh, err = CleanShare(sh, e.Owner)
	if err != nil {
		return Entry{}, err
	}
	n := e.clone()
	n.Share = sh
	if err := s.save(&n); err != nil {
		return Entry{}, err
	}
	*e = n
	return n.clone(), nil
}

// Delete removes an entry (author only).
func (s *Store) Delete(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.owned(w, id); err != nil {
		return err
	}
	if err := os.Remove(s.path(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	delete(s.entries, id)
	return nil
}

// Sort orders entries newest day first (then newest written first).
func Sort(es []Entry) {
	slices.SortStableFunc(es, func(a, b Entry) int {
		if c := strings.Compare(b.Day, a.Day); c != 0 {
			return c
		}
		if c := b.Created.Compare(a.Created); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// List returns the entries w may read, sorted.
func (s *Store) List(w Who) []Entry {
	s.mu.RLock()
	out := []Entry{}
	for _, e := range s.entries {
		if e.CanRead(w) {
			out = append(out, e.clone())
		}
	}
	s.mu.RUnlock()
	Sort(out)
	return out
}

// Fold lowers and strips accents, for searches ("ete" finds "Été").
func Fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	r, _, err := transform.String(t, s)
	if err != nil {
		r = s
	}
	return strings.ToLower(r)
}

// Matches: every word of q is in the title, the text or the place.
func Matches(e *Entry, q string) bool {
	q = Fold(strings.TrimSpace(q))
	if q == "" {
		return true
	}
	hay := Fold(e.Title + "\n" + e.Text + "\n" + e.Place.Name)
	for _, word := range strings.Fields(q) {
		if !strings.Contains(hay, word) {
			return false
		}
	}
	return true
}

// SameDay reports whether day falls on the month and day of now in an
// earlier year ("one year ago today"). A 29 February is remembered on the
// 28th in the years without one.
func SameDay(day string, now time.Time) (yearsAgo int, ok bool) {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil || t.Year() >= now.Year() {
		return 0, false
	}
	m, d := now.Month(), now.Day()
	if t.Month() == m && t.Day() == d {
		return now.Year() - t.Year(), true
	}
	leap := func(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }
	if t.Month() == time.February && t.Day() == 29 && m == time.February && d == 28 && !leap(now.Year()) {
		return now.Year() - t.Year(), true
	}
	return 0, false
}

// OnThisDay returns the entries w may read written about this day of an
// earlier year, the most recent year first.
func (s *Store) OnThisDay(w Who, now time.Time) []Entry {
	out := []Entry{}
	for _, e := range s.List(w) {
		if _, ok := SameDay(e.Day, now); ok {
			out = append(out, e)
		}
	}
	return out
}

// ForgetUser deletes the entries of a deleted account and takes it out of
// the others' sharing.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, e := range s.entries {
		if e.Owner == user {
			_ = os.Remove(s.path(id))
			delete(s.entries, id)
			continue
		}
		if slices.Contains(e.Share.Users, user) {
			n := e.clone()
			n.Share.Users = slices.DeleteFunc(n.Share.Users, func(u string) bool { return u == user })
			if s.save(&n) == nil {
				*e = n
			}
		}
	}
}

// Count is the number of entries of every account.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.entries)
}

// CountOf is the number of entries an account wrote.
func (s *Store) CountOf(user string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.countLocked(user)
}

// All returns every entry (configuration backup), sorted.
func (s *Store) All() []Entry {
	s.mu.RLock()
	out := make([]Entry, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e.clone())
	}
	s.mu.RUnlock()
	Sort(out)
	return out
}

// Has reports whether an entry exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.entries[id]
	return ok
}

// Import adds an entry of a configuration backup, as it was; an entry that
// exists is left as it is.
func (s *Store) Import(e Entry) error {
	if !idRe.MatchString(e.ID) || e.Owner == "" {
		return invalid("Invalid entry.")
	}
	in := Input{Title: e.Title, Text: e.Text, Day: e.Day, Place: e.Place, Photos: e.Photos}
	if err := in.Clean(); err != nil {
		return err
	}
	sh, err := CleanShare(e.Share, e.Owner)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.entries[e.ID]; ok {
		return nil
	}
	if len(s.entries) >= MaxEntries {
		return ErrTooMany
	}
	n := &Entry{ID: e.ID, Owner: e.Owner, Share: sh, Created: e.Created, Updated: e.Updated}
	in.apply(n)
	if err := s.save(n); err != nil {
		return err
	}
	s.entries[n.ID] = n
	return nil
}
