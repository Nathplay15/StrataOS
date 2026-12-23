// Package loans keeps the things the family lends and borrows (books,
// tools, games…; money is not tracked): what, with whom, since when, the
// date it should come back and a reminder, a photo, and the history of the
// returned loans. A loan is owned by the account that recorded it, private
// or shared with people or groups (read only or with editing).
//
// Every loan lives in its own folder under the data folder:
//
//	<dir>/<id>/loan.json   the loan
//	<dir>/<id>/photo.jpg   its photo (re-encoded by the server, no EXIF)
//	<dir>/<id>/thumb.jpg   a small copy of the photo
//
// The folders are readable by root only: loans are reached through the
// API, which checks who may read or change each one.
package loans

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
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Limits of a loan.
const (
	MaxWhat   = 120 // characters
	MaxPerson = 80
	MaxNotes  = 2000
	MaxShare  = 100 // accounts and groups a loan is shared with
	MaxLoans  = 10000
	// LateDays: a loan this many days past its date gets a second reminder.
	LateDays = 7
	// MaxRemindDays: the earliest reminder, in days before the date.
	MaxRemindDays = 60
)

// Directions of a loan.
const (
	Lent     = "lent"     // the family lent it to someone
	Borrowed = "borrowed" // the family borrowed it from someone
)

// Kinds are the kinds of things lent (an unknown kind is "other").
var Kinds = []string{"book", "game", "video", "tool", "sport", "kitchen", "clothes", "other"}

var (
	ErrNotFound = errors.New("loan not found")
	ErrReadOnly = errors.New("this loan is shared with you read only")
	ErrOwner    = errors.New("only the person who recorded the loan can do this")
	ErrConflict = errors.New("the loan was changed meanwhile")
	ErrQuota    = errors.New("no more space for loan photos on this account")
	ErrTooMany  = errors.New("too many loans")
)

// Share says who the loan is shared with, besides its owner.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	// Edit: they can change it and mark it returned.
	Edit bool `json:"edit,omitempty"`
}

// Loan is a loan as stored.
type Loan struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	// Dir: Lent or Borrowed.
	Dir  string `json:"dir"`
	What string `json:"what"`
	Kind string `json:"kind"`
	// Person: who has it (lent) or whom it belongs to (borrowed).
	Person string `json:"person"`
	// Since: the day it was lent or borrowed (YYYY-MM-DD).
	Since string `json:"since"`
	// Due: the day it should come back ("" none).
	Due string `json:"due,omitempty"`
	// RemindDays: the reminder, in days before Due (0 on the day, -1 none).
	RemindDays int    `json:"remindDays"`
	Notes      string `json:"notes,omitempty"`
	// Photo: when the photo was set (zero: none).
	Photo time.Time `json:"photo,omitzero"`
	// Returned: the day it came back ("" still out), with a word on it.
	Returned   string    `json:"returned,omitempty"`
	ReturnNote string    `json:"returnNote,omitempty"`
	Share      Share     `json:"share"`
	Created    time.Time `json:"created"`
	Updated    time.Time `json:"updated"`
	UpdatedBy  string    `json:"updatedBy"`
	// Rev grows by one at every change: a form saving an older revision
	// gets ErrConflict instead of erasing someone else's change.
	Rev int `json:"rev"`
	// Reminded: the reminders already sent ("due:<date>", "late:<date>").
	Reminded []string `json:"reminded,omitempty"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns reports whether w owns l.
func (l *Loan) Owns(w Who) bool { return l.Owner == w.User }

// CanRead reports whether w may see l.
func (l *Loan) CanRead(w Who) bool {
	if w.User == "" {
		return false
	}
	if l.Owner == w.User || slices.Contains(l.Share.Users, w.User) {
		return true
	}
	for _, g := range l.Share.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// CanEdit reports whether w may change l.
func (l *Loan) CanEdit(w Who) bool { return l.Owns(w) || (l.Share.Edit && l.CanRead(w)) }

// Shared reports whether the loan is shared with anyone.
func (l *Loan) Shared() bool { return len(l.Share.Users)+len(l.Share.Groups) > 0 }

// Out reports whether the thing is still out (not returned).
func (l *Loan) Out() bool { return l.Returned == "" }

func (l *Loan) clone() Loan {
	c := *l
	c.Share.Users = slices.Clone(l.Share.Users)
	c.Share.Groups = slices.Clone(l.Share.Groups)
	c.Reminded = slices.Clone(l.Reminded)
	return c
}

// ParseDay reads a YYYY-MM-DD date.
func ParseDay(s string) (time.Time, bool) {
	t, err := time.ParseInLocation(time.DateOnly, s, time.Local)
	return t, err == nil
}

// day is the date of t as YYYY-MM-DD (local time).
func day(t time.Time) string { return t.In(time.Local).Format(time.DateOnly) }

// DaysBetween is the number of days from a to b (both YYYY-MM-DD).
func DaysBetween(a, b string) int {
	ta, ok1 := ParseDay(a)
	tb, ok2 := ParseDay(b)
	if !ok1 || !ok2 {
		return 0
	}
	// Noon to noon: daylight saving changes do not shift the count.
	ta, tb = ta.Add(12*time.Hour), tb.Add(12*time.Hour)
	return int(tb.Sub(ta).Round(24*time.Hour) / (24 * time.Hour))
}

// DaysLeft is the number of days before the due date (negative: late), and
// whether the loan has one (returned loans have none).
func (l *Loan) DaysLeft(now time.Time) (int, bool) {
	if !l.Out() || l.Due == "" {
		return 0, false
	}
	return DaysBetween(day(now), l.Due), true
}

// Store holds the loans of the NAS.
type Store struct {
	dir string
	mu  sync.RWMutex
	m   map[string]*Loan
	now func() time.Time
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ValidID reports whether id looks like a loan ID.
func ValidID(id string) bool { return idRe.MatchString(id) }

// Open loads the loans kept in dir (created if missing).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, m: map[string]*Loan{}, now: time.Now}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.IsDir() || !idRe.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "loan.json"))
		if err != nil {
			continue
		}
		var l Loan
		if json.Unmarshal(b, &l) != nil || l.ID != e.Name() || l.Owner == "" {
			continue
		}
		s.m[l.ID] = &l
	}
	return s, nil
}

// Dir is the folder of the loans.
func (s *Store) Dir() string { return s.dir }

func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) save(l *Loan) error {
	d := filepath.Join(s.dir, l.ID)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(d, "loan.json"), b)
}

// Input is a loan as the form sends it.
type Input struct {
	Dir        string `json:"dir"`
	What       string `json:"what"`
	Kind       string `json:"kind"`
	Person     string `json:"person"`
	Since      string `json:"since"`
	Due        string `json:"due"`
	RemindDays int    `json:"remindDays"`
	Notes      string `json:"notes"`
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

// apply checks in and copies it into l (the dates are checked against
// today: a loan cannot start in the future).
func (in Input) apply(l *Loan, today string) error {
	if in.Dir != Lent && in.Dir != Borrowed {
		return invalid("choose whether you lent or borrowed it")
	}
	what, person, notes := cleanLine(in.What), cleanLine(in.Person), cleanText(in.Notes)
	switch {
	case what == "":
		return invalid("say what was lent")
	case utf8.RuneCountInString(what) > MaxWhat:
		return invalid("the name of the thing is too long (%d characters at most)", MaxWhat)
	case person == "":
		return invalid("say who has it or whom it belongs to")
	case utf8.RuneCountInString(person) > MaxPerson:
		return invalid("the name of the person is too long (%d characters at most)", MaxPerson)
	case utf8.RuneCountInString(notes) > MaxNotes:
		return invalid("the notes are too long (%d characters at most)", MaxNotes)
	}
	kind := in.Kind
	if !slices.Contains(Kinds, kind) {
		kind = "other"
	}
	since := in.Since
	if since == "" {
		since = today
	}
	if _, ok := ParseDay(since); !ok {
		return invalid("invalid date: %s", since)
	}
	if since > today {
		return invalid("the loan cannot start after today")
	}
	if in.Due != "" {
		if _, ok := ParseDay(in.Due); !ok {
			return invalid("invalid date: %s", in.Due)
		}
		if in.Due < since {
			return invalid("the return date is before the loan date")
		}
	}
	if in.RemindDays < -1 || in.RemindDays > MaxRemindDays {
		return invalid("invalid reminder")
	}
	l.Dir, l.What, l.Kind, l.Person, l.Since, l.Due, l.RemindDays, l.Notes = in.Dir, what, kind, person, since, in.Due, in.RemindDays, notes
	return nil
}

// reminderKey is the reminder a loan is at on day today ("" none yet).
func (l *Loan) reminderKey(today string) string {
	if !l.Out() || l.Due == "" || l.RemindDays < 0 {
		return ""
	}
	d := DaysBetween(today, l.Due)
	switch {
	case d <= -LateDays:
		return "late:" + l.Due
	case d <= l.RemindDays:
		return "due:" + l.Due
	}
	return ""
}

// skipReached marks as sent the reminders a loan has already reached when
// it is saved: the person sees its state on the screen, a message right
// after would be noise.
func (l *Loan) skipReached(today string) {
	k := l.reminderKey(today)
	if k == "" || slices.Contains(l.Reminded, k) {
		return
	}
	l.Reminded = append(l.Reminded, k)
	if strings.HasPrefix(k, "late:") {
		l.Reminded = append(l.Reminded, "due:"+l.Due)
	}
}

// Create records a loan owned by w.
func (s *Store) Create(w Who, in Input) (Loan, error) {
	now := s.now()
	l := &Loan{ID: newID(), Owner: w.User, Created: now, Updated: now, UpdatedBy: w.User, Rev: 1}
	if err := in.apply(l, day(now)); err != nil {
		return Loan{}, err
	}
	l.skipReached(day(now))
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.m) >= MaxLoans {
		return Loan{}, ErrTooMany
	}
	if err := s.save(l); err != nil {
		return Loan{}, err
	}
	s.m[l.ID] = l
	return l.clone(), nil
}

func (s *Store) get(w Who, id string) (*Loan, error) {
	l := s.m[id]
	if l == nil || !l.CanRead(w) {
		return nil, ErrNotFound
	}
	return l, nil
}

// Get returns a loan w may see.
func (s *Store) Get(w Who, id string) (Loan, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l, err := s.get(w, id)
	if err != nil {
		return Loan{}, err
	}
	return l.clone(), nil
}

// List returns the loans w may see: the ones still out first (the closest
// due date first), then the returned ones (the latest first).
func (s *Store) List(w Who) []Loan {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Loan{}
	for _, l := range s.m {
		if l.CanRead(w) {
			out = append(out, l.clone())
		}
	}
	Sort(out)
	return out
}

// Sort orders loans for the lists.
func Sort(ls []Loan) {
	sort.SliceStable(ls, func(i, j int) bool {
		a, b := &ls[i], &ls[j]
		if a.Out() != b.Out() {
			return a.Out()
		}
		if !a.Out() {
			if a.Returned != b.Returned {
				return a.Returned > b.Returned
			}
			return a.Updated.After(b.Updated)
		}
		// Out: with a date before without, the closest date first.
		if (a.Due == "") != (b.Due == "") {
			return a.Due != ""
		}
		if a.Due != b.Due {
			return a.Due < b.Due
		}
		if a.Since != b.Since {
			return a.Since < b.Since
		}
		return a.ID < b.ID
	})
}

// change applies f to a copy of the loan w may edit, saves it and returns
// it. baseRev is the revision the form started from (0: no check).
func (s *Store) change(w Who, id string, baseRev int, ownerOnly bool, f func(l *Loan) error) (Loan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.get(w, id)
	if err != nil {
		return Loan{}, err
	}
	if ownerOnly && !l.Owns(w) {
		return Loan{}, ErrOwner
	}
	if !l.CanEdit(w) {
		return Loan{}, ErrReadOnly
	}
	if baseRev > 0 && baseRev != l.Rev {
		return l.clone(), ErrConflict
	}
	next := l.clone()
	if err := f(&next); err != nil {
		return Loan{}, err
	}
	next.Rev, next.Updated, next.UpdatedBy = l.Rev+1, s.now(), w.User
	if err := s.save(&next); err != nil {
		return Loan{}, err
	}
	*l = next
	return l.clone(), nil
}

// Update changes a loan w may edit.
func (s *Store) Update(w Who, id string, baseRev int, in Input) (Loan, error) {
	today := day(s.now())
	return s.change(w, id, baseRev, false, func(l *Loan) error {
		// A loan already started keeps its start date if it is in the
		// future of today (clock changes): only the form's checks apply.
		if err := in.apply(l, today); err != nil {
			return err
		}
		l.skipReached(today)
		return nil
	})
}

// Return marks a loan as returned on date (YYYY-MM-DD, "" today) with an
// optional word on the state of the thing.
func (s *Store) Return(w Who, id, date, note string) (Loan, error) {
	today := day(s.now())
	if date == "" {
		date = today
	}
	note = cleanLine(note)
	if _, ok := ParseDay(date); !ok {
		return Loan{}, invalid("invalid date: %s", date)
	}
	if date > today {
		return Loan{}, invalid("the return date cannot be after today")
	}
	if utf8.RuneCountInString(note) > MaxNotes {
		return Loan{}, invalid("the notes are too long (%d characters at most)", MaxNotes)
	}
	return s.change(w, id, 0, false, func(l *Loan) error {
		if date < l.Since {
			return invalid("the return date is before the loan date")
		}
		l.Returned, l.ReturnNote = date, note
		return nil
	})
}

// Reopen puts a returned loan back in the current loans (a mistake).
func (s *Store) Reopen(w Who, id string) (Loan, error) {
	today := day(s.now())
	return s.change(w, id, 0, false, func(l *Loan) error {
		l.Returned, l.ReturnNote = "", ""
		l.skipReached(today)
		return nil
	})
}

// Delete removes a loan and its photo (its owner only).
func (s *Store) Delete(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.get(w, id)
	if err != nil {
		return err
	}
	if !l.Owns(w) {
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

// SetShare sets who the loan is shared with (its owner only).
func (s *Store) SetShare(w Who, id string, sh Share) (Loan, error) {
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Loan{}, invalid("shared with too many accounts")
	}
	sh.Users = slices.DeleteFunc(dedupe(sh.Users), func(u string) bool { return u == w.User })
	sh.Groups = dedupe(sh.Groups)
	if len(sh.Users)+len(sh.Groups) == 0 {
		sh.Edit = false
	}
	return s.change(w, id, 0, true, func(l *Loan) error {
		l.Share = sh
		return nil
	})
}

func (s *Store) photoPath(id string, thumb bool) string {
	if thumb {
		return filepath.Join(s.dir, id, "thumb.jpg")
	}
	return filepath.Join(s.dir, id, "photo.jpg")
}

// SetPhoto stores the photo of a loan w may edit (already re-encoded:
// photo and its small copy). quota checks the space it takes (nil: none).
func (s *Store) SetPhoto(w Who, id string, photo, thumb []byte, quota func(add int64) error) (Loan, error) {
	if quota != nil {
		old := s.photoSize(id)
		if add := int64(len(photo)+len(thumb)) - old; add > 0 {
			if err := quota(add); err != nil {
				return Loan{}, err
			}
		}
	}
	return s.change(w, id, 0, false, func(l *Loan) error {
		if err := writeAtomic(s.photoPath(l.ID, false), photo); err != nil {
			return err
		}
		if err := writeAtomic(s.photoPath(l.ID, true), thumb); err != nil {
			return err
		}
		l.Photo = s.now()
		return nil
	})
}

// RemovePhoto deletes the photo of a loan w may edit.
func (s *Store) RemovePhoto(w Who, id string) (Loan, error) {
	return s.change(w, id, 0, false, func(l *Loan) error {
		_ = os.Remove(s.photoPath(l.ID, false))
		_ = os.Remove(s.photoPath(l.ID, true))
		l.Photo = time.Time{}
		return nil
	})
}

// Photo returns the photo (or its small copy) of a loan w may see.
func (s *Store) Photo(w Who, id string, thumb bool) ([]byte, time.Time, error) {
	s.mu.RLock()
	l, err := s.get(w, id)
	var at time.Time
	if err == nil {
		at = l.Photo
	}
	s.mu.RUnlock()
	if err != nil {
		return nil, at, err
	}
	if at.IsZero() {
		return nil, at, ErrNotFound
	}
	b, err := os.ReadFile(s.photoPath(id, thumb))
	if err != nil {
		return nil, at, ErrNotFound
	}
	return b, at, nil
}

func (s *Store) photoSize(id string) int64 {
	var n int64
	for _, t := range []bool{false, true} {
		if fi, err := os.Stat(s.photoPath(id, t)); err == nil {
			n += fi.Size()
		}
	}
	return n
}

// Usage is the space the loans of an account take (their photos), in bytes.
func (s *Store) Usage(user string) int64 {
	s.mu.RLock()
	var ids []string
	for id, l := range s.m {
		if l.Owner == user && !l.Photo.IsZero() {
			ids = append(ids, id)
		}
	}
	s.mu.RUnlock()
	var total int64
	for _, id := range ids {
		total += s.photoSize(id)
	}
	return total
}

// carefulBefore orders two spellings of a name: the one written with more
// capitals and accents ("Élise" rather than "elise") first, then by bytes.
func carefulBefore(a, b string) bool {
	score := func(x string) int {
		n := 0
		for _, r := range x {
			if r > 127 || unicode.IsUpper(r) {
				n++
			}
		}
		return n
	}
	if sa, sb := score(a), score(b); sa != sb {
		return sa > sb
	}
	return a < b
}

// People lists the names of the people w lent to or borrowed from, the
// most frequent first (for the form's suggestions).
func (s *Store) People(w Who) []string {
	s.mu.RLock()
	count := map[string]int{}
	name := map[string]string{}
	first := map[string]*Loan{} // the spelling of the oldest loan (map order is random)
	for _, l := range s.m {
		if l.CanRead(w) {
			k := Fold(l.Person)
			count[k]++
			if f, ok := first[k]; !ok || l.Created.Before(f.Created) || (l.Created.Equal(f.Created) && carefulBefore(l.Person, f.Person)) {
				first[k], name[k] = l, l.Person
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

// Reminder is a reminder to send now.
type Reminder struct {
	Loan Loan
	// Key: "due:<date>" (the date is close or reached) or "late:<date>".
	Key string
}

// Late reports whether the reminder is the one for a late loan.
func (r Reminder) Late() bool { return strings.HasPrefix(r.Key, "late:") }

// Reminders lists the reminders due at now and not sent yet.
func (s *Store) Reminders(now time.Time) []Reminder {
	today := day(now)
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Reminder
	for _, l := range s.m {
		if k := l.reminderKey(today); k != "" && !slices.Contains(l.Reminded, k) {
			out = append(out, Reminder{Loan: l.clone(), Key: k})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Loan.ID < out[j].Loan.ID })
	return out
}

// MarkReminded records that a reminder was sent (a late one stands for
// the one before it too).
func (s *Store) MarkReminded(id, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.m[id]
	if l == nil || slices.Contains(l.Reminded, key) {
		return
	}
	l.Reminded = append(l.Reminded, key)
	if due, ok := strings.CutPrefix(key, "late:"); ok && !slices.Contains(l.Reminded, "due:"+due) {
		l.Reminded = append(l.Reminded, "due:"+due)
	}
	// Only the last few matter (the due date can change).
	if len(l.Reminded) > 8 {
		l.Reminded = l.Reminded[len(l.Reminded)-8:]
	}
	_ = s.save(l)
}

// ForgetUser deletes the loans of a deleted account and takes it out of
// the others' sharing.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, l := range s.m {
		if l.Owner == user {
			delete(s.m, id)
			_ = os.RemoveAll(filepath.Join(s.dir, id))
			continue
		}
		if slices.Contains(l.Share.Users, user) {
			l.Share.Users = slices.DeleteFunc(l.Share.Users, func(u string) bool { return u == user })
			if !l.Shared() {
				l.Share.Edit = false
			}
			_ = s.save(l)
		}
	}
}

// Count is the number of loans on the NAS.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}

// All returns every loan, oldest first (for the configuration backup:
// without their photos).
func (s *Store) All() []Loan {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Loan, 0, len(s.m))
	for _, l := range s.m {
		c := l.clone()
		c.Photo = time.Time{}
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

// Has reports whether a loan with this ID exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.m[id] != nil
}

// Import adds a loan from a backup as it was (an existing ID is left
// alone; its photo is not in the backup).
func (s *Store) Import(l Loan) error {
	if !idRe.MatchString(l.ID) || l.Owner == "" {
		return invalid("invalid loan")
	}
	c := Loan{ID: l.ID, Owner: l.Owner, Created: l.Created, Updated: l.Updated, UpdatedBy: l.UpdatedBy, Rev: max(l.Rev, 1), Reminded: slices.Clone(l.Reminded)}
	// The start date of an old loan is in the past: checked against the
	// far future so that a clock behind does not refuse it.
	in := Input{Dir: l.Dir, What: l.What, Kind: l.Kind, Person: l.Person, Since: l.Since, Due: l.Due, RemindDays: l.RemindDays, Notes: l.Notes}
	if err := in.apply(&c, "9999-12-31"); err != nil {
		return err
	}
	if l.Returned != "" {
		if _, ok := ParseDay(l.Returned); !ok {
			return invalid("invalid date: %s", l.Returned)
		}
		c.Returned, c.ReturnNote = l.Returned, cleanLine(l.ReturnNote)
	}
	if len(l.Share.Users)+len(l.Share.Groups) > MaxShare {
		return invalid("shared with too many accounts")
	}
	c.Share = Share{Users: dedupe(l.Share.Users), Groups: dedupe(l.Share.Groups), Edit: l.Share.Edit}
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
	if len(s.m) >= MaxLoans {
		return ErrTooMany
	}
	if err := s.save(&c); err != nil {
		return err
	}
	s.m[c.ID] = &c
	return nil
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

// Matches reports whether every word of q is in the loan (what, person,
// notes), accents and case aside.
func (l *Loan) Matches(q string) bool {
	hay := Fold(strings.Join([]string{l.What, l.Person, l.Notes, l.ReturnNote}, " "))
	for _, w := range strings.Fields(Fold(q)) {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}
