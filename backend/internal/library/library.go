// Package library keeps the family's home library: books, comics, board
// games, films, music and video games, with where they are kept (a shelf),
// a cover and who has one at the moment (a loan of the Loans app,
// internal/loans). An item is owned by the account that added it, private
// or shared with people or groups (read only or with editing), like a loan.
//
// Every item lives in its own folder under the data folder:
//
//	<dir>/<id>/item.json   the item
//	<dir>/<id>/cover.jpg   its cover (re-encoded by the server, no EXIF)
//	<dir>/<id>/thumb.jpg   a small copy of the cover
//
// The folders are readable by root only: the library is reached through
// the API, which checks who may read or change each item.
package library

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"strataos/internal/loans"
)

// Limits of an item.
const (
	MaxTitle    = 200 // characters
	MaxCreators = 200
	MaxShort    = 120 // publisher, series
	MaxVolume   = 20
	MaxShelf    = 80
	MaxNotes    = 2000
	MaxShare    = loans.MaxShare
	MaxItems    = 20000
)

// Kinds of items (an unknown kind is "other").
var Kinds = []string{"book", "comic", "boardgame", "film", "music", "videogame", "other"}

// LoanKind is the kind of a loan of the Loans app for an item kind.
func LoanKind(kind string) string {
	switch kind {
	case "book", "comic":
		return "book"
	case "boardgame":
		return "game"
	case "film", "music", "videogame":
		return "video"
	}
	return "other"
}

var (
	ErrNotFound = errors.New("item not found")
	ErrReadOnly = errors.New("this item is shared with you read only")
	ErrOwner    = errors.New("only the person who added the item can do this")
	ErrConflict = errors.New("the item was changed meanwhile")
	ErrQuota    = errors.New("no more space for covers on this account")
	ErrTooMany  = errors.New("too many items in the library")
)

// Who is the account asking, with its groups (as for a loan).
type Who = loans.Who

// Share says who an item is shared with, besides its owner (as for a loan).
type Share = loans.Share

// Item is an item of the library as stored.
type Item struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// Creators: the authors, director, artist or game designer.
	Creators  string `json:"creators,omitempty"`
	Publisher string `json:"publisher,omitempty"`
	// Year: of publication or release (0: unknown).
	Year int `json:"year,omitempty"`
	// Series and Volume: a comic series, a saga ("Astérix", "12").
	Series string `json:"series,omitempty"`
	Volume string `json:"volume,omitempty"`
	// Code: the barcode (ISBN or EAN), digits only.
	Code string `json:"code,omitempty"`
	// Shelf: where it is kept ("Living room, top shelf").
	Shelf string `json:"shelf,omitempty"`
	Notes string `json:"notes,omitempty"`
	// Cover: when the cover was set (zero: none).
	Cover time.Time `json:"cover,omitzero"`
	// LoanID and LoanOwner: the last loan of the Loans app made from the
	// library for it (the thing is out while that loan is).
	LoanID    string    `json:"loanId,omitempty"`
	LoanOwner string    `json:"loanOwner,omitempty"`
	Share     Share     `json:"share"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
	// Rev grows by one at every change: a form saving an older revision
	// gets ErrConflict instead of erasing someone else's change.
	Rev int `json:"rev"`
}

// Owns reports whether w owns it.
func (it *Item) Owns(w Who) bool { return it.Owner == w.User }

// CanRead reports whether w may see it.
func (it *Item) CanRead(w Who) bool {
	if w.User == "" {
		return false
	}
	if it.Owner == w.User || slices.Contains(it.Share.Users, w.User) {
		return true
	}
	for _, g := range it.Share.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// CanEdit reports whether w may change it.
func (it *Item) CanEdit(w Who) bool { return it.Owns(w) || (it.Share.Edit && it.CanRead(w)) }

// Shared reports whether it is shared with anyone.
func (it *Item) Shared() bool { return len(it.Share.Users)+len(it.Share.Groups) > 0 }

func (it *Item) clone() Item {
	c := *it
	c.Share.Users = slices.Clone(it.Share.Users)
	c.Share.Groups = slices.Clone(it.Share.Groups)
	return c
}

// Store holds the library of the NAS.
type Store struct {
	dir string
	mu  sync.RWMutex
	m   map[string]*Item
	now func() time.Time
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ValidID reports whether id looks like an item ID.
func ValidID(id string) bool { return idRe.MatchString(id) }

// Open loads the library kept in dir (created if missing).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, m: map[string]*Item{}, now: time.Now}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.IsDir() || !idRe.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "item.json"))
		if err != nil {
			continue
		}
		var it Item
		if json.Unmarshal(b, &it) != nil || it.ID != e.Name() || it.Owner == "" {
			continue
		}
		s.m[it.ID] = &it
	}
	return s, nil
}

// Dir is the folder of the library.
func (s *Store) Dir() string { return s.dir }

func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) save(it *Item) error {
	d := filepath.Join(s.dir, it.ID)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(it)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(d, "item.json"), b)
}

// Input is an item as the form sends it.
type Input struct {
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Creators  string `json:"creators"`
	Publisher string `json:"publisher"`
	Year      int    `json:"year"`
	Series    string `json:"series"`
	Volume    string `json:"volume"`
	Code      string `json:"code"`
	Shelf     string `json:"shelf"`
	Notes     string `json:"notes"`
}

// ValidationError is an invalid input (said to the user as is).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// CleanLine makes a text one clean line (no control characters).
func CleanLine(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func cleanText(s string) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\r\n", "\n"), "")
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// Truncate cuts s to n characters at most.
func Truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n]))
}

// apply checks in and copies it into it (thisYear bounds the year).
func (in Input) apply(it *Item, thisYear int) error {
	title, creators, publisher := CleanLine(in.Title), CleanLine(in.Creators), CleanLine(in.Publisher)
	series, volume, shelf, notes := CleanLine(in.Series), CleanLine(in.Volume), CleanLine(in.Shelf), cleanText(in.Notes)
	long := func(s string, n int) bool { return utf8.RuneCountInString(s) > n }
	switch {
	case title == "":
		return invalid("give it a title")
	case long(title, MaxTitle):
		return invalid("the title is too long (%d characters at most)", MaxTitle)
	case long(creators, MaxCreators):
		return invalid("the names of the authors are too long (%d characters at most)", MaxCreators)
	case long(publisher, MaxShort), long(series, MaxShort):
		return invalid("the publisher or the series is too long (%d characters at most)", MaxShort)
	case long(volume, MaxVolume):
		return invalid("the volume number is too long (%d characters at most)", MaxVolume)
	case long(shelf, MaxShelf):
		return invalid("the name of the shelf is too long (%d characters at most)", MaxShelf)
	case long(notes, MaxNotes):
		return invalid("the notes are too long (%d characters at most)", MaxNotes)
	}
	if in.Year != 0 && (in.Year < 1000 || in.Year > thisYear+1) {
		return invalid("invalid year: %d", in.Year)
	}
	code := ""
	if strings.TrimSpace(in.Code) != "" {
		c, ok := NormalizeCode(in.Code)
		if !ok {
			return invalid("this barcode or ISBN is not valid: check the digits")
		}
		code = c
	}
	kind := in.Kind
	if !slices.Contains(Kinds, kind) {
		kind = "other"
	}
	it.Kind, it.Title, it.Creators, it.Publisher, it.Year = kind, title, creators, publisher, in.Year
	it.Series, it.Volume, it.Code, it.Shelf, it.Notes = series, volume, code, shelf, notes
	return nil
}

// Create adds an item owned by w.
func (s *Store) Create(w Who, in Input) (Item, error) {
	now := s.now()
	it := &Item{ID: newID(), Owner: w.User, Created: now, Updated: now, UpdatedBy: w.User, Rev: 1}
	if err := in.apply(it, now.Year()); err != nil {
		return Item{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.m) >= MaxItems {
		return Item{}, ErrTooMany
	}
	if err := s.save(it); err != nil {
		return Item{}, err
	}
	s.m[it.ID] = it
	return it.clone(), nil
}

func (s *Store) get(w Who, id string) (*Item, error) {
	it := s.m[id]
	if it == nil || !it.CanRead(w) {
		return nil, ErrNotFound
	}
	return it, nil
}

// Get returns an item w may see.
func (s *Store) Get(w Who, id string) (Item, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	it, err := s.get(w, id)
	if err != nil {
		return Item{}, err
	}
	return it.clone(), nil
}

// List returns the items w may see, sorted.
func (s *Store) List(w Who) []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Item{}
	for _, it := range s.m {
		if it.CanRead(w) {
			out = append(out, it.clone())
		}
	}
	Sort(out)
	return out
}

// sortKey orders titles without their leading article ("Le", "The"…) and
// accents, with the volume of a series in number order.
func sortKey(it *Item) string {
	t := it.Title
	if it.Series != "" {
		t = it.Series
	}
	t = Fold(t)
	for _, a := range []string{"the ", "a ", "an ", "le ", "la ", "les ", "l'", "un ", "une ", "der ", "die ", "das ", "el ", "los ", "las ", "il ", "lo ", "gli ", "de ", "het ", "o ", "os ", "as "} {
		if rest, ok := strings.CutPrefix(t, a); ok && rest != "" {
			t = rest
			break
		}
	}
	return t
}

func volumeNum(v string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimLeft(v, "0#n°. "))
	if err != nil {
		if strings.Trim(v, "0") == "" && v != "" {
			return 0, true
		}
		return 0, false
	}
	return n, true
}

// Sort orders items by title (a series by volume).
func Sort(items []Item) {
	keys := make(map[string]string, len(items))
	for i := range items {
		keys[items[i].ID] = sortKey(&items[i])
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := &items[i], &items[j]
		if ka, kb := keys[a.ID], keys[b.ID]; ka != kb {
			return ka < kb
		}
		if a.Series != "" && a.Series == b.Series && a.Volume != b.Volume {
			na, oka := volumeNum(a.Volume)
			nb, okb := volumeNum(b.Volume)
			if oka && okb && na != nb {
				return na < nb
			}
			return a.Volume < b.Volume
		}
		if a.Title != b.Title {
			return Fold(a.Title) < Fold(b.Title)
		}
		return a.ID < b.ID
	})
}

// change applies f to a copy of the item w may edit, saves it and returns
// it. baseRev is the revision the form started from (0: no check).
func (s *Store) change(w Who, id string, baseRev int, ownerOnly bool, f func(it *Item) error) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.get(w, id)
	if err != nil {
		return Item{}, err
	}
	if ownerOnly && !it.Owns(w) {
		return Item{}, ErrOwner
	}
	if !it.CanEdit(w) {
		return Item{}, ErrReadOnly
	}
	if baseRev > 0 && baseRev != it.Rev {
		return it.clone(), ErrConflict
	}
	next := it.clone()
	if err := f(&next); err != nil {
		return Item{}, err
	}
	next.Rev, next.Updated, next.UpdatedBy = it.Rev+1, s.now(), w.User
	if err := s.save(&next); err != nil {
		return Item{}, err
	}
	*it = next
	return it.clone(), nil
}

// Update changes an item w may edit.
func (s *Store) Update(w Who, id string, baseRev int, in Input) (Item, error) {
	year := s.now().Year()
	return s.change(w, id, baseRev, false, func(it *Item) error { return in.apply(it, year) })
}

// SetLoan records the loan made for an item w may edit ("" forgets it).
func (s *Store) SetLoan(w Who, id, loanID, loanOwner string) (Item, error) {
	if loanID != "" && !loans.ValidID(loanID) {
		return Item{}, invalid("invalid loan")
	}
	return s.change(w, id, 0, false, func(it *Item) error {
		it.LoanID, it.LoanOwner = loanID, loanOwner
		if loanID == "" {
			it.LoanOwner = ""
		}
		return nil
	})
}

// Delete removes an item and its cover (its owner only).
func (s *Store) Delete(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.get(w, id)
	if err != nil {
		return err
	}
	if !it.Owns(w) {
		return ErrOwner
	}
	if err := os.RemoveAll(filepath.Join(s.dir, id)); err != nil {
		return err
	}
	delete(s.m, id)
	return nil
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

// SetShare sets who the item is shared with (its owner only).
func (s *Store) SetShare(w Who, id string, sh Share) (Item, error) {
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Item{}, invalid("shared with too many accounts")
	}
	sh.Users = slices.DeleteFunc(dedupe(sh.Users), func(u string) bool { return u == w.User })
	sh.Groups = dedupe(sh.Groups)
	if len(sh.Users)+len(sh.Groups) == 0 {
		sh.Edit = false
	}
	return s.change(w, id, 0, true, func(it *Item) error {
		it.Share = sh
		return nil
	})
}

// ShareMany shares every item of w's (owned) in ids the same way; it
// returns how many were changed.
func (s *Store) ShareMany(w Who, ids []string, sh Share) (int, error) {
	n := 0
	for _, id := range ids {
		if _, err := s.SetShare(w, id, sh); err != nil {
			if errors.Is(err, ErrNotFound) || errors.Is(err, ErrOwner) {
				continue
			}
			return n, err
		}
		n++
	}
	return n, nil
}

func (s *Store) coverPath(id string, thumb bool) string {
	if thumb {
		return filepath.Join(s.dir, id, "thumb.jpg")
	}
	return filepath.Join(s.dir, id, "cover.jpg")
}

// SetCover stores the cover of an item w may edit (already re-encoded:
// cover and its small copy). quota checks the space it takes (nil: none).
func (s *Store) SetCover(w Who, id string, cover, thumb []byte, quota func(add int64) error) (Item, error) {
	if quota != nil {
		old := s.coverSize(id)
		if add := int64(len(cover)+len(thumb)) - old; add > 0 {
			if err := quota(add); err != nil {
				return Item{}, err
			}
		}
	}
	return s.change(w, id, 0, false, func(it *Item) error {
		if err := writeAtomic(s.coverPath(it.ID, false), cover); err != nil {
			return err
		}
		if err := writeAtomic(s.coverPath(it.ID, true), thumb); err != nil {
			return err
		}
		it.Cover = s.now()
		return nil
	})
}

// RemoveCover deletes the cover of an item w may edit.
func (s *Store) RemoveCover(w Who, id string) (Item, error) {
	return s.change(w, id, 0, false, func(it *Item) error {
		_ = os.Remove(s.coverPath(it.ID, false))
		_ = os.Remove(s.coverPath(it.ID, true))
		it.Cover = time.Time{}
		return nil
	})
}

// Cover returns the cover (or its small copy) of an item w may see.
func (s *Store) Cover(w Who, id string, thumb bool) ([]byte, time.Time, error) {
	s.mu.RLock()
	it, err := s.get(w, id)
	var at time.Time
	if err == nil {
		at = it.Cover
	}
	s.mu.RUnlock()
	if err != nil {
		return nil, at, err
	}
	if at.IsZero() {
		return nil, at, ErrNotFound
	}
	b, err := os.ReadFile(s.coverPath(id, thumb))
	if err != nil {
		return nil, at, ErrNotFound
	}
	return b, at, nil
}

func (s *Store) coverSize(id string) int64 {
	var n int64
	for _, t := range []bool{false, true} {
		if fi, err := os.Stat(s.coverPath(id, t)); err == nil {
			n += fi.Size()
		}
	}
	return n
}

// Usage is the space the items of an account take (their covers), in bytes.
func (s *Store) Usage(user string) int64 {
	s.mu.RLock()
	var ids []string
	for id, it := range s.m {
		if it.Owner == user && !it.Cover.IsZero() {
			ids = append(ids, id)
		}
	}
	s.mu.RUnlock()
	var total int64
	for _, id := range ids {
		total += s.coverSize(id)
	}
	return total
}

// Shelves lists the shelves of the items w may see, the most used first
// (for the form's suggestions and the filter).
func (s *Store) Shelves(w Who) []string {
	s.mu.RLock()
	count := map[string]int{}
	name := map[string]string{}
	for _, it := range s.m {
		if it.Shelf != "" && it.CanRead(w) {
			k := Fold(it.Shelf)
			count[k]++
			if _, ok := name[k]; !ok {
				name[k] = it.Shelf
			}
		}
	}
	s.mu.RUnlock()
	keys := make([]string, 0, len(count))
	for k := range count {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if count[keys[i]] != count[keys[j]] {
			return count[keys[i]] > count[keys[j]]
		}
		return keys[i] < keys[j]
	})
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, name[k])
	}
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

// ForgetUser deletes the items of a deleted account and takes it out of
// the others' sharing.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, it := range s.m {
		if it.Owner == user {
			delete(s.m, id)
			_ = os.RemoveAll(filepath.Join(s.dir, id))
			continue
		}
		changed := false
		if slices.Contains(it.Share.Users, user) {
			it.Share.Users = slices.DeleteFunc(it.Share.Users, func(u string) bool { return u == user })
			if !it.Shared() {
				it.Share.Edit = false
			}
			changed = true
		}
		if it.LoanOwner == user { // their loans are gone with them
			it.LoanID, it.LoanOwner = "", ""
			changed = true
		}
		if changed {
			_ = s.save(it)
		}
	}
}

// Count is the number of items on the NAS.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}

// All returns every item, oldest first (for the configuration backup:
// without their covers).
func (s *Store) All() []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Item, 0, len(s.m))
	for _, it := range s.m {
		c := it.clone()
		c.Cover = time.Time{}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.Before(out[j].Created)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Has reports whether an item with this ID exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.m[id] != nil
}

// Import adds an item from a backup as it was (an existing ID is left
// alone; its cover is not in the backup).
func (s *Store) Import(it Item) error {
	if !idRe.MatchString(it.ID) || it.Owner == "" {
		return invalid("invalid item")
	}
	c := Item{ID: it.ID, Owner: it.Owner, Created: it.Created, Updated: it.Updated, UpdatedBy: it.UpdatedBy, Rev: max(it.Rev, 1)}
	in := Input{Kind: it.Kind, Title: it.Title, Creators: it.Creators, Publisher: it.Publisher, Year: it.Year, Series: it.Series, Volume: it.Volume, Code: it.Code, Shelf: it.Shelf, Notes: it.Notes}
	if err := in.apply(&c, 9999); err != nil {
		return err
	}
	if it.LoanID != "" && loans.ValidID(it.LoanID) {
		c.LoanID, c.LoanOwner = it.LoanID, it.LoanOwner
	}
	if len(it.Share.Users)+len(it.Share.Groups) > MaxShare {
		return invalid("shared with too many accounts")
	}
	c.Share = Share{Users: dedupe(it.Share.Users), Groups: dedupe(it.Share.Groups), Edit: it.Share.Edit}
	if c.Created.IsZero() {
		c.Created = s.now()
	}
	if c.Updated.IsZero() {
		c.Updated = c.Created
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[c.ID] != nil {
		return nil
	}
	if len(s.m) >= MaxItems {
		return ErrTooMany
	}
	if err := s.save(&c); err != nil {
		return err
	}
	s.m[c.ID] = &c
	return nil
}

// Fold lowers a text and drops its accents, for searching.
func Fold(s string) string { return loans.Fold(s) }

// Matches reports whether every word of q is in the item (title, authors,
// series, publisher, shelf, notes, barcode), accents and case aside.
func (it *Item) Matches(q string) bool {
	hay := Fold(strings.Join([]string{it.Title, it.Creators, it.Series, it.Publisher, it.Shelf, it.Notes, it.Code}, " "))
	for _, w := range strings.Fields(Fold(q)) {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}
