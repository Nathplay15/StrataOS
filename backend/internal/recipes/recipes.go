// Package recipes keeps the family recipes of the Recipes app: recipes owned
// by an account, private or shared with people or groups (read only or with
// editing), with ingredients, steps, tags, favourites and photos.
//
// Every recipe lives in its own folder under the data folder:
//
//	<dir>/<id>/recipe.json        the recipe
//	<dir>/<id>/photos/<photo id>  its photos
//
// The folders are readable by root only: recipes are reached through the
// API, which checks who may read (or change) each one.
//
// The texts are plain text (never HTML): the interface shows them as text.
package recipes

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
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

// Limits of a recipe.
const (
	MaxTitle       = 200  // characters
	MaxDescription = 2000 // characters
	MaxNotes       = 5000 // characters
	MaxIngredients = 150  // lines
	MaxIngredient  = 300  // characters a line
	MaxSteps       = 100
	MaxStep        = 3000 // characters a step
	MaxTags        = 20
	MaxTag         = 40 // characters
	MaxSource      = 2000
	MaxServings    = 1000
	MaxMinutes     = 100000
	MaxPhotos      = 12
	MaxShare       = 100 // accounts and groups a recipe is shared with
	MaxRecipes     = 10000
	// MaxBody is the largest JSON body of a recipe.
	MaxBody = 1 << 20
)

var (
	ErrNotFound = errors.New("recipe not found")
	ErrReadOnly = errors.New("this recipe is shared with you read only")
	ErrOwner    = errors.New("only the owner of the recipe can do this")
	ErrConflict = errors.New("the recipe was changed meanwhile")
	ErrQuota    = errors.New("no more space for recipes on this account")
	ErrTooMany  = errors.New("too many recipes")
	ErrNotImage = errors.New("this file is not a photo (JPEG, PNG, WebP or GIF)")
)

// Share says who the recipe is shared with, besides its owner.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	// Edit: they can change the recipe (otherwise they only read it).
	Edit bool `json:"edit,omitempty"`
}

// Photo is a photo of a recipe (the first one is its cover).
type Photo struct {
	ID    string    `json:"id"`
	Type  string    `json:"type"`
	Size  int64     `json:"size"`
	Added time.Time `json:"added"`
	By    string    `json:"by"`
}

// Recipe is a family recipe.
type Recipe struct {
	ID          string `json:"id"`
	Owner       string `json:"owner"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Servings the quantities are written for (0: not said).
	Servings int `json:"servings"`
	PrepMin  int `json:"prepMin"`
	CookMin  int `json:"cookMin"`
	// Ingredients: one per line ("200 g flour"); a line starting with "#"
	// is a heading ("# For the sauce").
	Ingredients []string `json:"ingredients"`
	// Steps: one per entry; an entry starting with "#" is a heading.
	Steps []string `json:"steps"`
	Tags  []string `json:"tags"`
	Notes string   `json:"notes"`
	// Source: the web page it was imported from (or written by hand: "").
	Source    string    `json:"source"`
	Photos    []Photo   `json:"photos"`
	Share     Share     `json:"share"`
	FavBy     []string  `json:"favBy,omitempty"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
	Rev       int       `json:"rev"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns tells whether w owns the recipe.
func (r *Recipe) Owns(w Who) bool { return r.Owner == w.User }

// CanRead tells whether w may read the recipe.
func (r *Recipe) CanRead(w Who) bool {
	if r.Owns(w) || (w.User != "" && slices.Contains(r.Share.Users, w.User)) {
		return true
	}
	for _, g := range r.Share.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// CanEdit tells whether w may change the recipe.
func (r *Recipe) CanEdit(w Who) bool { return r.Owns(w) || (r.Share.Edit && r.CanRead(w)) }

// Shared tells whether anyone but the owner has the recipe.
func (r *Recipe) Shared() bool { return len(r.Share.Users)+len(r.Share.Groups) > 0 }

// Favorite tells whether user marked the recipe as a favourite.
func (r *Recipe) Favorite(user string) bool { return slices.Contains(r.FavBy, user) }

func (r *Recipe) clone() Recipe {
	c := *r
	c.Ingredients = slices.Clone(r.Ingredients)
	c.Steps = slices.Clone(r.Steps)
	c.Tags = slices.Clone(r.Tags)
	c.Photos = slices.Clone(r.Photos)
	c.Share.Users = slices.Clone(r.Share.Users)
	c.Share.Groups = slices.Clone(r.Share.Groups)
	c.FavBy = slices.Clone(r.FavBy)
	return c
}

// Store holds the recipes of the NAS.
type Store struct {
	dir string
	mu  sync.Mutex
	all map[string]*Recipe
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open loads the recipes of dir (created if missing).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, all: map[string]*Recipe{}}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.IsDir() || !idRe.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "recipe.json"))
		if err != nil {
			continue
		}
		var r Recipe
		if json.Unmarshal(b, &r) != nil || r.ID != e.Name() {
			continue
		}
		s.all[r.ID] = &r
	}
	return s, nil
}

// Dir is the folder of the recipes.
func (s *Store) Dir() string { return s.dir }

func writeAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) save(r *Recipe) error {
	d := filepath.Join(s.dir, r.ID)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(d, "recipe.json"), r)
}

/* ---------- Validation ---------- */

// ValidationError is a refused input, said for people.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// CleanText removes control characters (keeping line breaks when multiline),
// invalid UTF-8 and surrounding spaces.
func CleanText(s string, multiline bool) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' && multiline:
			return r
		case r == '\t':
			return ' '
		case unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || r == '\ufeff':
			if multiline && (r == '\r' || r == '\u2028' || r == '\u2029') {
				return '\n'
			}
			if r == '\n' || r == '\r' {
				return ' '
			}
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// CleanTags trims, deduplicates (ignoring case) and checks tags.
func CleanTags(in []string) ([]string, error) {
	out := []string{}
	for _, t := range in {
		t = strings.TrimLeft(CleanText(t, false), "#")
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if utf8.RuneCountInString(t) > MaxTag {
			return nil, invalid("a tag is too long (%d characters at most)", MaxTag)
		}
		if slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, t) }) {
			continue
		}
		out = append(out, t)
	}
	if len(out) > MaxTags {
		return nil, invalid("too many tags (%d at most)", MaxTags)
	}
	return out, nil
}

// cleanLines cleans a list of one-line (or multi-line) texts, dropping the
// empty ones.
func cleanLines(in []string, max, each int, multiline bool, tooLong, tooMany string) ([]string, error) {
	out := []string{}
	for _, l := range in {
		l = CleanText(l, multiline)
		if l == "" {
			continue
		}
		if utf8.RuneCountInString(l) > each {
			return nil, invalid(tooLong, each)
		}
		out = append(out, l)
	}
	if len(out) > max {
		return nil, invalid(tooMany, max)
	}
	return out, nil
}

// CheckSource accepts an empty source or a web address (http or https).
func CheckSource(s string) (string, error) {
	s = CleanText(s, false)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(s) > MaxSource {
		return "", invalid("the source must be a web address (https://…)")
	}
	u.User = nil
	return u.String(), nil
}

// Input is a change of a recipe (nil: unchanged).
type Input struct {
	Title       *string   `json:"title"`
	Description *string   `json:"description"`
	Servings    *int      `json:"servings"`
	PrepMin     *int      `json:"prepMin"`
	CookMin     *int      `json:"cookMin"`
	Ingredients *[]string `json:"ingredients"`
	Steps       *[]string `json:"steps"`
	Tags        *[]string `json:"tags"`
	Notes       *string   `json:"notes"`
	Source      *string   `json:"source"`
}

func (in Input) apply(r *Recipe) error {
	if in.Title != nil {
		t := CleanText(*in.Title, false)
		if t == "" {
			return invalid("the recipe needs a name")
		}
		if utf8.RuneCountInString(t) > MaxTitle {
			return invalid("the name is too long (%d characters at most)", MaxTitle)
		}
		r.Title = t
	}
	if in.Description != nil {
		d := CleanText(*in.Description, true)
		if utf8.RuneCountInString(d) > MaxDescription {
			return invalid("the description is too long (%d characters at most)", MaxDescription)
		}
		r.Description = d
	}
	if in.Notes != nil {
		d := CleanText(*in.Notes, true)
		if utf8.RuneCountInString(d) > MaxNotes {
			return invalid("the tips are too long (%d characters at most)", MaxNotes)
		}
		r.Notes = d
	}
	for _, n := range []struct {
		p   *int
		dst *int
		max int
	}{{in.Servings, &r.Servings, MaxServings}, {in.PrepMin, &r.PrepMin, MaxMinutes}, {in.CookMin, &r.CookMin, MaxMinutes}} {
		if n.p == nil {
			continue
		}
		if *n.p < 0 || *n.p > n.max {
			return invalid("a number is out of range (0 to %d)", n.max)
		}
		*n.dst = *n.p
	}
	if in.Ingredients != nil {
		l, err := cleanLines(*in.Ingredients, MaxIngredients, MaxIngredient, false, "an ingredient is too long (%d characters at most)", "too many ingredients (%d at most)")
		if err != nil {
			return err
		}
		r.Ingredients = l
	}
	if in.Steps != nil {
		l, err := cleanLines(*in.Steps, MaxSteps, MaxStep, true, "a step is too long (%d characters at most)", "too many steps (%d at most)")
		if err != nil {
			return err
		}
		r.Steps = l
	}
	if in.Tags != nil {
		t, err := CleanTags(*in.Tags)
		if err != nil {
			return err
		}
		r.Tags = t
	}
	if in.Source != nil {
		src, err := CheckSource(*in.Source)
		if err != nil {
			return err
		}
		r.Source = src
	}
	return nil
}

/* ---------- Reading and changing ---------- */

// Create adds a recipe owned by w.
func (s *Store) Create(w Who, in Input, quota func(add int64) error) (Recipe, error) {
	if in.Title == nil {
		return Recipe{}, invalid("the recipe needs a name")
	}
	now := time.Now().UTC().Truncate(time.Second)
	r := &Recipe{ID: newID(), Owner: w.User, Ingredients: []string{}, Steps: []string{}, Tags: []string{}, Photos: []Photo{},
		Share: Share{Users: []string{}, Groups: []string{}}, Created: now, Updated: now, UpdatedBy: w.User, Rev: 1}
	if err := in.apply(r); err != nil {
		return Recipe{}, err
	}
	// The quota reads the usage (which takes the lock): checked before.
	if quota != nil {
		if err := quota(jsonSize(r)); err != nil {
			return Recipe{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.all) >= MaxRecipes {
		return Recipe{}, ErrTooMany
	}
	if err := s.save(r); err != nil {
		return Recipe{}, err
	}
	s.all[r.ID] = r
	return r.clone(), nil
}

func (s *Store) get(w Who, id string) (*Recipe, error) {
	r, ok := s.all[id]
	if !ok || !r.CanRead(w) {
		return nil, ErrNotFound
	}
	return r, nil
}

// Get returns a recipe w may read.
func (s *Store) Get(w Who, id string) (Recipe, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(w, id)
	if err != nil {
		return Recipe{}, err
	}
	return r.clone(), nil
}

// List returns the recipes w may read: favourites first, then by name.
func (s *Store) List(w Who) []Recipe {
	s.mu.Lock()
	out := []Recipe{}
	for _, r := range s.all {
		if r.CanRead(w) {
			out = append(out, r.clone())
		}
	}
	s.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		fi, fj := out[i].Favorite(w.User), out[j].Favorite(w.User)
		if fi != fj {
			return fi
		}
		ti, tj := Fold(out[i].Title), Fold(out[j].Title)
		if ti != tj {
			return ti < tj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Update changes a recipe w may edit. baseRev is the revision the change
// starts from (0: whatever it is now); a recipe changed meanwhile answers
// ErrConflict.
func (s *Store) Update(w Who, id string, baseRev int, in Input, quota func(add int64) error) (Recipe, error) {
	s.mu.Lock()
	r, err := s.get(w, id)
	if err == nil && !r.CanEdit(w) {
		err = ErrReadOnly
	}
	if err == nil && baseRev != 0 && baseRev != r.Rev {
		err = ErrConflict
	}
	var n Recipe
	var add int64
	if err == nil {
		n = r.clone()
		err = in.apply(&n)
		add = jsonSize(&n) - jsonSize(r)
	}
	rev := 0
	if r != nil {
		rev = r.Rev
	}
	s.mu.Unlock()
	if err != nil {
		return Recipe{}, err
	}
	// The quota reads the usage (which takes the lock): checked unlocked.
	if quota != nil && add > 0 {
		if err := quota(add); err != nil {
			return Recipe{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, err = s.get(w, id); err != nil {
		return Recipe{}, err
	}
	if r.Rev != rev {
		return Recipe{}, ErrConflict
	}
	n.Rev++
	n.Updated = time.Now().UTC().Truncate(time.Second)
	n.UpdatedBy = w.User
	if err := s.save(&n); err != nil {
		return Recipe{}, err
	}
	*r = n
	return n.clone(), nil
}

// SetShare changes who has the recipe (its owner only).
func (s *Store) SetShare(w Who, id string, sh Share) (Recipe, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(w, id)
	if err != nil {
		return Recipe{}, err
	}
	if !r.Owns(w) {
		return Recipe{}, ErrOwner
	}
	users := dedupe(slices.DeleteFunc(slices.Clone(sh.Users), func(u string) bool { return u == r.Owner }))
	groups := dedupe(sh.Groups)
	if len(users)+len(groups) > MaxShare {
		return Recipe{}, invalid("shared with too many accounts and groups (%d at most)", MaxShare)
	}
	n := r.clone()
	n.Share = Share{Users: users, Groups: groups, Edit: sh.Edit && len(users)+len(groups) > 0}
	// (A favourite mark of someone who loses the recipe stays: it shows
	// nothing, and comes back if the recipe is shared with them again.)
	if err := s.save(&n); err != nil {
		return Recipe{}, err
	}
	*r = n
	return n.clone(), nil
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

// SetFavorite marks (or unmarks) a recipe w may read as one of w's favourites.
func (s *Store) SetFavorite(w Who, id string, on bool) (Recipe, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(w, id)
	if err != nil {
		return Recipe{}, err
	}
	n := r.clone()
	n.FavBy = slices.DeleteFunc(n.FavBy, func(u string) bool { return u == w.User })
	if on {
		n.FavBy = append(n.FavBy, w.User)
	}
	if err := s.save(&n); err != nil {
		return Recipe{}, err
	}
	*r = n
	return n.clone(), nil
}

// Delete removes a recipe and its photos (its owner only).
func (s *Store) Delete(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(w, id)
	if err != nil {
		return err
	}
	if !r.Owns(w) {
		return ErrOwner
	}
	if err := os.RemoveAll(filepath.Join(s.dir, id)); err != nil {
		return err
	}
	delete(s.all, id)
	return nil
}

// ForgetUser removes the recipes of a deleted account, and the account from
// the others' sharing and favourites.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, r := range s.all {
		if r.Owner == user {
			_ = os.RemoveAll(filepath.Join(s.dir, id))
			delete(s.all, id)
			continue
		}
		if !slices.Contains(r.Share.Users, user) && !slices.Contains(r.FavBy, user) {
			continue
		}
		n := r.clone()
		n.Share.Users = slices.DeleteFunc(n.Share.Users, func(u string) bool { return u == user })
		n.FavBy = slices.DeleteFunc(n.FavBy, func(u string) bool { return u == user })
		if !n.Shared() {
			n.Share.Edit = false
		}
		if s.save(&n) == nil {
			*r = n
		}
	}
}

func jsonSize(r *Recipe) int64 {
	b, _ := json.Marshal(r)
	return int64(len(b))
}

// Usage is the space taken by the recipes of user (text and photos).
func (s *Store) Usage(user string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, r := range s.all {
		if r.Owner != user {
			continue
		}
		n += jsonSize(r)
		for _, p := range r.Photos {
			n += p.Size
		}
	}
	return n
}

// Count is the number of recipes on the NAS.
func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.all)
}

/* ---------- Search ---------- */

var foldT = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// Fold lowers a text and removes its accents, for searching.
func Fold(s string) string {
	out, _, err := transform.String(foldT, s)
	if err != nil {
		out = s
	}
	return strings.ToLower(out)
}

// Matches tells whether every word of q is in the recipe's name, tags,
// ingredients or description.
func Matches(r *Recipe, q string) bool {
	words := strings.Fields(Fold(q))
	if len(words) == 0 {
		return true
	}
	hay := Fold(r.Title + "\n" + strings.Join(r.Tags, "\n") + "\n" + strings.Join(r.Ingredients, "\n") + "\n" + r.Description)
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// Tags lists the tags of the recipes w may read, sorted.
func (s *Store) Tags(w Who) []string {
	seen := map[string]string{}
	for _, r := range s.List(w) {
		for _, t := range r.Tags {
			if _, ok := seen[Fold(t)]; !ok {
				seen[Fold(t)] = t
			}
		}
	}
	out := make([]string, 0, len(seen))
	for _, t := range seen {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return Fold(out[i]) < Fold(out[j]) })
	return out
}

/* ---------- Photos ---------- */

// PhotoTypes are the photo formats kept (never SVG: it can hold scripts).
var PhotoTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true, "image/gif": true}

func (s *Store) photosDir(id string) string { return filepath.Join(s.dir, id, "photos") }

// AddPhoto stores a photo of a recipe w may edit. ctype is the type found
// from the content (one of PhotoTypes); at most max bytes are read.
func (s *Store) AddPhoto(w Who, id, ctype string, rd io.Reader, max int64, quota func(add int64) error) (Photo, error) {
	if !PhotoTypes[ctype] {
		return Photo{}, ErrNotImage
	}
	s.mu.Lock()
	r, err := s.get(w, id)
	if err == nil && !r.CanEdit(w) {
		err = ErrReadOnly
	}
	if err == nil && len(r.Photos) >= MaxPhotos {
		err = invalid("this recipe already has %d photos", MaxPhotos)
	}
	s.mu.Unlock()
	if err != nil {
		return Photo{}, err
	}
	dir := s.photosDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Photo{}, err
	}
	p := Photo{ID: newID(), Type: ctype, Added: time.Now().UTC().Truncate(time.Second), By: w.User}
	path := filepath.Join(dir, p.ID)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Photo{}, err
	}
	n, err := io.Copy(f, io.LimitReader(rd, max+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = invalid("the photo is too large (%d MB at most)", max>>20)
	}
	if err == nil && n == 0 {
		err = invalid("the photo is empty")
	}
	if err == nil && quota != nil {
		err = quota(n)
	}
	if err != nil {
		_ = os.Remove(path)
		return Photo{}, err
	}
	p.Size = n
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err = s.get(w, id)
	if err != nil {
		_ = os.Remove(path)
		return Photo{}, err
	}
	nr := r.clone()
	nr.Photos = append(nr.Photos, p)
	if err := s.save(&nr); err != nil {
		_ = os.Remove(path)
		return Photo{}, err
	}
	*r = nr
	return p, nil
}

// OpenPhoto opens a photo of a recipe w may read.
func (s *Store) OpenPhoto(w Who, id, pid string) (*os.File, Photo, error) {
	s.mu.Lock()
	r, err := s.get(w, id)
	var p Photo
	if err == nil {
		i := slices.IndexFunc(r.Photos, func(x Photo) bool { return x.ID == pid })
		if i < 0 {
			err = ErrNotFound
		} else {
			p = r.Photos[i]
		}
	}
	s.mu.Unlock()
	if err != nil {
		return nil, Photo{}, err
	}
	f, err := os.Open(filepath.Join(s.photosDir(id), p.ID))
	if err != nil {
		return nil, Photo{}, ErrNotFound
	}
	return f, p, nil
}

// RemovePhoto deletes a photo of a recipe w may edit.
func (s *Store) RemovePhoto(w Who, id, pid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(w, id)
	if err != nil {
		return err
	}
	if !r.CanEdit(w) {
		return ErrReadOnly
	}
	i := slices.IndexFunc(r.Photos, func(x Photo) bool { return x.ID == pid })
	if i < 0 {
		return ErrNotFound
	}
	n := r.clone()
	n.Photos = slices.Delete(n.Photos, i, i+1)
	if err := s.save(&n); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(s.photosDir(id), pid))
	*r = n
	return nil
}

// SetCover makes a photo the first one (the cover) of a recipe w may edit.
func (s *Store) SetCover(w Who, id, pid string) (Recipe, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(w, id)
	if err != nil {
		return Recipe{}, err
	}
	if !r.CanEdit(w) {
		return Recipe{}, ErrReadOnly
	}
	i := slices.IndexFunc(r.Photos, func(x Photo) bool { return x.ID == pid })
	if i < 0 {
		return Recipe{}, ErrNotFound
	}
	n := r.clone()
	p := n.Photos[i]
	n.Photos = append([]Photo{p}, slices.Delete(n.Photos, i, i+1)...)
	if err := s.save(&n); err != nil {
		return Recipe{}, err
	}
	*r = n
	return n.clone(), nil
}

/* ---------- Configuration backup ---------- */

// All returns every recipe (the configuration backup), without photos.
func (s *Store) All() []Recipe {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Recipe, 0, len(s.all))
	for _, r := range s.all {
		c := r.clone()
		c.Photos = []Photo{}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Has tells whether a recipe exists.
func (s *Store) Has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.all[id]
	return ok
}

// Import adds a recipe of a configuration backup (never overwriting one).
// Its content is checked like any input.
func (s *Store) Import(r Recipe) error {
	if !idRe.MatchString(r.ID) || r.Owner == "" {
		return invalid("invalid recipe")
	}
	title := r.Title
	if title == "" {
		title = "?"
	}
	n := &Recipe{ID: r.ID, Owner: r.Owner, Created: r.Created, Updated: r.Updated, UpdatedBy: r.UpdatedBy, Rev: max(r.Rev, 1),
		Ingredients: []string{}, Steps: []string{}, Tags: []string{}, Photos: []Photo{}}
	in := Input{Title: &title, Description: &r.Description, Servings: &r.Servings, PrepMin: &r.PrepMin, CookMin: &r.CookMin,
		Ingredients: &r.Ingredients, Steps: &r.Steps, Tags: &r.Tags, Notes: &r.Notes, Source: &r.Source}
	if err := in.apply(n); err != nil {
		return err
	}
	n.Share = Share{Users: dedupe(r.Share.Users), Groups: dedupe(r.Share.Groups), Edit: r.Share.Edit}
	n.FavBy = dedupe(r.FavBy)
	if n.Created.IsZero() {
		n.Created = time.Now().UTC().Truncate(time.Second)
	}
	if n.Updated.IsZero() {
		n.Updated = n.Created
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.all[n.ID]; ok {
		return nil
	}
	if err := s.save(n); err != nil {
		return err
	}
	s.all[n.ID] = n
	return nil
}
