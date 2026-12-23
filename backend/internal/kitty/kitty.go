// Package kitty keeps the shared expenses of the Kitty app: groups (a trip,
// flatmates…) with their participants, the expenses each one paid and for
// whom, the balances and the fewest transfers to settle up. It only keeps
// accounts: no money is ever moved.
//
// Amounts are whole hundredths of their currency (cents). A group has one
// main currency; an expense in another currency is converted with the rate
// the group set by hand for it.
//
// Every group is one file under the data folder, readable by root only:
//
//	<dir>/<id>.json
//
// Groups are reached through the API, which checks who may read or change
// each one: its owner, the accounts and groups it is shared with, and the
// NAS accounts that take part in it.
package kitty

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
	MaxName     = 80  // characters of a group or participant name
	MaxTitle    = 120 // characters of an expense
	MaxNote     = 1000
	MaxMembers  = 50
	MaxExpenses = 10000 // per group
	MaxGroups   = 2000  // on the NAS
	MaxOwned    = 200   // per account
	MaxShare    = 100   // accounts and groups a group is shared with
	MaxRates    = 50
	MaxAmount   = 100_000_000_000 // cents (one billion units)
	MaxWeight   = 1000            // parts of a "shares" split
	MaxRate     = 1_000_000.0
)

var (
	ErrNotFound = errors.New("group not found")
	ErrReadOnly = errors.New("this group is shared with you read only")
	ErrOwner    = errors.New("only the owner of the group can do this")
	ErrTooMany  = errors.New("too many groups")
	ErrNoExp    = errors.New("expense not found")
)

// ValidationError is an invalid input (said to the user as is).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// Share says who the group is shared with, besides its owner and the
// accounts taking part.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	// Edit: they can add and change expenses (otherwise they only read).
	Edit bool `json:"edit,omitempty"`
}

// Member is a participant: a NAS account or just a name (a friend
// without an account).
type Member struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	User string `json:"user,omitempty"`
}

// Part is one participant's part of an expense: a weight for a "shares"
// split, an amount in cents (of the expense's currency) for "amounts",
// ignored for "equal".
type Part struct {
	Member string `json:"member"`
	Value  int64  `json:"value,omitempty"`
}

// Split modes.
const (
	SplitEqual   = "equal"
	SplitShares  = "shares"
	SplitAmounts = "amounts"
)

// Kinds of entries.
const (
	KindExpense  = "expense"
	KindTransfer = "transfer" // money given back: PaidBy gave Amount to the one member of For
)

// Expense is an entry of a group: an expense paid by one participant for
// some of them, or a repayment from one participant to another.
type Expense struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	Date     string `json:"date"` // YYYY-MM-DD
	PaidBy   string `json:"paidBy"`
	Amount   int64  `json:"amount"` // cents of Currency
	Currency string `json:"currency"`
	Split    string `json:"split"`
	For      []Part `json:"for"`
	Note     string `json:"note,omitempty"`
	// Created/By: who wrote it and when; Updated/UpdatedBy: the last change.
	Created   time.Time `json:"created"`
	By        string    `json:"by"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
}

// Group is a kitty as stored.
type Group struct {
	ID       string `json:"id"`
	Owner    string `json:"owner"`
	Name     string `json:"name"`
	Currency string `json:"currency"`
	// Rates: what one unit of another currency is worth in Currency, set
	// by hand ("1 USD = 0.92 EUR" is Rates["USD"] = 0.92).
	Rates    map[string]float64 `json:"rates,omitempty"`
	Members  []Member           `json:"members"`
	Expenses []Expense          `json:"expenses"`
	Share    Share              `json:"share"`
	// Closed: settled and put away (read only until reopened).
	Closed  bool      `json:"closed,omitempty"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	// next: counter of the short member/expense IDs.
	Next int `json:"next"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns reports whether w owns g.
func (g *Group) Owns(w Who) bool { return w.User != "" && g.Owner == w.User }

// Takes reports whether w is a participant of g (a member linked to its account).
func (g *Group) Takes(w Who) bool {
	return w.User != "" && slices.ContainsFunc(g.Members, func(m Member) bool { return m.User == w.User })
}

func (g *Group) sharedWith(w Who) bool {
	if w.User == "" {
		return false
	}
	if slices.Contains(g.Share.Users, w.User) {
		return true
	}
	for _, x := range g.Share.Groups {
		if slices.Contains(w.Groups, x) {
			return true
		}
	}
	return false
}

// CanRead reports whether w may see g.
func (g *Group) CanRead(w Who) bool { return g.Owns(w) || g.Takes(w) || g.sharedWith(w) }

// CanEdit reports whether w may add and change the expenses of g: its
// owner, the participants with an account, and those it is shared with for
// editing. A closed group is read only.
func (g *Group) CanEdit(w Who) bool {
	if g.Closed {
		return false
	}
	return g.Owns(w) || g.Takes(w) || (g.Share.Edit && g.sharedWith(w))
}

// Shared reports whether the group is shared with anyone.
func (g *Group) Shared() bool { return len(g.Share.Users)+len(g.Share.Groups) > 0 }

// Member returns the participant with this ID.
func (g *Group) Member(id string) *Member {
	for i := range g.Members {
		if g.Members[i].ID == id {
			return &g.Members[i]
		}
	}
	return nil
}

// MemberOf returns the participant linked to an account.
func (g *Group) MemberOf(user string) *Member {
	for i := range g.Members {
		if user != "" && g.Members[i].User == user {
			return &g.Members[i]
		}
	}
	return nil
}

func (g *Group) clone() Group {
	c := *g
	c.Rates = make(map[string]float64, len(g.Rates))
	for k, v := range g.Rates {
		c.Rates[k] = v
	}
	c.Members = slices.Clone(g.Members)
	c.Expenses = make([]Expense, len(g.Expenses))
	for i, e := range g.Expenses {
		e.For = slices.Clone(e.For)
		c.Expenses[i] = e
	}
	c.Share.Users = slices.Clone(g.Share.Users)
	c.Share.Groups = slices.Clone(g.Share.Groups)
	return c
}

// Store holds the groups of the NAS.
type Store struct {
	dir string
	mu  sync.RWMutex
	m   map[string]*Group
	now func() time.Time
}

var (
	idRe       = regexp.MustCompile(`^[a-z0-9]{16}$`)
	currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)
	dateRe     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	memberRe   = regexp.MustCompile(`^m[0-9]{1,6}$`)
	expenseRe  = regexp.MustCompile(`^e[0-9]{1,6}$`)
)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open loads the groups kept in dir (created if missing).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, m: map[string]*Group{}, now: time.Now}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if e.IsDir() || !ok || !idRe.MatchString(id) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var g Group
		if json.Unmarshal(b, &g) != nil || g.ID != id || g.Owner == "" {
			continue
		}
		if g.Expenses == nil {
			g.Expenses = []Expense{}
		}
		s.m[g.ID] = &g
	}
	return s, nil
}

func (s *Store) save(g *Group) error {
	b, err := json.Marshal(g)
	if err != nil {
		return err
	}
	p := filepath.Join(s.dir, g.ID+".json")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// cleanLine keeps one line of plain text: no control characters.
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

func (g *Group) nextID(prefix string) string {
	g.Next++
	return fmt.Sprintf("%s%d", prefix, g.Next)
}

// Settings are the fields of a group set by its editors (nil: unchanged).
type Settings struct {
	Name     *string             `json:"name"`
	Currency *string             `json:"currency"`
	Rates    *map[string]float64 `json:"rates"`
}

func (in Settings) apply(g *Group) error {
	if in.Name != nil {
		n := cleanLine(*in.Name)
		if n == "" {
			return invalid("give the group a name")
		}
		if utf8.RuneCountInString(n) > MaxName {
			return invalid("the name is too long (%d characters at most)", MaxName)
		}
		g.Name = n
	}
	if in.Currency != nil {
		c := strings.ToUpper(strings.TrimSpace(*in.Currency))
		if !currencyRe.MatchString(c) {
			return invalid("unknown currency: %s", c)
		}
		if c != g.Currency && len(g.Expenses) > 0 {
			return invalid("the main currency cannot change once there are expenses")
		}
		g.Currency = c
	}
	if in.Rates != nil {
		if len(*in.Rates) > MaxRates {
			return invalid("too many currencies (%d at most)", MaxRates)
		}
		rates := map[string]float64{}
		for k, v := range *in.Rates {
			c := strings.ToUpper(strings.TrimSpace(k))
			if !currencyRe.MatchString(c) {
				return invalid("unknown currency: %s", c)
			}
			if c == g.Currency {
				continue
			}
			if !(v > 0) || v > MaxRate || math.IsInf(v, 0) {
				return invalid("the rate of %s must be a number above 0", c)
			}
			rates[c] = v
		}
		g.Rates = rates
	}
	for _, e := range g.Expenses {
		if e.Currency != g.Currency && g.Rates[e.Currency] == 0 {
			return invalid("some expenses are in %s: keep its rate", e.Currency)
		}
	}
	return nil
}

// MemberInput is a participant sent by the editors (User: an existing
// account, checked by the caller, or empty).
type MemberInput struct {
	Name string `json:"name"`
	User string `json:"user"`
}

func (g *Group) checkMember(id string, in MemberInput) (Member, error) {
	m := Member{ID: id, Name: cleanLine(in.Name), User: strings.TrimSpace(in.User)}
	if m.Name == "" {
		m.Name = m.User
	}
	if m.Name == "" {
		return m, invalid("give the participant a name")
	}
	if utf8.RuneCountInString(m.Name) > MaxName {
		return m, invalid("the name is too long (%d characters at most)", MaxName)
	}
	for _, o := range g.Members {
		if o.ID == id {
			continue
		}
		if strings.EqualFold(o.Name, m.Name) {
			return m, invalid("%s is already in the group", m.Name)
		}
		if m.User != "" && o.User == m.User {
			return m, invalid("the account %s is already in the group", m.User)
		}
	}
	return m, nil
}

// Create makes a group owned by w with its first participants; w takes
// part too (as ownerName) unless one of them is already its account.
func (s *Store) Create(w Who, ownerName string, in Settings, members []MemberInput) (Group, error) {
	if w.User == "" {
		return Group{}, ErrOwner
	}
	now := s.now()
	g := &Group{ID: newID(), Owner: w.User, Currency: "EUR", Rates: map[string]float64{}, Members: []Member{}, Expenses: []Expense{}, Created: now, Updated: now}
	if in.Name == nil {
		return Group{}, invalid("give the group a name")
	}
	if err := in.apply(g); err != nil {
		return Group{}, err
	}
	if !slices.ContainsFunc(members, func(m MemberInput) bool { return m.User == w.User }) {
		members = append([]MemberInput{{Name: ownerName, User: w.User}}, members...)
	}
	if len(members) > MaxMembers {
		return Group{}, invalid("too many participants (%d at most)", MaxMembers)
	}
	for _, mi := range members {
		if cleanLine(mi.Name) == "" && mi.User == "" {
			continue
		}
		m, err := g.checkMember(g.nextID("m"), mi)
		if err != nil {
			return Group{}, err
		}
		g.Members = append(g.Members, m)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.m) >= MaxGroups {
		return Group{}, ErrTooMany
	}
	owned := 0
	for _, o := range s.m {
		if o.Owner == w.User {
			owned++
		}
	}
	if owned >= MaxOwned {
		return Group{}, ErrTooMany
	}
	if err := s.save(g); err != nil {
		return Group{}, err
	}
	s.m[g.ID] = g
	return g.clone(), nil
}

func (s *Store) get(w Who, id string) (*Group, error) {
	g := s.m[id]
	if g == nil || !g.CanRead(w) {
		return nil, ErrNotFound
	}
	return g, nil
}

// Get returns a group w may read.
func (s *Store) Get(w Who, id string) (Group, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	g, err := s.get(w, id)
	if err != nil {
		return Group{}, err
	}
	return g.clone(), nil
}

// List returns the groups w may read: open ones first, the latest changed first.
func (s *Store) List(w Who) []Group {
	s.mu.RLock()
	out := []Group{}
	for _, g := range s.m {
		if g.CanRead(w) {
			out = append(out, g.clone())
		}
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Closed != out[j].Closed {
			return !out[i].Closed
		}
		if !out[i].Updated.Equal(out[j].Updated) {
			return out[i].Updated.After(out[j].Updated)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// change runs f on a group w may edit and saves it; the group is left as
// it was when f fails.
func (s *Store) change(w Who, id string, f func(g *Group) error) (Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.get(w, id)
	if err != nil {
		return Group{}, err
	}
	if !cur.CanEdit(w) {
		if cur.Closed && (cur.Owns(w) || cur.Takes(w) || cur.Share.Edit) {
			return Group{}, invalid("this group is closed: reopen it first")
		}
		return Group{}, ErrReadOnly
	}
	g := cur.clone()
	if err := f(&g); err != nil {
		return Group{}, err
	}
	g.Updated = s.now()
	if err := s.save(&g); err != nil {
		return Group{}, err
	}
	s.m[id] = &g
	return g.clone(), nil
}

// Update changes the name, main currency and rates of a group.
func (s *Store) Update(w Who, id string, in Settings) (Group, error) {
	return s.change(w, id, func(g *Group) error { return in.apply(g) })
}

// AddMember adds a participant.
func (s *Store) AddMember(w Who, id string, in MemberInput) (Group, error) {
	return s.change(w, id, func(g *Group) error {
		if len(g.Members) >= MaxMembers {
			return invalid("too many participants (%d at most)", MaxMembers)
		}
		m, err := g.checkMember(g.nextID("m"), in)
		if err != nil {
			return err
		}
		g.Members = append(g.Members, m)
		return nil
	})
}

// UpdateMember renames a participant or links it to an account.
func (s *Store) UpdateMember(w Who, id, mid string, in MemberInput) (Group, error) {
	return s.change(w, id, func(g *Group) error {
		cur := g.Member(mid)
		if cur == nil {
			return invalid("unknown participant")
		}
		m, err := g.checkMember(mid, in)
		if err != nil {
			return err
		}
		// Nobody takes the owner out of their own group.
		if cur.User == g.Owner && m.User != g.Owner {
			return invalid("the owner of the group stays linked to their account")
		}
		*cur = m
		return nil
	})
}

// RemoveMember takes out a participant without any expense.
func (s *Store) RemoveMember(w Who, id, mid string) (Group, error) {
	return s.change(w, id, func(g *Group) error {
		m := g.Member(mid)
		if m == nil {
			return invalid("unknown participant")
		}
		if m.User == g.Owner {
			return invalid("the owner of the group stays in it")
		}
		for _, e := range g.Expenses {
			if e.PaidBy == mid || slices.ContainsFunc(e.For, func(p Part) bool { return p.Member == mid }) {
				return invalid("%s has expenses in the group: change or delete them first", m.Name)
			}
		}
		g.Members = slices.DeleteFunc(g.Members, func(x Member) bool { return x.ID == mid })
		return nil
	})
}

// ExpenseInput is an expense sent by the editors.
type ExpenseInput struct {
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	Date     string `json:"date"`
	PaidBy   string `json:"paidBy"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	Split    string `json:"split"`
	For      []Part `json:"for"`
	Note     string `json:"note"`
}

func (g *Group) checkExpense(in ExpenseInput) (Expense, error) {
	e := Expense{Kind: in.Kind, Title: cleanLine(in.Title), Date: strings.TrimSpace(in.Date), PaidBy: in.PaidBy, Amount: in.Amount,
		Currency: strings.ToUpper(strings.TrimSpace(in.Currency)), Split: in.Split, Note: cleanText(in.Note)}
	if e.Kind == "" {
		e.Kind = KindExpense
	}
	if e.Kind != KindExpense && e.Kind != KindTransfer {
		return e, invalid("unknown kind of entry")
	}
	if utf8.RuneCountInString(e.Title) > MaxTitle {
		return e, invalid("the description is too long (%d characters at most)", MaxTitle)
	}
	if utf8.RuneCountInString(e.Note) > MaxNote {
		return e, invalid("the note is too long (%d characters at most)", MaxNote)
	}
	if e.Kind == KindExpense && e.Title == "" {
		return e, invalid("say what the expense was for")
	}
	if _, err := time.Parse("2006-01-02", e.Date); err != nil || !dateRe.MatchString(e.Date) {
		return e, invalid("invalid date")
	}
	if e.Amount <= 0 || e.Amount > MaxAmount {
		return e, invalid("the amount must be above 0")
	}
	if e.Currency == "" {
		e.Currency = g.Currency
	}
	if !currencyRe.MatchString(e.Currency) {
		return e, invalid("unknown currency: %s", e.Currency)
	}
	if e.Currency != g.Currency && g.Rates[e.Currency] == 0 {
		return e, invalid("set the rate of %s in the group first", e.Currency)
	}
	if g.Member(e.PaidBy) == nil {
		return e, invalid("say who paid")
	}
	seen := map[string]bool{}
	for _, p := range in.For {
		if g.Member(p.Member) == nil {
			return e, invalid("unknown participant")
		}
		if seen[p.Member] {
			continue
		}
		seen[p.Member] = true
		e.For = append(e.For, p)
	}
	if len(e.For) == 0 {
		return e, invalid("say who the expense was for")
	}
	if e.Kind == KindTransfer {
		if len(e.For) != 1 || e.For[0].Member == e.PaidBy {
			return e, invalid("a repayment goes from one participant to another")
		}
		e.Split = SplitEqual
	}
	if e.Split == "" {
		e.Split = SplitEqual
	}
	switch e.Split {
	case SplitEqual:
		for i := range e.For {
			e.For[i].Value = 0
		}
	case SplitShares:
		for _, p := range e.For {
			if p.Value < 0 || p.Value > MaxWeight {
				return e, invalid("parts go from 0 to %d", MaxWeight)
			}
		}
		e.For = slices.DeleteFunc(e.For, func(p Part) bool { return p.Value == 0 })
		if len(e.For) == 0 {
			return e, invalid("say who the expense was for")
		}
	case SplitAmounts:
		var sum int64
		for _, p := range e.For {
			if p.Value < 0 || p.Value > MaxAmount {
				return e, invalid("the amount must be above 0")
			}
			sum += p.Value
		}
		if sum != e.Amount {
			return e, invalid("the amounts of each one must add up to the total")
		}
		e.For = slices.DeleteFunc(e.For, func(p Part) bool { return p.Value == 0 })
	default:
		return e, invalid("unknown way to split")
	}
	return e, nil
}

// AddExpense adds an expense (or a repayment).
func (s *Store) AddExpense(w Who, id string, in ExpenseInput) (Group, Expense, error) {
	var out Expense
	g, err := s.change(w, id, func(g *Group) error {
		if len(g.Expenses) >= MaxExpenses {
			return invalid("too many expenses in this group (%d at most)", MaxExpenses)
		}
		e, err := g.checkExpense(in)
		if err != nil {
			return err
		}
		now := s.now()
		e.ID, e.Created, e.By, e.Updated, e.UpdatedBy = g.nextID("e"), now, w.User, now, w.User
		g.Expenses = append(g.Expenses, e)
		out = e
		return nil
	})
	return g, out, err
}

// UpdateExpense replaces an expense.
func (s *Store) UpdateExpense(w Who, id, eid string, in ExpenseInput) (Group, error) {
	return s.change(w, id, func(g *Group) error {
		i := slices.IndexFunc(g.Expenses, func(e Expense) bool { return e.ID == eid })
		if i < 0 {
			return ErrNoExp
		}
		e, err := g.checkExpense(in)
		if err != nil {
			return err
		}
		old := g.Expenses[i]
		e.ID, e.Created, e.By, e.Updated, e.UpdatedBy = old.ID, old.Created, old.By, s.now(), w.User
		g.Expenses[i] = e
		return nil
	})
}

// DeleteExpense removes an expense.
func (s *Store) DeleteExpense(w Who, id, eid string) (Group, Expense, error) {
	var out Expense
	g, err := s.change(w, id, func(g *Group) error {
		i := slices.IndexFunc(g.Expenses, func(e Expense) bool { return e.ID == eid })
		if i < 0 {
			return ErrNoExp
		}
		out = g.Expenses[i]
		g.Expenses = slices.Delete(g.Expenses, i, i+1)
		return nil
	})
	return g, out, err
}

// owned runs f on a group w owns and saves it.
func (s *Store) owned(w Who, id string, f func(g *Group) error) (Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.get(w, id)
	if err != nil {
		return Group{}, err
	}
	if !cur.Owns(w) {
		return Group{}, ErrOwner
	}
	g := cur.clone()
	if err := f(&g); err != nil {
		return Group{}, err
	}
	g.Updated = s.now()
	if err := s.save(&g); err != nil {
		return Group{}, err
	}
	s.m[id] = &g
	return g.clone(), nil
}

// SetShare replaces who the group is shared with (owner only; the caller
// checks that the accounts and groups exist).
func (s *Store) SetShare(w Who, id string, sh Share) (Group, error) {
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Group{}, invalid("shared with too many accounts")
	}
	return s.owned(w, id, func(g *Group) error {
		g.Share = Share{Users: dedupe(slices.DeleteFunc(slices.Clone(sh.Users), func(u string) bool { return u == g.Owner })), Groups: dedupe(sh.Groups), Edit: sh.Edit}
		if !g.Shared() {
			g.Share.Edit = false
		}
		return nil
	})
}

// SetClosed closes a settled group (read only) or reopens it (owner only).
func (s *Store) SetClosed(w Who, id string, closed bool) (Group, error) {
	return s.owned(w, id, func(g *Group) error { g.Closed = closed; return nil })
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

// Delete removes a group (owner only).
func (s *Store) Delete(w Who, id string) (Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.get(w, id)
	if err != nil {
		return Group{}, err
	}
	if !g.Owns(w) {
		return Group{}, ErrOwner
	}
	if err := os.Remove(filepath.Join(s.dir, id+".json")); err != nil && !os.IsNotExist(err) {
		return Group{}, err
	}
	delete(s.m, id)
	return g.clone(), nil
}

// ForgetUser handles a deleted account: its participants keep their name
// (the accounts stay right) but lose the link; a group it owned goes to
// another participant with an account, or is deleted when nobody else
// can reach it.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, g := range s.m {
		touched := false
		for i := range g.Members {
			if g.Members[i].User == user {
				g.Members[i].User = ""
				touched = true
			}
		}
		if slices.Contains(g.Share.Users, user) {
			g.Share.Users = slices.DeleteFunc(g.Share.Users, func(u string) bool { return u == user })
			touched = true
		}
		if g.Owner == user {
			heir := ""
			for _, m := range g.Members {
				if m.User != "" {
					heir = m.User
					break
				}
			}
			if heir == "" && len(g.Share.Users) > 0 {
				heir = g.Share.Users[0]
			}
			if heir == "" {
				delete(s.m, id)
				_ = os.Remove(filepath.Join(s.dir, id+".json"))
				continue
			}
			g.Owner = heir
			g.Share.Users = slices.DeleteFunc(g.Share.Users, func(u string) bool { return u == heir })
			touched = true
		}
		if !g.Shared() {
			g.Share.Edit = false
		}
		if touched {
			_ = s.save(g)
		}
	}
}

// Count is the number of groups kept.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}

// All returns every group, oldest first (for the configuration backup).
func (s *Store) All() []Group {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Group, 0, len(s.m))
	for _, g := range s.m {
		out = append(out, g.clone())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// Has reports whether a group with this ID exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.m[id] != nil
}

// Import adds a group from a backup as it was, after checking it (an
// existing ID is left alone).
func (s *Store) Import(in Group) error {
	if !idRe.MatchString(in.ID) || in.Owner == "" {
		return invalid("invalid group")
	}
	name := in.Name
	g := &Group{ID: in.ID, Owner: in.Owner, Currency: "EUR", Rates: map[string]float64{}, Members: []Member{}, Expenses: []Expense{},
		Closed: in.Closed, Created: in.Created, Updated: in.Updated, Next: in.Next}
	cur := in.Currency
	rates := in.Rates
	if rates == nil {
		rates = map[string]float64{}
	}
	if err := (Settings{Name: &name, Currency: &cur, Rates: &rates}).apply(g); err != nil {
		return err
	}
	if len(in.Members) > MaxMembers || len(in.Expenses) > MaxExpenses {
		return invalid("invalid group")
	}
	for _, m := range in.Members {
		if !memberRe.MatchString(m.ID) || g.Member(m.ID) != nil {
			return invalid("invalid group")
		}
		c, err := g.checkMember(m.ID, MemberInput{Name: m.Name, User: m.User})
		if err != nil {
			return err
		}
		g.Members = append(g.Members, c)
	}
	for _, e := range in.Expenses {
		c, err := g.checkExpense(ExpenseInput{Kind: e.Kind, Title: e.Title, Date: e.Date, PaidBy: e.PaidBy, Amount: e.Amount, Currency: e.Currency, Split: e.Split, For: e.For, Note: e.Note})
		if err != nil {
			return err
		}
		if !expenseRe.MatchString(e.ID) || slices.ContainsFunc(g.Expenses, func(x Expense) bool { return x.ID == e.ID }) {
			return invalid("invalid group")
		}
		c.ID, c.Created, c.By, c.Updated, c.UpdatedBy = e.ID, e.Created, e.By, e.Updated, e.UpdatedBy
		g.Expenses = append(g.Expenses, c)
	}
	// IDs made later must not collide with the imported ones.
	g.Next = max(g.Next, len(g.Members)+len(g.Expenses))
	for _, m := range g.Members {
		var n int
		if _, err := fmt.Sscanf(m.ID, "m%d", &n); err == nil {
			g.Next = max(g.Next, n)
		}
	}
	for _, e := range g.Expenses {
		var n int
		if _, err := fmt.Sscanf(e.ID, "e%d", &n); err == nil {
			g.Next = max(g.Next, n)
		}
	}
	if len(in.Share.Users)+len(in.Share.Groups) > MaxShare {
		return invalid("shared with too many accounts")
	}
	g.Share = Share{Users: dedupe(in.Share.Users), Groups: dedupe(in.Share.Groups), Edit: in.Share.Edit}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[g.ID] != nil {
		return nil
	}
	if len(s.m) >= MaxGroups {
		return ErrTooMany
	}
	if err := s.save(g); err != nil {
		return err
	}
	s.m[g.ID] = g
	return nil
}
