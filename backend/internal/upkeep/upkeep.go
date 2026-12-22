// Package upkeep keeps the maintenance logbook of the house and the cars
// (the Upkeep app): assets (a car, the boiler, the washing machine…) owned
// by an account, private or shared with people or groups (read only or
// with editing), each with its history of maintenance (date, cost, mileage,
// who did it, invoices), its recurring tasks (MOT every 2 years, service
// every year or 15,000 km, chimney sweeping…) and, for vehicles, its
// mileage readings.
//
// Every asset lives in its own folder under the data folder:
//
//	<dir>/<id>/asset.json   the asset, its history, tasks and readings
//	<dir>/<id>/files/<fid>  its invoices and photos
//
// The folders are readable by root only: assets are reached through the
// API, which checks who may read or change each one.
package upkeep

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
)

// Limits.
const (
	MaxName     = 120 // characters of a name, title, model, provider
	MaxPlate    = 20
	MaxNotes    = 4000 // characters of free notes
	MaxEvents   = 2000 // history entries per asset
	MaxTasks    = 50   // recurring tasks per asset
	MaxReadings = 1000 // mileage readings per asset
	MaxFiles    = 500  // invoices and photos per asset
	MaxFileName = 120
	MaxShare    = 100 // accounts and groups an asset is shared with
	MaxAssets   = 5000
	MaxCost     = 100_000_000_00 // cents (100 million)
	MaxKm       = 5_000_000
	MaxMonths   = 240
	MaxEveryKm  = 1_000_000
	MaxRemind   = 365 // days
	// DefaultRemindDays: how long before a task is due its owner is told.
	DefaultRemindDays = 30
	// DefaultRemindKm: how many kilometres before a task due by mileage.
	DefaultRemindKm = 1000
)

// Kinds of assets (the page shows an icon and suggests tasks for each).
var Kinds = []string{"car", "motorbike", "home", "boiler", "heating", "chimney", "appliance", "garden", "pool", "other"}

// Vehicle reports whether assets of this kind have a mileage.
func Vehicle(kind string) bool { return kind == "car" || kind == "motorbike" }

var (
	ErrNotFound = errors.New("item not found")
	ErrReadOnly = errors.New("this item is shared with you read only")
	ErrOwner    = errors.New("only the owner of the item can do this")
	ErrQuota    = errors.New("no more space for the logbook on this account")
	ErrTooMany  = errors.New("too many items")
)

// ValidationError is an invalid input (said to the user as is).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// Share says who the asset is shared with, besides its owner.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	// Edit: they can add to the history, tasks and readings (otherwise
	// they only read them).
	Edit bool `json:"edit,omitempty"`
}

// Event is one maintenance done: a service, a repair, a check.
type Event struct {
	ID    string `json:"id"`
	Date  string `json:"date"` // YYYY-MM-DD
	Title string `json:"title"`
	// Task: the recurring task this event did (its next date counts from it).
	Task     string    `json:"task,omitempty"`
	Cost     int64     `json:"cost,omitempty"` // cents
	Km       int       `json:"km,omitempty"`
	Provider string    `json:"provider,omitempty"` // garage, plumber…
	Notes    string    `json:"notes,omitempty"`
	By       string    `json:"by"`
	Added    time.Time `json:"added"`
}

// Task is a recurring maintenance: every Months months and/or every Km
// kilometres, whichever comes first. Without either it is a one-off task
// due on DueDate.
type Task struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Months int    `json:"months,omitempty"`
	Km     int    `json:"km,omitempty"`
	// LastDate, LastKm: when it was last done before the logbook (the
	// events of the task, when later, count instead).
	LastDate string `json:"lastDate,omitempty"`
	LastKm   int    `json:"lastKm,omitempty"`
	// DueDate: a fixed next date (the first MOT of a new car, a one-off
	// task); an event of the task done on or after the day before it
	// replaces it.
	DueDate    string `json:"dueDate,omitempty"`
	RemindDays int    `json:"remindDays,omitempty"` // 0: DefaultRemindDays
	Notes      string `json:"notes,omitempty"`
	// Reminded: the due key the owner was last told about.
	Reminded string `json:"reminded,omitempty"`
}

// Reading is a mileage read on the dashboard.
type Reading struct {
	Date string `json:"date"`
	Km   int    `json:"km"`
}

// Attachment is an invoice or a photo of an asset, of one of its events
// or of the asset itself.
type Attachment struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Type  string    `json:"type"`
	Size  int64     `json:"size"`
	Event string    `json:"event,omitempty"`
	Added time.Time `json:"added"`
	By    string    `json:"by"`
}

// Asset is a car, a boiler, an appliance… as stored.
type Asset struct {
	ID        string       `json:"id"`
	Owner     string       `json:"owner"`
	Kind      string       `json:"kind"`
	Name      string       `json:"name"`
	Model     string       `json:"model,omitempty"`
	Year      int          `json:"year,omitempty"`
	Plate     string       `json:"plate,omitempty"`
	Since     string       `json:"since,omitempty"` // bought or installed on
	Notes     string       `json:"notes,omitempty"`
	Share     Share        `json:"share"`
	Events    []Event      `json:"events,omitempty"`
	Tasks     []Task       `json:"tasks,omitempty"`
	Readings  []Reading    `json:"readings,omitempty"`
	Files     []Attachment `json:"files,omitempty"`
	Created   time.Time    `json:"created"`
	Updated   time.Time    `json:"updated"`
	UpdatedBy string       `json:"updatedBy"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns reports whether w owns a.
func (a *Asset) Owns(w Who) bool { return a.Owner == w.User }

// CanRead reports whether w may read a.
func (a *Asset) CanRead(w Who) bool {
	if w.User == "" {
		return false
	}
	if a.Owner == w.User || slices.Contains(a.Share.Users, w.User) {
		return true
	}
	for _, g := range a.Share.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// CanEdit reports whether w may add to the history, tasks and readings of a.
func (a *Asset) CanEdit(w Who) bool { return a.Owns(w) || (a.Share.Edit && a.CanRead(w)) }

// Shared reports whether the asset is shared with anyone.
func (a *Asset) Shared() bool { return len(a.Share.Users)+len(a.Share.Groups) > 0 }

// Clone is a deep copy of a.
func (a *Asset) Clone() Asset {
	c := *a
	c.Share.Users = slices.Clone(a.Share.Users)
	c.Share.Groups = slices.Clone(a.Share.Groups)
	c.Events = slices.Clone(a.Events)
	c.Tasks = slices.Clone(a.Tasks)
	c.Readings = slices.Clone(a.Readings)
	c.Files = slices.Clone(a.Files)
	return c
}

// Store holds the assets of the NAS.
type Store struct {
	dir string
	mu  sync.RWMutex
	m   map[string]*Asset
	now func() time.Time
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open loads the assets kept in dir (created if missing).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, m: map[string]*Asset{}, now: time.Now}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.IsDir() || !idRe.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "asset.json"))
		if err != nil {
			continue
		}
		var a Asset
		if json.Unmarshal(b, &a) != nil || a.ID != e.Name() || a.Owner == "" {
			continue
		}
		s.m[a.ID] = &a
	}
	return s, nil
}

// Dir is the folder of the logbook.
func (s *Store) Dir() string { return s.dir }

func (s *Store) save(a *Asset) error {
	d := filepath.Join(s.dir, a.ID)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	p := filepath.Join(d, "asset.json")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

/* ---------- Cleaning the input ---------- */

func cleanLine(s string, max int, what string) (string, error) {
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
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		return "", invalid("the %s is too long (%d characters at most)", what, max)
	}
	return s, nil
}

func cleanText(s string) (string, error) {
	s = strings.ToValidUTF8(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > MaxNotes {
		return "", invalid("the notes are too long (%d characters at most)", MaxNotes)
	}
	return s, nil
}

// ParseDate reads a YYYY-MM-DD date (from 1950 to 2100).
func ParseDate(s string) (time.Time, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil || t.Year() < 1950 || t.Year() > 2100 {
		return time.Time{}, invalid("invalid date: %s", s)
	}
	return t, nil
}

func cleanDate(s string, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		if required {
			return "", invalid("the date is missing")
		}
		return "", nil
	}
	if _, err := ParseDate(s); err != nil {
		return "", err
	}
	return s, nil
}

func checkKm(km int) error {
	if km < 0 || km > MaxKm {
		return invalid("invalid mileage: %d", km)
	}
	return nil
}

// AssetInput is the description of an asset sent by the page.
type AssetInput struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Model string `json:"model"`
	Year  int    `json:"year"`
	Plate string `json:"plate"`
	Since string `json:"since"`
	Notes string `json:"notes"`
}

func (in AssetInput) apply(a *Asset) error {
	if !slices.Contains(Kinds, in.Kind) {
		return invalid("unknown kind: %s", in.Kind)
	}
	var err error
	name, err := cleanLine(in.Name, MaxName, "name")
	if err != nil {
		return err
	}
	if name == "" {
		return invalid("the name is missing")
	}
	model, err := cleanLine(in.Model, MaxName, "model")
	if err != nil {
		return err
	}
	plate, err := cleanLine(in.Plate, MaxPlate, "plate")
	if err != nil {
		return err
	}
	since, err := cleanDate(in.Since, false)
	if err != nil {
		return err
	}
	notes, err := cleanText(in.Notes)
	if err != nil {
		return err
	}
	if in.Year != 0 && (in.Year < 1900 || in.Year > 2100) {
		return invalid("invalid year: %d", in.Year)
	}
	a.Kind, a.Name, a.Model, a.Year, a.Plate, a.Since, a.Notes = in.Kind, name, model, in.Year, plate, since, notes
	return nil
}

// EventInput is a maintenance entry sent by the page.
type EventInput struct {
	Date     string `json:"date"`
	Title    string `json:"title"`
	Task     string `json:"task"`
	Cost     int64  `json:"cost"`
	Km       int    `json:"km"`
	Provider string `json:"provider"`
	Notes    string `json:"notes"`
}

func (in EventInput) apply(a *Asset, e *Event) error {
	var err error
	if e.Date, err = cleanDate(in.Date, true); err != nil {
		return err
	}
	if e.Title, err = cleanLine(in.Title, MaxName, "title"); err != nil {
		return err
	}
	if e.Provider, err = cleanLine(in.Provider, MaxName, "provider name"); err != nil {
		return err
	}
	if e.Notes, err = cleanText(in.Notes); err != nil {
		return err
	}
	if in.Cost < 0 || in.Cost > MaxCost {
		return invalid("invalid cost")
	}
	if err := checkKm(in.Km); err != nil {
		return err
	}
	e.Cost, e.Km = in.Cost, in.Km
	e.Task = ""
	if in.Task != "" {
		t := a.task(in.Task)
		if t == nil {
			return invalid("unknown task")
		}
		e.Task = t.ID
		if e.Title == "" {
			e.Title = t.Title
		}
	}
	if e.Title == "" {
		return invalid("the title is missing")
	}
	return nil
}

// TaskInput is a recurring task sent by the page.
type TaskInput struct {
	Title      string `json:"title"`
	Months     int    `json:"months"`
	Km         int    `json:"km"`
	LastDate   string `json:"lastDate"`
	LastKm     int    `json:"lastKm"`
	DueDate    string `json:"dueDate"`
	RemindDays int    `json:"remindDays"`
	Notes      string `json:"notes"`
}

func (in TaskInput) apply(t *Task) error {
	var err error
	if t.Title, err = cleanLine(in.Title, MaxName, "title"); err != nil {
		return err
	}
	if t.Title == "" {
		return invalid("the title is missing")
	}
	if in.Months < 0 || in.Months > MaxMonths {
		return invalid("invalid interval: %d months", in.Months)
	}
	if in.Km < 0 || in.Km > MaxEveryKm {
		return invalid("invalid interval: %d km", in.Km)
	}
	if in.RemindDays < 0 || in.RemindDays > MaxRemind {
		return invalid("invalid reminder delay")
	}
	if err := checkKm(in.LastKm); err != nil {
		return err
	}
	if t.LastDate, err = cleanDate(in.LastDate, false); err != nil {
		return err
	}
	if t.DueDate, err = cleanDate(in.DueDate, false); err != nil {
		return err
	}
	if t.Notes, err = cleanText(in.Notes); err != nil {
		return err
	}
	if in.Months == 0 && in.Km == 0 && t.DueDate == "" {
		return invalid("say how often (months or km), or when it is due")
	}
	t.Months, t.Km, t.LastKm, t.RemindDays = in.Months, in.Km, in.LastKm, in.RemindDays
	t.Reminded = ""
	return nil
}

func (a *Asset) task(id string) *Task {
	for i := range a.Tasks {
		if a.Tasks[i].ID == id {
			return &a.Tasks[i]
		}
	}
	return nil
}

func (a *Asset) event(id string) *Event {
	for i := range a.Events {
		if a.Events[i].ID == id {
			return &a.Events[i]
		}
	}
	return nil
}

// sortEvents puts the newest first.
func (a *Asset) sortEvents() {
	sort.SliceStable(a.Events, func(i, j int) bool {
		if a.Events[i].Date != a.Events[j].Date {
			return a.Events[i].Date > a.Events[j].Date
		}
		return a.Events[i].Added.After(a.Events[j].Added)
	})
}

/* ---------- Reading ---------- */

func (s *Store) get(w Who, id string) (*Asset, error) {
	a := s.m[id]
	if a == nil || !a.CanRead(w) {
		return nil, ErrNotFound
	}
	return a, nil
}

// Get returns an asset w may read.
func (s *Store) Get(w Who, id string) (Asset, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, err := s.get(w, id)
	if err != nil {
		return Asset{}, err
	}
	return a.Clone(), nil
}

// List returns the assets w may read, by name.
func (s *Store) List(w Who) []Asset {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Asset{}
	for _, a := range s.m {
		if a.CanRead(w) {
			out = append(out, a.Clone())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if x, y := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name); x != y {
			return x < y
		}
		return out[i].ID < out[j].ID
	})
	return out
}

/* ---------- Changing ---------- */

// change applies fn to a copy of an asset w may edit (or own) and saves it.
func (s *Store) change(w Who, id string, owner bool, fn func(a *Asset) error) (Asset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.get(w, id)
	if err != nil {
		return Asset{}, err
	}
	if owner && !a.Owns(w) {
		return Asset{}, ErrOwner
	}
	if !a.CanEdit(w) {
		return Asset{}, ErrReadOnly
	}
	next := a.Clone()
	if err := fn(&next); err != nil {
		return Asset{}, err
	}
	next.Updated, next.UpdatedBy = s.now(), w.User
	if err := s.save(&next); err != nil {
		return Asset{}, err
	}
	*a = next
	return next.Clone(), nil
}

// Create makes an asset owned by w. quota checks the space left (nil: none).
func (s *Store) Create(w Who, in AssetInput, quota func(add int64) error) (Asset, error) {
	now := s.now()
	a := &Asset{ID: newID(), Owner: w.User, Created: now, Updated: now, UpdatedBy: w.User}
	if err := in.apply(a); err != nil {
		return Asset{}, err
	}
	if quota != nil {
		if err := quota(4096); err != nil {
			return Asset{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.m) >= MaxAssets {
		return Asset{}, ErrTooMany
	}
	if err := s.save(a); err != nil {
		return Asset{}, err
	}
	s.m[a.ID] = a
	return a.Clone(), nil
}

// Update changes the description of an asset (its owner or an editor).
func (s *Store) Update(w Who, id string, in AssetInput) (Asset, error) {
	return s.change(w, id, false, func(a *Asset) error { return in.apply(a) })
}

// Delete removes an asset, its history and its files (its owner only).
func (s *Store) Delete(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.get(w, id)
	if err != nil {
		return err
	}
	if !a.Owns(w) {
		return ErrOwner
	}
	if err := os.RemoveAll(filepath.Join(s.dir, id)); err != nil {
		return err
	}
	delete(s.m, id)
	return nil
}

// SetShare replaces who the asset is shared with (its owner only).
func (s *Store) SetShare(w Who, id string, sh Share) (Asset, error) {
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Asset{}, invalid("shared with too many accounts")
	}
	return s.change(w, id, true, func(a *Asset) error {
		users := dedupe(slices.DeleteFunc(slices.Clone(sh.Users), func(u string) bool { return u == a.Owner }))
		a.Share = Share{Users: users, Groups: dedupe(sh.Groups), Edit: sh.Edit}
		if !a.Shared() {
			a.Share.Edit = false
		}
		return nil
	})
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

// AddEvent adds a maintenance entry.
func (s *Store) AddEvent(w Who, id string, in EventInput) (Asset, Event, error) {
	var e Event
	a, err := s.change(w, id, false, func(a *Asset) error {
		if len(a.Events) >= MaxEvents {
			return invalid("too many entries in this logbook (%d at most)", MaxEvents)
		}
		e = Event{ID: newID(), By: w.User, Added: s.now()}
		if err := in.apply(a, &e); err != nil {
			return err
		}
		a.Events = append(a.Events, e)
		a.sortEvents()
		a.doneTask(e)
		return nil
	})
	return a, e, err
}

// doneTask: an event of a task with a fixed due date clears it once done.
func (a *Asset) doneTask(e Event) {
	t := a.task(e.Task)
	if t == nil || t.DueDate == "" {
		return
	}
	due, err1 := ParseDate(t.DueDate)
	at, err2 := ParseDate(e.Date)
	// Done on time or late, or early by less than a year: the next one
	// counts from this event.
	if err1 == nil && err2 == nil && at.After(due.AddDate(-1, 0, 0)) {
		t.DueDate = ""
		t.Reminded = ""
	}
}

// UpdateEvent changes a maintenance entry.
func (s *Store) UpdateEvent(w Who, id, eid string, in EventInput) (Asset, error) {
	return s.change(w, id, false, func(a *Asset) error {
		e := a.event(eid)
		if e == nil {
			return ErrNotFound
		}
		next := *e
		if err := in.apply(a, &next); err != nil {
			return err
		}
		*e = next
		a.sortEvents()
		a.doneTask(next)
		return nil
	})
}

// DeleteEvent removes a maintenance entry; its files stay with the asset.
func (s *Store) DeleteEvent(w Who, id, eid string) (Asset, error) {
	return s.change(w, id, false, func(a *Asset) error {
		i := slices.IndexFunc(a.Events, func(e Event) bool { return e.ID == eid })
		if i < 0 {
			return ErrNotFound
		}
		a.Events = slices.Delete(a.Events, i, i+1)
		for k := range a.Files {
			if a.Files[k].Event == eid {
				a.Files[k].Event = ""
			}
		}
		return nil
	})
}

// AddTask adds a recurring task.
func (s *Store) AddTask(w Who, id string, in TaskInput) (Asset, error) {
	return s.change(w, id, false, func(a *Asset) error {
		if len(a.Tasks) >= MaxTasks {
			return invalid("too many tasks on this item (%d at most)", MaxTasks)
		}
		t := Task{ID: newID()}
		if err := in.apply(&t); err != nil {
			return err
		}
		a.Tasks = append(a.Tasks, t)
		return nil
	})
}

// UpdateTask changes a recurring task.
func (s *Store) UpdateTask(w Who, id, tid string, in TaskInput) (Asset, error) {
	return s.change(w, id, false, func(a *Asset) error {
		t := a.task(tid)
		if t == nil {
			return ErrNotFound
		}
		next := *t
		if err := in.apply(&next); err != nil {
			return err
		}
		*t = next
		return nil
	})
}

// DeleteTask removes a recurring task (its events stay in the history).
func (s *Store) DeleteTask(w Who, id, tid string) (Asset, error) {
	return s.change(w, id, false, func(a *Asset) error {
		i := slices.IndexFunc(a.Tasks, func(t Task) bool { return t.ID == tid })
		if i < 0 {
			return ErrNotFound
		}
		a.Tasks = slices.Delete(a.Tasks, i, i+1)
		for k := range a.Events {
			if a.Events[k].Task == tid {
				a.Events[k].Task = ""
			}
		}
		return nil
	})
}

// AddReading records a mileage (one per day: a second one replaces it).
func (s *Store) AddReading(w Who, id string, r Reading) (Asset, error) {
	return s.change(w, id, false, func(a *Asset) error {
		if !Vehicle(a.Kind) {
			return invalid("only vehicles have a mileage")
		}
		var err error
		if r.Date, err = cleanDate(r.Date, true); err != nil {
			return err
		}
		if err := checkKm(r.Km); err != nil {
			return err
		}
		a.Readings = slices.DeleteFunc(a.Readings, func(x Reading) bool { return x.Date == r.Date })
		if len(a.Readings) >= MaxReadings {
			return invalid("too many mileage readings (%d at most)", MaxReadings)
		}
		a.Readings = append(a.Readings, r)
		sort.Slice(a.Readings, func(i, j int) bool { return a.Readings[i].Date < a.Readings[j].Date })
		return nil
	})
}

// DeleteReading removes the mileage read on a day.
func (s *Store) DeleteReading(w Who, id, date string) (Asset, error) {
	return s.change(w, id, false, func(a *Asset) error {
		n := len(a.Readings)
		a.Readings = slices.DeleteFunc(a.Readings, func(x Reading) bool { return x.Date == date })
		if len(a.Readings) == n {
			return ErrNotFound
		}
		return nil
	})
}

/* ---------- Files ---------- */

func (s *Store) filesDir(id string) string { return filepath.Join(s.dir, id, "files") }

// CleanFileName keeps the last part of a file name, without control
// characters, at most MaxFileName characters.
func CleanFileName(name string) string {
	name, _ = cleanLine(strings.ReplaceAll(name, "\\", "/"), 1<<20, "name")
	name = filepath.Base(name)
	if name == "." || name == "/" || name == "" {
		name = "file"
	}
	if r := []rune(name); len(r) > MaxFileName {
		name = string(r[:MaxFileName])
	}
	return name
}

// AddFile stores an invoice or a photo of an asset (of one of its events
// when event is set), read from r (at most max bytes).
func (s *Store) AddFile(w Who, id, event, name, ctype string, r io.Reader, max int64, quota func(add int64) error) (Attachment, error) {
	s.mu.RLock()
	a, err := s.get(w, id)
	if err == nil && !a.CanEdit(w) {
		err = ErrReadOnly
	}
	if err == nil && len(a.Files) >= MaxFiles {
		err = invalid("too many files on this item (%d at most)", MaxFiles)
	}
	if err == nil && event != "" && a.event(event) == nil {
		err = ErrNotFound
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
	f0 := Attachment{ID: newID(), Name: CleanFileName(name), Type: ctype, Event: event, Added: s.now(), By: w.User}
	p := filepath.Join(tmpDir, f0.ID)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Attachment{}, err
	}
	n, err := io.Copy(f, io.LimitReader(r, max+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = invalid("the file is too large (%d MB at most)", max>>20)
	}
	if err == nil && n == 0 {
		err = invalid("the file is empty")
	}
	if err == nil && quota != nil {
		err = quota(n)
	}
	if err != nil {
		_ = os.Remove(p)
		return Attachment{}, err
	}
	f0.Size = n
	dst := filepath.Join(s.filesDir(id), f0.ID)
	_, err = s.change(w, id, false, func(a *Asset) error {
		if event != "" && a.event(event) == nil {
			return ErrNotFound
		}
		if len(a.Files) >= MaxFiles {
			return invalid("too many files on this item (%d at most)", MaxFiles)
		}
		if err := os.MkdirAll(s.filesDir(id), 0o700); err != nil {
			return err
		}
		if err := os.Rename(p, dst); err != nil {
			return err
		}
		a.Files = append(a.Files, f0)
		return nil
	})
	if err != nil {
		_ = os.Remove(p)
		_ = os.Remove(dst)
		return Attachment{}, err
	}
	return f0, nil
}

// OpenFile opens a file of an asset w may read.
func (s *Store) OpenFile(w Who, id, fid string) (*os.File, Attachment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, err := s.get(w, id)
	if err != nil {
		return nil, Attachment{}, err
	}
	for _, f := range a.Files {
		if f.ID == fid {
			fh, err := os.Open(filepath.Join(s.filesDir(id), f.ID))
			if err != nil {
				return nil, f, ErrNotFound
			}
			return fh, f, nil
		}
	}
	return nil, Attachment{}, ErrNotFound
}

// RemoveFile deletes a file of an asset w may edit.
func (s *Store) RemoveFile(w Who, id, fid string) (Asset, error) {
	return s.change(w, id, false, func(a *Asset) error {
		i := slices.IndexFunc(a.Files, func(f Attachment) bool { return f.ID == fid })
		if i < 0 {
			return ErrNotFound
		}
		if err := os.Remove(filepath.Join(s.filesDir(id), fid)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		a.Files = slices.Delete(a.Files, i, i+1)
		return nil
	})
}

/* ---------- Accounts, space, backup ---------- */

// ForgetUser deletes the assets of a removed account and takes it out of
// the shares of the others.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.m {
		if a.Owner == user {
			delete(s.m, id)
			_ = os.RemoveAll(filepath.Join(s.dir, id))
			continue
		}
		if slices.Contains(a.Share.Users, user) {
			a.Share.Users = slices.DeleteFunc(a.Share.Users, func(u string) bool { return u == user })
			if !a.Shared() {
				a.Share.Edit = false
			}
			_ = s.save(a)
		}
	}
}

// Usage is the space used by the assets of an account (their files and
// descriptions).
func (s *Store) Usage(user string) int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var n int64
	for _, a := range s.m {
		if a.Owner != user {
			continue
		}
		if fi, err := os.Stat(filepath.Join(s.dir, a.ID, "asset.json")); err == nil {
			n += fi.Size()
		}
		for _, f := range a.Files {
			n += f.Size
		}
	}
	return n
}

// Count is the number of assets on the NAS.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}

// All returns every asset (for the configuration backup), without the
// reminder marks.
func (s *Store) All() []Asset {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Asset{}
	for _, a := range s.m {
		c := a.Clone()
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Has reports whether an asset exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.m[id] != nil
}

// Import adds an asset from a configuration backup (checked like a new
// one; its files are not in the backup). An existing asset is left as is.
func (s *Store) Import(in Asset) error {
	if !idRe.MatchString(in.ID) || in.Owner == "" {
		return invalid("invalid item")
	}
	c := Asset{ID: in.ID, Owner: in.Owner, Created: in.Created, Updated: in.Updated, UpdatedBy: in.UpdatedBy}
	if err := (AssetInput{Kind: in.Kind, Name: in.Name, Model: in.Model, Year: in.Year, Plate: in.Plate, Since: in.Since, Notes: in.Notes}).apply(&c); err != nil {
		return err
	}
	if len(in.Share.Users)+len(in.Share.Groups) > MaxShare {
		return invalid("shared with too many accounts")
	}
	c.Share = Share{Users: dedupe(in.Share.Users), Groups: dedupe(in.Share.Groups), Edit: in.Share.Edit}
	if len(in.Tasks) > MaxTasks || len(in.Events) > MaxEvents || len(in.Readings) > MaxReadings {
		return invalid("invalid item")
	}
	for _, t := range in.Tasks {
		nt := Task{ID: t.ID, Reminded: t.Reminded}
		if !idRe.MatchString(t.ID) {
			return invalid("invalid item")
		}
		if err := (TaskInput{Title: t.Title, Months: t.Months, Km: t.Km, LastDate: t.LastDate, LastKm: t.LastKm, DueDate: t.DueDate, RemindDays: t.RemindDays, Notes: t.Notes}).apply(&nt); err != nil {
			return err
		}
		nt.Reminded = t.Reminded
		c.Tasks = append(c.Tasks, nt)
	}
	for _, e := range in.Events {
		if !idRe.MatchString(e.ID) {
			return invalid("invalid item")
		}
		ne := Event{ID: e.ID, By: e.By, Added: e.Added}
		if err := (EventInput{Date: e.Date, Title: e.Title, Task: e.Task, Cost: e.Cost, Km: e.Km, Provider: e.Provider, Notes: e.Notes}).apply(&c, &ne); err != nil {
			return err
		}
		c.Events = append(c.Events, ne)
	}
	c.sortEvents()
	for _, r := range in.Readings {
		if _, err := cleanDate(r.Date, true); err != nil {
			return err
		}
		if err := checkKm(r.Km); err != nil {
			return err
		}
		c.Readings = append(c.Readings, r)
	}
	sort.Slice(c.Readings, func(i, j int) bool { return c.Readings[i].Date < c.Readings[j].Date })
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[c.ID] != nil {
		return nil
	}
	if len(s.m) >= MaxAssets {
		return ErrTooMany
	}
	if err := s.save(&c); err != nil {
		return err
	}
	s.m[c.ID] = &c
	return nil
}

// MarkReminded records that the people of a task were told about its due key.
func (s *Store) MarkReminded(id, tid, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.m[id]
	if a == nil {
		return
	}
	t := a.task(tid)
	if t == nil || t.Reminded == key {
		return
	}
	next := a.Clone()
	next.task(tid).Reminded = key
	if s.save(&next) == nil {
		*a = next
	}
}
