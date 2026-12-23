// Package familytree keeps the family trees of the Family tree app
// ("Arbre généalogique"): people (names, birth, death, notes, photos of the
// Photos app, memories of the Journal app) and the families that link them
// (two partners at most and their children), owned by one account and
// private or shared with people or groups of the NAS, read only or with
// changes. Trees come in and go out as GEDCOM files (gedcom.go).
//
// Every tree is one file, <dir>/<id>.json, readable by root only: trees are
// reached through the API, which checks who may read or change each one.
// Photos are paths of the photo index and memories are ids of Journal
// entries, never copies: the API checks on every request that they may
// still be shown.
package familytree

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
	"strconv"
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
	MaxName     = 200    // characters of a tree's name
	MaxNamePart = 120    // characters of given names, surname
	MaxPlace    = 200    // characters of a place
	MaxDateText = 100    // characters of a date written in words
	MaxNotes    = 20_000 // bytes of a person's notes
	MaxPhotos   = 50     // photos per person
	MaxJournal  = 50     // memories per person
	MaxPath     = 4096
	MaxChildren = 100   // children of one family
	MaxPeople   = 20000 // people of one tree
	MaxFamilies = 20000 // families of one tree
	MaxShare    = 100   // accounts and groups a tree is shared with
	MaxPerUser  = 50    // trees one account owns
	MaxTrees    = 500   // trees of the NAS
	// MaxAllPeople: people of every tree of the NAS (they are all in memory).
	MaxAllPeople = 200_000
)

var (
	ErrNotFound = errors.New("family tree not found")
	ErrOwner    = errors.New("only the owner of the tree can do this")
	ErrReadOnly = errors.New("this tree is shared with you read only")
	ErrTooMany  = errors.New("too many family trees")
)

// ValidationError is an invalid field (shown to the user as is).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// Date is a date of genealogy: often only a year, sometimes "about" or
// "before" one; Text is a date that is not a calendar date ("Easter 1850",
// a date of another calendar), kept as written.
type Date struct {
	Q    string `json:"q,omitempty"` // "", "about", "before", "after"
	Y    int    `json:"y,omitempty"`
	M    int    `json:"m,omitempty"`
	D    int    `json:"d,omitempty"`
	Text string `json:"text,omitempty"`
}

// IsZero: no date.
func (d Date) IsZero() bool { return d.Y == 0 && d.Text == "" }

// Sort is a number that orders dates (0: unknown).
func (d Date) Sort() int { return d.Y*10000 + d.M*100 + d.D }

func daysIn(y, m int) int {
	if m == 2 {
		if y%4 == 0 && (y%100 != 0 || y%400 == 0) {
			return 29
		}
		return 28
	}
	if m == 4 || m == 6 || m == 9 || m == 11 {
		return 30
	}
	return 31
}

func (d *Date) clean() error {
	d.Text = CleanLine(d.Text)
	if !slices.Contains([]string{"", "about", "before", "after"}, d.Q) {
		return invalid("Invalid date.")
	}
	if d.Y == 0 {
		d.M, d.D = 0, 0
		if d.Text == "" {
			d.Q = ""
		}
	} else {
		d.Text = ""
	}
	switch {
	case utf8.RuneCountInString(d.Text) > MaxDateText:
		return invalid("A date is too long (%d characters at most).", MaxDateText)
	case d.Y < 0 || d.Y > 9999, d.M < 0 || d.M > 12, d.D < 0 || d.D > 31:
		return invalid("Invalid date.")
	case d.D > 0 && (d.M == 0 || d.D > daysIn(d.Y, d.M)):
		return invalid("Invalid date.")
	}
	return nil
}

// Event is a birth, a death or a marriage: when and where.
type Event struct {
	Date  Date   `json:"date,omitzero"`
	Place string `json:"place,omitempty"`
}

func (e *Event) clean() error {
	e.Place = CleanLine(e.Place)
	if utf8.RuneCountInString(e.Place) > MaxPlace {
		return invalid("A place is too long (%d characters at most).", MaxPlace)
	}
	return e.Date.clean()
}

// Photo is a photo of the photo index, with the account that added it: it
// is shown while that account can still read it.
type Photo struct {
	Path string `json:"path"`
	By   string `json:"by"`
}

// Person is someone of the tree.
type Person struct {
	ID      string  `json:"id"`
	Given   string  `json:"given"`
	Surname string  `json:"surname"`
	Sex     string  `json:"sex,omitempty"` // "M", "F" or "" (unknown)
	Birth   Event   `json:"birth,omitzero"`
	Death   Event   `json:"death,omitzero"`
	Dead    bool    `json:"dead,omitempty"` // died, even without a date
	Notes   string  `json:"notes,omitempty"`
	Photos  []Photo `json:"photos,omitempty"`
	// Journal: ids of entries of the Journal app about this person.
	Journal []string `json:"journal,omitempty"`
}

// Deceased: died (a death date, a place, or marked so).
func (p *Person) Deceased() bool { return p.Dead || !p.Death.Date.IsZero() || p.Death.Place != "" }

// Living: maybe still alive (not deceased and not born more than 100 years
// ago): hidden from exports made for others.
func (p *Person) Living(now time.Time) bool {
	return !p.Deceased() && (p.Birth.Date.Y == 0 || p.Birth.Date.Y > now.Year()-100)
}

// Family is a couple (or one parent) and their children.
type Family struct {
	ID       string   `json:"id"`
	Partners []string `json:"partners"` // two at most
	Children []string `json:"children"`
	Married  Event    `json:"married,omitzero"`
	Divorced bool     `json:"divorced,omitempty"`
}

// Share: who else may read the tree, and whether they may change it.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	Edit   bool     `json:"edit,omitempty"`
}

// Tree is a family tree.
type Tree struct {
	ID       string    `json:"id"`
	Owner    string    `json:"owner"`
	Name     string    `json:"name"`
	Root     string    `json:"root,omitempty"` // the person the tree opens on
	Share    Share     `json:"share"`
	People   []Person  `json:"people"`
	Families []Family  `json:"families"`
	Next     int       `json:"next"` // last number given to a person or family
	Created  time.Time `json:"created"`
	Updated  time.Time `json:"updated"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns: the owner.
func (t *Tree) Owns(w Who) bool { return w.User != "" && t.Owner == w.User }

func (t *Tree) sharedWith(w Who) bool {
	if w.User == "" {
		return false
	}
	return slices.Contains(t.Share.Users, w.User) || slices.ContainsFunc(t.Share.Groups, func(g string) bool { return slices.Contains(w.Groups, g) })
}

// CanRead: the owner and the people and groups it is shared with.
func (t *Tree) CanRead(w Who) bool { return t.Owns(w) || t.sharedWith(w) }

// CanEdit: the owner, and those it is shared with for changes.
func (t *Tree) CanEdit(w Who) bool { return t.Owns(w) || (t.Share.Edit && t.sharedWith(w)) }

// Shared: someone else may read it.
func (t *Tree) Shared() bool { return len(t.Share.Users)+len(t.Share.Groups) > 0 }

// Person returns a person of the tree.
func (t *Tree) Person(id string) *Person {
	i := slices.IndexFunc(t.People, func(p Person) bool { return p.ID == id })
	if i < 0 {
		return nil
	}
	return &t.People[i]
}

// Family returns a family of the tree.
func (t *Tree) Family(id string) *Family {
	i := slices.IndexFunc(t.Families, func(f Family) bool { return f.ID == id })
	if i < 0 {
		return nil
	}
	return &t.Families[i]
}

// ParentsOf: the families in which id is a child (usually one).
func (t *Tree) ParentsOf(id string) []*Family {
	var out []*Family
	for i := range t.Families {
		if slices.Contains(t.Families[i].Children, id) {
			out = append(out, &t.Families[i])
		}
	}
	return out
}

// UnionsOf: the families in which id is a partner.
func (t *Tree) UnionsOf(id string) []*Family {
	var out []*Family
	for i := range t.Families {
		if slices.Contains(t.Families[i].Partners, id) {
			out = append(out, &t.Families[i])
		}
	}
	return out
}

func (t *Tree) clone() Tree {
	c := *t
	c.Share.Users = slices.Clone(t.Share.Users)
	c.Share.Groups = slices.Clone(t.Share.Groups)
	if c.Share.Users == nil {
		c.Share.Users = []string{}
	}
	if c.Share.Groups == nil {
		c.Share.Groups = []string{}
	}
	c.People = make([]Person, len(t.People))
	for i, p := range t.People {
		p.Photos = slices.Clone(p.Photos)
		p.Journal = slices.Clone(p.Journal)
		c.People[i] = p
	}
	c.Families = make([]Family, len(t.Families))
	for i, f := range t.Families {
		f.Partners = slices.Clone(f.Partners)
		f.Children = slices.Clone(f.Children)
		if f.Partners == nil {
			f.Partners = []string{}
		}
		if f.Children == nil {
			f.Children = []string{}
		}
		c.Families[i] = f
	}
	return c
}

func (t *Tree) newID(prefix string) string {
	t.Next++
	return prefix + strconv.Itoa(t.Next)
}

// Store holds the trees of a data folder.
type Store struct {
	dir   string
	mu    sync.RWMutex
	trees map[string]*Tree
}

var (
	idRe     = regexp.MustCompile(`^[a-z0-9]{16}$`)
	memberRe = regexp.MustCompile(`^[pf][1-9][0-9]{0,6}$`)
	// JournalIDRe is the form of the id of a Journal entry.
	JournalIDRe = regexp.MustCompile(`^[a-z0-9]{16}$`)
)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open loads (or creates) the trees of dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, trees: map[string]*Tree{}}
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
		var t Tree
		if json.Unmarshal(b, &t) != nil || t.ID != id || t.Owner == "" {
			continue
		}
		s.trees[id] = &t
	}
	return s, nil
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".json") }

func (s *Store) save(t *Tree) error {
	b, err := json.Marshal(t)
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
		err = os.Rename(tmp.Name(), s.path(t.ID))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// cleanText removes the control characters, and the bidi and other format
// characters that could reorder what others read (new lines and tabs stay
// when lines is set).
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

// CleanLine is a one-line field, trimmed, with single spaces.
func CleanLine(s string) string { return strings.Join(strings.Fields(cleanText(s, false)), " ") }

// CleanNotes is a text of several lines.
func CleanNotes(s string) string { return strings.TrimRight(cleanText(s, true), " \n\t") }

// Fold lowers and strips accents, for searches ("eloise" finds "Éloïse").
func Fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	r, _, err := transform.String(t, s)
	if err != nil {
		r = s
	}
	return strings.ToLower(r)
}

// PersonInput is what an editor writes about someone. Photos and Journal
// are the lists the editor sees; the API completes them (who added a
// photo, the memories the editor cannot read).
type PersonInput struct {
	Given   string   `json:"given"`
	Surname string   `json:"surname"`
	Sex     string   `json:"sex"`
	Birth   Event    `json:"birth"`
	Death   Event    `json:"death"`
	Dead    bool     `json:"dead"`
	Notes   string   `json:"notes"`
	Photos  []Photo  `json:"-"`
	Journal []string `json:"-"`
}

// Clean validates and normalizes the input.
func (in *PersonInput) Clean() error {
	in.Given, in.Surname = CleanLine(in.Given), CleanLine(in.Surname)
	if utf8.RuneCountInString(in.Given) > MaxNamePart || utf8.RuneCountInString(in.Surname) > MaxNamePart {
		return invalid("A name is too long (%d characters at most).", MaxNamePart)
	}
	if in.Given == "" && in.Surname == "" {
		return invalid("Write a first name or a surname.")
	}
	switch strings.ToUpper(in.Sex) {
	case "M", "F":
		in.Sex = strings.ToUpper(in.Sex)
	case "":
	default:
		return invalid("Invalid sex.")
	}
	if err := in.Birth.clean(); err != nil {
		return err
	}
	if err := in.Death.clean(); err != nil {
		return err
	}
	in.Notes = CleanNotes(in.Notes)
	if len(in.Notes) > MaxNotes {
		return invalid("The notes are too long.")
	}
	if len(in.Photos) > MaxPhotos {
		return invalid("Too many photos (%d at most per person).", MaxPhotos)
	}
	var ph []Photo
	for _, p := range in.Photos {
		if p.Path == "" || len(p.Path) > MaxPath || !filepath.IsAbs(p.Path) || strings.ContainsRune(p.Path, 0) || p.By == "" {
			return invalid("Invalid photo.")
		}
		p.Path = filepath.Clean(p.Path)
		if !slices.ContainsFunc(ph, func(x Photo) bool { return x.Path == p.Path }) {
			ph = append(ph, p)
		}
	}
	in.Photos = ph
	if len(in.Journal) > MaxJournal {
		return invalid("Too many memories (%d at most per person).", MaxJournal)
	}
	var js []string
	for _, id := range in.Journal {
		if !JournalIDRe.MatchString(id) {
			return invalid("Invalid memory.")
		}
		if !slices.Contains(js, id) {
			js = append(js, id)
		}
	}
	in.Journal = js
	return nil
}

func (in *PersonInput) apply(p *Person) {
	p.Given, p.Surname, p.Sex, p.Birth, p.Death, p.Notes = in.Given, in.Surname, in.Sex, in.Birth, in.Death, in.Notes
	p.Dead = in.Dead || !in.Death.Date.IsZero() || in.Death.Place != ""
	p.Photos = slices.Clone(in.Photos)
	p.Journal = slices.Clone(in.Journal)
}

// CleanShare removes duplicates, empty names and the owner, and checks the size.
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
	out := Share{Users: clean(sh.Users, owner), Groups: clean(sh.Groups, ""), Edit: sh.Edit}
	if len(out.Users)+len(out.Groups) == 0 {
		out.Edit = false
	}
	return out, nil
}

// CleanName checks the name of a tree.
func CleanName(n string) (string, error) {
	n = CleanLine(n)
	if n == "" {
		return "", invalid("Give the tree a name.")
	}
	if utf8.RuneCountInString(n) > MaxName {
		return "", invalid("The name is too long (%d characters at most).", MaxName)
	}
	return n, nil
}

func (s *Store) countLocked(user string) (trees, people int) {
	for _, t := range s.trees {
		if t.Owner == user {
			trees++
		}
	}
	return trees, s.peopleLocked()
}

func (s *Store) peopleLocked() int {
	n := 0
	for _, t := range s.trees {
		n += len(t.People)
	}
	return n
}

func (s *Store) roomLocked(user string, people int) error {
	n, all := s.countLocked(user)
	if len(s.trees) >= MaxTrees || n >= MaxPerUser || all+people > MaxAllPeople {
		return ErrTooMany
	}
	return nil
}

// Create adds an empty tree owned by w.
func (s *Store) Create(w Who, name string, sh Share) (Tree, error) {
	t := &Tree{Name: name, People: []Person{}, Families: []Family{}}
	return s.add(w, t, sh)
}

func (s *Store) add(w Who, t *Tree, sh Share) (Tree, error) {
	if w.User == "" {
		return Tree{}, ErrNotFound
	}
	name, err := CleanName(t.Name)
	if err != nil {
		return Tree{}, err
	}
	sh, err = CleanShare(sh, w.User)
	if err != nil {
		return Tree{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.roomLocked(w.User, len(t.People)); err != nil {
		return Tree{}, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	t.ID, t.Owner, t.Name, t.Share, t.Created, t.Updated = newID(), w.User, name, sh, now, now
	if err := s.save(t); err != nil {
		return Tree{}, err
	}
	s.trees[t.ID] = t
	return t.clone(), nil
}

// Get returns a tree w may read (another's private tree: not found).
func (s *Store) Get(w Who, id string) (Tree, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.trees[id]
	if !ok || !t.CanRead(w) {
		return Tree{}, ErrNotFound
	}
	return t.clone(), nil
}

// Summary is a tree in the list of trees.
type Summary struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Owner    string    `json:"owner"`
	People   int       `json:"people"`
	Shared   bool      `json:"shared"`
	Mine     bool      `json:"mine"`
	CanEdit  bool      `json:"canEdit"`
	Updated  time.Time `json:"updated"`
	Root     string    `json:"root,omitempty"`
	RootName string    `json:"rootName,omitempty"`
}

// List returns the trees w may read, by name.
func (s *Store) List(w Who) []Summary {
	s.mu.RLock()
	out := []Summary{}
	for _, t := range s.trees {
		if !t.CanRead(w) {
			continue
		}
		sm := Summary{ID: t.ID, Name: t.Name, Owner: t.Owner, People: len(t.People), Shared: t.Shared(), Mine: t.Owns(w), CanEdit: t.CanEdit(w), Updated: t.Updated, Root: t.Root}
		if p := t.Person(t.Root); p != nil {
			sm.RootName = strings.TrimSpace(p.Given + " " + p.Surname)
		}
		out = append(out, sm)
	}
	s.mu.RUnlock()
	slices.SortFunc(out, func(a, b Summary) int {
		if c := strings.Compare(Fold(a.Name), Fold(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// change runs f on a copy of a tree w may change, then saves it.
func (s *Store) change(w Who, id string, owner bool, f func(t *Tree) error) (Tree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.trees[id]
	if !ok || !t.CanRead(w) {
		return Tree{}, ErrNotFound
	}
	switch {
	case owner && !t.Owns(w):
		return Tree{}, ErrOwner
	case !t.CanEdit(w):
		return Tree{}, ErrReadOnly
	}
	n := t.clone()
	before := len(n.People)
	if err := f(&n); err != nil {
		return Tree{}, err
	}
	if len(n.People) > before && s.peopleLocked()+len(n.People)-before > MaxAllPeople {
		return Tree{}, ErrTooMany
	}
	n.Updated = time.Now().UTC().Truncate(time.Second)
	if err := s.save(&n); err != nil {
		return Tree{}, err
	}
	*t = n
	return n.clone(), nil
}

// Rename changes the name of a tree and the person it opens on (editors).
func (s *Store) Rename(w Who, id, name, root string) (Tree, error) {
	name, err := CleanName(name)
	if err != nil {
		return Tree{}, err
	}
	return s.change(w, id, false, func(t *Tree) error {
		if root != "" && t.Person(root) == nil {
			return invalid("This person is not in the tree.")
		}
		t.Name, t.Root = name, root
		return nil
	})
}

// SetShare replaces who else may read or change the tree (owner only).
func (s *Store) SetShare(w Who, id string, sh Share) (Tree, error) {
	return s.change(w, id, true, func(t *Tree) error {
		c, err := CleanShare(sh, t.Owner)
		t.Share = c
		return err
	})
}

// Delete removes a tree (owner only).
func (s *Store) Delete(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.trees[id]
	if !ok || !t.CanRead(w) {
		return ErrNotFound
	}
	if !t.Owns(w) {
		return ErrOwner
	}
	if err := os.Remove(s.path(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	delete(s.trees, id)
	return nil
}

// Relation is how a new or existing person is linked to another.
type Relation string

const (
	AsParent  Relation = "parent"  // the other one is a parent of the person
	AsChild   Relation = "child"   // the other one is a child of the person
	AsPartner Relation = "partner" // the other one is a partner of the person
)

// AddPerson adds someone (in must be Clean), linked to "to" as rel when
// given (the new person is then the parent, child or partner of "to"); fam
// chooses the family of a child when "to" has several partners.
func (s *Store) AddPerson(w Who, id string, in PersonInput, to string, rel Relation, fam string) (Tree, string, error) {
	var pid string
	t, err := s.change(w, id, false, func(t *Tree) error {
		if len(t.People) >= MaxPeople {
			return invalid("This tree is full (%d people at most).", MaxPeople)
		}
		if to != "" && t.Person(to) == nil {
			return ErrNotFound
		}
		p := Person{ID: t.newID("p")}
		in.apply(&p)
		t.People = append(t.People, p)
		pid = p.ID
		if t.Root == "" {
			t.Root = pid
		}
		if to == "" {
			return nil
		}
		return link(t, to, rel, pid, fam)
	})
	return t, pid, err
}

// UpdatePerson replaces what is known about someone (in must be Clean).
func (s *Store) UpdatePerson(w Who, id, pid string, in PersonInput) (Tree, error) {
	return s.change(w, id, false, func(t *Tree) error {
		p := t.Person(pid)
		if p == nil {
			return ErrNotFound
		}
		in.apply(p)
		return nil
	})
}

// RemovePerson takes someone out of the tree and of its families.
func (s *Store) RemovePerson(w Who, id, pid string) (Tree, error) {
	return s.change(w, id, false, func(t *Tree) error {
		if t.Person(pid) == nil {
			return ErrNotFound
		}
		t.People = slices.DeleteFunc(t.People, func(p Person) bool { return p.ID == pid })
		for i := range t.Families {
			f := &t.Families[i]
			f.Partners = slices.DeleteFunc(f.Partners, func(x string) bool { return x == pid })
			f.Children = slices.DeleteFunc(f.Children, func(x string) bool { return x == pid })
		}
		prune(t)
		if t.Root == pid {
			t.Root = ""
			if len(t.People) > 0 {
				t.Root = t.People[0].ID
			}
		}
		return nil
	})
}

// prune removes the families that no longer link anybody.
func prune(t *Tree) {
	t.Families = slices.DeleteFunc(t.Families, func(f Family) bool { return len(f.Partners)+len(f.Children) < 2 })
}

// Link links two people of the tree: other becomes a parent, a child or a
// partner of pid.
func (s *Store) Link(w Who, id, pid string, rel Relation, other, fam string) (Tree, error) {
	return s.change(w, id, false, func(t *Tree) error {
		if t.Person(pid) == nil || t.Person(other) == nil {
			return ErrNotFound
		}
		return link(t, pid, rel, other, fam)
	})
}

// Unlink removes a link made by Link.
func (s *Store) Unlink(w Who, id, pid string, rel Relation, other string) (Tree, error) {
	return s.change(w, id, false, func(t *Tree) error {
		if t.Person(pid) == nil || t.Person(other) == nil {
			return ErrNotFound
		}
		switch rel {
		case AsChild:
			pid, other = other, pid
			fallthrough
		case AsParent: // other is no longer a parent of pid
			found := false
			var keep []Family
			for _, f := range t.ParentsOf(pid) {
				if slices.Contains(f.Partners, other) {
					found = true
					f.Children = slices.DeleteFunc(f.Children, func(x string) bool { return x == pid })
					if len(f.Partners) == 2 {
						// The other parent keeps the child, in a family of their own.
						rest := f.Partners[0]
						if rest == other {
							rest = f.Partners[1]
						}
						keep = append(keep, Family{ID: t.newID("f"), Partners: []string{rest}, Children: []string{pid}})
					}
				}
			}
			t.Families = append(t.Families, keep...)
			if !found {
				return invalid("They are not linked this way.")
			}
		case AsPartner:
			found := false
			for _, f := range t.UnionsOf(pid) {
				if !slices.Contains(f.Partners, other) {
					continue
				}
				found = true
				if len(f.Children) > 0 {
					return invalid("They have children together: take the children out first, or remove one of them as a parent.")
				}
				f.Partners = nil
			}
			if !found {
				return invalid("They are not linked this way.")
			}
		default:
			return invalid("Invalid link.")
		}
		prune(t)
		return nil
	})
}

// ancestorOf reports whether a is an ancestor of b (or b itself).
func ancestorOf(t *Tree, a, b string) bool {
	seen := map[string]bool{}
	todo := []string{b}
	for len(todo) > 0 {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if x == a {
			return true
		}
		if seen[x] {
			continue
		}
		seen[x] = true
		for _, f := range t.ParentsOf(x) {
			todo = append(todo, f.Partners...)
		}
	}
	return false
}

// link makes other a parent, child or partner of pid.
func link(t *Tree, pid string, rel Relation, other, fam string) error {
	if pid == other {
		return invalid("A person cannot be linked to themselves.")
	}
	switch rel {
	case AsParent: // other is a parent of pid
		if ancestorOf(t, pid, other) {
			return invalid("This would make someone their own ancestor.")
		}
		ps := t.ParentsOf(pid)
		for _, f := range ps {
			if slices.Contains(f.Partners, other) {
				return nil
			}
		}
		for _, f := range ps {
			if len(f.Partners) == 1 {
				// The couple may exist already (their other children): the
				// child joins it.
				for _, u := range t.UnionsOf(other) {
					if len(u.Partners) == 2 && slices.Contains(u.Partners, f.Partners[0]) {
						f.Children = slices.DeleteFunc(f.Children, func(x string) bool { return x == pid })
						err := addChild(u, pid)
						prune(t)
						return err
					}
				}
			}
			if len(f.Partners) < 2 {
				f.Partners = append(f.Partners, other)
				return nil
			}
		}
		if len(ps) > 0 {
			return invalid("This person already has two parents.")
		}
		// A family of the other one without a partner takes the child (brothers and sisters stay together).
		for _, f := range t.UnionsOf(other) {
			if len(f.Partners) == 1 {
				return addChild(f, pid)
			}
		}
		t.Families = append(t.Families, Family{ID: t.newID("f"), Partners: []string{other}, Children: []string{pid}})
	case AsChild: // other is a child of pid
		if ancestorOf(t, other, pid) {
			return invalid("This would make someone their own ancestor.")
		}
		if len(t.ParentsOf(other)) > 0 {
			// The child already has a parent: pid joins that family.
			return link(t, other, AsParent, pid, "")
		}
		us := t.UnionsOf(pid)
		var f *Family
		switch {
		case fam != "":
			f = t.Family(fam)
			if f == nil || !slices.Contains(f.Partners, pid) {
				return ErrNotFound
			}
		case len(us) == 1:
			f = us[0]
		case len(us) > 1:
			return invalid("Choose the other parent.")
		}
		if f == nil {
			t.Families = append(t.Families, Family{ID: t.newID("f"), Partners: []string{pid}, Children: []string{other}})
			return nil
		}
		return addChild(f, other)
	case AsPartner:
		for _, f := range t.UnionsOf(pid) {
			if slices.Contains(f.Partners, other) {
				return nil
			}
		}
		t.Families = append(t.Families, Family{ID: t.newID("f"), Partners: []string{pid, other}, Children: []string{}})
	default:
		return invalid("Invalid link.")
	}
	return nil
}

func addChild(f *Family, id string) error {
	if slices.Contains(f.Children, id) {
		return nil
	}
	if len(f.Children) >= MaxChildren {
		return invalid("Too many children in one family (%d at most).", MaxChildren)
	}
	f.Children = append(f.Children, id)
	return nil
}

// FamilyInput is what an editor writes about a couple.
type FamilyInput struct {
	Married  Event    `json:"married"`
	Divorced bool     `json:"divorced"`
	Children []string `json:"children"` // the order of the children (the same people)
}

// UpdateFamily changes the marriage of a family and the order of its children.
func (s *Store) UpdateFamily(w Who, id, fid string, in FamilyInput) (Tree, error) {
	if err := in.Married.clean(); err != nil {
		return Tree{}, err
	}
	return s.change(w, id, false, func(t *Tree) error {
		f := t.Family(fid)
		if f == nil {
			return ErrNotFound
		}
		if in.Children != nil {
			a, b := slices.Clone(in.Children), slices.Clone(f.Children)
			slices.Sort(a)
			slices.Sort(b)
			if !slices.Equal(a, b) {
				return invalid("Invalid order of the children.")
			}
			f.Children = slices.Clone(in.Children)
		}
		f.Married, f.Divorced = in.Married, in.Divorced
		return nil
	})
}

// Valid checks a whole tree (imports and backups): ids, links, limits.
func (t *Tree) Valid() error {
	if !idRe.MatchString(t.ID) || t.Owner == "" {
		return invalid("Invalid tree.")
	}
	name, err := CleanName(t.Name)
	if err != nil {
		return err
	}
	t.Name = name
	if len(t.People) > MaxPeople || len(t.Families) > MaxFamilies {
		return invalid("This tree is too big.")
	}
	ids := map[string]bool{}
	for i := range t.People {
		p := &t.People[i]
		if !memberRe.MatchString(p.ID) || p.ID[0] != 'p' || ids[p.ID] {
			return invalid("Invalid person.")
		}
		ids[p.ID] = true
		in := PersonInput{Given: p.Given, Surname: p.Surname, Sex: p.Sex, Birth: p.Birth, Death: p.Death, Dead: p.Dead, Notes: p.Notes, Photos: p.Photos, Journal: p.Journal}
		if in.Given == "" && in.Surname == "" {
			in.Given = "?"
		}
		if err := in.Clean(); err != nil {
			return err
		}
		in.apply(p)
	}
	for i := range t.Families {
		f := &t.Families[i]
		if !memberRe.MatchString(f.ID) || f.ID[0] != 'f' || ids[f.ID] || len(f.Partners) > 2 || len(f.Children) > MaxChildren {
			return invalid("Invalid family.")
		}
		ids[f.ID] = true
		for _, x := range append(slices.Clone(f.Partners), f.Children...) {
			if !ids[x] || x[0] != 'p' {
				return invalid("Invalid family.")
			}
		}
		if err := f.Married.clean(); err != nil {
			return err
		}
	}
	if t.Root != "" && !ids[t.Root] {
		t.Root = ""
	}
	for id := range ids {
		if n, _ := strconv.Atoi(id[1:]); n > t.Next {
			t.Next = n
		}
	}
	sh, err := CleanShare(t.Share, t.Owner)
	t.Share = sh
	return err
}

// ForgetUser deletes the trees of a deleted account, takes it out of the
// others' sharing, and forgets the photos it added (they can no longer be
// checked).
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, t := range s.trees {
		if t.Owner == user {
			_ = os.Remove(s.path(id))
			delete(s.trees, id)
			continue
		}
		n := t.clone()
		changed := false
		if slices.Contains(n.Share.Users, user) {
			n.Share.Users = slices.DeleteFunc(n.Share.Users, func(u string) bool { return u == user })
			n.Share, _ = CleanShare(n.Share, n.Owner)
			changed = true
		}
		for i := range n.People {
			p := &n.People[i]
			if slices.ContainsFunc(p.Photos, func(ph Photo) bool { return ph.By == user }) {
				p.Photos = slices.DeleteFunc(p.Photos, func(ph Photo) bool { return ph.By == user })
				changed = true
			}
		}
		if changed && s.save(&n) == nil {
			*t = n
		}
	}
}

// Count is the number of trees and of people on the NAS.
func (s *Store) Count() (trees, people int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.trees), s.peopleLocked()
}

// All returns every tree (configuration backup), by id.
func (s *Store) All() []Tree {
	s.mu.RLock()
	out := make([]Tree, 0, len(s.trees))
	for _, t := range s.trees {
		out = append(out, t.clone())
	}
	s.mu.RUnlock()
	slices.SortFunc(out, func(a, b Tree) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// Has reports whether a tree exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.trees[id]
	return ok
}

// Import adds a tree of a configuration backup, as it was; a tree that
// exists is left as it is.
func (s *Store) Import(t Tree) error {
	t = t.clone()
	if err := t.Valid(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.trees[t.ID]; ok {
		return nil
	}
	if len(s.trees) >= MaxTrees || s.peopleLocked()+len(t.People) > MaxAllPeople {
		return ErrTooMany
	}
	if err := s.save(&t); err != nil {
		return err
	}
	s.trees[t.ID] = &t
	return nil
}

// AddTree adds a tree read from a GEDCOM file, owned by w and private.
func (s *Store) AddTree(w Who, t *Tree) (Tree, error) {
	if len(t.People) > MaxPeople || len(t.Families) > MaxFamilies {
		return Tree{}, invalid("This tree is too big (%d people at most).", MaxPeople)
	}
	return s.add(w, t, Share{})
}
