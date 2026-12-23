// Package subscriptions keeps the subscriptions of a household for the
// "Subscriptions" app: streaming, phone, internet, insurance, energy… with
// their price and how often it is paid, the next renewal, the end of the
// commitment, and what they cost per month and per year. It only tracks:
// nothing is paid or cancelled from the NAS.
//
// Each subscription is owned by an account, private or shared with people
// or groups (read only or with editing). They are kept in one file,
// <dir>/subscriptions.json, readable by root only: they are reached through
// the API, which checks who may read or change each one.
package subscriptions

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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

// Limits of a subscription.
const (
	MaxName     = 120 // characters
	MaxField    = 120 // paid with
	MaxNotes    = 2000
	MaxURL      = 500
	MaxShare    = 100 // accounts and groups a subscription is shared with
	MaxPerOwner = 500
	MaxTotal    = 20000
	MaxPrice    = 10_000_000_00 // cents (10 million)
	MaxRemind   = 90            // days
	// CommitRemind is the number of days before the end of a commitment
	// the owner is reminded.
	CommitRemind = 30
)

var (
	ErrNotFound = errors.New("subscription not found")
	ErrReadOnly = errors.New("this subscription is shared with you read only")
	ErrOwner    = errors.New("only the owner of the subscription can do this")
	ErrConflict = errors.New("the subscription was changed meanwhile")
	ErrTooMany  = errors.New("too many subscriptions")
)

// Periods: how often a subscription is paid.
const (
	Week    = "week"
	Month   = "month"
	Quarter = "quarter"
	Half    = "half"
	Year    = "year"
)

// Periods lists the periods, shortest first.
var Periods = []string{Week, Month, Quarter, Half, Year}

// perYear is the number of payments in a year.
var perYear = map[string]int64{Week: 52, Month: 12, Quarter: 4, Half: 2, Year: 1}

// months is the length of a period in months (0: a week).
var months = map[string]int{Week: 0, Month: 1, Quarter: 3, Half: 6, Year: 12}

// Categories of subscriptions, in the order they are shown.
var Categories = []string{"video", "music", "phone", "internet", "energy", "insurance", "bank", "news", "software", "games", "sport", "transport", "other"}

// Share says who the subscription is shared with, besides its owner.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	// Edit: they can change it (otherwise they only see it).
	Edit bool `json:"edit,omitempty"`
}

// Sub is a subscription, as stored.
type Sub struct {
	ID       string `json:"id"`
	Owner    string `json:"owner"`
	Name     string `json:"name"`
	Category string `json:"category,omitempty"`
	// Price in cents of Currency, paid every Period.
	Price    int64  `json:"price"`
	Currency string `json:"currency,omitempty"`
	Period   string `json:"period"`
	// Renewal: a day it is paid or renewed (YYYY-MM-DD, "" unknown); the
	// next ones follow every Period.
	Renewal string `json:"renewal,omitempty"`
	// CommitmentEnd: last day of the minimum commitment ("" none).
	CommitmentEnd string `json:"commitmentEnd,omitempty"`
	// Ends: cancelled, its last day ("" still running).
	Ends string `json:"ends,omitempty"`
	// RemindDays: days before a renewal the owner is reminded (0: the
	// default for its period; -1: no reminder at all).
	RemindDays int `json:"remindDays,omitempty"`
	// RemindedRenewal and RemindedCommit: the days a reminder was sent for
	// (one per renewal, one per commitment end).
	RemindedRenewal string `json:"remindedRenewal,omitempty"`
	RemindedCommit  string `json:"remindedCommit,omitempty"`
	// PaidWith: how it is paid (a card, a bank account…), free text.
	PaidWith string `json:"paidWith,omitempty"`
	// URL: the page of the account (to manage or cancel it), http(s) only.
	URL       string    `json:"url,omitempty"`
	Notes     string    `json:"notes,omitempty"`
	Share     Share     `json:"share"`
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
func (s *Sub) Owns(w Who) bool { return s.Owner == w.User }

// CanRead reports whether w may see it.
func (s *Sub) CanRead(w Who) bool {
	if w.User == "" {
		return false
	}
	if s.Owner == w.User || slices.Contains(s.Share.Users, w.User) {
		return true
	}
	for _, g := range s.Share.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// CanEdit reports whether w may change it.
func (s *Sub) CanEdit(w Who) bool { return s.Owns(w) || (s.Share.Edit && s.CanRead(w)) }

// Shared reports whether someone else sees it.
func (s *Sub) Shared() bool { return len(s.Share.Users)+len(s.Share.Groups) > 0 }

// DefaultRemind is the number of days before a renewal the owner is
// reminded when they did not choose: a month for the yearly and half-yearly
// ones (often renewed without notice), a week for the quarterly ones, none
// for the monthly and weekly ones (too often to be useful).
func DefaultRemind(period string) int {
	switch period {
	case Year, Half:
		return 30
	case Quarter:
		return 7
	}
	return 0
}

// Remind is the number of days before a renewal the owner is reminded
// (0: never).
func (s *Sub) Remind() int {
	switch {
	case s.RemindDays < 0:
		return 0
	case s.RemindDays == 0:
		return DefaultRemind(s.Period)
	}
	return s.RemindDays
}

// day is the start of a day in today's location.
func day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func parseDay(v string, loc *time.Location) (time.Time, bool) {
	t, err := time.ParseInLocation(time.DateOnly, v, loc)
	return t, err == nil
}

// daysBetween counts the days from a to b (both at the start of a day).
func daysBetween(a, b time.Time) int {
	return int(b.Sub(a).Hours()/24 + 0.5)
}

// AddMonths is a day plus n months: the same day of the month, or the last
// day of a shorter month.
func AddMonths(t time.Time, n int) time.Time {
	y, m, d := t.Date()
	first := time.Date(y, m+time.Month(n), 1, 0, 0, 0, 0, t.Location())
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(d, last), 0, 0, 0, 0, t.Location())
}

// Active reports whether it still runs on that day (not cancelled, or
// cancelled but not over yet).
func (s *Sub) Active(today time.Time) bool {
	if s.Ends == "" {
		return true
	}
	end, ok := parseDay(s.Ends, today.Location())
	return !ok || !end.Before(day(today))
}

// NextRenewal is the first renewal on or after today ("" without a renewal
// day, or when it is cancelled before it).
func (s *Sub) NextRenewal(today time.Time) string {
	anchor, ok := parseDay(s.Renewal, today.Location())
	if !ok {
		return ""
	}
	t0 := day(today)
	next := anchor
	if anchor.Before(t0) {
		step := months[s.Period]
		if step == 0 {
			n := (daysBetween(anchor, t0) + 6) / 7
			next = anchor.AddDate(0, 0, 7*n)
		} else {
			// Counted from the anchor each time, so that the 31st stays
			// the last day of the shorter months.
			n := ((t0.Year()-anchor.Year())*12 + int(t0.Month()-anchor.Month())) / step
			n = max(n-1, 0)
			for next = AddMonths(anchor, n*step); next.Before(t0); next = AddMonths(anchor, n*step) {
				n++
			}
		}
	}
	if s.Ends != "" {
		if end, ok := parseDay(s.Ends, today.Location()); ok && next.After(end) {
			return ""
		}
	}
	return next.Format(time.DateOnly)
}

// DaysTo counts the days from today to a YYYY-MM-DD day (negative once
// past); ok is false when it is not a day.
func DaysTo(v string, today time.Time) (int, bool) {
	t, ok := parseDay(v, today.Location())
	if !ok {
		return 0, false
	}
	return daysBetween(day(today), t), true
}

// Yearly is what it costs in a year, in cents.
func (s *Sub) Yearly() int64 { return s.Price * perYear[s.Period] }

// Monthly is what it costs in a month on average, in cents (rounded).
func (s *Sub) Monthly() int64 { return (s.Yearly() + 6) / 12 }

func (s *Sub) clone() Sub {
	c := *s
	c.Share.Users = slices.Clone(s.Share.Users)
	c.Share.Groups = slices.Clone(s.Share.Groups)
	return c
}

// Total is the cost of some subscriptions in one currency.
type Total struct {
	Currency string `json:"currency"`
	Count    int    `json:"count"`
	Monthly  int64  `json:"monthly"`
	Yearly   int64  `json:"yearly"`
}

// Totals sums the subscriptions still running by currency (the most
// expensive currency first).
func Totals(list []Sub, today time.Time) []Total {
	m := map[string]*Total{}
	for i := range list {
		s := &list[i]
		if !s.Active(today) {
			continue
		}
		cur := s.Currency
		if cur == "" {
			cur = "EUR"
		}
		t := m[cur]
		if t == nil {
			t = &Total{Currency: cur}
			m[cur] = t
		}
		t.Count++
		t.Yearly += s.Yearly()
	}
	out := []Total{}
	for _, t := range m {
		t.Monthly = (t.Yearly + 6) / 12
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Yearly != out[j].Yearly {
			return out[i].Yearly > out[j].Yearly
		}
		return out[i].Currency < out[j].Currency
	})
	return out
}

// Store holds the subscriptions of the NAS.
type Store struct {
	dir string
	mu  sync.RWMutex
	m   map[string]*Sub
	now func() time.Time
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type file struct {
	Subs []*Sub `json:"subs"`
}

func (s *Store) path() string { return filepath.Join(s.dir, "subscriptions.json") }

// Open loads the subscriptions kept in dir (created if missing).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, m: map[string]*Sub{}, now: time.Now}
	b, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path(), err)
	}
	for _, x := range f.Subs {
		if x != nil && idRe.MatchString(x.ID) && x.Owner != "" {
			s.m[x.ID] = x
		}
	}
	return s, nil
}

// Dir is the folder of the subscriptions.
func (s *Store) Dir() string { return s.dir }

// save writes every subscription (lock held), next replacing the one with
// its id (nil: none).
func (s *Store) save(next *Sub) error {
	f := file{Subs: make([]*Sub, 0, len(s.m)+1)}
	for id, x := range s.m {
		if next != nil && id == next.ID {
			continue
		}
		f.Subs = append(f.Subs, x)
	}
	if next != nil {
		f.Subs = append(f.Subs, next)
	}
	sort.Slice(f.Subs, func(i, j int) bool { return f.Subs[i].ID < f.Subs[j].ID })
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	tmp := s.path() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path())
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

// Input is a subscription sent by the editor. Nil fields are left as they
// are.
type Input struct {
	Name          *string `json:"name"`
	Category      *string `json:"category"`
	Price         *int64  `json:"price"`
	Currency      *string `json:"currency"`
	Period        *string `json:"period"`
	Renewal       *string `json:"renewal"`
	CommitmentEnd *string `json:"commitmentEnd"`
	Ends          *string `json:"ends"`
	RemindDays    *int    `json:"remindDays"`
	PaidWith      *string `json:"paidWith"`
	URL           *string `json:"url"`
	Notes         *string `json:"notes"`
}

func validDate(v, msg string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil || t.Year() < 1900 || t.Year() > 2200 {
		return "", invalid("%s", msg)
	}
	return t.Format(time.DateOnly), nil
}

// CleanURL keeps a web address (http or https only: never javascript: or
// data:); "" stays "".
func CleanURL(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if !strings.Contains(v, "://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || len(v) > MaxURL || strings.ContainsAny(v, " \"<>\\") {
		return "", invalid("invalid web address (for example https://www.example.com)")
	}
	return u.String(), nil
}

func (in Input) apply(s *Sub) error {
	line := func(p *string, dst *string, max int) error {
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
	if err := line(in.Name, &s.Name, MaxName); err != nil {
		return err
	}
	if err := line(in.PaidWith, &s.PaidWith, MaxField); err != nil {
		return err
	}
	if in.Notes != nil {
		v := cleanText(*in.Notes)
		if utf8.RuneCountInString(v) > MaxNotes {
			return invalid("text too long (%d characters at most)", MaxNotes)
		}
		s.Notes = v
	}
	if in.URL != nil {
		v, err := CleanURL(*in.URL)
		if err != nil {
			return err
		}
		s.URL = v
	}
	if in.Category != nil {
		v := strings.TrimSpace(*in.Category)
		if v != "" && !slices.Contains(Categories, v) {
			return invalid("unknown category")
		}
		s.Category = v
	}
	if in.Period != nil {
		s.Period = strings.TrimSpace(*in.Period)
	}
	if s.Period == "" {
		s.Period = Month
	}
	if !slices.Contains(Periods, s.Period) {
		return invalid("unknown period (week, month, quarter, half or year)")
	}
	for _, d := range []struct {
		p   *string
		dst *string
		msg string
	}{
		{in.Renewal, &s.Renewal, "invalid renewal date"},
		{in.CommitmentEnd, &s.CommitmentEnd, "invalid end of the commitment"},
		{in.Ends, &s.Ends, "invalid end date"},
	} {
		if d.p == nil {
			continue
		}
		v, err := validDate(*d.p, d.msg)
		if err != nil {
			return err
		}
		*d.dst = v
	}
	if in.Price != nil {
		if *in.Price < 0 || *in.Price > MaxPrice {
			return invalid("invalid price")
		}
		s.Price = *in.Price
	}
	if in.Currency != nil {
		v := strings.ToUpper(strings.TrimSpace(*in.Currency))
		if v != "" && !currencyRe.MatchString(v) {
			return invalid("invalid currency (a three-letter code such as EUR)")
		}
		s.Currency = v
	}
	if in.RemindDays != nil {
		if *in.RemindDays < -1 || *in.RemindDays > MaxRemind {
			return invalid("invalid reminder (%d days at most)", MaxRemind)
		}
		s.RemindDays = *in.RemindDays
	}
	if s.Name == "" {
		return invalid("give the subscription a name")
	}
	return nil
}

// Create adds a subscription owned by w.
func (s *Store) Create(w Who, in Input) (Sub, error) {
	if w.User == "" {
		return Sub{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.m) >= MaxTotal || s.countOf(w.User) >= MaxPerOwner {
		return Sub{}, ErrTooMany
	}
	now := s.now()
	x := Sub{ID: newID(), Owner: w.User, Share: Share{}, Created: now, Updated: now, UpdatedBy: w.User, Rev: 1}
	if err := in.apply(&x); err != nil {
		return Sub{}, err
	}
	if err := s.save(&x); err != nil {
		return Sub{}, err
	}
	s.m[x.ID] = &x
	return x.clone(), nil
}

func (s *Store) countOf(user string) int {
	n := 0
	for _, x := range s.m {
		if x.Owner == user {
			n++
		}
	}
	return n
}

// get returns the subscription if w may read it (lock held).
func (s *Store) get(w Who, id string) (*Sub, error) {
	x, ok := s.m[id]
	if !ok || !x.CanRead(w) {
		return nil, ErrNotFound
	}
	return x, nil
}

// Get returns a subscription w may read.
func (s *Store) Get(w Who, id string) (Sub, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	x, err := s.get(w, id)
	if err != nil {
		return Sub{}, err
	}
	return x.clone(), nil
}

// List returns the subscriptions w may read, by name.
func (s *Store) List(w Who) []Sub {
	s.mu.RLock()
	out := []Sub{}
	for _, x := range s.m {
		if x.CanRead(w) {
			out = append(out, x.clone())
		}
	}
	s.mu.RUnlock()
	Sort(out)
	return out
}

// Sort orders subscriptions by name (case and accents ignored).
func Sort(list []Sub) {
	sort.SliceStable(list, func(i, j int) bool {
		if a, b := Fold(list[i].Name), Fold(list[j].Name); a != b {
			return a < b
		}
		return list[i].ID < list[j].ID
	})
}

// commit saves next in place of x (lock held).
func (s *Store) commit(x *Sub, next Sub, by string) (Sub, error) {
	next.Rev++
	next.Updated, next.UpdatedBy = s.now(), by
	if err := s.save(&next); err != nil {
		return Sub{}, err
	}
	*x = next
	return next.clone(), nil
}

// Update changes a subscription w may edit; baseRev is the revision the
// editor started from (0: no check).
func (s *Store) Update(w Who, id string, baseRev int, in Input) (Sub, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.get(w, id)
	if err != nil {
		return Sub{}, err
	}
	if !x.CanEdit(w) {
		return Sub{}, ErrReadOnly
	}
	if baseRev != 0 && baseRev != x.Rev {
		return Sub{}, ErrConflict
	}
	next := x.clone()
	if err := in.apply(&next); err != nil {
		return Sub{}, err
	}
	return s.commit(x, next, w.User)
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

// SetShare sets who else sees the subscription (owner only). Users and
// groups must have been checked by the caller.
func (s *Store) SetShare(w Who, id string, sh Share) (Sub, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.get(w, id)
	if err != nil {
		return Sub{}, err
	}
	if !x.Owns(w) {
		return Sub{}, ErrOwner
	}
	sh.Users = slices.DeleteFunc(dedupe(sh.Users), func(u string) bool { return u == x.Owner })
	sh.Groups = dedupe(sh.Groups)
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Sub{}, invalid("shared with too many accounts and groups (%d at most)", MaxShare)
	}
	if len(sh.Users)+len(sh.Groups) == 0 {
		sh.Edit = false
	}
	next := x.clone()
	next.Share = sh
	return s.commit(x, next, w.User)
}

// Delete removes a subscription (owner only).
func (s *Store) Delete(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.get(w, id)
	if err != nil {
		return err
	}
	if !x.Owns(w) {
		return ErrOwner
	}
	delete(s.m, id)
	if err := s.save(nil); err != nil {
		s.m[id] = x
		return err
	}
	return nil
}

// ForgetUser removes the subscriptions of a deleted account and takes it
// out of the ones shared with it.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for id, x := range s.m {
		if x.Owner == user {
			delete(s.m, id)
			changed = true
			continue
		}
		if slices.Contains(x.Share.Users, user) {
			x.Share.Users = slices.DeleteFunc(x.Share.Users, func(u string) bool { return u == user })
			if !x.Shared() {
				x.Share.Edit = false
			}
			changed = true
		}
	}
	if changed {
		_ = s.save(nil)
	}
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

// Reminder kinds.
const (
	RemindRenewal = "renewal"
	RemindCommit  = "commitment"
)

// Reminder is a reminder to send.
type Reminder struct {
	Sub  Sub
	Kind string // RemindRenewal | RemindCommit
	Day  string // the renewal or the end of the commitment
	Days int    // days left
}

// Due returns the reminders to send today: a renewal within its reminder
// delay, an end of commitment within CommitRemind days; each once.
func (s *Store) Due(today time.Time) []Reminder {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Reminder{}
	for _, x := range s.m {
		if x.RemindDays < 0 || !x.Active(today) {
			continue
		}
		if r := x.Remind(); r > 0 {
			if next := x.NextRenewal(today); next != "" && next != x.RemindedRenewal {
				if d, _ := DaysTo(next, today); d >= 0 && d <= r {
					out = append(out, Reminder{Sub: x.clone(), Kind: RemindRenewal, Day: next, Days: d})
				}
			}
		}
		if x.CommitmentEnd != "" && x.CommitmentEnd != x.RemindedCommit && x.Ends == "" {
			if d, ok := DaysTo(x.CommitmentEnd, today); ok && d >= 0 && d <= CommitRemind {
				out = append(out, Reminder{Sub: x.clone(), Kind: RemindCommit, Day: x.CommitmentEnd, Days: d})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Day != out[j].Day {
			return out[i].Day < out[j].Day
		}
		return out[i].Sub.ID < out[j].Sub.ID
	})
	return out
}

// MarkReminded notes that the reminder r was sent.
func (s *Store) MarkReminded(r Reminder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, ok := s.m[r.Sub.ID]
	if !ok {
		return
	}
	switch r.Kind {
	case RemindRenewal:
		x.RemindedRenewal = r.Day
	case RemindCommit:
		if x.CommitmentEnd != r.Day {
			return
		}
		x.RemindedCommit = r.Day
	}
	_ = s.save(nil)
}

// Count is the number of subscriptions on the NAS.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}

// All returns every subscription (configuration backup), sorted.
func (s *Store) All() []Sub {
	s.mu.RLock()
	out := make([]Sub, 0, len(s.m))
	for _, x := range s.m {
		out = append(out, x.clone())
	}
	s.mu.RUnlock()
	Sort(out)
	return out
}

// Has reports whether a subscription exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.m[id]
	return ok
}

// Import adds a subscription from a configuration backup; an existing one
// is left as it is.
func (s *Store) Import(x Sub) error {
	if !idRe.MatchString(x.ID) || x.Owner == "" {
		return invalid("invalid subscription")
	}
	c := x.clone()
	// Every value checked again, as if typed.
	if _, err := CleanURL(c.URL); err != nil {
		x.URL = ""
	}
	in := Input{Name: &x.Name, Category: &x.Category, Price: &x.Price, Currency: &x.Currency, Period: &x.Period, Renewal: &x.Renewal,
		CommitmentEnd: &x.CommitmentEnd, Ends: &x.Ends, RemindDays: &x.RemindDays, PaidWith: &x.PaidWith, URL: &x.URL, Notes: &x.Notes}
	if err := in.apply(&c); err != nil {
		return err
	}
	if c.Rev < 1 {
		c.Rev = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[c.ID]; ok {
		return nil
	}
	if len(s.m) >= MaxTotal {
		return ErrTooMany
	}
	if err := s.save(&c); err != nil {
		return err
	}
	s.m[c.ID] = &c
	return nil
}
