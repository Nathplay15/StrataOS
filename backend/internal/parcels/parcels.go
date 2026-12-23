// Package parcels keeps the parcels followed in the Parcels app ("Suivi des
// colis"): a tracking number, its carrier, the status and the events of the
// delivery, owned by one account and private or shared (read only) with
// people or groups of the NAS.
//
// Every parcel is one file, <dir>/<id>.json, readable by root only: parcels
// are reached through the API, which checks who may read each one. The
// status comes from the carrier when it offers a public tracking service
// without an account (see Carriers), otherwise from the user.
package parcels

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
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits.
const (
	MaxLabel   = 120 // characters
	MaxNote    = 300 // characters
	MaxLink    = 500 // bytes
	MaxEvents  = 60  // events kept per parcel (the newest)
	MaxShare   = 100 // accounts and groups a parcel is shared with
	MaxParcels = 20000
	// MaxPerUser: parcels of one account (archived ones included).
	MaxPerUser = 1000
	// maxEventText: characters of an event label or place.
	maxEventText = 200
)

// Status is where a parcel is.
type Status string

const (
	Unknown   Status = "unknown"   // nothing known yet
	Announced Status = "announced" // label printed, not handed over yet
	Transit   Status = "transit"   // on its way
	Out       Status = "out"       // out for delivery today
	Pickup    Status = "pickup"    // waiting at a pickup point or post office
	Delivered Status = "delivered" // delivered
	Problem   Status = "problem"   // missed delivery, damage, address issue…
	Returned  Status = "returned"  // going back to the sender
)

// Statuses lists every status, in delivery order.
var Statuses = []Status{Unknown, Announced, Transit, Out, Pickup, Delivered, Problem, Returned}

// Done: the delivery is over (no more checks).
func (s Status) Done() bool { return s == Delivered || s == Returned }

var (
	ErrNotFound  = errors.New("parcel not found")
	ErrOwner     = errors.New("only the owner can change this parcel")
	ErrTooMany   = errors.New("too many parcels")
	ErrDuplicate = errors.New("this parcel is already followed")
)

// ValidationError is an invalid field (shown to the user as is).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// Share: who else may read a parcel (nobody: private).
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
}

// Event is one step of the delivery, as the carrier tells it.
type Event struct {
	Time  time.Time `json:"time"`
	Label string    `json:"label"`
	Place string    `json:"place,omitempty"`
	// Status: what the step means (the status of the parcel after it).
	Status Status `json:"status"`
}

// Check is the state of the automatic checks of a parcel.
type Check struct {
	Last time.Time `json:"last,omitzero"`
	Next time.Time `json:"next,omitzero"`
	// Fails: checks failed in a row (the next one waits longer each time).
	Fails int `json:"fails,omitempty"`
	// Err: why the last check failed ("" when it worked).
	Err string `json:"err,omitempty"`
	// Found: the carrier knows the number.
	Found bool `json:"found,omitempty"`
}

// Parcel is one followed shipment.
type Parcel struct {
	ID      string `json:"id"`
	Owner   string `json:"owner"`
	Number  string `json:"number"`
	Carrier string `json:"carrier"`
	Label   string `json:"label"`
	// Link: tracking page given by the user (carrier "other"), https only.
	Link   string  `json:"link,omitempty"`
	Status Status  `json:"status"`
	Events []Event `json:"events"`
	// Manual: the status was set by the owner (not by the carrier).
	Manual bool   `json:"manual,omitempty"`
	Note   string `json:"note,omitempty"` // with a manual status
	Check  Check  `json:"check,omitzero"`
	// Archived: out of the main list (delivered long ago, given up).
	Archived    bool      `json:"archived,omitempty"`
	Share       Share     `json:"share"`
	Created     time.Time `json:"created"`
	Updated     time.Time `json:"updated"`
	DeliveredAt time.Time `json:"deliveredAt,omitzero"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns: the owner.
func (p *Parcel) Owns(w Who) bool { return p.Owner == w.User }

// CanRead: the owner, and the people and groups it is shared with.
func (p *Parcel) CanRead(w Who) bool {
	if w.User == "" {
		return false
	}
	if p.Owns(w) || slices.Contains(p.Share.Users, w.User) {
		return true
	}
	return slices.ContainsFunc(p.Share.Groups, func(g string) bool { return slices.Contains(w.Groups, g) })
}

// Shared: someone else may read it.
func (p *Parcel) Shared() bool { return len(p.Share.Users)+len(p.Share.Groups) > 0 }

// Auto: the NAS fetches its status.
func (p *Parcel) Auto() bool {
	c, ok := CarrierByID(p.Carrier)
	return ok && c.Auto
}

// TrackingLink is the page where the user follows the parcel.
func (p *Parcel) TrackingLink() string {
	if p.Carrier == Other {
		return p.Link
	}
	return Link(p.Carrier, p.Number)
}

func (p *Parcel) clone() Parcel {
	c := *p
	c.Events = slices.Clone(p.Events)
	c.Share.Users = slices.Clone(p.Share.Users)
	c.Share.Groups = slices.Clone(p.Share.Groups)
	if c.Events == nil {
		c.Events = []Event{}
	}
	if c.Share.Users == nil {
		c.Share.Users = []string{}
	}
	if c.Share.Groups == nil {
		c.Share.Groups = []string{}
	}
	return c
}

// Store holds the parcels of a data folder.
type Store struct {
	dir     string
	mu      sync.RWMutex
	parcels map[string]*Parcel
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open loads (or creates) the parcels of dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, parcels: map[string]*Parcel{}}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !idRe.MatchString(id) || !f.Type().IsRegular() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			continue
		}
		var p Parcel
		if json.Unmarshal(b, &p) != nil || p.ID != id || p.Owner == "" {
			continue
		}
		s.parcels[id] = &p
	}
	return s, nil
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".json") }

func (s *Store) save(p *Parcel) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".tmp-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o600)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), s.path(p.ID))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// cleanText drops the control and format characters (bidi overrides could
// reorder what others read) and makes one line of s.
func cleanText(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r) && r != '‍':
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// cut shortens s to n characters.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// Input is what the owner writes.
type Input struct {
	Number  string `json:"number"`
	Carrier string `json:"carrier"`
	Label   string `json:"label"`
	Link    string `json:"link"`
}

// CleanLink checks a tracking page given by the user: https, a host, no
// credentials (it is shown as a link to the people the parcel is shared with).
func CleanLink(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || len(s) > MaxLink || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.ContainsAny(s, " \t\r\n\"'<>") {
		return "", invalid("The tracking page must be an https:// address.")
	}
	return u.String(), nil
}

// Clean validates and normalizes the input. With no carrier, the detected one is used.
func (in *Input) Clean() error {
	n, ok := Normalize(in.Number)
	if !ok {
		return invalid("This does not look like a tracking number (6 to 40 letters and digits).")
	}
	in.Number = n
	if in.Carrier == "" {
		if d := Detect(n); len(d) > 0 {
			in.Carrier = d[0]
		} else {
			in.Carrier = Other
		}
	}
	if _, ok := CarrierByID(in.Carrier); !ok {
		return invalid("Unknown carrier.")
	}
	in.Label = cleanText(in.Label)
	if utf8.RuneCountInString(in.Label) > MaxLabel {
		return invalid("The name is too long (%d characters at most).", MaxLabel)
	}
	link, err := CleanLink(in.Link)
	if err != nil {
		return err
	}
	if in.Carrier != Other {
		link = ""
	}
	in.Link = link
	return nil
}

// CleanShare removes duplicates, empty names and the owner, and checks the size.
func CleanShare(sh Share, owner string) (Share, error) {
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Share{}, invalid("Shared with too many people or groups.")
	}
	clean := func(in []string, skip string) []string {
		out := []string{}
		for _, x := range in {
			x = strings.TrimSpace(x)
			if x != "" && x != skip && !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
		slices.Sort(out)
		return out
	}
	return Share{Users: clean(sh.Users, owner), Groups: clean(sh.Groups, "")}, nil
}

func (s *Store) countLocked(user string) int {
	n := 0
	for _, p := range s.parcels {
		if p.Owner == user {
			n++
		}
	}
	return n
}

// Create adds a parcel followed by w (in must be Clean). An automatic one
// is checked as soon as possible.
func (s *Store) Create(w Who, in Input, sh Share, now time.Time) (Parcel, error) {
	if w.User == "" {
		return Parcel{}, ErrNotFound
	}
	sh, err := CleanShare(sh, w.User)
	if err != nil {
		return Parcel{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.parcels) >= MaxParcels || s.countLocked(w.User) >= MaxPerUser {
		return Parcel{}, ErrTooMany
	}
	for _, p := range s.parcels {
		if p.Owner == w.User && p.Number == in.Number && !p.Archived {
			return Parcel{}, ErrDuplicate
		}
	}
	now = now.UTC().Truncate(time.Second)
	p := &Parcel{ID: newID(), Owner: w.User, Number: in.Number, Carrier: in.Carrier, Label: in.Label, Link: in.Link,
		Status: Unknown, Events: []Event{}, Share: sh, Created: now, Updated: now}
	if p.Auto() {
		p.Check.Next = now
	}
	if err := s.save(p); err != nil {
		return Parcel{}, err
	}
	s.parcels[p.ID] = p
	return p.clone(), nil
}

// Get returns a parcel w may read (another's private parcel: not found).
func (s *Store) Get(w Who, id string) (Parcel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.parcels[id]
	if !ok || !p.CanRead(w) {
		return Parcel{}, ErrNotFound
	}
	return p.clone(), nil
}

// owned returns a parcel of w for a change: not found when w cannot read
// it, refused when w only reads it.
func (s *Store) owned(w Who, id string) (*Parcel, error) {
	p, ok := s.parcels[id]
	if !ok || !p.CanRead(w) {
		return nil, ErrNotFound
	}
	if !p.Owns(w) {
		return nil, ErrOwner
	}
	return p, nil
}

// change applies f to a copy of a parcel of w and saves it.
func (s *Store) change(w Who, id string, f func(p *Parcel) error) (Parcel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.owned(w, id)
	if err != nil {
		return Parcel{}, err
	}
	n := p.clone()
	if err := f(&n); err != nil {
		return Parcel{}, err
	}
	n.Updated = time.Now().UTC().Truncate(time.Second)
	if err := s.save(&n); err != nil {
		return Parcel{}, err
	}
	*p = n
	return n.clone(), nil
}

// Update changes the name, the carrier, the link and the archive flag
// (owner only; in must be Clean). A new carrier or number starts the
// tracking again.
func (s *Store) Update(w Who, id string, in Input, archived bool) (Parcel, error) {
	return s.change(w, id, func(p *Parcel) error {
		if in.Number != p.Number || in.Carrier != p.Carrier {
			for _, o := range s.parcels {
				if o.ID != p.ID && o.Owner == p.Owner && o.Number == in.Number && !o.Archived {
					return ErrDuplicate
				}
			}
			p.Number, p.Carrier = in.Number, in.Carrier
			p.Status, p.Events, p.Manual, p.Note, p.Check, p.DeliveredAt = Unknown, []Event{}, false, "", Check{}, time.Time{}
			if p.Auto() {
				p.Check.Next = time.Now().UTC()
			}
		}
		p.Label, p.Link, p.Archived = in.Label, in.Link, archived
		return nil
	})
}

// SetStatus sets the status by hand (owner only), with a short note.
func (s *Store) SetStatus(w Who, id string, st Status, note string, now time.Time) (Parcel, error) {
	if !slices.Contains(Statuses, st) {
		return Parcel{}, invalid("Unknown status.")
	}
	note = cleanText(note)
	if utf8.RuneCountInString(note) > MaxNote {
		return Parcel{}, invalid("The note is too long (%d characters at most).", MaxNote)
	}
	return s.change(w, id, func(p *Parcel) error {
		p.Status, p.Manual, p.Note = st, true, note
		if st == Delivered {
			if p.DeliveredAt.IsZero() {
				p.DeliveredAt = now.UTC().Truncate(time.Second)
			}
		} else {
			p.DeliveredAt = time.Time{}
		}
		if st.Done() {
			p.Check.Next = time.Time{}
		} else if p.Auto() && p.Check.Next.IsZero() {
			p.Check.Next = now.UTC().Add(time.Hour)
		}
		return nil
	})
}

// SetShare replaces who else may read the parcel (owner only).
func (s *Store) SetShare(w Who, id string, sh Share) (Parcel, error) {
	sh, err := CleanShare(sh, w.User)
	if err != nil {
		return Parcel{}, err
	}
	return s.change(w, id, func(p *Parcel) error { p.Share = sh; return nil })
}

// Delete removes a parcel (owner only).
func (s *Store) Delete(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.owned(w, id); err != nil {
		return err
	}
	if err := os.Remove(s.path(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	delete(s.parcels, id)
	return nil
}

// rank orders the statuses of the list: what needs the user first.
func rank(st Status) int {
	switch st {
	case Pickup, Problem:
		return 0
	case Out:
		return 1
	case Transit, Announced, Unknown:
		return 2
	}
	return 3
}

// Sort orders parcels: the ones that need attention first, then the
// newest; delivered ones last, most recently delivered first.
func Sort(ps []Parcel) {
	slices.SortStableFunc(ps, func(a, b Parcel) int {
		if c := rank(a.Status) - rank(b.Status); c != 0 {
			return c
		}
		if c := b.Updated.Compare(a.Updated); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// List returns the parcels w may read, sorted.
func (s *Store) List(w Who) []Parcel {
	s.mu.RLock()
	out := []Parcel{}
	for _, p := range s.parcels {
		if p.CanRead(w) {
			out = append(out, p.clone())
		}
	}
	s.mu.RUnlock()
	Sort(out)
	return out
}

// ForgetUser deletes the parcels of a deleted account and takes it out of
// the others' sharing.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, p := range s.parcels {
		if p.Owner == user {
			_ = os.Remove(s.path(id))
			delete(s.parcels, id)
			continue
		}
		if slices.Contains(p.Share.Users, user) {
			n := p.clone()
			n.Share.Users = slices.DeleteFunc(n.Share.Users, func(u string) bool { return u == user })
			if s.save(&n) == nil {
				*p = n
			}
		}
	}
}

// Count is the number of parcels of every account.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.parcels)
}

// All returns every parcel (configuration backup), sorted.
func (s *Store) All() []Parcel {
	s.mu.RLock()
	out := make([]Parcel, 0, len(s.parcels))
	for _, p := range s.parcels {
		out = append(out, p.clone())
	}
	s.mu.RUnlock()
	Sort(out)
	return out
}

// Has reports whether a parcel exists.
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.parcels[id]
	return ok
}

// Import adds a parcel of a configuration backup, as it was; a parcel that
// exists is left as it is.
func (s *Store) Import(p Parcel) error {
	if !idRe.MatchString(p.ID) || p.Owner == "" {
		return invalid("Invalid parcel.")
	}
	in := Input{Number: p.Number, Carrier: p.Carrier, Label: p.Label, Link: p.Link}
	if err := in.Clean(); err != nil {
		return err
	}
	sh, err := CleanShare(p.Share, p.Owner)
	if err != nil {
		return err
	}
	if !slices.Contains(Statuses, p.Status) {
		p.Status = Unknown
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.parcels[p.ID]; ok {
		return nil
	}
	if len(s.parcels) >= MaxParcels {
		return ErrTooMany
	}
	n := &Parcel{ID: p.ID, Owner: p.Owner, Number: in.Number, Carrier: in.Carrier, Label: in.Label, Link: in.Link,
		Status: p.Status, Events: cleanEvents(p.Events), Manual: p.Manual, Note: cut(cleanText(p.Note), MaxNote),
		Archived: p.Archived, Share: sh, Created: p.Created, Updated: p.Updated, DeliveredAt: p.DeliveredAt}
	if n.Auto() && !n.Status.Done() && !n.Archived {
		n.Check.Next = time.Now().UTC()
	}
	if err := s.save(n); err != nil {
		return err
	}
	s.parcels[n.ID] = n
	return nil
}

// cleanEvents checks the events (from a carrier or a backup): clean text,
// known statuses, oldest first, the newest MaxEvents.
func cleanEvents(in []Event) []Event {
	out := []Event{}
	for _, e := range in {
		e.Label = cut(cleanText(e.Label), maxEventText)
		e.Place = cut(cleanText(e.Place), maxEventText)
		if !slices.Contains(Statuses, e.Status) {
			e.Status = Transit
		}
		if e.Label == "" || e.Time.IsZero() {
			continue
		}
		e.Time = e.Time.UTC()
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b Event) int { return a.Time.Compare(b.Time) })
	out = slices.CompactFunc(out, func(a, b Event) bool { return a.Time.Equal(b.Time) && a.Label == b.Label && a.Place == b.Place })
	if len(out) > MaxEvents {
		out = out[len(out)-MaxEvents:]
	}
	return out
}
