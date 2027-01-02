// Package healthbook keeps the family health records of the "Health
// record" app: one record per person of the family (an adult, a child, a
// grandparent), with their vaccines, appointments, prescriptions,
// allergies and check-ups, reminders before a booster, a check-up or an
// appointment, and scans attached to each entry.
//
// Health data is the most private data of a family. A record is seen only
// by the account that made it (its owner, a parent for a child), by the
// accounts the owner names explicitly — managers, who keep it up to date
// with the owner (the other parent), and readers — and by the account of
// the person it is about, when the owner links it. Administrators of the
// NAS have no special access.
//
// Every record lives in its own folder under the data folder:
//
//	<dir>/<id>/record.json   the record and its entries
//	<dir>/<id>/files/<id>    its files (scans)
//
// The folders are readable by root only: records are reached through the
// API, which checks who may read or change each one.
package healthbook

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
	MaxName        = 80  // name of a person
	MaxField       = 200 // title, practitioner, place, dose…
	MaxNotes       = 4000
	MaxEntries     = 2000 // entries of a record
	MaxFiles       = 500  // files of a record
	MaxFileName    = 120
	MaxShare       = 50 // managers, readers and groups of a record
	MaxRecords     = 1000
	MaxRemind      = 365 // days
	DefaultRemind  = 14  // days before a booster, a check-up or a renewal
	DefaultApptRem = 1   // day before an appointment
)

var (
	ErrNotFound = errors.New("health record not found")
	ErrReadOnly = errors.New("this health record is shared with you read only")
	ErrOwner    = errors.New("only the owner of the health record can do this")
	ErrConflict = errors.New("the health record was changed meanwhile")
	ErrQuota    = errors.New("no more space for health records on this account")
	ErrTooMany  = errors.New("too many health records")
)

// Kinds of entries.
const (
	KindVaccine      = "vaccine"
	KindAppointment  = "appointment"
	KindPrescription = "prescription"
	KindAllergy      = "allergy"
	KindCheckup      = "checkup"
)

// Kinds lists the kinds of entries, in the order they are shown.
var Kinds = []string{KindAllergy, KindVaccine, KindAppointment, KindPrescription, KindCheckup}

// Severities of an allergy ("" unknown).
var Severities = []string{"", "mild", "moderate", "severe"}

// BloodTypes accepted ("" unknown).
var BloodTypes = []string{"", "A+", "A-", "B+", "B-", "AB+", "AB-", "O+", "O-"}

// Access says who sees the record besides its owner.
type Access struct {
	// Managers keep the record up to date with the owner (add and change
	// entries and files); they cannot delete it nor change who sees it.
	Managers []string `json:"managers"`
	// Readers and Groups only see it.
	Readers []string `json:"readers"`
	Groups  []string `json:"groups"`
}

// File is a file of a record (a scan of a prescription, a vaccination
// page, a report), attached to one of its entries or to the record.
type File struct {
	ID string `json:"id"`
	// Entry: the entry it belongs to ("" the record itself).
	Entry string    `json:"entry"`
	Name  string    `json:"name"`
	Type  string    `json:"type"`
	Size  int64     `json:"size"`
	Added time.Time `json:"added"`
	By    string    `json:"by"`
}

// Entry is one fact of a record.
type Entry struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Title: the vaccine, the reason of the appointment, the medicine, the
	// allergen or the check-up.
	Title string `json:"title"`
	// Date: day it was given, of the appointment, of the prescription, the
	// allergy was found, the check-up was done (YYYY-MM-DD, "" unknown).
	Date string `json:"date,omitempty"`
	// Time of an appointment (HH:MM, "" none).
	Time string `json:"time,omitempty"`
	// Due: the next booster (vaccine), the next check-up, or the day a
	// prescription must be renewed (YYYY-MM-DD, "" none).
	Due string `json:"due,omitempty"`
	// Who: the doctor, the nurse, the pharmacy.
	Who   string `json:"who,omitempty"`
	Place string `json:"place,omitempty"`
	// Dose: the dose of a vaccine (1st, booster) or of a medicine.
	Dose string `json:"dose,omitempty"`
	// Lot: the batch number of a vaccine.
	Lot      string `json:"lot,omitempty"`
	Severity string `json:"severity,omitempty"`
	Notes    string `json:"notes,omitempty"`
	// Paper: a document of the "My papers" app (its identifier), when
	// that app is there.
	Paper string `json:"paper,omitempty"`
	// RemindDays: days before the reminder date the managers are told (0:
	// the default of the kind; -1: no reminder).
	RemindDays int `json:"remindDays,omitempty"`
	// Reminded: the reminder date a reminder was sent for (one per date).
	Reminded string `json:"reminded,omitempty"`
	// Done: an appointment that took place or was cancelled, a check-up
	// or a renewal dealt with (no more reminder).
	Done      bool      `json:"done,omitempty"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
	Rev       int       `json:"rev"`
}

// Record is the health record of one person, as stored.
type Record struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	// Name of the person.
	Name string `json:"name"`
	// Birth: day of birth (YYYY-MM-DD, "" unknown).
	Birth string `json:"birth,omitempty"`
	// Account: the NAS account of the person, who then sees the record
	// ("" none: a young child, a grandparent without an account).
	Account   string `json:"account,omitempty"`
	BloodType string `json:"bloodType,omitempty"`
	// Doctor: the family doctor (name, phone).
	Doctor    string    `json:"doctor,omitempty"`
	Notes     string    `json:"notes,omitempty"`
	Access    Access    `json:"access"`
	Entries   []Entry   `json:"entries,omitempty"`
	Files     []File    `json:"files,omitempty"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
	// Rev grows by one at every change of the record's own fields: an
	// editor saving an older revision gets ErrConflict.
	Rev int `json:"rev"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns reports whether w owns it.
func (r *Record) Owns(w Who) bool { return w.User != "" && r.Owner == w.User }

// Manages reports whether w may change its entries and files.
func (r *Record) Manages(w Who) bool {
	return r.Owns(w) || (w.User != "" && slices.Contains(r.Access.Managers, w.User))
}

// CanRead reports whether w may see it.
func (r *Record) CanRead(w Who) bool {
	if w.User == "" {
		return false
	}
	if r.Manages(w) || r.Account == w.User || slices.Contains(r.Access.Readers, w.User) {
		return true
	}
	for _, g := range r.Access.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// Shared reports whether someone else than the owner sees it.
func (r *Record) Shared() bool {
	return len(r.Access.Managers)+len(r.Access.Readers)+len(r.Access.Groups) > 0 || (r.Account != "" && r.Account != r.Owner)
}

func (r *Record) clone() Record {
	c := *r
	c.Access.Managers = slices.Clone(r.Access.Managers)
	c.Access.Readers = slices.Clone(r.Access.Readers)
	c.Access.Groups = slices.Clone(r.Access.Groups)
	c.Entries = slices.Clone(r.Entries)
	c.Files = slices.Clone(r.Files)
	return c
}

func (r *Record) entry(id string) int {
	return slices.IndexFunc(r.Entries, func(e Entry) bool { return e.ID == id })
}

// ReminderDate is the day an entry reminds of (the next booster or
// check-up, the renewal, the appointment), "" none.
func (e *Entry) ReminderDate() string {
	switch e.Kind {
	case KindAppointment:
		return e.Date
	case KindVaccine, KindCheckup, KindPrescription:
		return e.Due
	}
	return ""
}

// Remind is the number of days before the reminder date the managers are
// told (0: never).
func (e *Entry) Remind() int {
	switch {
	case e.Kind == KindAllergy || e.RemindDays < 0:
		return 0
	case e.RemindDays > 0:
		return e.RemindDays
	case e.Kind == KindAppointment:
		return DefaultApptRem
	}
	return DefaultRemind
}

// DaysTo is the number of days from today to a day (0 on that day,
// negative once past); ok is false for an empty or invalid day.
func DaysTo(day string, today time.Time) (days int, ok bool) {
	d, err := time.ParseInLocation(time.DateOnly, day, today.Location())
	if err != nil {
		return 0, false
	}
	y, m, dd := today.Date()
	start := time.Date(y, m, dd, 0, 0, 0, 0, today.Location())
	return int(d.Sub(start).Hours()/24 + 0.5), true
}

// Store holds the records of the NAS.
type Store struct {
	dir string
	mu  sync.RWMutex
	m   map[string]*Record
	now func() time.Time
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open loads the records kept in dir (created if missing).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, m: map[string]*Record{}, now: time.Now}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.IsDir() || !idRe.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "record.json"))
		if err != nil {
			continue
		}
		var r Record
		if json.Unmarshal(b, &r) != nil || r.ID != e.Name() || r.Owner == "" {
			continue
		}
		s.m[r.ID] = &r
	}
	return s, nil
}

// Dir is the folder of the records.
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

func (s *Store) save(r *Record) error {
	d := filepath.Join(s.dir, r.ID)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(d, "record.json"), r)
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

// cleanText drops control characters but new lines and tabs.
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

func setLine(p *string, dst *string, max int) error {
	if p == nil {
		return nil
	}
	v := cleanLine(*p)
	if utf8.RuneCountInString(v) > max {
		return invalid("text too long (%d characters at most)", max)
	}
	*dst = v
	return nil
}

func setNotes(p *string, dst *string) error {
	if p == nil {
		return nil
	}
	v := cleanText(*p)
	if utf8.RuneCountInString(v) > MaxNotes {
		return invalid("text too long (%d characters at most)", MaxNotes)
	}
	*dst = v
	return nil
}

func setDate(p *string, dst *string, msg string) error {
	if p == nil {
		return nil
	}
	v := strings.TrimSpace(*p)
	if v != "" {
		t, err := time.Parse(time.DateOnly, v)
		if err != nil || t.Year() < 1900 || t.Year() > 2200 {
			return invalid("%s", msg)
		}
		v = t.Format(time.DateOnly)
	}
	*dst = v
	return nil
}

var timeRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
var paperRe = regexp.MustCompile(`^[A-Za-z0-9_-]{0,64}$`)

// RecordInput is a record sent by the editor. Nil fields are left as they are.
type RecordInput struct {
	Name      *string `json:"name"`
	Birth     *string `json:"birth"`
	BloodType *string `json:"bloodType"`
	Doctor    *string `json:"doctor"`
	Notes     *string `json:"notes"`
}

func (in RecordInput) apply(r *Record) error {
	if err := setLine(in.Name, &r.Name, MaxName); err != nil {
		return err
	}
	if err := setLine(in.Doctor, &r.Doctor, MaxField); err != nil {
		return err
	}
	if err := setNotes(in.Notes, &r.Notes); err != nil {
		return err
	}
	if err := setDate(in.Birth, &r.Birth, "invalid date of birth"); err != nil {
		return err
	}
	// A day ahead is left for the people east of the NAS's time zone.
	if in.Birth != nil && r.Birth > time.Now().AddDate(0, 0, 1).Format(time.DateOnly) {
		return invalid("the birth date is in the future")
	}
	if in.BloodType != nil {
		v := strings.ToUpper(strings.TrimSpace(*in.BloodType))
		if !slices.Contains(BloodTypes, v) {
			return invalid("invalid blood type")
		}
		r.BloodType = v
	}
	if r.Name == "" {
		return invalid("give the name of the person")
	}
	return nil
}

// EntryInput is an entry sent by the editor. Nil fields are left as they are.
type EntryInput struct {
	Kind       *string `json:"kind"`
	Title      *string `json:"title"`
	Date       *string `json:"date"`
	Time       *string `json:"time"`
	Due        *string `json:"due"`
	Who        *string `json:"who"`
	Place      *string `json:"place"`
	Dose       *string `json:"dose"`
	Lot        *string `json:"lot"`
	Severity   *string `json:"severity"`
	Notes      *string `json:"notes"`
	Paper      *string `json:"paper"`
	RemindDays *int    `json:"remindDays"`
	Done       *bool   `json:"done"`
}

func (in EntryInput) apply(e *Entry) error {
	if in.Kind != nil {
		if !slices.Contains(Kinds, *in.Kind) {
			return invalid("unknown kind of entry")
		}
		e.Kind = *in.Kind
	}
	for _, f := range []struct {
		p   *string
		dst *string
	}{{in.Title, &e.Title}, {in.Who, &e.Who}, {in.Place, &e.Place}, {in.Dose, &e.Dose}, {in.Lot, &e.Lot}} {
		if err := setLine(f.p, f.dst, MaxField); err != nil {
			return err
		}
	}
	if err := setNotes(in.Notes, &e.Notes); err != nil {
		return err
	}
	if err := setDate(in.Date, &e.Date, "invalid date"); err != nil {
		return err
	}
	if err := setDate(in.Due, &e.Due, "invalid date of the next one"); err != nil {
		return err
	}
	if in.Time != nil {
		v := strings.TrimSpace(*in.Time)
		if v != "" && !timeRe.MatchString(v) {
			return invalid("invalid time (HH:MM)")
		}
		e.Time = v
	}
	if in.Severity != nil {
		v := strings.TrimSpace(*in.Severity)
		if !slices.Contains(Severities, v) {
			return invalid("invalid severity")
		}
		e.Severity = v
	}
	if in.Paper != nil {
		v := strings.TrimSpace(*in.Paper)
		if !paperRe.MatchString(v) {
			return invalid("invalid document of My papers")
		}
		e.Paper = v
	}
	if in.RemindDays != nil {
		if *in.RemindDays < -1 || *in.RemindDays > MaxRemind {
			return invalid("invalid reminder (%d days at most)", MaxRemind)
		}
		e.RemindDays = *in.RemindDays
	}
	if in.Done != nil {
		e.Done = *in.Done
	}
	if !slices.Contains(Kinds, e.Kind) {
		return invalid("unknown kind of entry")
	}
	if e.Title == "" {
		return invalid("say what it is (the vaccine, the medicine, the allergy…)")
	}
	if e.Kind != KindAllergy {
		e.Severity = ""
	}
	if e.Kind != KindAppointment {
		e.Time = ""
	}
	if e.Kind == KindAppointment || e.Kind == KindAllergy {
		e.Due = ""
	}
	if e.Kind == KindAppointment && e.Date == "" {
		return invalid("give the day of the appointment")
	}
	return nil
}

// Create adds a record owned by w; account is the NAS account of the
// person ("" none), checked by the caller.
func (s *Store) Create(w Who, account string, in RecordInput) (Record, error) {
	if w.User == "" {
		return Record{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.m) >= MaxRecords {
		return Record{}, ErrTooMany
	}
	now := s.now()
	r := Record{ID: newID(), Owner: w.User, Account: strings.TrimSpace(account), Created: now, Updated: now, UpdatedBy: w.User, Rev: 1}
	if err := in.apply(&r); err != nil {
		return Record{}, err
	}
	if err := s.save(&r); err != nil {
		return Record{}, err
	}
	s.m[r.ID] = &r
	return r.clone(), nil
}

// get returns the record if w may read it (lock held). Another account's
// record answers ErrNotFound: its existence is not told.
func (s *Store) get(w Who, id string) (*Record, error) {
	r, ok := s.m[id]
	if !ok || !r.CanRead(w) {
		return nil, ErrNotFound
	}
	return r, nil
}

// Get returns a record w may read.
func (s *Store) Get(w Who, id string) (Record, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, err := s.get(w, id)
	if err != nil {
		return Record{}, err
	}
	return r.clone(), nil
}

// List returns the records w may read: their own first, then by name.
func (s *Store) List(w Who) []Record {
	s.mu.RLock()
	out := []Record{}
	for _, r := range s.m {
		if r.CanRead(w) {
			out = append(out, r.clone())
		}
	}
	s.mu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Account == w.User, out[j].Account == w.User
		if a != b {
			return a
		}
		if x, y := Fold(out[i].Name), Fold(out[j].Name); x != y {
			return x < y
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// change runs f on a copy of a record w manages and saves it.
func (s *Store) change(w Who, id string, ownerOnly bool, f func(*Record) error) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(w, id)
	if err != nil {
		return Record{}, err
	}
	if ownerOnly && !r.Owns(w) {
		return Record{}, ErrOwner
	}
	if !r.Manages(w) {
		return Record{}, ErrReadOnly
	}
	next := r.clone()
	if err := f(&next); err != nil {
		return Record{}, err
	}
	next.Updated, next.UpdatedBy = s.now(), w.User
	if err := s.save(&next); err != nil {
		return Record{}, err
	}
	*r = next
	return next.clone(), nil
}

// Update changes the record's own fields; baseRev is the revision the
// editor started from (0: no check).
func (s *Store) Update(w Who, id string, baseRev int, in RecordInput) (Record, error) {
	return s.change(w, id, false, func(r *Record) error {
		if baseRev != 0 && baseRev != r.Rev {
			return ErrConflict
		}
		if err := in.apply(r); err != nil {
			return err
		}
		r.Rev++
		return nil
	})
}

func dedupe(in []string, drop ...string) []string {
	out := []string{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v != "" && !slices.Contains(out, v) && !slices.Contains(drop, v) {
			out = append(out, v)
		}
	}
	return out
}

// SetAccess sets who else sees the record and the account of the person
// (owner only). Accounts and groups must have been checked by the caller.
func (s *Store) SetAccess(w Who, id string, a Access, account string) (Record, error) {
	return s.change(w, id, true, func(r *Record) error {
		a.Managers = dedupe(a.Managers, r.Owner)
		a.Readers = dedupe(a.Readers, append([]string{r.Owner}, a.Managers...)...)
		a.Groups = dedupe(a.Groups)
		if len(a.Managers)+len(a.Readers)+len(a.Groups) > MaxShare {
			return invalid("shared with too many accounts and groups (%d at most)", MaxShare)
		}
		r.Access = a
		r.Account = strings.TrimSpace(account)
		r.Rev++
		return nil
	})
}

// Transfer gives the record to another account (owner only), checked by
// the caller: a child grown up takes their own record. The former owner
// stays a manager when keep is set.
func (s *Store) Transfer(w Who, id, to string, keep bool) (Record, error) {
	to = strings.TrimSpace(to)
	return s.change(w, id, true, func(r *Record) error {
		if to == "" || to == r.Owner {
			return invalid("choose another account")
		}
		old := r.Owner
		r.Owner = to
		r.Access.Managers = slices.DeleteFunc(r.Access.Managers, func(u string) bool { return u == to })
		r.Access.Readers = slices.DeleteFunc(r.Access.Readers, func(u string) bool { return u == to })
		if keep && !slices.Contains(r.Access.Managers, old) {
			r.Access.Managers = append(r.Access.Managers, old)
		}
		r.Rev++
		return nil
	})
}

// Delete removes a record, its entries and files (owner only).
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
	delete(s.m, id)
	return os.RemoveAll(filepath.Join(s.dir, id))
}

// AddEntry adds an entry to a record w manages.
func (s *Store) AddEntry(w Who, id string, in EntryInput) (Entry, error) {
	var e Entry
	_, err := s.change(w, id, false, func(r *Record) error {
		if len(r.Entries) >= MaxEntries {
			return invalid("too many entries in this record (%d at most)", MaxEntries)
		}
		now := s.now()
		e = Entry{ID: newID(), Created: now, Updated: now, UpdatedBy: w.User, Rev: 1}
		if err := in.apply(&e); err != nil {
			return err
		}
		r.Entries = append(r.Entries, e)
		return nil
	})
	return e, err
}

// UpdateEntry changes an entry of a record w manages; baseRev is the
// revision of the entry the editor started from (0: no check).
func (s *Store) UpdateEntry(w Who, id, eid string, baseRev int, in EntryInput) (Entry, error) {
	var e Entry
	_, err := s.change(w, id, false, func(r *Record) error {
		i := r.entry(eid)
		if i < 0 {
			return ErrNotFound
		}
		e = r.Entries[i]
		if baseRev != 0 && baseRev != e.Rev {
			return ErrConflict
		}
		if err := in.apply(&e); err != nil {
			return err
		}
		e.Rev++
		e.Updated, e.UpdatedBy = s.now(), w.User
		r.Entries[i] = e
		return nil
	})
	return e, err
}

// RemoveEntry deletes an entry and its files from a record w manages.
func (s *Store) RemoveEntry(w Who, id, eid string) error {
	var gone []string
	_, err := s.change(w, id, false, func(r *Record) error {
		i := r.entry(eid)
		if i < 0 {
			return ErrNotFound
		}
		r.Entries = slices.Delete(r.Entries, i, i+1)
		r.Files = slices.DeleteFunc(r.Files, func(f File) bool {
			if f.Entry == eid {
				gone = append(gone, f.ID)
				return true
			}
			return false
		})
		return nil
	})
	if err == nil {
		for _, fid := range gone {
			_ = os.Remove(filepath.Join(s.filesDir(id), fid))
		}
	}
	return err
}

// ForgetUser handles a deleted account: the records it owned go to their
// first manager (a child's record stays with the other parent) or are
// deleted, and the account leaves the records shared with it.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, r := range s.m {
		changed := false
		if r.Owner == user {
			if len(r.Access.Managers) == 0 {
				delete(s.m, id)
				_ = os.RemoveAll(filepath.Join(s.dir, id))
				continue
			}
			r.Owner, r.Access.Managers = r.Access.Managers[0], r.Access.Managers[1:]
			changed = true
		}
		drop := func(l []string) []string {
			if slices.Contains(l, user) {
				changed = true
				return slices.DeleteFunc(l, func(u string) bool { return u == user })
			}
			return l
		}
		r.Access.Managers, r.Access.Readers = drop(r.Access.Managers), drop(r.Access.Readers)
		if r.Account == user {
			r.Account, changed = "", true
		}
		if changed {
			r.Rev++
			_ = s.save(r)
		}
	}
}

// Usage is the space used by the records an account owns, in bytes.
func (s *Store) Usage(user string) int64 {
	s.mu.RLock()
	var ids []string
	for id, r := range s.m {
		if r.Owner == user {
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

// AddFile stores a file read from rd (at most max bytes) on a record w
// manages, attached to an entry (eid, "" the record). quota is asked
// whether the owner has room for it.
func (s *Store) AddFile(w Who, id, eid, name, ctype string, rd io.Reader, max int64, quota func(owner string, add int64) error) (File, error) {
	s.mu.RLock()
	r, err := s.get(w, id)
	owner := ""
	if err == nil {
		owner = r.Owner
		switch {
		case !r.Manages(w):
			err = ErrReadOnly
		case eid != "" && r.entry(eid) < 0:
			err = ErrNotFound
		case len(r.Files) >= MaxFiles:
			err = invalid("too many files in this record (%d at most)", MaxFiles)
		}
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
	f := File{ID: newID(), Entry: eid, Name: CleanFileName(name), Type: ctype, Added: s.now(), By: w.User}
	p := filepath.Join(tmpDir, f.ID)
	fh, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return File{}, err
	}
	nw, err := io.Copy(fh, io.LimitReader(rd, max+1))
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
		err = quota(owner, nw)
	}
	if err != nil {
		_ = os.Remove(p)
		return File{}, err
	}
	f.Size = nw
	_, err = s.change(w, id, false, func(r *Record) error {
		if eid != "" && r.entry(eid) < 0 {
			return ErrNotFound
		}
		if err := os.MkdirAll(s.filesDir(id), 0o700); err != nil {
			return err
		}
		if err := os.Rename(p, filepath.Join(s.filesDir(id), f.ID)); err != nil {
			return err
		}
		r.Files = append(r.Files, f)
		return nil
	})
	if err != nil {
		_ = os.Remove(p)
		_ = os.Remove(filepath.Join(s.filesDir(id), f.ID))
		return File{}, err
	}
	return f, nil
}

// OpenFile opens a file of a record w may read.
func (s *Store) OpenFile(w Who, id, fid string) (*os.File, File, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, err := s.get(w, id)
	if err != nil {
		return nil, File{}, err
	}
	for _, f := range r.Files {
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

// RemoveFile deletes a file of a record w manages.
func (s *Store) RemoveFile(w Who, id, fid string) error {
	_, err := s.change(w, id, false, func(r *Record) error {
		before := len(r.Files)
		r.Files = slices.DeleteFunc(r.Files, func(f File) bool { return f.ID == fid })
		if len(r.Files) == before {
			return ErrNotFound
		}
		return nil
	})
	if err == nil && idRe.MatchString(fid) {
		_ = os.Remove(filepath.Join(s.filesDir(id), fid))
	}
	return err
}

// Due is an entry to remind of.
type Due struct {
	Record string
	Name   string
	// People to tell: the owner, the managers and the person.
	People []string
	Entry  Entry
	Days   int
}

// Due returns the entries whose reminder date is within their delay (and
// not past), not done, and not reminded for this date yet.
func (s *Store) Due(today time.Time) []Due {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Due{}
	for _, r := range s.m {
		for _, e := range r.Entries {
			day := e.ReminderDate()
			days, ok := DaysTo(day, today)
			if !ok || e.Done || e.Remind() == 0 || days < 0 || days > e.Remind() || e.Reminded == day {
				continue
			}
			people := append([]string{r.Owner}, r.Access.Managers...)
			if r.Account != "" && !slices.Contains(people, r.Account) {
				people = append(people, r.Account)
			}
			out = append(out, Due{Record: r.ID, Name: r.Name, People: people, Entry: e, Days: days})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Days != out[j].Days {
			return out[i].Days < out[j].Days
		}
		return out[i].Entry.ID < out[j].Entry.ID
	})
	return out
}

// MarkReminded notes that the reminder of an entry for a date was sent.
func (s *Store) MarkReminded(id, eid, day string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.m[id]
	if !ok {
		return
	}
	if i := r.entry(eid); i >= 0 && r.Entries[i].ReminderDate() == day {
		r.Entries[i].Reminded = day
		_ = s.save(r)
	}
}

// Count is the number of records on the NAS.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}

// All returns every record (configuration backup), sorted by id.
func (s *Store) All() []Record {
	s.mu.RLock()
	out := make([]Record, 0, len(s.m))
	for _, r := range s.m {
		out = append(out, r.clone())
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Has reports whether a record exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.m[id]
	return ok
}

// Import adds a record from a configuration backup (without its files,
// which stay in the data backups); an existing record is left as it is.
func (s *Store) Import(r Record) error {
	if !idRe.MatchString(r.ID) || r.Owner == "" {
		return invalid("invalid health record")
	}
	c := r.clone()
	c.Files = nil
	if err := (RecordInput{}).apply(&c); err != nil {
		return err
	}
	if len(c.Entries) > MaxEntries {
		return invalid("too many entries in this record (%d at most)", MaxEntries)
	}
	for i := range c.Entries {
		e := &c.Entries[i]
		if !idRe.MatchString(e.ID) {
			return invalid("invalid health record")
		}
		if err := (EntryInput{}).apply(e); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[c.ID]; ok {
		return nil
	}
	if len(s.m) >= MaxRecords {
		return ErrTooMany
	}
	if err := s.save(&c); err != nil {
		return err
	}
	s.m[c.ID] = &c
	return nil
}
