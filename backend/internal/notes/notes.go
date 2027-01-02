// Package notes keeps the family notes of the Notes app: Markdown notes
// owned by an account, private or shared with people or groups (read only
// or with editing), with folders, tags, pins, attachments and the last
// versions of their text.
//
// Every note lives in its own folder under the data folder:
//
//	<dir>/<id>/note.json          the note
//	<dir>/<id>/versions/<rev>.json earlier versions of its text
//	<dir>/<id>/files/<file id>    its attachments
//
// The folders are readable by root only: notes are reached through the API,
// which checks who may read or change each one.
package notes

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

// Limits of a note.
const (
	MaxTitle    = 200     // characters
	MaxBody     = 1 << 20 // bytes of Markdown
	MaxTags     = 20
	MaxTag      = 40 // characters
	MaxFolder   = 60 // characters
	MaxFiles    = 50 // attachments per note
	MaxFileName = 120
	MaxShare    = 100 // accounts and groups a note is shared with
	MaxNotes    = 5000
	// DefaultVersions is the number of earlier versions kept per note.
	DefaultVersions = 20
	// versionGap: edits of the same person closer than this make one
	// version (the editor saves as one types).
	versionGap = 10 * time.Minute
)

var (
	ErrNotFound = errors.New("note not found")
	ErrReadOnly = errors.New("this note is shared with you read only")
	ErrOwner    = errors.New("only the owner of the note can do this")
	ErrConflict = errors.New("the note was changed meanwhile")
	ErrQuota    = errors.New("no more space for notes on this account")
	ErrTooMany  = errors.New("too many notes")
)

// Share says who the note is shared with, besides its owner.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	// Edit: they can change the text (otherwise they only read it).
	Edit bool `json:"edit,omitempty"`
}

// Attachment is a file attached to a note (an image shown in its text, a
// PDF…).
type Attachment struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Type  string    `json:"type"`
	Size  int64     `json:"size"`
	Added time.Time `json:"added"`
	By    string    `json:"by"`
}

// Note is a note as stored.
type Note struct {
	ID     string   `json:"id"`
	Owner  string   `json:"owner"`
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	Folder string   `json:"folder,omitempty"`
	Tags   []string `json:"tags,omitempty"`
	// PinnedBy: the accounts that pinned the note (each has its own pins).
	PinnedBy  []string     `json:"pinnedBy,omitempty"`
	Share     Share        `json:"share"`
	Files     []Attachment `json:"files,omitempty"`
	Created   time.Time    `json:"created"`
	Updated   time.Time    `json:"updated"`
	UpdatedBy string       `json:"updatedBy"`
	// Rev grows by one at every change: an editor saving an older revision
	// gets ErrConflict instead of erasing someone else's text.
	Rev int `json:"rev"`
	// VersionAt: when the last version was kept.
	VersionAt time.Time `json:"versionAt,omitzero"`
}

// Version is an earlier text of a note.
type Version struct {
	Rev   int       `json:"rev"`
	Title string    `json:"title"`
	Body  string    `json:"body"`
	Saved time.Time `json:"saved"`
	By    string    `json:"by"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns reports whether w owns n.
func (n *Note) Owns(w Who) bool { return n.Owner == w.User }

// CanRead reports whether w may read n.
func (n *Note) CanRead(w Who) bool {
	if w.User == "" {
		return false
	}
	if n.Owner == w.User || slices.Contains(n.Share.Users, w.User) {
		return true
	}
	for _, g := range n.Share.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// CanEdit reports whether w may change the text of n.
func (n *Note) CanEdit(w Who) bool { return n.Owns(w) || (n.Share.Edit && n.CanRead(w)) }

// Shared reports whether the note is shared with anyone.
func (n *Note) Shared() bool { return len(n.Share.Users)+len(n.Share.Groups) > 0 }

func (n *Note) clone() Note {
	c := *n
	c.Tags = slices.Clone(n.Tags)
	c.PinnedBy = slices.Clone(n.PinnedBy)
	c.Share.Users = slices.Clone(n.Share.Users)
	c.Share.Groups = slices.Clone(n.Share.Groups)
	c.Files = slices.Clone(n.Files)
	return c
}

// Store holds the notes of the NAS.
type Store struct {
	dir string
	mu  sync.RWMutex
	m   map[string]*Note
	// Keep returns the number of versions kept per note (nil or ≤0: DefaultVersions).
	Keep func() int
	now  func() time.Time
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open loads the notes kept in dir (created if missing).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, m: map[string]*Note{}, now: time.Now}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.IsDir() || !idRe.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "note.json"))
		if err != nil {
			continue
		}
		var n Note
		if json.Unmarshal(b, &n) != nil || n.ID != e.Name() || n.Owner == "" {
			continue
		}
		s.m[n.ID] = &n
	}
	return s, nil
}

// Dir is the folder of the notes.
func (s *Store) Dir() string { return s.dir }

func (s *Store) keep() int {
	if s.Keep != nil {
		if k := s.Keep(); k > 0 {
			return k
		}
	}
	return DefaultVersions
}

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

func (s *Store) save(n *Note) error {
	d := filepath.Join(s.dir, n.ID)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(d, "note.json"), n)
}

// Input is the content of a note sent by the editor. Nil fields are left
// as they are.
type Input struct {
	Title  *string   `json:"title"`
	Body   *string   `json:"body"`
	Folder *string   `json:"folder"`
	Tags   *[]string `json:"tags"`
}

// ValidationError is an invalid input (said to the user as is).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

func cleanLine(s string) string {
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
	return strings.TrimSpace(s)
}

// CleanTags trims, deduplicates (case-insensitively) and checks tags.
func CleanTags(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range in {
		t = strings.TrimPrefix(cleanLine(t), "#")
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if utf8.RuneCountInString(t) > MaxTag {
			return nil, invalid("a tag is too long (%d characters at most)", MaxTag)
		}
		k := strings.ToLower(t)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, t)
	}
	if len(out) > MaxTags {
		return nil, invalid("too many tags (%d at most)", MaxTags)
	}
	return out, nil
}

func (in Input) apply(n *Note) error {
	if in.Title != nil {
		t := cleanLine(*in.Title)
		if utf8.RuneCountInString(t) > MaxTitle {
			return invalid("the title is too long (%d characters at most)", MaxTitle)
		}
		n.Title = t
	}
	if in.Body != nil {
		b := strings.ToValidUTF8(*in.Body, "")
		if len(b) > MaxBody {
			return invalid("the note is too long (%d KB at most)", MaxBody>>10)
		}
		n.Body = strings.ReplaceAll(b, "\r\n", "\n")
	}
	if in.Folder != nil {
		f := cleanLine(*in.Folder)
		if utf8.RuneCountInString(f) > MaxFolder {
			return invalid("the folder name is too long (%d characters at most)", MaxFolder)
		}
		n.Folder = f
	}
	if in.Tags != nil {
		t, err := CleanTags(*in.Tags)
		if err != nil {
			return err
		}
		n.Tags = t
	}
	return nil
}

// Create makes a note owned by w. quota is the space left check (nil: none).
func (s *Store) Create(w Who, in Input, quota func(add int64) error) (Note, error) {
	now := s.now()
	n := &Note{ID: newID(), Owner: w.User, Created: now, Updated: now, UpdatedBy: w.User, Rev: 1}
	if err := in.apply(n); err != nil {
		return Note{}, err
	}
	if quota != nil {
		if err := quota(int64(len(n.Body))); err != nil {
			return Note{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.m) >= MaxNotes {
		return Note{}, ErrTooMany
	}
	if err := s.save(n); err != nil {
		return Note{}, err
	}
	s.m[n.ID] = n
	return n.clone(), nil
}

func (s *Store) get(w Who, id string) (*Note, error) {
	n := s.m[id]
	if n == nil || !n.CanRead(w) {
		return nil, ErrNotFound
	}
	return n, nil
}

// Get returns a note w may read.
func (s *Store) Get(w Who, id string) (Note, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, err := s.get(w, id)
	if err != nil {
		return Note{}, err
	}
	return n.clone(), nil
}

// List returns the notes w may read (owned and shared with w).
func (s *Store) List(w Who) []Note {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Note{}
	for _, n := range s.m {
		if n.CanRead(w) {
			out = append(out, n.clone())
		}
	}
	SortNotes(out, w.User)
	return out
}

// SortNotes puts the notes pinned by user first, then the most recent.
func SortNotes(ns []Note, user string) {
	sort.SliceStable(ns, func(i, j int) bool {
		pi, pj := slices.Contains(ns[i].PinnedBy, user), slices.Contains(ns[j].PinnedBy, user)
		if pi != pj {
			return pi
		}
		if !ns[i].Updated.Equal(ns[j].Updated) {
			return ns[i].Updated.After(ns[j].Updated)
		}
		return ns[i].ID < ns[j].ID
	})
}

// Update changes the content of a note w may edit. baseRev is the revision
// the editor started from (0: no check).
func (s *Store) Update(w Who, id string, baseRev int, in Input, quota func(add int64) error) (Note, error) {
	return s.update(w, id, baseRev, in, quota, false)
}

// update is Update; force keeps the current text as a version whatever
// the pause since the last one.
func (s *Store) update(w Who, id string, baseRev int, in Input, quota func(add int64) error, force bool) (Note, error) {
	// The quota is asked before the lock is taken: it measures the space
	// used, which needs the lock itself (a note longer than before would
	// wait for itself, and every later request with it).
	if quota != nil && in.Body != nil {
		if n, err := s.Get(w, id); err == nil && n.CanEdit(w) && (baseRev <= 0 || baseRev == n.Rev) && len(*in.Body) > len(n.Body) {
			if err := quota(int64(len(*in.Body) - len(n.Body))); err != nil {
				return Note{}, err
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.get(w, id)
	if err != nil {
		return Note{}, err
	}
	if !n.CanEdit(w) {
		return Note{}, ErrReadOnly
	}
	if baseRev > 0 && baseRev != n.Rev {
		return n.clone(), ErrConflict
	}
	// Only the owner files the note (its folder and tags are hers).
	if !n.Owns(w) {
		in.Folder, in.Tags = nil, nil
	}
	next := n.clone()
	if err := in.apply(&next); err != nil {
		return Note{}, err
	}
	if next.Title == n.Title && next.Body == n.Body && next.Folder == n.Folder && slices.Equal(next.Tags, n.Tags) {
		return n.clone(), nil
	}
	now := s.now()
	if next.Title != n.Title || next.Body != n.Body {
		// The text as it was is kept as a version when someone else
		// changes it, or after a pause.
		if force || n.UpdatedBy != w.User || now.Sub(n.VersionAt) >= versionGap {
			if err := s.keepVersion(n); err != nil {
				return Note{}, err
			}
			next.VersionAt = now
		}
	}
	next.Rev, next.Updated, next.UpdatedBy = n.Rev+1, now, w.User
	if err := s.save(&next); err != nil {
		return Note{}, err
	}
	*n = next
	return n.clone(), nil
}

func (s *Store) versionsDir(id string) string { return filepath.Join(s.dir, id, "versions") }

// keepVersion saves the current text of n as a version and drops the oldest
// beyond the number kept.
func (s *Store) keepVersion(n *Note) error {
	if n.Title == "" && n.Body == "" {
		return nil
	}
	d := s.versionsDir(n.ID)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	v := Version{Rev: n.Rev, Title: n.Title, Body: n.Body, Saved: n.Updated, By: n.UpdatedBy}
	if err := writeAtomic(filepath.Join(d, strconv.Itoa(n.Rev)+".json"), v); err != nil {
		return err
	}
	revs := s.revs(n.ID)
	for len(revs) > s.keep() {
		_ = os.Remove(filepath.Join(d, strconv.Itoa(revs[0])+".json"))
		revs = revs[1:]
	}
	return nil
}

// revs lists the kept versions of a note, oldest first.
func (s *Store) revs(id string) []int {
	ents, _ := os.ReadDir(s.versionsDir(id))
	var out []int
	for _, e := range ents {
		if r, ok := strings.CutSuffix(e.Name(), ".json"); ok {
			if n, err := strconv.Atoi(r); err == nil && n > 0 {
				out = append(out, n)
			}
		}
	}
	slices.Sort(out)
	return out
}

func (s *Store) readVersion(id string, rev int) (Version, error) {
	var v Version
	b, err := os.ReadFile(filepath.Join(s.versionsDir(id), strconv.Itoa(rev)+".json"))
	if err != nil {
		return v, ErrNotFound
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return v, ErrNotFound
	}
	return v, nil
}

// Versions lists the earlier versions of a note w may read, newest first.
func (s *Store) Versions(w Who, id string) ([]Version, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, err := s.get(w, id); err != nil {
		return nil, err
	}
	revs := s.revs(id)
	out := []Version{}
	for i := len(revs) - 1; i >= 0; i-- {
		if v, err := s.readVersion(id, revs[i]); err == nil {
			out = append(out, v)
		}
	}
	return out, nil
}

// Version returns one earlier version of a note w may read.
func (s *Store) Version(w Who, id string, rev int) (Version, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, err := s.get(w, id); err != nil {
		return Version{}, err
	}
	return s.readVersion(id, rev)
}

// Restore puts an earlier text back (the current one becomes a version).
func (s *Store) Restore(w Who, id string, rev int) (Note, error) {
	v, err := s.Version(w, id, rev)
	if err != nil {
		return Note{}, err
	}
	// The text being replaced is always kept.
	return s.update(w, id, 0, Input{Title: &v.Title, Body: &v.Body}, nil, true)
}

// SetShare replaces who the note is shared with (owner only).
func (s *Store) SetShare(w Who, id string, sh Share) (Note, error) {
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Note{}, invalid("shared with too many accounts")
	}
	sh.Users = slices.DeleteFunc(dedupe(sh.Users), func(u string) bool { return u == w.User })
	sh.Groups = dedupe(sh.Groups)
	if len(sh.Users)+len(sh.Groups) == 0 {
		sh.Edit = false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.get(w, id)
	if err != nil {
		return Note{}, err
	}
	if !n.Owns(w) {
		return Note{}, ErrOwner
	}
	next := n.clone()
	next.Share = sh
	// Pins of people who lost the note go with it.
	next.PinnedBy = slices.DeleteFunc(next.PinnedBy, func(u string) bool {
		return u != next.Owner && !slices.Contains(sh.Users, u) && len(sh.Groups) == 0
	})
	if err := s.save(&next); err != nil {
		return Note{}, err
	}
	*n = next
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

// Pin pins or unpins a note for w (everyone has their own pins).
func (s *Store) Pin(w Who, id string, on bool) (Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.get(w, id)
	if err != nil {
		return Note{}, err
	}
	next := n.clone()
	next.PinnedBy = slices.DeleteFunc(next.PinnedBy, func(u string) bool { return u == w.User })
	if on {
		next.PinnedBy = append(next.PinnedBy, w.User)
	}
	if err := s.save(&next); err != nil {
		return Note{}, err
	}
	*n = next
	return n.clone(), nil
}

// Delete removes a note, its versions and attachments (owner only).
func (s *Store) Delete(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.get(w, id)
	if err != nil {
		return err
	}
	if !n.Owns(w) {
		return ErrOwner
	}
	delete(s.m, id)
	return os.RemoveAll(filepath.Join(s.dir, id))
}

// ForgetUser removes the notes of an account that is deleted and takes it
// out of the notes shared with it.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, n := range s.m {
		if n.Owner == user {
			delete(s.m, id)
			_ = os.RemoveAll(filepath.Join(s.dir, id))
			continue
		}
		if slices.Contains(n.Share.Users, user) || slices.Contains(n.PinnedBy, user) {
			n.Share.Users = slices.DeleteFunc(n.Share.Users, func(u string) bool { return u == user })
			n.PinnedBy = slices.DeleteFunc(n.PinnedBy, func(u string) bool { return u == user })
			if !n.Shared() {
				n.Share.Edit = false
			}
			_ = s.save(n)
		}
	}
}

// Usage is the space used by the notes an account owns (text, versions
// and attachments), in bytes.
func (s *Store) Usage(user string) int64 {
	s.mu.RLock()
	var ids []string
	for id, n := range s.m {
		if n.Owner == user {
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

// Fold lowers a text and drops its accents, for searching.
func Fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		out = s
	}
	return strings.ToLower(out)
}

// Matches reports whether every word of the query is in the note (title,
// text, folder or tags), case and accents ignored.
func Matches(n *Note, q string) bool {
	words := strings.Fields(Fold(q))
	if len(words) == 0 {
		return true
	}
	hay := Fold(n.Title + "\n" + n.Body + "\n" + n.Folder + "\n" + strings.Join(n.Tags, " "))
	for _, w := range words {
		if !strings.Contains(hay, strings.TrimPrefix(w, "#")) {
			return false
		}
	}
	return true
}

// Search returns the notes w may read that match q.
func (s *Store) Search(w Who, q string) []Note {
	all := s.List(w)
	return slices.DeleteFunc(all, func(n Note) bool { return !Matches(&n, q) })
}

func (s *Store) filesDir(id string) string { return filepath.Join(s.dir, id, "files") }

// CleanFileName keeps a safe display name for an attachment.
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

// AddFile stores an attachment read from r (at most max bytes) on a note w
// may edit.
func (s *Store) AddFile(w Who, id, name, ctype string, r io.Reader, max int64, quota func(add int64) error) (Attachment, error) {
	s.mu.RLock()
	n, err := s.get(w, id)
	if err == nil && !n.CanEdit(w) {
		err = ErrReadOnly
	}
	if err == nil && len(n.Files) >= MaxFiles {
		err = invalid("too many attachments on this note (%d at most)", MaxFiles)
	}
	s.mu.RUnlock()
	if err != nil {
		return Attachment{}, err
	}
	// Written aside first: the space check must not count it yet.
	tmpDir := filepath.Join(s.dir, "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return Attachment{}, err
	}
	a := Attachment{ID: newID(), Name: CleanFileName(name), Type: ctype, Added: s.now(), By: w.User}
	p := filepath.Join(tmpDir, a.ID)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Attachment{}, err
	}
	nw, err := io.Copy(f, io.LimitReader(r, max+1))
	if cerr := f.Close(); err == nil {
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
		return Attachment{}, err
	}
	a.Size = nw
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err = s.get(w, id)
	if err == nil {
		err = os.MkdirAll(s.filesDir(id), 0o700)
	}
	if err == nil {
		err = os.Rename(p, filepath.Join(s.filesDir(id), a.ID))
	}
	if err != nil {
		_ = os.Remove(p)
		return Attachment{}, err
	}
	p = filepath.Join(s.filesDir(id), a.ID)
	next := n.clone()
	next.Files = append(next.Files, a)
	if err := s.save(&next); err != nil {
		_ = os.Remove(p)
		return Attachment{}, err
	}
	*n = next
	return a, nil
}

// OpenFile opens an attachment of a note w may read.
func (s *Store) OpenFile(w Who, id, fid string) (*os.File, Attachment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, err := s.get(w, id)
	if err != nil {
		return nil, Attachment{}, err
	}
	for _, a := range n.Files {
		if a.ID == fid {
			f, err := os.Open(filepath.Join(s.filesDir(id), a.ID))
			if err != nil {
				return nil, a, ErrNotFound
			}
			return f, a, nil
		}
	}
	return nil, Attachment{}, ErrNotFound
}

// RemoveFile deletes an attachment of a note w may edit.
func (s *Store) RemoveFile(w Who, id, fid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.get(w, id)
	if err != nil {
		return err
	}
	if !n.CanEdit(w) {
		return ErrReadOnly
	}
	next := n.clone()
	before := len(next.Files)
	next.Files = slices.DeleteFunc(next.Files, func(a Attachment) bool { return a.ID == fid })
	if len(next.Files) == before {
		return ErrNotFound
	}
	if err := s.save(&next); err != nil {
		return err
	}
	*n = next
	if idRe.MatchString(fid) {
		_ = os.Remove(filepath.Join(s.filesDir(id), fid))
	}
	return nil
}

// Folders lists the folders of the notes w owns, sorted.
func (s *Store) Folders(w Who) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []string{}
	for _, n := range s.m {
		if n.Owner == w.User && n.Folder != "" && !slices.Contains(out, n.Folder) {
			out = append(out, n.Folder)
		}
	}
	sort.Slice(out, func(i, j int) bool { return Fold(out[i]) < Fold(out[j]) })
	return out
}

// Tags lists the tags of the notes w may read, sorted.
func (s *Store) Tags(w Who) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := map[string]bool{}
	out := []string{}
	for _, n := range s.m {
		if !n.CanRead(w) {
			continue
		}
		for _, t := range n.Tags {
			if k := strings.ToLower(t); !seen[k] {
				seen[k] = true
				out = append(out, t)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return Fold(out[i]) < Fold(out[j]) })
	return out
}

// Count is the number of notes kept.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}

// All returns every note, oldest first, without attachments (the
// configuration backup keeps the text, its filing and its sharing).
func (s *Store) All() []Note {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Note, 0, len(s.m))
	for _, n := range s.m {
		c := n.clone()
		c.Files = nil
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// Has reports whether a note with this ID exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.m[id] != nil
}

// Import adds a note from a backup as it was (an existing ID is left alone).
func (s *Store) Import(n Note) error {
	if !idRe.MatchString(n.ID) || n.Owner == "" {
		return invalid("invalid note")
	}
	in := Input{Title: &n.Title, Body: &n.Body, Folder: &n.Folder, Tags: &n.Tags}
	c := Note{ID: n.ID, Owner: n.Owner, PinnedBy: dedupe(n.PinnedBy), Created: n.Created, Updated: n.Updated, UpdatedBy: n.UpdatedBy, Rev: max(n.Rev, 1)}
	if err := in.apply(&c); err != nil {
		return err
	}
	if len(n.Share.Users)+len(n.Share.Groups) > MaxShare {
		return invalid("shared with too many accounts")
	}
	c.Share = Share{Users: dedupe(n.Share.Users), Groups: dedupe(n.Share.Groups), Edit: n.Share.Edit}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[c.ID] != nil {
		return nil
	}
	if len(s.m) >= MaxNotes {
		return ErrTooMany
	}
	if err := s.save(&c); err != nil {
		return err
	}
	s.m[c.ID] = &c
	return nil
}
