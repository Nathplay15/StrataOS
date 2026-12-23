// Package school keeps the school life of the children of the family: one
// profile per child (name, class, school), the weekly timetable, the
// homework with its due date and a "done" tick, and the school events and
// trips (with the things to bring and a permission slip to sign), which
// the API also writes into the Agenda app.
//
// A profile is owned by the account that created it (a parent), private or
// shared with chosen accounts and groups (read only or with editing). The
// child's own NAS account, when the parent links one, sees the profile in
// a simple view and may tick its homework, nothing else.
//
// Every profile lives in its own folder, readable by root only:
//
//	<dir>/<id>/child.json
package school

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
)

// Limits.
const (
	MaxName      = 60 // characters: child, class, school, subject…
	MaxText      = 1000
	MaxNotes     = 2000
	MaxShare     = 100
	MaxSlots     = 120
	MaxHomework  = 1000
	MaxEvents    = 500
	MaxChildren  = 2000 // on the NAS
	MaxPerOwner  = 20
	KeepDoneDays = 180 // done homework older than this (by due date) goes
)

// Kinds of school events (an unknown kind is "event").
var Kinds = []string{"event", "trip", "meeting", "exam", "holiday"}

var (
	ErrNotFound = errors.New("child not found")
	ErrItem     = errors.New("item not found")
	ErrReadOnly = errors.New("this child is shared with you read only")
	ErrOwner    = errors.New("only the person who added the child can do this")
	ErrConflict = errors.New("the profile was changed meanwhile")
	ErrTooMany  = errors.New("too many items")
)

// Share says who sees the child, besides its owner.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	// Edit: they can change the timetable, homework and events.
	Edit bool `json:"edit,omitempty"`
}

// Slot is one lesson of the weekly timetable.
type Slot struct {
	ID string `json:"id"`
	// Day: 1 Monday … 7 Sunday.
	Day     int    `json:"day"`
	Start   string `json:"start"` // HH:MM
	End     string `json:"end"`
	Subject string `json:"subject"`
	Room    string `json:"room,omitempty"`
	Teacher string `json:"teacher,omitempty"`
}

// Homework is one piece of homework.
type Homework struct {
	ID      string `json:"id"`
	Subject string `json:"subject,omitempty"`
	Text    string `json:"text"`
	Due     string `json:"due"` // YYYY-MM-DD
	Done    bool   `json:"done,omitempty"`
	// DoneAt / DoneBy: who ticked it, when.
	DoneAt    time.Time `json:"doneAt,omitzero"`
	DoneBy    string    `json:"doneBy,omitempty"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"createdBy"`
}

// Event is a school event or trip.
type Event struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Day   string `json:"day"`             // YYYY-MM-DD
	Until string `json:"until,omitempty"` // last day ("" the same day)
	Start string `json:"start,omitempty"` // HH:MM ("" all day)
	End   string `json:"end,omitempty"`   // HH:MM
	Place string `json:"place,omitempty"` // where
	Notes string `json:"notes,omitempty"` // details
	Bring string `json:"bring,omitempty"` // what to bring
	Slip  bool   `json:"slip,omitempty"`  // a permission slip to sign
	// Signed: the slip was signed and given back.
	Signed bool `json:"signed,omitempty"`
	// Remind: a reminder the evening before (through the Agenda).
	Remind    bool      `json:"remind,omitempty"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
}

// Child is one child's profile with all its school data.
type Child struct {
	ID     string `json:"id"`
	Owner  string `json:"owner"`
	Name   string `json:"name"`
	Grade  string `json:"grade,omitempty"`  // class
	School string `json:"school,omitempty"` // name of the school
	Color  string `json:"color,omitempty"`  // #rrggbb
	// Account: the child's own NAS account ("" none): it sees the profile
	// and ticks its homework.
	Account string `json:"account,omitempty"`
	Share   Share  `json:"share"`
	// NoAgenda: the events stay out of the Agenda app.
	NoAgenda bool `json:"noAgenda,omitempty"`
	// Calendar: the Agenda calendar the events go to ("" not made yet).
	Calendar  string     `json:"calendar,omitempty"`
	Slots     []Slot     `json:"slots"`
	Homework  []Homework `json:"homework"`
	Events    []Event    `json:"events"`
	Created   time.Time  `json:"created"`
	Updated   time.Time  `json:"updated"`
	UpdatedBy string     `json:"updatedBy"`
	// Rev grows at every change: the profile form saving an older one
	// gets ErrConflict.
	Rev int `json:"rev"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns reports whether w owns c.
func (c *Child) Owns(w Who) bool { return w.User != "" && c.Owner == w.User }

// IsChild reports whether w is the child's own account.
func (c *Child) IsChild(w Who) bool { return w.User != "" && c.Account == w.User }

func (c *Child) inShare(w Who) bool {
	if slices.Contains(c.Share.Users, w.User) {
		return true
	}
	for _, g := range c.Share.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// CanRead reports whether w may see c.
func (c *Child) CanRead(w Who) bool {
	return w.User != "" && (c.Owns(w) || c.IsChild(w) || c.inShare(w))
}

// CanEdit reports whether w may change c's school data.
func (c *Child) CanEdit(w Who) bool {
	return c.Owns(w) || (c.Share.Edit && w.User != "" && c.inShare(w))
}

// CanTick reports whether w may tick c's homework.
func (c *Child) CanTick(w Who) bool { return c.CanEdit(w) || c.IsChild(w) }

// Shared reports whether c is shared with anyone (its account included).
func (c *Child) Shared() bool { return len(c.Share.Users)+len(c.Share.Groups) > 0 || c.Account != "" }

// Readers are the accounts named on the profile (owner, child, shared
// accounts) and the groups it is shared with: who sees its Agenda calendar.
func (c *Child) Readers() (users, groups []string) {
	users = append(users, c.Share.Users...)
	if c.Account != "" && !slices.Contains(users, c.Account) && c.Account != c.Owner {
		users = append(users, c.Account)
	}
	return users, slices.Clone(c.Share.Groups)
}

func (c *Child) clone() Child {
	x := *c
	x.Share.Users = slices.Clone(c.Share.Users)
	x.Share.Groups = slices.Clone(c.Share.Groups)
	x.Slots = slices.Clone(c.Slots)
	x.Homework = slices.Clone(c.Homework)
	x.Events = slices.Clone(c.Events)
	if x.Slots == nil {
		x.Slots = []Slot{}
	}
	if x.Homework == nil {
		x.Homework = []Homework{}
	}
	if x.Events == nil {
		x.Events = []Event{}
	}
	return x
}

/* ---------- Dates ---------- */

// ParseDay reads a YYYY-MM-DD date.
func ParseDay(s string) (time.Time, bool) {
	t, err := time.ParseInLocation(time.DateOnly, s, time.UTC)
	return t, err == nil && t.Year() >= 1900 && t.Year() <= 2200
}

// Day is the date of t as YYYY-MM-DD (local time).
func Day(t time.Time) string { return t.In(time.Local).Format(time.DateOnly) }

// AddDays is the date n days after d.
func AddDays(d string, n int) string {
	t, ok := ParseDay(d)
	if !ok {
		return d
	}
	return t.AddDate(0, 0, n).Format(time.DateOnly)
}

var clockRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// ValidClock reports whether s is a time of day HH:MM.
func ValidClock(s string) bool { return clockRe.MatchString(s) }

/* ---------- Text ---------- */

// ValidationError is an invalid input (said to the user as is).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// cleanLine keeps one line of text without control characters.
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

// cleanText keeps a text of several lines without control characters.
func cleanText(s string) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\r\n", "\n"), "")
	s = strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

func tooLong(s string, n int) bool { return utf8.RuneCountInString(s) > n }

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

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

/* ---------- Store ---------- */

// Store holds the children's profiles of the NAS.
type Store struct {
	dir string
	mu  sync.RWMutex
	m   map[string]*Child
	now func() time.Time
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)
var itemRe = regexp.MustCompile(`^[a-z0-9]{12}$`)

func newID(n int) string {
	b := make([]byte, n/2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ValidID reports whether id looks like a child ID.
func ValidID(id string) bool { return idRe.MatchString(id) }

// Open loads the profiles kept in dir (created if missing).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, m: map[string]*Child{}, now: time.Now}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.IsDir() || !idRe.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "child.json"))
		if err != nil {
			continue
		}
		var c Child
		if json.Unmarshal(b, &c) != nil || c.ID != e.Name() || c.Owner == "" {
			continue
		}
		s.m[c.ID] = &c
	}
	return s, nil
}

func (s *Store) save(c *Child) error {
	d := filepath.Join(s.dir, c.ID)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp := filepath.Join(d, "child.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(d, "child.json"))
}

func (s *Store) get(w Who, id string) (*Child, error) {
	c := s.m[id]
	if c == nil || !c.CanRead(w) {
		return nil, ErrNotFound
	}
	return c, nil
}

// Get returns a profile w may see.
func (s *Store) Get(w Who, id string) (Child, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, err := s.get(w, id)
	if err != nil {
		return Child{}, err
	}
	return c.clone(), nil
}

// List returns the profiles w may see, by name.
func (s *Store) List(w Who) []Child {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Child{}
	for _, c := range s.m {
		if c.CanRead(w) {
			out = append(out, c.clone())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name); a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ChildInput is the profile form.
type ChildInput struct {
	Name     string `json:"name"`
	Grade    string `json:"grade"`
	School   string `json:"school"`
	Color    string `json:"color"`
	Account  string `json:"account"`
	NoAgenda bool   `json:"noAgenda"`
}

func (in ChildInput) apply(c *Child, owner bool) error {
	name, grade, sch := cleanLine(in.Name), cleanLine(in.Grade), cleanLine(in.School)
	switch {
	case name == "":
		return invalid("give the child's first name")
	case tooLong(name, MaxName), tooLong(grade, MaxName), tooLong(sch, MaxName):
		return invalid("too long (%d characters at most)", MaxName)
	case in.Color != "" && !colorRe.MatchString(in.Color):
		return invalid("invalid color")
	}
	c.Name, c.Grade, c.School, c.Color, c.NoAgenda = name, grade, sch, in.Color, in.NoAgenda
	// Linking an account gives it access: the owner's choice only.
	if owner {
		acc := strings.TrimSpace(in.Account)
		if acc == c.Owner {
			acc = ""
		}
		c.Account = acc
	}
	return nil
}

// Create adds a child owned by w.
func (s *Store) Create(w Who, in ChildInput) (Child, error) {
	now := s.now()
	c := &Child{ID: newID(16), Owner: w.User, Created: now, Updated: now, UpdatedBy: w.User, Rev: 1}
	if err := in.apply(c, true); err != nil {
		return Child{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, x := range s.m {
		if x.Owner == w.User {
			n++
		}
	}
	if len(s.m) >= MaxChildren || n >= MaxPerOwner {
		return Child{}, ErrTooMany
	}
	if err := s.save(c); err != nil {
		return Child{}, err
	}
	s.m[c.ID] = c
	return c.clone(), nil
}

// change applies f to a copy of a profile w may change and saves it.
// need: "edit", "tick" or "owner". baseRev: 0 no check.
func (s *Store) change(w Who, id string, baseRev int, need string, f func(c *Child) error) (Child, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(w, id)
	if err != nil {
		return Child{}, err
	}
	switch need {
	case "owner":
		if !c.Owns(w) {
			return Child{}, ErrOwner
		}
	case "tick":
		if !c.CanTick(w) {
			return Child{}, ErrReadOnly
		}
	default:
		if !c.CanEdit(w) {
			return Child{}, ErrReadOnly
		}
	}
	if baseRev > 0 && baseRev != c.Rev {
		return c.clone(), ErrConflict
	}
	next := c.clone()
	if err := f(&next); err != nil {
		return Child{}, err
	}
	next.prune(Day(s.now()))
	next.Rev, next.Updated, next.UpdatedBy = c.Rev+1, s.now(), w.User
	if err := s.save(&next); err != nil {
		return Child{}, err
	}
	*c = next
	return c.clone(), nil
}

// prune drops the done homework long past.
func (c *Child) prune(today string) {
	limit := AddDays(today, -KeepDoneDays)
	c.Homework = slices.DeleteFunc(c.Homework, func(h Homework) bool { return h.Done && h.Due < limit })
}

// Update saves the profile form (the linked account: its owner only).
func (s *Store) Update(w Who, id string, baseRev int, in ChildInput) (Child, error) {
	return s.change(w, id, baseRev, "edit", func(c *Child) error { return in.apply(c, c.Owns(w)) })
}

// Delete removes a profile (its owner only) and returns it.
func (s *Store) Delete(w Who, id string) (Child, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(w, id)
	if err != nil {
		return Child{}, err
	}
	if !c.Owns(w) {
		return Child{}, ErrOwner
	}
	if err := os.RemoveAll(filepath.Join(s.dir, id)); err != nil {
		return Child{}, err
	}
	delete(s.m, id)
	return c.clone(), nil
}

// SetShare sets who sees the profile (its owner only).
func (s *Store) SetShare(w Who, id string, sh Share) (Child, error) {
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Child{}, invalid("shared with too many accounts")
	}
	sh.Users = slices.DeleteFunc(dedupe(sh.Users), func(u string) bool { return u == w.User })
	sh.Groups = dedupe(sh.Groups)
	if len(sh.Users)+len(sh.Groups) == 0 {
		sh.Edit = false
	}
	return s.change(w, id, 0, "owner", func(c *Child) error {
		c.Share = sh
		return nil
	})
}

// SetCalendar records the Agenda calendar of a profile (no access check:
// the API calls it after a change it allowed).
func (s *Store) SetCalendar(id, cal string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.m[id]; c != nil && c.Calendar != cal {
		c.Calendar = cal
		_ = s.save(c)
	}
}

/* ---------- Timetable ---------- */

func (sl *Slot) check() error {
	sl.Subject, sl.Room, sl.Teacher = cleanLine(sl.Subject), cleanLine(sl.Room), cleanLine(sl.Teacher)
	switch {
	case sl.Day < 1 || sl.Day > 7:
		return invalid("invalid day")
	case !ValidClock(sl.Start) || !ValidClock(sl.End):
		return invalid("invalid time")
	case sl.End <= sl.Start:
		return invalid("a lesson ends after it starts")
	case sl.Subject == "":
		return invalid("give the subject of each lesson")
	case tooLong(sl.Subject, MaxName), tooLong(sl.Room, MaxName), tooLong(sl.Teacher, MaxName):
		return invalid("too long (%d characters at most)", MaxName)
	}
	return nil
}

// SortSlots orders lessons by day and time.
func SortSlots(sl []Slot) {
	sort.SliceStable(sl, func(i, j int) bool {
		if sl[i].Day != sl[j].Day {
			return sl[i].Day < sl[j].Day
		}
		if sl[i].Start != sl[j].Start {
			return sl[i].Start < sl[j].Start
		}
		return sl[i].Subject < sl[j].Subject
	})
}

// SetTimetable replaces the weekly timetable.
func (s *Store) SetTimetable(w Who, id string, slots []Slot) (Child, error) {
	if len(slots) > MaxSlots {
		return Child{}, invalid("too many lessons (%d at most)", MaxSlots)
	}
	out := make([]Slot, 0, len(slots))
	for _, sl := range slots {
		if err := sl.check(); err != nil {
			return Child{}, err
		}
		if !itemRe.MatchString(sl.ID) {
			sl.ID = newID(12)
		}
		if slices.ContainsFunc(out, func(x Slot) bool { return x.ID == sl.ID }) {
			sl.ID = newID(12)
		}
		out = append(out, sl)
	}
	SortSlots(out)
	return s.change(w, id, 0, "edit", func(c *Child) error {
		c.Slots = out
		return nil
	})
}

/* ---------- Homework ---------- */

// HomeworkInput is the homework form.
type HomeworkInput struct {
	Subject string `json:"subject"`
	Text    string `json:"text"`
	Due     string `json:"due"`
}

func (in HomeworkInput) apply(h *Homework) error {
	sub, text := cleanLine(in.Subject), cleanText(in.Text)
	switch {
	case text == "":
		return invalid("say what the homework is")
	case tooLong(text, MaxText):
		return invalid("the homework is too long (%d characters at most)", MaxText)
	case tooLong(sub, MaxName):
		return invalid("too long (%d characters at most)", MaxName)
	}
	if _, ok := ParseDay(in.Due); !ok {
		return invalid("invalid date: %s", in.Due)
	}
	h.Subject, h.Text, h.Due = sub, text, in.Due
	return nil
}

// SortHomework orders homework: not done first, by due date.
func SortHomework(hs []Homework) {
	sort.SliceStable(hs, func(i, j int) bool {
		a, b := &hs[i], &hs[j]
		if a.Done != b.Done {
			return !a.Done
		}
		if a.Due != b.Due {
			if a.Done {
				return a.Due > b.Due
			}
			return a.Due < b.Due
		}
		return a.Created.Before(b.Created)
	})
}

// AddHomework adds homework.
func (s *Store) AddHomework(w Who, id string, in HomeworkInput) (Child, Homework, error) {
	h := Homework{ID: newID(12), Created: s.now(), CreatedBy: w.User}
	if err := in.apply(&h); err != nil {
		return Child{}, Homework{}, err
	}
	c, err := s.change(w, id, 0, "edit", func(c *Child) error {
		if len(c.Homework) >= MaxHomework {
			return ErrTooMany
		}
		c.Homework = append(c.Homework, h)
		SortHomework(c.Homework)
		return nil
	})
	return c, h, err
}

func (c *Child) homework(hid string) int {
	return slices.IndexFunc(c.Homework, func(h Homework) bool { return h.ID == hid })
}

// UpdateHomework changes homework.
func (s *Store) UpdateHomework(w Who, id, hid string, in HomeworkInput) (Child, error) {
	return s.change(w, id, 0, "edit", func(c *Child) error {
		i := c.homework(hid)
		if i < 0 {
			return ErrItem
		}
		if err := in.apply(&c.Homework[i]); err != nil {
			return err
		}
		SortHomework(c.Homework)
		return nil
	})
}

// Tick marks homework done or not (the child's account may too).
func (s *Store) Tick(w Who, id, hid string, done bool) (Child, error) {
	now := s.now()
	return s.change(w, id, 0, "tick", func(c *Child) error {
		i := c.homework(hid)
		if i < 0 {
			return ErrItem
		}
		h := &c.Homework[i]
		h.Done = done
		if done {
			h.DoneAt, h.DoneBy = now, w.User
		} else {
			h.DoneAt, h.DoneBy = time.Time{}, ""
		}
		SortHomework(c.Homework)
		return nil
	})
}

// DeleteHomework removes homework.
func (s *Store) DeleteHomework(w Who, id, hid string) (Child, error) {
	return s.change(w, id, 0, "edit", func(c *Child) error {
		i := c.homework(hid)
		if i < 0 {
			return ErrItem
		}
		c.Homework = slices.Delete(c.Homework, i, i+1)
		return nil
	})
}

/* ---------- Events ---------- */

// EventInput is the event form.
type EventInput struct {
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Day    string `json:"day"`
	Until  string `json:"until"`
	Start  string `json:"start"`
	End    string `json:"end"`
	Place  string `json:"place"`
	Notes  string `json:"notes"`
	Bring  string `json:"bring"`
	Slip   bool   `json:"slip"`
	Signed bool   `json:"signed"`
	Remind bool   `json:"remind"`
}

func (in EventInput) apply(e *Event) error {
	title, place, notes, bring := cleanLine(in.Title), cleanLine(in.Place), cleanText(in.Notes), cleanText(in.Bring)
	switch {
	case title == "":
		return invalid("give the event a title")
	case tooLong(title, 120), tooLong(place, 120):
		return invalid("too long (%d characters at most)", 120)
	case tooLong(notes, MaxNotes), tooLong(bring, MaxText):
		return invalid("the notes are too long (%d characters at most)", MaxNotes)
	}
	if _, ok := ParseDay(in.Day); !ok {
		return invalid("invalid date: %s", in.Day)
	}
	until := in.Until
	if until == in.Day {
		until = ""
	}
	if until != "" {
		if _, ok := ParseDay(until); !ok {
			return invalid("invalid date: %s", until)
		}
		if until < in.Day {
			return invalid("the end is before the start")
		}
		if AddDays(in.Day, 62) < until {
			return invalid("an event lasts two months at most")
		}
	}
	start, end := in.Start, in.End
	if start == "" {
		end = ""
	} else {
		if !ValidClock(start) || (end != "" && !ValidClock(end)) {
			return invalid("invalid time")
		}
		if end != "" && until == "" && end <= start {
			return invalid("the end is before the start")
		}
	}
	kind := in.Kind
	if !slices.Contains(Kinds, kind) {
		kind = "event"
	}
	e.Kind, e.Title, e.Day, e.Until, e.Start, e.End, e.Place, e.Notes, e.Bring = kind, title, in.Day, until, start, end, place, notes, bring
	e.Slip, e.Signed, e.Remind = in.Slip, in.Slip && in.Signed, in.Remind
	return nil
}

// LastDay is the last day of the event.
func (e *Event) LastDay() string {
	if e.Until != "" {
		return e.Until
	}
	return e.Day
}

// SortEvents orders events by date.
func SortEvents(es []Event) {
	sort.SliceStable(es, func(i, j int) bool {
		a, b := &es[i], &es[j]
		if a.Day != b.Day {
			return a.Day < b.Day
		}
		if a.Start != b.Start {
			return a.Start < b.Start
		}
		return a.ID < b.ID
	})
}

// AddEvent adds an event.
func (s *Store) AddEvent(w Who, id string, in EventInput) (Child, Event, error) {
	now := s.now()
	e := Event{ID: newID(12), Created: now, Updated: now, UpdatedBy: w.User}
	if err := in.apply(&e); err != nil {
		return Child{}, Event{}, err
	}
	c, err := s.change(w, id, 0, "edit", func(c *Child) error {
		if len(c.Events) >= MaxEvents {
			return ErrTooMany
		}
		c.Events = append(c.Events, e)
		SortEvents(c.Events)
		return nil
	})
	return c, e, err
}

func (c *Child) event(eid string) int {
	return slices.IndexFunc(c.Events, func(e Event) bool { return e.ID == eid })
}

// UpdateEvent changes an event.
func (s *Store) UpdateEvent(w Who, id, eid string, in EventInput) (Child, error) {
	now := s.now()
	return s.change(w, id, 0, "edit", func(c *Child) error {
		i := c.event(eid)
		if i < 0 {
			return ErrItem
		}
		if err := in.apply(&c.Events[i]); err != nil {
			return err
		}
		c.Events[i].Updated, c.Events[i].UpdatedBy = now, w.User
		SortEvents(c.Events)
		return nil
	})
}

// DeleteEvent removes an event.
func (s *Store) DeleteEvent(w Who, id, eid string) (Child, error) {
	return s.change(w, id, 0, "edit", func(c *Child) error {
		i := c.event(eid)
		if i < 0 {
			return ErrItem
		}
		c.Events = slices.Delete(c.Events, i, i+1)
		return nil
	})
}

/* ---------- Accounts, backup ---------- */

// ForgetUser deletes the profiles of a deleted account (returned, for
// their calendars) and takes it out of the others.
func (s *Store) ForgetUser(user string) []Child {
	s.mu.Lock()
	defer s.mu.Unlock()
	var gone []Child
	for id, c := range s.m {
		if c.Owner == user {
			gone = append(gone, c.clone())
			delete(s.m, id)
			_ = os.RemoveAll(filepath.Join(s.dir, id))
			continue
		}
		changed := false
		if slices.Contains(c.Share.Users, user) {
			c.Share.Users = slices.DeleteFunc(c.Share.Users, func(u string) bool { return u == user })
			if len(c.Share.Users)+len(c.Share.Groups) == 0 {
				c.Share.Edit = false
			}
			changed = true
		}
		if c.Account == user {
			c.Account, changed = "", true
		}
		if changed {
			_ = s.save(c)
		}
	}
	return gone
}

// Count is the number of profiles on the NAS.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}

// All returns every profile, oldest first (configuration backup).
func (s *Store) All() []Child {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Child, 0, len(s.m))
	for _, c := range s.m {
		out = append(out, c.clone())
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.Before(out[j].Created)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Has reports whether a profile with this ID exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.m[id] != nil
}

// Import adds a profile from a backup, checked like a form (an existing
// ID is left alone; its Agenda calendar is made again).
func (s *Store) Import(in Child) error {
	if !idRe.MatchString(in.ID) || in.Owner == "" {
		return invalid("invalid child")
	}
	c := Child{ID: in.ID, Owner: in.Owner, Created: in.Created, Updated: in.Updated, UpdatedBy: in.UpdatedBy, Rev: max(in.Rev, 1)}
	if err := (ChildInput{Name: in.Name, Grade: in.Grade, School: in.School, Color: in.Color, Account: in.Account, NoAgenda: in.NoAgenda}).apply(&c, true); err != nil {
		return err
	}
	if len(in.Share.Users)+len(in.Share.Groups) > MaxShare || len(in.Slots) > MaxSlots || len(in.Homework) > MaxHomework || len(in.Events) > MaxEvents {
		return invalid("too many items")
	}
	c.Share = Share{Users: dedupe(in.Share.Users), Groups: dedupe(in.Share.Groups), Edit: in.Share.Edit}
	for _, sl := range in.Slots {
		if err := sl.check(); err != nil {
			return err
		}
		if !itemRe.MatchString(sl.ID) {
			sl.ID = newID(12)
		}
		c.Slots = append(c.Slots, sl)
	}
	for _, h := range in.Homework {
		x := Homework{ID: h.ID, Done: h.Done, DoneAt: h.DoneAt, DoneBy: cleanLine(h.DoneBy), Created: h.Created, CreatedBy: cleanLine(h.CreatedBy)}
		if err := (HomeworkInput{Subject: h.Subject, Text: h.Text, Due: h.Due}).apply(&x); err != nil {
			return err
		}
		if !itemRe.MatchString(x.ID) {
			x.ID = newID(12)
		}
		c.Homework = append(c.Homework, x)
	}
	for _, e := range in.Events {
		x := Event{ID: e.ID, Created: e.Created, Updated: e.Updated, UpdatedBy: cleanLine(e.UpdatedBy)}
		if err := (EventInput{Kind: e.Kind, Title: e.Title, Day: e.Day, Until: e.Until, Start: e.Start, End: e.End, Place: e.Place, Notes: e.Notes, Bring: e.Bring, Slip: e.Slip, Signed: e.Signed, Remind: e.Remind}).apply(&x); err != nil {
			return err
		}
		if !itemRe.MatchString(x.ID) {
			x.ID = newID(12)
		}
		c.Events = append(c.Events, x)
	}
	SortSlots(c.Slots)
	SortHomework(c.Homework)
	SortEvents(c.Events)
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
	if len(s.m) >= MaxChildren {
		return ErrTooMany
	}
	if err := s.save(&c); err != nil {
		return err
	}
	s.m[c.ID] = &c
	return nil
}
