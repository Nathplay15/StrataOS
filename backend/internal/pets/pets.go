// Package pets keeps the family's pets: their profile and photo, vaccines,
// vet visits, treatments (deworming, flea treatment, pills…), food, weight
// over time, reminders, and a pet-sitter sheet that can be opened without
// an account through a guest link.
//
// A pet belongs to an account and is private or shared with people, a
// group or every account of the NAS; everyone who has it writes in its
// health record, only its owner shares it, makes the guest link or deletes
// it. Everything is kept in one JSON file under the NAS data directory
// (<dataDir>/pets/pets.json, root only, written atomically) with the photos
// next to it (<dataDir>/pets/photos); the system backup carries them with
// the rest of /var/lib/strata. Texts are plain text: the interface shows
// them as text, never as HTML.
package pets

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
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

// Sharing modes.
const (
	SharePrivate = "private"
	SharePeople  = "people"
	ShareGroup   = "group"
	ShareAll     = "all" // every account of the NAS
)

// Kinds of animal (the interface names them; "other" lets the breed field say).
var Species = []string{"dog", "cat", "rabbit", "rodent", "bird", "fish", "reptile", "horse", "other"}

// Limits: family data, but a runaway client must not fill the system disk.
const (
	MaxPetsPerOwner = 50
	MaxRecords      = 500  // vaccines, visits, treatments, reminders (each)
	MaxWeights      = 2000 // weighings
	MaxName         = 60
	MaxShort        = 120 // breed, vaccine name, dose, phone…
	MaxText         = 2000
	MaxShareUsers   = 50
	MaxKg           = 2000.0
	MaxLinkDays     = 90
	MaxPhotoBytes   = 3 << 20
	maxFileBytes    = 16 << 20
)

// Share says who besides the owner sees the pet and writes in its record.
type Share struct {
	Mode  string   `json:"mode"`
	Users []string `json:"users,omitempty"`
	Group string   `json:"group,omitempty"`
}

// Contact is the vet (or another useful person).
type Contact struct {
	Name    string `json:"name,omitempty"`
	Phone   string `json:"phone,omitempty"`
	Address string `json:"address,omitempty"`
}

// Food is what the pet eats.
type Food struct {
	What   string   `json:"what,omitempty"`   // brand, kind of food
	Amount string   `json:"amount,omitempty"` // per meal: "80 g", "1 cup"
	Times  []string `json:"times,omitempty"`  // meal times, 15:04
	Notes  string   `json:"notes,omitempty"`  // treats, what not to give…
}

// Repeat is a repetition: every N days, weeks or months (Every 0: once).
type Repeat struct {
	Every int    `json:"every"`
	Unit  string `json:"unit"` // day | week | month
}

// Vaccine is a vaccination; Next is when the booster is due. A later
// vaccination with the same name replaces it for the reminders.
type Vaccine struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Date     string `json:"date"`
	Next     string `json:"next,omitempty"`
	Vet      string `json:"vet,omitempty"`
	Note     string `json:"note,omitempty"`
	Reminded string `json:"reminded,omitempty"`
}

// Visit is a visit to the vet.
type Visit struct {
	ID     string `json:"id"`
	Date   string `json:"date"`
	Reason string `json:"purpose"` // not "reason": the API translates such fields (api/lang.go)
	Vet    string `json:"vet,omitempty"`
	Notes  string `json:"notes,omitempty"`
	Cost   string `json:"cost,omitempty"`
}

// Treatment is a care given again and again (a deworming every 3 months, a
// pill every day) or once; Next is the next time it is due ("" when
// finished), Until the last day of a treatment with an end.
type Treatment struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Dose     string    `json:"dose,omitempty"`
	Repeat   Repeat    `json:"repeat"`
	Next     string    `json:"next,omitempty"`
	Until    string    `json:"until,omitempty"`
	Note     string    `json:"note,omitempty"`
	Last     string    `json:"last,omitempty"`
	LastBy   string    `json:"lastBy,omitempty"`
	LastAt   time.Time `json:"lastAt,omitzero"`
	Reminded string    `json:"reminded,omitempty"`
}

// Weight is a weighing.
type Weight struct {
	Date string  `json:"date"`
	Kg   float64 `json:"kg"`
}

// Reminder is a free reminder ("buy kibble", "groomer").
type Reminder struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Due      string `json:"due"`
	Repeat   Repeat `json:"repeat"`
	Done     bool   `json:"done,omitempty"`
	Reminded string `json:"reminded,omitempty"`
}

// GuestLink opens the pet-sitter sheet without an account until Expires.
type GuestLink struct {
	Token   string    `json:"token"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	Views   int       `json:"views"`
}

// Sitter is what a pet-sitter needs besides the profile, food and treatments.
type Sitter struct {
	Instructions string     `json:"instructions,omitempty"` // walks, habits, fears…
	Contacts     string     `json:"contacts,omitempty"`     // who to call
	Link         *GuestLink `json:"link,omitempty"`
}

// Pet is an animal of the family and its record.
type Pet struct {
	ID         string       `json:"id"`
	Owner      string       `json:"owner"`
	Share      Share        `json:"share"`
	Name       string       `json:"name"`
	Species    string       `json:"species"`
	Breed      string       `json:"breed,omitempty"`
	Sex        string       `json:"sex,omitempty"` // male | female | ""
	Birth      string       `json:"birth,omitempty"`
	Color      string       `json:"color,omitempty"`
	Chip       string       `json:"chip,omitempty"` // identification number
	Neutered   bool         `json:"neutered,omitempty"`
	Allergies  string       `json:"allergies,omitempty"`
	Notes      string       `json:"notes,omitempty"`
	Photo      string       `json:"photo,omitempty"` // file name under photos/
	Vet        Contact      `json:"vet"`
	Food       Food         `json:"food"`
	Vaccines   []*Vaccine   `json:"vaccines"`
	Visits     []*Visit     `json:"visits"`
	Treatments []*Treatment `json:"treatments"`
	Weights    []Weight     `json:"weights"`
	Reminders  []*Reminder  `json:"reminders"`
	Sitter     Sitter       `json:"sitter"`
	Created    time.Time    `json:"created"`
	Updated    time.Time    `json:"updated"`
}

// Data is the content of the file.
type Data struct {
	// Off: an administrator turned the app off.
	Off  bool   `json:"off,omitempty"`
	Pets []*Pet `json:"pets"`
}

// Clone returns a deep copy of a pet.
func (p *Pet) Clone() *Pet {
	c := *p
	c.Share.Users = slices.Clone(p.Share.Users)
	c.Food.Times = slices.Clone(p.Food.Times)
	c.Weights = slices.Clone(p.Weights)
	c.Vaccines = cloneAll(p.Vaccines)
	c.Visits = cloneAll(p.Visits)
	c.Treatments = cloneAll(p.Treatments)
	c.Reminders = cloneAll(p.Reminders)
	if p.Sitter.Link != nil {
		l := *p.Sitter.Link
		c.Sitter.Link = &l
	}
	return &c
}

func cloneAll[T any](in []*T) []*T {
	out := make([]*T, 0, len(in))
	for _, x := range in {
		if x != nil {
			c := *x
			out = append(out, &c)
		}
	}
	return out
}

// Access tells whether user may see the pet and write in its record.
// groups returns the groups of an account (only called for a group share).
func (p *Pet) Access(user string, groups func(string) []string) bool {
	if user == "" {
		return false
	}
	if p.Owner == user {
		return true
	}
	switch p.Share.Mode {
	case SharePeople:
		return slices.Contains(p.Share.Users, user)
	case ShareGroup:
		return p.Share.Group != "" && groups != nil && slices.Contains(groups(user), p.Share.Group)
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

// NewToken returns the random secret of a guest link (32 characters).
func NewToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// SameToken compares two tokens in constant time.
func SameToken(a, b string) bool {
	return a != "" && len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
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
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' && multiline {
			return r
		}
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		// Control and bidi-override characters could disguise a text.
		if unicode.IsControl(r) || (r >= '‪' && r <= '‮') || (r >= '⁦' && r <= '⁩') {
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

// ForgetUser removes an account that is deleted: its pets go (their photo
// files are returned, to be removed) and it leaves the others' shares.
func ForgetUser(d *Data, user string) (photos []string) {
	d.Pets = slices.DeleteFunc(d.Pets, func(p *Pet) bool {
		if p.Owner == user {
			if p.Photo != "" {
				photos = append(photos, p.Photo)
			}
			return true
		}
		return false
	})
	for _, p := range d.Pets {
		if p.Share.Mode == SharePeople && slices.Contains(p.Share.Users, user) {
			p.Share.Users = slices.DeleteFunc(p.Share.Users, func(u string) bool { return u == user })
			if len(p.Share.Users) == 0 {
				p.Share = Share{Mode: SharePrivate}
			}
		}
	}
	return photos
}

// Store is the file of pets.
type Store struct {
	path string
	mu   sync.RWMutex
	data Data
}

// Open reads (or starts) the file at path ("" keeps everything in memory).
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	if path != "" {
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
	}
	s.data.Pets = slices.DeleteFunc(s.data.Pets, func(p *Pet) bool { return p == nil })
	for i, p := range s.data.Pets {
		s.data.Pets[i] = p.Clone() // drops nil records
	}
	return s, nil
}

// Dir is the folder of the file (photos are kept in Dir()/photos).
func (s *Store) Dir() string {
	if s.path == "" {
		return ""
	}
	return filepath.Dir(s.path)
}

// Read runs fn on the data, read-only.
func (s *Store) Read(fn func(d *Data)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(&s.data)
}

// Update runs fn on a copy of the data and keeps it when fn succeeds and
// the file is written; the pets whose id fn returns get a new Updated time.
func (s *Store) Update(fn func(d *Data) ([]string, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := Data{Off: s.data.Off, Pets: make([]*Pet, len(s.data.Pets))}
	for i, p := range s.data.Pets {
		cp.Pets[i] = p.Clone()
	}
	changed, err := fn(&cp)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, p := range cp.Pets {
		if slices.Contains(changed, p.ID) {
			p.Updated = now
		}
	}
	if err := s.save(&cp); err != nil {
		return err
	}
	s.data = cp
	return nil
}

func (s *Store) save(d *Data) error {
	if d.Pets == nil {
		d.Pets = []*Pet{}
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if len(b) > maxFileBytes {
		return Invalid("the pets' records are full: delete old entries")
	}
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	return sys.WriteFileAtomic(s.path, b, 0o600)
}
