// Package warranty keeps the home inventory of the "Warranties and
// invoices" app: the things of a household (a fridge, a laptop, a bike…)
// with their room, purchase date and price, serial number, the end of their
// warranty (and a reminder before it), and their files: photos, the invoice,
// manuals. Each item is owned by an account, private or shared with people
// or groups (read only or with editing).
//
// Every item lives in its own folder under the data folder:
//
//	<dir>/<id>/item.json      the item
//	<dir>/<id>/files/<id>     its files
//
// The folders are readable by root only: items are reached through the API,
// which checks who may read or change each one.
package warranty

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

// Limits of an item.
const (
	MaxName     = 120 // characters
	MaxField    = 120 // brand, model, serial, room, shop
	MaxNotes    = 4000
	MaxFiles    = 40 // files per item
	MaxFileName = 120
	MaxShare    = 100 // accounts and groups an item is shared with
	MaxItems    = 5000
	MaxPrice    = 100_000_000_00 // cents (100 million)
	MaxRemind   = 365            // days
	// DefaultRemind is the number of days before the end of a warranty
	// the reminder is sent.
	DefaultRemind = 30
)

var (
	ErrNotFound = errors.New("item not found")
	ErrReadOnly = errors.New("this item is shared with you read only")
	ErrOwner    = errors.New("only the owner of the item can do this")
	ErrConflict = errors.New("the item was changed meanwhile")
	ErrQuota    = errors.New("no more space for the inventory on this account")
	ErrTooMany  = errors.New("too many items")
)

// File kinds.
const (
	KindPhoto   = "photo"
	KindInvoice = "invoice"
	KindManual  = "manual"
	KindOther   = "other"
)

// Kinds lists the kinds of files, in the order they are shown.
var Kinds = []string{KindPhoto, KindInvoice, KindManual, KindOther}

// Share says who the item is shared with, besides its owner.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	// Edit: they can change it (otherwise they only see it).
	Edit bool `json:"edit,omitempty"`
}

// File is a file of an item.
type File struct {
	ID    string    `json:"id"`
	Kind  string    `json:"kind"`
	Name  string    `json:"name"`
	Type  string    `json:"type"`
	Size  int64     `json:"size"`
	Added time.Time `json:"added"`
	By    string    `json:"by"`
}

// Item is a thing of the household, as stored.
type Item struct {
	ID     string `json:"id"`
	Owner  string `json:"owner"`
	Name   string `json:"name"`
	Brand  string `json:"brand,omitempty"`
	Model  string `json:"model,omitempty"`
	Serial string `json:"serial,omitempty"`
	Room   string `json:"room,omitempty"`
	// Purchased: day of purchase (YYYY-MM-DD, "" unknown).
	Purchased string `json:"purchased,omitempty"`
	// Price in cents of Currency (0: unknown).
	Price    int64  `json:"price,omitempty"`
	Currency string `json:"currency,omitempty"`
	Shop     string `json:"shop,omitempty"`
	// WarrantyEnd: last day of the warranty (YYYY-MM-DD, "" none).
	WarrantyEnd string `json:"warrantyEnd,omitempty"`
	// RemindDays: days before WarrantyEnd the owner is reminded (0: the
	// default; -1: no reminder).
	RemindDays int `json:"remindDays,omitempty"`
	// Reminded: the WarrantyEnd a reminder was sent for (one per end date).
	Reminded string `json:"reminded,omitempty"`
	// Paper: a document of the "My papers" app holding the invoice
	// (its identifier), when that app is there.
	Paper     string    `json:"paper,omitempty"`
	Notes     string    `json:"notes,omitempty"`
	Share     Share     `json:"share"`
	Files     []File    `json:"files,omitempty"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
	// Rev grows by one at every change: an editor saving an older revision
	// gets ErrConflict instead of erasing someone else's change.
	Rev int `json:"rev"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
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

// Shared reports whether someone else sees it.
func (it *Item) Shared() bool { return len(it.Share.Users)+len(it.Share.Groups) > 0 }

// Remind is the number of days before the end of the warranty the owner
// is reminded (0: never).
func (it *Item) Remind() int {
	switch {
	case it.RemindDays < 0:
		return 0
	case it.RemindDays == 0:
		return DefaultRemind
	}
	return it.RemindDays
}

// DaysLeft is the number of days from today to the last day of the
// warranty (0 on that day, negative once over); ok is false without one.
func (it *Item) DaysLeft(today time.Time) (days int, ok bool) {
	end, err := time.ParseInLocation(time.DateOnly, it.WarrantyEnd, today.Location())
	if err != nil {
		return 0, false
	}
	y, m, d := today.Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, today.Location())
	return int(end.Sub(start).Hours()/24 + 0.5), true
}

func (it *Item) clone() Item {
	c := *it
	c.Share.Users = slices.Clone(it.Share.Users)
	c.Share.Groups = slices.Clone(it.Share.Groups)
	c.Files = slices.Clone(it.Files)
	return c
}

// Store holds the items of the NAS.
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

// Open loads the items kept in dir (created if missing).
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

// Dir is the folder of the items.
func (s *Store) Dir() string { return s.dir }

func writeAtomic(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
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
	return writeAtomic(filepath.Join(d, "item.json"), it)
}

// ValidationError is a refused value, said to the user.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// cleanLine drops control characters and trims a one-line text.
func cleanLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// cleanText drops control characters but new lines.
func cleanText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

var currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)

// Input is an item sent by the editor. Nil fields are left as they are.
type Input struct {
	Name        *string `json:"name"`
	Brand       *string `json:"brand"`
	Model       *string `json:"model"`
	Serial      *string `json:"serial"`
	Room        *string `json:"room"`
	Purchased   *string `json:"purchased"`
	Price       *int64  `json:"price"`
	Currency    *string `json:"currency"`
	Shop        *string `json:"shop"`
	WarrantyEnd *string `json:"warrantyEnd"`
	RemindDays  *int    `json:"remindDays"`
	Paper       *string `json:"paper"`
	Notes       *string `json:"notes"`
}

func validDate(v, what string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil || t.Year() < 1900 || t.Year() > 2200 {
		return "", invalid("invalid date for %s (YYYY-MM-DD)", what)
	}
	return t.Format(time.DateOnly), nil
}

func (in Input) apply(it *Item) error {
	line := func(p *string, dst *string, max int, what string) error {
		if p == nil {
			return nil
		}
		v := cleanLine(*p)
		if utf8.RuneCountInString(v) > max {
			return invalid("%s too long (%d characters at most)", what, max)
		}
		*dst = v
		return nil
	}
	for _, f := range []struct {
		p    *string
		dst  *string
		max  int
		what string
	}{
		{in.Name, &it.Name, MaxName, "name"},
		{in.Brand, &it.Brand, MaxField, "brand"},
		{in.Model, &it.Model, MaxField, "model"},
		{in.Serial, &it.Serial, MaxField, "serial number"},
		{in.Room, &it.Room, MaxField, "room"},
		{in.Shop, &it.Shop, MaxField, "shop"},
		{in.Paper, &it.Paper, 64, "document"},
	} {
		if err := line(f.p, f.dst, f.max, f.what); err != nil {
			return err
		}
	}
	if in.Notes != nil {
		v := cleanText(*in.Notes)
		if utf8.RuneCountInString(v) > MaxNotes {
			return invalid("notes too long (%d characters at most)", MaxNotes)
		}
		it.Notes = v
	}
	if in.Purchased != nil {
		v, err := validDate(*in.Purchased, "the purchase")
		if err != nil {
			return err
		}
		it.Purchased = v
	}
	if in.WarrantyEnd != nil {
		v, err := validDate(*in.WarrantyEnd, "the end of the warranty")
		if err != nil {
			return err
		}
		it.WarrantyEnd = v
	}
	if in.Price != nil {
		if *in.Price < 0 || *in.Price > MaxPrice {
			return invalid("invalid price")
		}
		it.Price = *in.Price
	}
	if in.Currency != nil {
		v := strings.ToUpper(strings.TrimSpace(*in.Currency))
		if v != "" && !currencyRe.MatchString(v) {
			return invalid("invalid currency (a three-letter code such as EUR)")
		}
		it.Currency = v
	}
	if in.RemindDays != nil {
		if *in.RemindDays < -1 || *in.RemindDays > MaxRemind {
			return invalid("invalid reminder (%d days at most)", MaxRemind)
		}
		it.RemindDays = *in.RemindDays
	}
	if it.Name == "" {
		return invalid("give the item a name")
	}
	if it.Purchased != "" && it.WarrantyEnd != "" && it.WarrantyEnd < it.Purchased {
		return invalid("the warranty ends before the purchase")
	}
	return nil
}

// Create adds an item owned by w.
func (s *Store) Create(w Who, in Input) (Item, error) {
	if w.User == "" {
		return Item{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.m) >= MaxItems {
		return Item{}, ErrTooMany
	}
	now := s.now()
	it := Item{ID: newID(), Owner: w.User, Share: Share{}, Created: now, Updated: now, UpdatedBy: w.User, Rev: 1}
	if err := in.apply(&it); err != nil {
		return Item{}, err
	}
	if err := s.save(&it); err != nil {
		return Item{}, err
	}
	s.m[it.ID] = &it
	return it.clone(), nil
}

// get returns the item if w may read it (lock held).
func (s *Store) get(w Who, id string) (*Item, error) {
	it, ok := s.m[id]
	if !ok || !it.CanRead(w) {
		return nil, ErrNotFound
	}
	return it, nil
}

// Get returns an item w may read.
func (s *Store) Get(w Who, id string) (Item, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	it, err := s.get(w, id)
	if err != nil {
		return Item{}, err
	}
	return it.clone(), nil
}

// List returns the items w may read, by room then name.
func (s *Store) List(w Who) []Item {
	s.mu.RLock()
	out := []Item{}
	for _, it := range s.m {
		if it.CanRead(w) {
			out = append(out, it.clone())
		}
	}
	s.mu.RUnlock()
	Sort(out)
	return out
}

// Sort orders items by room, then name (case and accents ignored).
func Sort(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := Fold(items[i].Room), Fold(items[j].Room)
		if a != b {
			if a == "" || b == "" {
				return b == "" // without a room last
			}
			return a < b
		}
		if x, y := Fold(items[i].Name), Fold(items[j].Name); x != y {
			return x < y
		}
		return items[i].ID < items[j].ID
	})
}

// Update changes an item w may edit; baseRev is the revision the editor
// started from (0: no check).
func (s *Store) Update(w Who, id string, baseRev int, in Input) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.get(w, id)
	if err != nil {
		return Item{}, err
	}
	if !it.CanEdit(w) {
		return Item{}, ErrReadOnly
	}
	if baseRev != 0 && baseRev != it.Rev {
		return Item{}, ErrConflict
	}
	next := it.clone()
	if err := in.apply(&next); err != nil {
		return Item{}, err
	}
	next.Rev++
	next.Updated, next.UpdatedBy = s.now(), w.User
	if err := s.save(&next); err != nil {
		return Item{}, err
	}
	*it = next
	return next.clone(), nil
}

func dedupe(in []string) []string {
	out := []string{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// SetShare sets who else sees the item (owner only). Users and groups
// must have been checked by the caller.
func (s *Store) SetShare(w Who, id string, sh Share) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.get(w, id)
	if err != nil {
		return Item{}, err
	}
	if !it.Owns(w) {
		return Item{}, ErrOwner
	}
	sh.Users = slices.DeleteFunc(dedupe(sh.Users), func(u string) bool { return u == it.Owner })
	sh.Groups = dedupe(sh.Groups)
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Item{}, invalid("shared with too many accounts and groups (%d at most)", MaxShare)
	}
	if len(sh.Users)+len(sh.Groups) == 0 {
		sh.Edit = false
	}
	next := it.clone()
	next.Share = sh
	next.Rev++
	next.Updated, next.UpdatedBy = s.now(), w.User
	if err := s.save(&next); err != nil {
		return Item{}, err
	}
	*it = next
	return next.clone(), nil
}

// Delete removes an item and its files (owner only).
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
	delete(s.m, id)
	return os.RemoveAll(filepath.Join(s.dir, id))
}

// ForgetUser removes the items of a deleted account and takes it out of
// the items shared with it.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, it := range s.m {
		if it.Owner == user {
			delete(s.m, id)
			_ = os.RemoveAll(filepath.Join(s.dir, id))
			continue
		}
		if slices.Contains(it.Share.Users, user) {
			it.Share.Users = slices.DeleteFunc(it.Share.Users, func(u string) bool { return u == user })
			if !it.Shared() {
				it.Share.Edit = false
			}
			_ = s.save(it)
		}
	}
}

// Usage is the space used by the items an account owns, in bytes.
func (s *Store) Usage(user string) int64 {
	s.mu.RLock()
	var ids []string
	for id, it := range s.m {
		if it.Owner == user {
			ids = append(ids, id)
		}
	}
	s.mu.RUnlock()
	var total int64
	for _, id := range ids {
		_ = filepath.WalkDir(filepath.Join(s.dir, id), func(_ string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if fi, err := d.Info(); err == nil {
					total += fi.Size()
				}
			}
			return nil
		})
	}
	return total
}

// Fold lowers a text and drops its accents, for searching and sorting.
func Fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		out = s
	}
	return strings.ToLower(out)
}

// Matches reports whether every word of the query is in the item (name,
// brand, model, serial number, room, shop or notes).
func Matches(it *Item, q string) bool {
	words := strings.Fields(Fold(q))
	if len(words) == 0 {
		return true
	}
	hay := Fold(strings.Join([]string{it.Name, it.Brand, it.Model, it.Serial, it.Room, it.Shop, it.Notes}, "\n"))
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// Rooms lists the rooms of the items w sees, sorted.
func (s *Store) Rooms(w Who) []string {
	out := []string{}
	for _, it := range s.List(w) {
		if it.Room != "" && !slices.ContainsFunc(out, func(r string) bool { return Fold(r) == Fold(it.Room) }) {
			out = append(out, it.Room)
		}
	}
	sort.Slice(out, func(i, j int) bool { return Fold(out[i]) < Fold(out[j]) })
	return out
}

func (s *Store) filesDir(id string) string { return filepath.Join(s.dir, id, "files") }

// CleanFileName keeps a safe display name for a file.
func CleanFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(cleanLine(name), "\\", "/"))
	if name == "." || name == "/" || name == "" {
		name = "file"
	}
	if r := []rune(name); len(r) > MaxFileName {
		name = string(r[:MaxFileName])
	}
	return name
}

// AddFile stores a file read from r (at most max bytes) on an item w may
// edit. quota is asked whether the owner has room for it.
func (s *Store) AddFile(w Who, id, kind, name, ctype string, r io.Reader, max int64, quota func(add int64) error) (File, error) {
	if !slices.Contains(Kinds, kind) {
		return File{}, invalid("unknown kind of file")
	}
	s.mu.RLock()
	it, err := s.get(w, id)
	if err == nil && !it.CanEdit(w) {
		err = ErrReadOnly
	}
	if err == nil && len(it.Files) >= MaxFiles {
		err = invalid("too many files on this item (%d at most)", MaxFiles)
	}
	s.mu.RUnlock()
	if err != nil {
		return File{}, err
	}
	// Written aside first: the space check must not count it yet.
	tmpDir := filepath.Join(s.dir, "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return File{}, err
	}
	f := File{ID: newID(), Kind: kind, Name: CleanFileName(name), Type: ctype, Added: s.now(), By: w.User}
	p := filepath.Join(tmpDir, f.ID)
	fh, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return File{}, err
	}
	nw, err := io.Copy(fh, io.LimitReader(r, max+1))
	if cerr := fh.Close(); err == nil {
		err = cerr
	}
	if err == nil && nw > max {
		err = invalid("the file is too large (%d MB at most)", max>>20)
	}
	if err == nil && nw == 0 {
		err = invalid("the file is empty")
	}
	if err == nil && quota != nil {
		err = quota(nw)
	}
	if err != nil {
		_ = os.Remove(p)
		return File{}, err
	}
	f.Size = nw
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err = s.get(w, id)
	if err == nil {
		err = os.MkdirAll(s.filesDir(id), 0o700)
	}
	if err == nil {
		err = os.Rename(p, filepath.Join(s.filesDir(id), f.ID))
	}
	if err != nil {
		_ = os.Remove(p)
		return File{}, err
	}
	next := it.clone()
	next.Files = append(next.Files, f)
	next.Rev++
	next.Updated, next.UpdatedBy = s.now(), w.User
	if err := s.save(&next); err != nil {
		_ = os.Remove(filepath.Join(s.filesDir(id), f.ID))
		return File{}, err
	}
	*it = next
	return f, nil
}

// OpenFile opens a file of an item w may read.
func (s *Store) OpenFile(w Who, id, fid string) (*os.File, File, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	it, err := s.get(w, id)
	if err != nil {
		return nil, File{}, err
	}
	for _, f := range it.Files {
		if f.ID == fid {
			fh, err := os.Open(filepath.Join(s.filesDir(id), f.ID))
			if err != nil {
				return nil, f, ErrNotFound
			}
			return fh, f, nil
		}
	}
	return nil, File{}, ErrNotFound
}

// RemoveFile deletes a file of an item w may edit.
func (s *Store) RemoveFile(w Who, id, fid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.get(w, id)
	if err != nil {
		return err
	}
	if !it.CanEdit(w) {
		return ErrReadOnly
	}
	next := it.clone()
	before := len(next.Files)
	next.Files = slices.DeleteFunc(next.Files, func(f File) bool { return f.ID == fid })
	if len(next.Files) == before {
		return ErrNotFound
	}
	next.Rev++
	next.Updated, next.UpdatedBy = s.now(), w.User
	if err := s.save(&next); err != nil {
		return err
	}
	*it = next
	if idRe.MatchString(fid) {
		_ = os.Remove(filepath.Join(s.filesDir(id), fid))
		_ = os.Remove(s.thumbPath(id, fid))
	}
	return nil
}

// Due returns the items whose warranty ends within their reminder delay
// (and is not over) and that were not reminded for this end yet.
func (s *Store) Due(today time.Time) []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Item{}
	for _, it := range s.m {
		days, ok := it.DaysLeft(today)
		if !ok || it.Remind() == 0 || days < 0 || days > it.Remind() || it.Reminded == it.WarrantyEnd {
			continue
		}
		out = append(out, it.clone())
	}
	Sort(out)
	return out
}

// MarkReminded notes that the reminder for the current end of the
// warranty of an item was sent.
func (s *Store) MarkReminded(id, end string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if it, ok := s.m[id]; ok && it.WarrantyEnd == end {
		it.Reminded = end
		_ = s.save(it)
	}
}

// Count is the number of items on the NAS.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}

// All returns every item (configuration backup), sorted.
func (s *Store) All() []Item {
	s.mu.RLock()
	out := make([]Item, 0, len(s.m))
	for _, it := range s.m {
		c := it.clone()
		out = append(out, c)
	}
	s.mu.RUnlock()
	Sort(out)
	return out
}

// Has reports whether an item exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.m[id]
	return ok
}

// Import adds an item from a configuration backup (without its files,
// which stay in the data backups); an existing item is left as it is.
func (s *Store) Import(it Item) error {
	if !idRe.MatchString(it.ID) || it.Owner == "" {
		return invalid("invalid item")
	}
	c := it.clone()
	c.Files = nil
	if err := (Input{}).apply(&c); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[c.ID]; ok {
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
