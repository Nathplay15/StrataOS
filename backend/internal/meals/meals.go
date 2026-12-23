// Package meals keeps the family's weekly meal plans: plans owned by an
// account, private or shared like the lists of the Lists app (some people,
// a group, every account), whose meals are placed on a day and a moment of
// the day (breakfast, lunch, snack, dinner), with a recipe of the Recipes
// app or a free text, and a number of servings.
//
// Everything is kept in one JSON file under the NAS data directory
// (<dataDir>/meals/meals.json, root only), written atomically; the system
// backup carries it with the rest of /var/lib/strata. Texts are plain
// text: the interface shows them as text, never as HTML.
package meals

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/lists"
	"strataos/internal/sys"
)

// Moments of the day, in the order of the day.
const (
	SlotBreakfast = "breakfast"
	SlotLunch     = "lunch"
	SlotSnack     = "snack"
	SlotDinner    = "dinner"
)

// AllSlots lists the moments of the day in their order.
var AllSlots = []string{SlotBreakfast, SlotLunch, SlotSnack, SlotDinner}

// DefaultSlots: the moments shown by a new plan.
var DefaultSlots = []string{SlotLunch, SlotDinner}

// Limits: family data, but a runaway client must not fill the system disk.
const (
	MaxPlansPerOwner = 20
	MaxMeals         = 3000
	MaxName          = 80
	MaxTitle         = 120
	MaxNote          = 300
	MaxServings      = 50
	DefaultServings  = 4
	MaxCopyDays      = 28
	// KeepDays: meals older than this are forgotten when the plan changes.
	KeepDays     = 730
	maxFileBytes = 16 << 20
	dayLayout    = "2006-01-02"
)

// ErrInvalid is returned (wrapped) for a value refused by the checks (the
// same error as the Lists app: the API answers 400 for both).
var ErrInvalid = lists.ErrInvalid

// Invalid builds a refusal of a value (errors.Is(err, ErrInvalid)).
func Invalid(msg string) error { return lists.Invalid(msg) }

// Meal is a dish planned on a day.
type Meal struct {
	ID   string `json:"id"`
	Day  string `json:"day"`  // 2006-01-02
	Slot string `json:"slot"` // breakfast | lunch | snack | dinner
	// Recipe: id of a recipe of the Recipes app ("" for a free text).
	Recipe string `json:"recipe,omitempty"`
	// Title: the free text, or the recipe's title when it was chosen
	// (shown to those who cannot read the recipe).
	Title    string    `json:"title"`
	Servings int       `json:"servings"`
	Note     string    `json:"note,omitempty"`
	AddedBy  string    `json:"addedBy,omitempty"`
	Added    time.Time `json:"added"`
}

// Plan is the meal plan of a family (or of one person).
type Plan struct {
	ID    string      `json:"id"`
	Name  string      `json:"name"`
	Owner string      `json:"owner"`
	Share lists.Share `json:"share"`
	// Servings: the number of servings of a new meal.
	Servings int `json:"servings"`
	// Slots: the moments of the day shown (in the order of AllSlots).
	Slots   []string  `json:"slots"`
	Meals   []*Meal   `json:"meals"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	Rev     int64     `json:"rev"`
}

// Data is the content of the file.
type Data struct {
	Plans []*Plan `json:"plans"`
}

// Clone returns a deep copy of a plan.
func (p *Plan) Clone() *Plan {
	c := *p
	c.Share.Users = slices.Clone(p.Share.Users)
	c.Slots = slices.Clone(p.Slots)
	c.Meals = make([]*Meal, len(p.Meals))
	for i, m := range p.Meals {
		x := *m
		c.Meals[i] = &x
	}
	return &c
}

// Meal returns the meal of the plan with this id, or nil.
func (p *Plan) Meal(id string) *Meal {
	for _, m := range p.Meals {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// Access tells whether user may see and change the meals of the plan.
// groups returns the groups of an account (only called for a group share).
func (p *Plan) Access(user string, groups func(string) []string) bool {
	if user == "" {
		return false
	}
	if p.Owner == user {
		return true
	}
	switch p.Share.Mode {
	case lists.SharePeople:
		return slices.Contains(p.Share.Users, user)
	case lists.ShareGroup:
		return p.Share.Group != "" && groups != nil && slices.Contains(groups(user), p.Share.Group)
	case lists.ShareAll:
		return true
	}
	return false
}

// ParseDay reads a day (2006-01-02, years 2000 to 2199).
func ParseDay(s string) (time.Time, error) {
	t, err := time.Parse(dayLayout, s)
	if err != nil || t.Year() < 2000 || t.Year() > 2199 {
		return time.Time{}, Invalid("invalid day")
	}
	return t, nil
}

// AddDays returns the day n days after day (which must be valid).
func AddDays(day string, n int) string {
	t, err := time.Parse(dayLayout, day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, n).Format(dayLayout)
}

// ValidSlot checks a moment of the day.
func ValidSlot(s string) error {
	if !slices.Contains(AllSlots, s) {
		return Invalid("invalid moment of the day")
	}
	return nil
}

// CleanSlots keeps the known moments, without duplicates, in the order of
// the day; none: the default ones.
func CleanSlots(in []string) ([]string, error) {
	out := []string{}
	for _, s := range AllSlots {
		if slices.Contains(in, s) {
			out = append(out, s)
		}
	}
	for _, s := range in {
		if err := ValidSlot(s); err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		return slices.Clone(DefaultSlots), nil
	}
	return out, nil
}

// CheckServings checks a number of servings (0: def).
func CheckServings(n, def int) (int, error) {
	if n == 0 {
		n = def
	}
	if n < 1 || n > MaxServings {
		return 0, Invalid("the number of servings must be between 1 and 50")
	}
	return n, nil
}

// CleanTitle checks the text of a meal.
func CleanTitle(s string) (string, error) { return lists.CleanText(s, MaxTitle, false, false) }

// CleanNote checks the note of a meal (optional).
func CleanNote(s string) (string, error) { return lists.CleanText(s, MaxNote, true, false) }

// CleanName checks the name of a plan.
func CleanName(s string) (string, error) { return lists.CleanText(s, MaxName, false, false) }

func slotRank(s string) int { return slices.Index(AllSlots, s) }

// Between returns the meals from day from (included) to day to (excluded),
// in the order of the days, then of the day, then as they were added.
func (p *Plan) Between(from, to string) []*Meal {
	out := []*Meal{}
	for _, m := range p.Meals {
		if m.Day >= from && m.Day < to {
			out = append(out, m)
		}
	}
	SortMeals(out)
	return out
}

// SortMeals orders meals by day, moment of the day, then time added.
func SortMeals(ms []*Meal) {
	slices.SortStableFunc(ms, func(a, b *Meal) int {
		if c := strings.Compare(a.Day, b.Day); c != 0 {
			return c
		}
		if c := slotRank(a.Slot) - slotRank(b.Slot); c != 0 {
			return c
		}
		return a.Added.Compare(b.Added)
	})
}

// CopyDays copies the meals of the days [from, from+days) to the days
// starting at to (a week onto the next one). A meal already there (same
// day, moment and dish) is not copied twice. Returns how many were added.
func (p *Plan) CopyDays(from, to string, days int, who string, now time.Time) (int, error) {
	if days < 1 || days > MaxCopyDays {
		return 0, Invalid("invalid number of days")
	}
	ft, err := ParseDay(from)
	if err != nil {
		return 0, err
	}
	tt, err := ParseDay(to)
	if err != nil {
		return 0, err
	}
	shift := int(tt.Sub(ft).Hours() / 24)
	if shift == 0 {
		return 0, Invalid("choose other days to copy to")
	}
	src := p.Between(from, AddDays(from, days))
	n := 0
	for _, m := range src {
		day := AddDays(m.Day, shift)
		dup := slices.ContainsFunc(p.Meals, func(o *Meal) bool {
			return o.Day == day && o.Slot == m.Slot && o.Recipe == m.Recipe && strings.EqualFold(o.Title, m.Title)
		})
		if dup {
			continue
		}
		if len(p.Meals) >= MaxMeals {
			return n, Invalid("the plan is full")
		}
		c := *m
		c.ID, c.Day, c.AddedBy, c.Added = lists.NewID(), day, who, now
		p.Meals = append(p.Meals, &c)
		n++
	}
	return n, nil
}

// Prune forgets the meals older than KeepDays before today.
func (p *Plan) Prune(today string) {
	limit := AddDays(today, -KeepDays)
	p.Meals = slices.DeleteFunc(p.Meals, func(m *Meal) bool { return m.Day < limit })
}

// Store is the file of meal plans.
type Store struct {
	path string
	mu   sync.RWMutex
	data Data
}

// Open reads (or starts) the file at path ("": in memory only, tests).
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := os.ReadFile(path)
	switch {
	case path == "" || errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(b, &s.data); err != nil {
			return nil, err
		}
	}
	s.data.Plans = slices.DeleteFunc(s.data.Plans, func(p *Plan) bool { return p == nil })
	for _, p := range s.data.Plans {
		p.Meals = slices.DeleteFunc(p.Meals, func(m *Meal) bool { return m == nil })
	}
	return s, nil
}

// Read runs fn on the data, read-only.
func (s *Store) Read(fn func(d *Data)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(&s.data)
}

// Update runs fn on a copy of the data and keeps it when fn succeeds and
// the file is written; the plans whose id fn returns get a new revision.
func (s *Store) Update(fn func(d *Data) ([]string, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := Data{Plans: make([]*Plan, len(s.data.Plans))}
	for i, p := range s.data.Plans {
		cp.Plans[i] = p.Clone()
	}
	changed, err := fn(&cp)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, id := range changed {
		for _, p := range cp.Plans {
			if p.ID == id {
				p.Rev++
				p.Updated = now
			}
		}
	}
	if err := s.save(&cp); err != nil {
		return err
	}
	s.data = cp
	return nil
}

func (s *Store) save(d *Data) error {
	if d.Plans == nil {
		d.Plans = []*Plan{}
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if len(b) > maxFileBytes {
		return Invalid("the meal plans are full: delete old plans")
	}
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	return sys.WriteFileAtomic(s.path, b, 0o600)
}

// ForgetUser deletes the plans of a deleted account and takes it out of
// the plans shared with it.
func (s *Store) ForgetUser(user string) error {
	return s.Update(func(d *Data) ([]string, error) {
		changed := []string{}
		d.Plans = slices.DeleteFunc(d.Plans, func(p *Plan) bool { return p.Owner == user })
		for _, p := range d.Plans {
			if p.Share.Mode == lists.SharePeople && slices.Contains(p.Share.Users, user) {
				p.Share.Users = slices.DeleteFunc(p.Share.Users, func(u string) bool { return u == user })
				if len(p.Share.Users) == 0 {
					p.Share = lists.Share{Mode: lists.SharePrivate}
				}
				changed = append(changed, p.ID)
			}
		}
		return changed, nil
	})
}

// All returns a copy of every plan (configuration backup).
func (s *Store) All() []Plan {
	out := []Plan{}
	s.Read(func(d *Data) {
		for _, p := range d.Plans {
			out = append(out, *p.Clone())
		}
	})
	return out
}

// Has tells whether a plan with this id exists.
func (s *Store) Has(id string) bool {
	found := false
	s.Read(func(d *Data) { found = slices.ContainsFunc(d.Plans, func(p *Plan) bool { return p.ID == id }) })
	return found
}

// Count returns the number of plans.
func (s *Store) Count() int {
	n := 0
	s.Read(func(d *Data) { n = len(d.Plans) })
	return n
}

// Import adds a plan of a configuration backup (never overwrites one that
// exists). Its values are checked again: the file may have been edited.
func (s *Store) Import(p Plan) error {
	if p.ID == "" || p.Owner == "" {
		return Invalid("invalid plan")
	}
	c := p.Clone()
	var err error
	if c.Name, err = CleanName(c.Name); err != nil {
		return err
	}
	if c.Slots, err = CleanSlots(c.Slots); err != nil {
		return err
	}
	if c.Servings, err = CheckServings(c.Servings, DefaultServings); err != nil {
		return err
	}
	switch c.Share.Mode {
	case lists.SharePrivate, lists.SharePeople, lists.ShareGroup, lists.ShareAll:
	default:
		c.Share = lists.Share{Mode: lists.SharePrivate}
	}
	if len(c.Meals) > MaxMeals {
		return Invalid("the plan is full")
	}
	for _, m := range c.Meals {
		if _, err := ParseDay(m.Day); err != nil {
			return err
		}
		if err := ValidSlot(m.Slot); err != nil {
			return err
		}
		if m.Title, err = CleanTitle(m.Title); err != nil {
			return err
		}
		if m.Note, err = CleanNote(m.Note); err != nil {
			return err
		}
		if m.Servings, err = CheckServings(m.Servings, c.Servings); err != nil {
			return err
		}
		if m.ID == "" {
			m.ID = lists.NewID()
		}
	}
	return s.Update(func(d *Data) ([]string, error) {
		if slices.ContainsFunc(d.Plans, func(x *Plan) bool { return x.ID == c.ID }) {
			return nil, nil
		}
		d.Plans = append(d.Plans, c)
		return nil, nil
	})
}
