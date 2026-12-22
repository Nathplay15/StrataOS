// Package lists keeps the family's shopping lists and household tasks:
// lists owned by an account, private or shared with people, a group or
// every account of the NAS, whose items are checked off live (subscribers
// are told of every change), with quantities, and tasks with a due date,
// an assignee, a repetition ("every Tuesday") and a reminder.
//
// Everything is kept in one JSON file under the NAS data directory
// (<dataDir>/lists/lists.json, root only), written atomically; the system
// backup carries it with the rest of /var/lib/strata. Texts are plain
// text: the interface shows them as text, never as HTML.
package lists

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"strataos/internal/sys"
)

// Kinds of list.
const (
	KindShopping = "shopping"
	KindTasks    = "tasks"
)

// Sharing modes.
const (
	SharePrivate = "private"
	SharePeople  = "people"
	ShareGroup   = "group"
	ShareAll     = "all" // every account of the NAS
)

// Limits: family data, but a runaway client must not fill the system disk.
const (
	MaxListsPerOwner = 200
	MaxItems         = 1000
	MaxName          = 80
	MaxText          = 200
	MaxQty           = 30
	MaxNote          = 500
	MaxShareUsers    = 50
	MaxRecent        = 60
	maxFileBytes     = 16 << 20
)

// Share says who besides the owner sees and changes the items of a list.
type Share struct {
	Mode  string   `json:"mode"`
	Users []string `json:"users,omitempty"`
	Group string   `json:"group,omitempty"`
}

// Repeat is the repetition of a task: every N days, weeks (on some days of
// the week, 0 = Sunday) or months (on the same day of the month, the last
// day for a shorter month).
type Repeat struct {
	Unit  string `json:"unit"` // day | week | month
	Every int    `json:"every"`
	Days  []int  `json:"days,omitempty"`
	// MonthDay is the day of the month of a monthly task (from its first due date).
	MonthDay int `json:"monthDay,omitempty"`
}

// Item is a line of a list: a product to buy or a task.
type Item struct {
	ID      string    `json:"id"`
	Text    string    `json:"text"`
	Qty     string    `json:"qty,omitempty"`
	Note    string    `json:"note,omitempty"`
	Done    bool      `json:"done"`
	DoneBy  string    `json:"doneBy,omitempty"`
	DoneAt  time.Time `json:"doneAt,omitzero"`
	AddedBy string    `json:"addedBy,omitempty"`
	Added   time.Time `json:"added"`
	// Tasks: due day (2006-01-02) and time (15:04, optional), repetition,
	// who does it, and whether a reminder is sent.
	Due      string  `json:"due,omitempty"`
	Time     string  `json:"time,omitempty"`
	Repeat   *Repeat `json:"repeat,omitempty"`
	Assignee string  `json:"assignee,omitempty"`
	Remind   bool    `json:"remind,omitempty"`
	// Reminded is the occurrence ("due time") the reminder was sent for.
	Reminded string `json:"reminded,omitempty"`
	// LastDone/LastDoneBy: the last time a repeating task was done (it
	// then moves to its next date instead of staying checked).
	LastDone   time.Time `json:"lastDone,omitzero"`
	LastDoneBy string    `json:"lastDoneBy,omitempty"`
}

// List is a shopping list or a list of household tasks.
type List struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Kind    string    `json:"kind"`
	Owner   string    `json:"owner"`
	Share   Share     `json:"share"`
	TV      bool      `json:"tv,omitempty"` // shown on the TV (read-only)
	Items   []*Item   `json:"items"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	Rev     int64     `json:"rev"`
	// Recent: products checked off before (shopping lists), newest first,
	// offered again when adding.
	Recent []string `json:"recent,omitempty"`
}

// Data is the content of the file.
type Data struct {
	// Off: an administrator turned the app off.
	Off   bool    `json:"off,omitempty"`
	Lists []*List `json:"lists"`
}

// Clone returns a deep copy of a list.
func (l *List) Clone() *List {
	c := *l
	c.Share.Users = slices.Clone(l.Share.Users)
	c.Recent = slices.Clone(l.Recent)
	c.Items = make([]*Item, len(l.Items))
	for i, it := range l.Items {
		x := *it
		if it.Repeat != nil {
			r := *it.Repeat
			r.Days = slices.Clone(it.Repeat.Days)
			x.Repeat = &r
		}
		c.Items[i] = &x
	}
	return &c
}

// Item returns the item of the list with this id, or nil.
func (l *List) Item(id string) *Item {
	for _, it := range l.Items {
		if it.ID == id {
			return it
		}
	}
	return nil
}

// Access tells whether user may see and change the items of the list.
// groups returns the groups of an account (only called for a group share).
func (l *List) Access(user string, groups func(string) []string) bool {
	if user == "" {
		return false
	}
	if l.Owner == user {
		return true
	}
	switch l.Share.Mode {
	case SharePeople:
		return slices.Contains(l.Share.Users, user)
	case ShareGroup:
		return l.Share.Group != "" && groups != nil && slices.Contains(groups(user), l.Share.Group)
	case ShareAll:
		return true
	}
	return false
}

// NewID returns a random identifier.
func NewID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ErrInvalid is returned (wrapped) for a value refused by the checks.
var ErrInvalid = errors.New("invalid")

type invalid string

func (e invalid) Error() string   { return string(e) }
func (e invalid) Is(t error) bool { return t == ErrInvalid }

// Invalid builds a refusal of a value (errors.Is(err, ErrInvalid)).
func Invalid(msg string) error { return invalid(msg) }

// CleanText trims a text, drops control characters (line breaks become
// spaces unless multiline) and refuses it when empty (unless optional) or
// longer than max characters.
func CleanText(s string, max int, optional, multiline bool) (string, error) {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if r == '\n' && multiline {
			return r
		}
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s == "" && !optional {
		return "", Invalid("the text is empty")
	}
	if utf8.RuneCountInString(s) > max {
		return "", Invalid("the text is too long")
	}
	return s, nil
}

// ValidKind checks a kind of list ("" is a shopping list).
func ValidKind(k string) (string, error) {
	switch k {
	case "", KindShopping:
		return KindShopping, nil
	case KindTasks:
		return KindTasks, nil
	}
	return "", Invalid("invalid kind of list")
}

// CheckShare normalizes a share: users exist (exists), without the owner
// and without duplicates; a group is one the owner is a member of.
func CheckShare(sh Share, owner string, exists func(string) bool, ownerGroups []string) (Share, error) {
	switch sh.Mode {
	case "", SharePrivate:
		return Share{Mode: SharePrivate}, nil
	case ShareAll:
		return Share{Mode: ShareAll}, nil
	case SharePeople:
		if len(sh.Users) > MaxShareUsers {
			return Share{}, Invalid("too many people")
		}
		out := Share{Mode: SharePeople, Users: []string{}}
		for _, u := range sh.Users {
			u = strings.TrimSpace(u)
			if u == "" || u == owner || slices.Contains(out.Users, u) {
				continue
			}
			if !exists(u) {
				return Share{}, Invalid("unknown account: " + u)
			}
			out.Users = append(out.Users, u)
		}
		if len(out.Users) == 0 {
			return Share{Mode: SharePrivate}, nil
		}
		slices.Sort(out.Users)
		return out, nil
	case ShareGroup:
		if sh.Group == "" || !slices.Contains(ownerGroups, sh.Group) {
			return Share{}, Invalid("choose a group you are a member of")
		}
		return Share{Mode: ShareGroup, Group: sh.Group}, nil
	}
	return Share{}, Invalid("invalid sharing")
}

// Store is the file of lists, with the subscribers told of changes.
type Store struct {
	path string
	mu   sync.RWMutex
	data Data

	subMu sync.Mutex
	subs  map[chan string]struct{}
}

// Open reads (or starts) the file at path.
func Open(path string) (*Store, error) {
	s := &Store{path: path, subs: map[chan string]struct{}{}}
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(b, &s.data); err != nil {
			return nil, err
		}
	}
	s.data.Lists = slices.DeleteFunc(s.data.Lists, func(l *List) bool { return l == nil })
	for _, l := range s.data.Lists {
		l.Items = slices.DeleteFunc(l.Items, func(it *Item) bool { return it == nil })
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
// the file is written; the lists whose id fn returns are announced to the
// subscribers.
func (s *Store) Update(fn func(d *Data) ([]string, error)) error {
	s.mu.Lock()
	cp := Data{Off: s.data.Off, Lists: make([]*List, len(s.data.Lists))}
	for i, l := range s.data.Lists {
		cp.Lists[i] = l.Clone()
	}
	changed, err := fn(&cp)
	if err == nil {
		now := time.Now()
		for _, id := range changed {
			for _, l := range cp.Lists {
				if l.ID == id {
					l.Rev++
					l.Updated = now
				}
			}
		}
		err = s.save(&cp)
	}
	if err == nil {
		s.data = cp
	}
	s.mu.Unlock()
	if err == nil {
		for _, id := range changed {
			s.publish(id)
		}
	}
	return err
}

func (s *Store) save(d *Data) error {
	if d.Lists == nil {
		d.Lists = []*List{}
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if len(b) > maxFileBytes {
		return Invalid("the lists are full: delete old lists or items")
	}
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	return sys.WriteFileAtomic(s.path, b, 0o600)
}

// Subscribe returns a channel receiving the id of every changed list (a
// removed list too), and the function that ends the subscription. A slow
// reader misses events rather than blocking writers: it reads the lists
// again on the next one (or when it reconnects).
func (s *Store) Subscribe() (<-chan string, func()) {
	ch := make(chan string, 32)
	s.subMu.Lock()
	s.subs[ch] = struct{}{}
	s.subMu.Unlock()
	return ch, func() {
		s.subMu.Lock()
		delete(s.subs, ch)
		s.subMu.Unlock()
	}
}

func (s *Store) publish(id string) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- id:
		default:
		}
	}
}
