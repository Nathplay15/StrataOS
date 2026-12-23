// Package emergency keeps the emergency vaults: for each account, the
// essential information its family would need if something happened to it
// (insurances, doctors, the list of its accounts without any password,
// people to call, instructions, documents of the NAS), and the people it
// trusts with it.
//
// A trusted person reads nothing at first: they ask for access, and the
// access opens by itself only after the waiting delay the owner chose for
// them, unless the owner refuses it meanwhile (the owner is told at once).
// An open access lasts OpenFor, then closes; the owner can close it at any
// time. Every step is written in the vault's journal, which only the owner
// reads.
//
// Each vault is one file in the data folder, encrypted with AES-256-GCM
// (seal.go) under a key kept next to it, readable by root only. Passwords
// are never stored: a text that looks like one is refused (NoPassword), the
// page points to the password vault instead.
package emergency

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits of a vault.
const (
	MaxEntries  = 200
	MaxTitle    = 120  // characters
	MaxField    = 200  // characters of a name, phone, e-mail or number
	MaxNotes    = 4000 // characters of the notes of an entry
	MaxTrusted  = 10
	MaxReason   = 500 // characters of the reason of a request
	MaxJournal  = 500 // events kept
	MaxRequests = 100 // requests kept (the oldest finished ones go first)

	// MinDelay..MaxDelay: the waiting delay a trusted person may get.
	MinDelay     = 12 * time.Hour
	MaxDelay     = 30 * 24 * time.Hour
	DefaultDelay = 48 * time.Hour
	// OpenFor: how long an opened access lasts.
	OpenFor = 30 * 24 * time.Hour
	// Cooldown: after a refused or withdrawn request, how long before the
	// same person can ask again (the owner is not flooded).
	Cooldown = 24 * time.Hour
)

// Kinds of entries.
const (
	KindHealth      = "health"      // doctor, blood group, allergies, treatments
	KindInsurance   = "insurance"   // insurance, health insurance, contracts
	KindAccount     = "account"     // bank, online account… never its password
	KindContact     = "contact"     // a person to call
	KindInstruction = "instruction" // what to do, wishes
	KindDocument    = "document"    // a file of the NAS (identity papers, will…)
)

// Kinds lists the kinds of entries in the order the page shows them.
var Kinds = []string{KindInstruction, KindContact, KindHealth, KindInsurance, KindAccount, KindDocument}

// States of a request.
const (
	StateWaiting = "waiting"   // the delay runs
	StateOpen    = "open"      // the person can read the vault
	Denied       = "denied"    // refused by the owner while it waited
	Withdrawn    = "withdrawn" // cancelled by the person who asked
	Closed       = "closed"    // the owner closed an open access
	Expired      = "expired"   // an open access reached its end
	Removed      = "removed"   // the person is no longer trusted
)

var (
	ErrNotFound   = errors.New("not found")
	ErrNotTrusted = errors.New("this person did not add you to their emergency vault")
	ErrPending    = errors.New("you already asked: wait for the end of the delay")
	ErrNotOpen    = errors.New("your access to this vault is not open")
	ErrCooldown   = errors.New("your last request was refused or withdrawn less than a day ago: try again later")
	ErrState      = errors.New("this request is no longer waiting")
	// ErrPassword refuses a text that looks like a password or a PIN code.
	ErrPassword = errors.New("do not write passwords or PIN codes here: keep them in the Passwords app, the emergency vault can only say where they are")
)

// ValidationError is an input refused with a message for the user.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// Entry is one piece of information of a vault.
type Entry struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// Name: the organisation or the person (insurer, bank, doctor…).
	Name  string `json:"name,omitempty"`
	Phone string `json:"phone,omitempty"`
	Email string `json:"email,omitempty"`
	// Number: contract, member, customer or account number (an
	// identifier, never a password).
	Number string `json:"number,omitempty"`
	Notes  string `json:"notes,omitempty"`
	// Path: the file of the NAS a document entry points to, read with
	// the owner's rights at the time it is opened.
	Path    string    `json:"path,omitempty"`
	Updated time.Time `json:"updated"`
}

// Trusted is a person who may ask for access.
type Trusted struct {
	User string `json:"user"`
	// DelayHours: how long a request of this person waits before it opens.
	DelayHours int       `json:"delayHours"`
	Added      time.Time `json:"added"`
}

// Delay is the waiting delay of t.
func (t Trusted) Delay() time.Duration { return time.Duration(t.DelayHours) * time.Hour }

// Request is an access asked by a trusted person.
type Request struct {
	ID      string    `json:"id"`
	By      string    `json:"by"`
	Reason  string    `json:"reason,omitempty"`
	Created time.Time `json:"created"`
	// ReadyAt: when it opens by itself if the owner does nothing.
	ReadyAt time.Time `json:"readyAt"`
	State   string    `json:"state"`
	// Opened and Until: when the access opened and until when it lasts.
	Opened time.Time `json:"opened,omitzero"`
	Until  time.Time `json:"until,omitzero"`
	// Ended: when it was refused, withdrawn, closed or expired.
	Ended time.Time `json:"ended,omitzero"`
	// Viewed: the person opened the vault at least once (the owner is
	// told the first time).
	Viewed bool `json:"viewed,omitempty"`
}

// Active reports whether r still counts (waiting or open).
func (r *Request) Active() bool { return r.State == StateWaiting || r.State == StateOpen }

// Event is a line of the journal of a vault.
type Event struct {
	Time time.Time `json:"time"`
	// By: the account that acted ("" for the NAS itself: a delay that ran out).
	By string `json:"by,omitempty"`
	// What: added, changed, deleted, trusted, untrusted, requested,
	// withdrawn, denied, approved, opened, closed, expired, viewed, file.
	What string `json:"what"`
	// Detail: the title of an entry, the person concerned…
	Detail string `json:"detail,omitempty"`
}

// Vault is the emergency vault of one account.
type Vault struct {
	Owner    string    `json:"owner"`
	Entries  []Entry   `json:"entries"`
	Trusted  []Trusted `json:"trusted"`
	Requests []Request `json:"requests"`
	Journal  []Event   `json:"journal"`
	Updated  time.Time `json:"updated,omitzero"`
}

func (v *Vault) clone() *Vault {
	c := *v
	c.Entries = slices.Clone(v.Entries)
	c.Trusted = slices.Clone(v.Trusted)
	c.Requests = slices.Clone(v.Requests)
	c.Journal = slices.Clone(v.Journal)
	return &c
}

// Empty reports whether the vault holds nothing worth keeping.
func (v *Vault) Empty() bool {
	return len(v.Entries) == 0 && len(v.Trusted) == 0 && len(v.Requests) == 0
}

// TrustedOf returns the trust given to user, or nil.
func (v *Vault) TrustedOf(user string) *Trusted {
	for i := range v.Trusted {
		if v.Trusted[i].User == user {
			return &v.Trusted[i]
		}
	}
	return nil
}

// Request returns the request id, or nil.
func (v *Vault) Request(id string) *Request {
	for i := range v.Requests {
		if v.Requests[i].ID == id {
			return &v.Requests[i]
		}
	}
	return nil
}

// Last returns the latest request of user, or nil.
func (v *Vault) Last(user string) *Request {
	for i := len(v.Requests) - 1; i >= 0; i-- {
		if v.Requests[i].By == user {
			return &v.Requests[i]
		}
	}
	return nil
}

// OpenFor returns the open request of user, or nil.
func (v *Vault) OpenFor(user string, now time.Time) *Request {
	if r := v.Last(user); r != nil && r.State == StateOpen && now.Before(r.Until) {
		return r
	}
	return nil
}

// Entry returns the entry id, or nil.
func (v *Vault) Entry(id string) *Entry {
	for i := range v.Entries {
		if v.Entries[i].ID == id {
			return &v.Entries[i]
		}
	}
	return nil
}

func (v *Vault) log(now time.Time, by, what, detail string) {
	v.Journal = append(v.Journal, Event{Time: now, By: by, What: what, Detail: detail})
	if n := len(v.Journal) - MaxJournal; n > 0 {
		v.Journal = slices.Delete(v.Journal, 0, n)
	}
}

// prune drops the oldest finished requests beyond MaxRequests.
func (v *Vault) prune() {
	for len(v.Requests) > MaxRequests {
		i := slices.IndexFunc(v.Requests, func(r Request) bool { return !r.Active() })
		if i < 0 {
			return
		}
		v.Requests = slices.Delete(v.Requests, i, i+1)
	}
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// clean removes control characters (keeping new lines when multiline),
// bidirectional overrides and surrounding spaces.
func clean(s string, multiline bool) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' && multiline:
			return r
		case r == '\t':
			return ' '
		case r == '\r', unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

func tooLong(s string, max int) bool { return utf8.RuneCountInString(s) > max }

// secretRe finds a password or a PIN code written with its value:
// "password: x", "mot de passe = x", "PIN 1234", "code secret : 1234"…
// Saying where a password is ("the password is in Bitwarden") stays
// possible: a value must follow ":" or "=" (or digits follow PIN).
var secretRe = regexp.MustCompile(`(?i)(\b(pass ?word|passwd|pwd|passcode|mot de passe|mdp|passwort|kennwort|contraseña|contrasena|clave|senha|palavra-passe|wachtwoord|parola d'ordine|codice segreto|code secret|code confidentiel|geheimzahl)\b|密码|口令)\s*[:=：]\s*\S|(?i)\b(pin|code pin|pin-code|pincode|code)\s*[:=：]?\s*\d{4,8}\b`)

// NoPassword refuses a text holding a password or a PIN code.
func NoPassword(texts ...string) error {
	for _, t := range texts {
		if secretRe.MatchString(t) {
			return ErrPassword
		}
	}
	return nil
}

// Valid checks and cleans an entry (its ID and date are set by the store).
func (e *Entry) Valid() error {
	e.Kind = strings.TrimSpace(e.Kind)
	if !slices.Contains(Kinds, e.Kind) {
		return invalid("unknown kind of information")
	}
	e.Title = clean(e.Title, false)
	e.Name = clean(e.Name, false)
	e.Phone = clean(e.Phone, false)
	e.Email = clean(e.Email, false)
	e.Number = clean(e.Number, false)
	e.Notes = clean(e.Notes, true)
	e.Path = strings.TrimSpace(e.Path)
	if e.Title == "" {
		return invalid("enter a title")
	}
	if tooLong(e.Title, MaxTitle) {
		return invalid("the title is too long (%d characters at most)", MaxTitle)
	}
	for _, f := range []string{e.Name, e.Phone, e.Email, e.Number} {
		if tooLong(f, MaxField) {
			return invalid("a field is too long (%d characters at most)", MaxField)
		}
	}
	if tooLong(e.Notes, MaxNotes) {
		return invalid("the notes are too long (%d characters at most)", MaxNotes)
	}
	if e.Email != "" {
		if a, err := mail.ParseAddress(e.Email); err != nil || a.Address != e.Email {
			return invalid("invalid e-mail address")
		}
	}
	if e.Phone != "" && strings.Trim(e.Phone, "+0123456789 ().-/") != "" {
		return invalid("invalid phone number")
	}
	if err := NoPassword(e.Title, e.Name, e.Number, e.Notes); err != nil {
		return err
	}
	if e.Kind == KindDocument {
		if e.Path == "" {
			return invalid("choose the file of this document")
		}
		c := filepath.Clean("/" + e.Path)
		if c != e.Path || !strings.HasPrefix(c, "/srv/strata/") || tooLong(c, 1024) {
			return invalid("invalid file path")
		}
	} else {
		e.Path = ""
	}
	return nil
}
