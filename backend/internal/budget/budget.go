// Package budget keeps the household budgets of the Budget app: plain
// tracking of the family's money, never advice and never a bank connection.
//
// A budget ("book") belongs to an account and can be shared with people or
// groups (read only, or with changes). It holds its bank accounts (only a
// name: no bank number, no credential), its categories with their rules,
// the recurring expenses to expect, the transactions typed in or imported
// from bank statements (CSV, OFX, QIF: see import.go) and the list of those
// imports, each of which can be undone.
//
// Every budget is one JSON file, readable by root only:
//
//	<dir>/<id>.json
//
// Amounts are in cents (negative: money going out).
package budget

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

// Limits of a budget.
const (
	MaxBooks      = 20 // budgets owned by one account
	MaxName       = 60 // characters of a name (budget, account, category)
	MaxLabel      = 200
	MaxNote       = 500
	MaxAccounts   = 30
	MaxCategories = 100
	MaxRules      = 500
	MaxRecurring  = 200
	MaxTx         = 100000 // transactions of one budget
	MaxImports    = 200    // imports remembered (older ones can no longer be undone)
	MaxShare      = 100
	// MaxAmount: 10 billion in cents, far above any household amount.
	MaxAmount = 1_000_000_000_000
)

var (
	ErrNotFound = errors.New("budget not found")
	ErrReadOnly = errors.New("this budget is shared with you read only")
	ErrOwner    = errors.New("only the owner of the budget can do this")
	ErrTooMany  = errors.New("too many budgets")
	ErrItem     = errors.New("item not found in this budget")
)

// ValidationError is a refused input, with a message for the person.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// Share says who the budget is shared with, besides its owner.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	// Edit: they can import, classify and change it (otherwise they read).
	Edit bool `json:"edit,omitempty"`
}

// Account is a bank account (or cash, savings…), by its name only.
type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind: "current", "savings" or "cash".
	Kind string `json:"kind"`
	// Opening: the balance before the first transaction kept here.
	Opening int64 `json:"opening"`
}

// Category groups transactions (groceries, housing…).
type Category struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	// Income: money coming in (salary…); otherwise an expense category.
	Income bool `json:"income,omitempty"`
	// Limit: the amount planned per month, in cents (0: none).
	Limit int64 `json:"limit,omitempty"`
	// Key: the default category it was made from ("groceries"…).
	Key string `json:"key,omitempty"`
}

// Rule puts a transaction whose label holds Match in a category.
type Rule struct {
	ID       string `json:"id"`
	Match    string `json:"match"`
	Category string `json:"category"`
	// Sign: -1 expenses only, 1 income only, 0 both.
	Sign int `json:"sign,omitempty"`
	// Default: made with the budget (not by someone).
	Default bool `json:"default,omitempty"`
}

// Recurring is an expense (or income) expected at a regular interval.
type Recurring struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Amount   int64  `json:"amount"`
	Category string `json:"category,omitempty"`
	Account  string `json:"account,omitempty"`
	// Every: "week", "month", "quarter" or "year".
	Every string `json:"every"`
	// Start: the first date it is due (YYYY-MM-DD).
	Start string `json:"start"`
	// Match: text of the bank label that recognises it as paid (the label
	// when empty).
	Match string `json:"match,omitempty"`
}

// Tx is a transaction.
type Tx struct {
	ID      string `json:"id"`
	Account string `json:"account"`
	Date    string `json:"date"` // YYYY-MM-DD
	Amount  int64  `json:"amount"`
	Label   string `json:"label"`
	Note    string `json:"note,omitempty"`
	// Category: "" while not classified.
	Category string `json:"category,omitempty"`
	// Auto: classified by a rule (a rule run again may change it; a
	// category chosen by someone is never changed by the rules).
	Auto bool `json:"auto,omitempty"`
	// FitID: the bank's own transaction id (OFX), to skip it when imported again.
	FitID string `json:"fitId,omitempty"`
	// Import: the import it came from ("" when typed in).
	Import string `json:"import,omitempty"`
}

// Import is a bank statement imported into the budget.
type Import struct {
	ID      string    `json:"id"`
	Account string    `json:"account"`
	Name    string    `json:"name"`
	Format  string    `json:"format"`
	At      time.Time `json:"at"`
	By      string    `json:"by"`
	Added   int       `json:"added"`
	Skipped int       `json:"skipped"`
}

// Book is a household budget as stored.
type Book struct {
	ID         string      `json:"id"`
	Owner      string      `json:"owner"`
	Name       string      `json:"name"`
	Currency   string      `json:"currency"`
	Share      Share       `json:"share"`
	Accounts   []Account   `json:"accounts"`
	Categories []Category  `json:"categories"`
	Rules      []Rule      `json:"rules"`
	Recurring  []Recurring `json:"recurring"`
	Tx         []Tx        `json:"tx"`
	Imports    []Import    `json:"imports"`
	Created    time.Time   `json:"created"`
	Updated    time.Time   `json:"updated"`
	UpdatedBy  string      `json:"updatedBy"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns: the account owns the budget.
func (b *Book) Owns(w Who) bool { return b.Owner == w.User }

// CanRead: the owner, or someone it is shared with.
func (b *Book) CanRead(w Who) bool {
	if b.Owns(w) || slices.Contains(b.Share.Users, w.User) {
		return true
	}
	for _, g := range b.Share.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// CanEdit: the owner, or someone it is shared with for changes.
func (b *Book) CanEdit(w Who) bool { return b.Owns(w) || (b.Share.Edit && b.CanRead(w)) }

// Shared: someone besides the owner has it.
func (b *Book) Shared() bool { return len(b.Share.Users)+len(b.Share.Groups) > 0 }

// Category returns a category by id (nil when unknown).
func (b *Book) Category(id string) *Category {
	for i := range b.Categories {
		if b.Categories[i].ID == id {
			return &b.Categories[i]
		}
	}
	return nil
}

// Account returns an account by id (nil when unknown).
func (b *Book) Account(id string) *Account {
	for i := range b.Accounts {
		if b.Accounts[i].ID == id {
			return &b.Accounts[i]
		}
	}
	return nil
}

// Balance is the balance of an account: its opening balance and every
// transaction.
func (b *Book) Balance(account string) int64 {
	a := b.Account(account)
	if a == nil {
		return 0
	}
	sum := a.Opening
	for i := range b.Tx {
		if b.Tx[i].Account == account {
			sum += b.Tx[i].Amount
		}
	}
	return sum
}

func (b *Book) clone() Book {
	c := *b
	c.Share.Users = slices.Clone(b.Share.Users)
	c.Share.Groups = slices.Clone(b.Share.Groups)
	c.Accounts = slices.Clone(b.Accounts)
	c.Categories = slices.Clone(b.Categories)
	c.Rules = slices.Clone(b.Rules)
	c.Recurring = slices.Clone(b.Recurring)
	c.Tx = slices.Clone(b.Tx)
	c.Imports = slices.Clone(b.Imports)
	return c
}

// Store keeps the budgets of a data folder.
type Store struct {
	dir   string
	mu    sync.Mutex
	books map[string]*Book
	now   func() time.Time
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

func newID(n int) string {
	b := make([]byte, n/2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open reads the budgets of a folder (created when missing).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, books: map[string]*Book{}, now: time.Now}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !idRe.MatchString(id) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var b Book
		if json.Unmarshal(data, &b) != nil || b.ID != id {
			continue
		}
		s.books[id] = &b
	}
	return s, nil
}

func (s *Store) save(b *Book) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	path := filepath.Join(s.dir, b.ID+".json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// cleanLine trims a one-line text: no control characters, single spaces,
// at most max characters.
func cleanLine(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > max {
		s = strings.TrimSpace(string([]rune(s)[:max]))
	}
	return s
}

// checkName cleans a name; empty is the error to give when there is none.
func checkName(empty, s string) (string, error) {
	n := cleanLine(s, 1000)
	if n == "" {
		return "", invalid("%s", empty)
	}
	if utf8.RuneCountInString(n) > MaxName {
		return "", invalid("the name is too long (%d characters at most)", MaxName)
	}
	return n, nil
}

var currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)

// Create makes a budget for w. With defaults, it gets the usual categories
// and their rules (names: their translations, by key; English otherwise)
// and one current account.
func (s *Store) Create(w Who, name, currency string, defaults bool, names map[string]string) (Book, error) {
	n, err := checkName("the budget needs a name", name)
	if err != nil {
		return Book{}, err
	}
	if currency == "" {
		currency = "EUR"
	}
	if !currencyRe.MatchString(currency) {
		return Book{}, invalid("unknown currency")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	owned := 0
	for _, b := range s.books {
		if b.Owner == w.User {
			owned++
		}
	}
	if owned >= MaxBooks {
		return Book{}, ErrTooMany
	}
	now := s.now().UTC().Truncate(time.Second)
	b := &Book{ID: newID(16), Owner: w.User, Name: n, Currency: currency, Created: now, Updated: now, UpdatedBy: w.User,
		Share: Share{Users: []string{}, Groups: []string{}}, Accounts: []Account{}, Categories: []Category{}, Rules: []Rule{},
		Recurring: []Recurring{}, Tx: []Tx{}, Imports: []Import{}}
	if defaults {
		b.Categories, b.Rules = DefaultCategories(names)
		acc := cleanLine(names["account"], MaxName)
		if acc == "" {
			acc = "Current account"
		}
		b.Accounts = []Account{{ID: newID(10), Name: acc, Kind: "current"}}
	}
	if err := s.save(b); err != nil {
		return Book{}, err
	}
	s.books[b.ID] = b
	return b.clone(), nil
}

func (s *Store) get(w Who, id string) (*Book, error) {
	b := s.books[id]
	if b == nil || !b.CanRead(w) {
		return nil, ErrNotFound
	}
	return b, nil
}

// Get returns a budget w may read.
func (s *Store) Get(w Who, id string) (Book, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.get(w, id)
	if err != nil {
		return Book{}, err
	}
	return b.clone(), nil
}

// List returns the budgets w may read: its own first, then by name.
func (s *Store) List(w Who) []Book {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Book{}
	for _, b := range s.books {
		if b.CanRead(w) {
			out = append(out, b.clone())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Owner == w.User) != (out[j].Owner == w.User) {
			return out[i].Owner == w.User
		}
		if out[i].Name != out[j].Name {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Change applies fn to a budget w may change, then saves it. fn's error
// leaves the budget as it was.
func (s *Store) Change(w Who, id string, owner bool, fn func(b *Book) error) (Book, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.get(w, id)
	if err != nil {
		return Book{}, err
	}
	if owner && !b.Owns(w) {
		return Book{}, ErrOwner
	}
	if !b.CanEdit(w) {
		return Book{}, ErrReadOnly
	}
	c := b.clone()
	if err := fn(&c); err != nil {
		return Book{}, err
	}
	c.Updated = s.now().UTC().Truncate(time.Second)
	c.UpdatedBy = w.User
	if err := s.save(&c); err != nil {
		return Book{}, err
	}
	*b = c
	return c.clone(), nil
}

// Rename changes the name and currency of a budget (owner only).
func (s *Store) Rename(w Who, id, name, currency string) (Book, error) {
	n, err := checkName("the budget needs a name", name)
	if err != nil {
		return Book{}, err
	}
	if currency != "" && !currencyRe.MatchString(currency) {
		return Book{}, invalid("unknown currency")
	}
	return s.Change(w, id, true, func(b *Book) error {
		b.Name = n
		if currency != "" {
			b.Currency = currency
		}
		return nil
	})
}

// SetShare replaces who the budget is shared with (owner only). The names
// are checked by the caller.
func (s *Store) SetShare(w Who, id string, sh Share) (Book, error) {
	sh.Users = dedupe(slices.DeleteFunc(slices.Clone(sh.Users), func(u string) bool { return u == w.User }))
	sh.Groups = dedupe(sh.Groups)
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Book{}, invalid("shared with too many accounts")
	}
	if len(sh.Users)+len(sh.Groups) == 0 {
		sh.Edit = false
	}
	return s.Change(w, id, true, func(b *Book) error { b.Share = sh; return nil })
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

// Delete removes a budget (owner only).
func (s *Store) Delete(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.get(w, id)
	if err != nil {
		return err
	}
	if !b.Owns(w) {
		return ErrOwner
	}
	if err := os.Remove(filepath.Join(s.dir, id+".json")); err != nil && !os.IsNotExist(err) {
		return err
	}
	delete(s.books, id)
	return nil
}

// ForgetUser deletes the budgets of a deleted account and takes it out of
// the others' sharing.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, b := range s.books {
		if b.Owner == user {
			_ = os.Remove(filepath.Join(s.dir, id+".json"))
			delete(s.books, id)
			continue
		}
		if slices.Contains(b.Share.Users, user) {
			b.Share.Users = slices.DeleteFunc(b.Share.Users, func(u string) bool { return u == user })
			_ = s.save(b)
		}
	}
}

// Count is the number of budgets on the NAS.
func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.books)
}

// All returns every budget (configuration backup).
func (s *Store) All() []Book {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Book, 0, len(s.books))
	for _, b := range s.books {
		out = append(out, b.clone())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Has: a budget with this id exists.
func (s *Store) Has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.books[id] != nil
}

// Import adds a budget from a configuration backup (never over one that
// exists).
func (s *Store) Import(b Book) error {
	if !idRe.MatchString(b.ID) || b.Owner == "" {
		return invalid("invalid budget")
	}
	if len(b.Tx) > MaxTx {
		return invalid("too many transactions")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.books[b.ID] != nil {
		return nil
	}
	c := b.clone()
	c.Name = cleanLine(c.Name, MaxName)
	if c.Name == "" {
		c.Name = "Budget"
	}
	if !currencyRe.MatchString(c.Currency) {
		c.Currency = "EUR"
	}
	c.Share.Users, c.Share.Groups = dedupe(c.Share.Users), dedupe(c.Share.Groups)
	if c.Accounts == nil {
		c.Accounts = []Account{}
	}
	if c.Categories == nil {
		c.Categories = []Category{}
	}
	if c.Rules == nil {
		c.Rules = []Rule{}
	}
	if c.Recurring == nil {
		c.Recurring = []Recurring{}
	}
	if c.Tx == nil {
		c.Tx = []Tx{}
	}
	if c.Imports == nil {
		c.Imports = []Import{}
	}
	if err := s.save(&c); err != nil {
		return err
	}
	s.books[c.ID] = &c
	return nil
}
