// Package dashboard is the logic of the family dashboard: the home screen
// of the TV and of a wall tablet that shows, at a glance, today's agenda,
// the weather, the shopping list and the tasks of the day, a slideshow of
// the family albums and whether the NAS is fine. It holds no data of its
// own: the server reads the other apps with the rights of the account the
// screen acts as, and this package picks and trims what is shown.
package dashboard

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"strataos/internal/agenda"
	"strataos/internal/lists"
)

// The parts of the dashboard.
const (
	Agenda  = "agenda"
	Weather = "weather"
	Lists   = "lists"
	Photos  = "photos"
	Status  = "status"
)

// Sections are the parts, in the order of the screen.
var Sections = []string{Agenda, Weather, Lists, Photos, Status}

// KidsDefault: the parts a kids profile does not see unless an
// administrator chose otherwise (the state of the NAS means nothing to a
// child and could worry it).
var KidsDefault = []string{Status}

// Limits of what one answer carries.
const (
	MaxEvents    = 12
	MaxDays      = 7 // the agenda looks this many days ahead
	MaxListItems = 30
	MaxTasks     = 20
	MaxPhotos    = 60
	MaxScreens   = 10 // wall tablets per account
	MaxName      = 60
)

// Valid reports whether s is a part of the dashboard.
func Valid(s string) bool { return slices.Contains(Sections, s) }

// Clean keeps the known parts of a list, once each, in screen order.
func Clean(in []string) []string {
	out := []string{}
	for _, s := range Sections {
		if slices.Contains(in, s) {
			out = append(out, s)
		}
	}
	return out
}

// Shown lists the parts a screen shows: those nobody hid, minus, for a
// kids profile, those hidden for kids (the default when kidsSet is false).
func Shown(hidden, kidsHidden []string, kidsSet, kids bool) []string {
	if kids && !kidsSet {
		kidsHidden = KidsDefault
	}
	out := []string{}
	for _, s := range Sections {
		if slices.Contains(hidden, s) || (kids && slices.Contains(kidsHidden, s)) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// CleanName trims a screen name: one line, MaxName characters, no control
// characters. Empty when nothing is left.
func CleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || (r >= 0x200b && r <= 0x200f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > MaxName {
		s = string([]rune(s)[:MaxName])
	}
	return s
}

// TokenPrefix starts the token of a wall tablet (it must not collide with
// the other bearer tokens: stt_, stdev_, hdmi:).
const TokenPrefix = "stwall_"

// NewToken returns a new wall-tablet token, the start shown to recognise
// it, and the hash kept by the NAS (the token itself is never stored).
func NewToken() (secret, prefix, hash string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", "", err
	}
	secret = TokenPrefix + hex.EncodeToString(b)
	return secret, secret[:len(TokenPrefix)+6], HashToken(secret), nil
}

// HashToken is the stored form of a token.
func HashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// WellFormed checks the shape of a token before it is looked up.
func WellFormed(tok string) bool {
	if !strings.HasPrefix(tok, TokenPrefix) || len(tok) != len(TokenPrefix)+64 {
		return false
	}
	_, err := hex.DecodeString(tok[len(TokenPrefix):])
	return err == nil
}

// Event is an occurrence of the agenda as the dashboard shows it.
type Event struct {
	Title    string `json:"title"`
	Location string `json:"location,omitempty"`
	Start    string `json:"start"`
	End      string `json:"end"`
	AllDay   bool   `json:"allDay,omitempty"`
	Birthday bool   `json:"birthday,omitempty"`
	Age      int    `json:"age,omitempty"`
	// Day: the day it falls on (2006-01-02, the NAS's zone) and whether
	// that is today.
	Day   string `json:"day"`
	Today bool   `json:"today,omitempty"`
}

// Events keeps the occurrences still to come (or under way) from now, the
// ones of today first, at most MaxEvents, in time order.
func Events(occ []agenda.Occurrence, now time.Time, loc *time.Location) []Event {
	occ = slices.Clone(occ)
	agenda.Sort(occ)
	today := now.In(loc).Format(time.DateOnly)
	out := []Event{}
	for _, o := range occ {
		if !o.Until.IsZero() && !o.Until.After(now) {
			continue // already over
		}
		day := o.At.In(loc).Format(time.DateOnly)
		if o.AllDay && len(o.Start) >= 10 {
			day = o.Start[:10]
		}
		if day < today {
			day = today // began earlier, still under way
		}
		out = append(out, Event{Title: o.Title, Location: o.Location, Start: o.Start, End: o.End, AllDay: o.AllDay, Birthday: o.Birthday, Age: o.Age, Day: day, Today: day == today})
		if len(out) == MaxEvents {
			break
		}
	}
	return out
}

// ListItem is a thing still to buy.
type ListItem struct {
	Text string `json:"text"`
	Qty  string `json:"qty,omitempty"`
}

// ShopList is a shopping list with what is left to buy.
type ShopList struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	Items []ListItem `json:"items"`
	More  int        `json:"more,omitempty"` // left out (MaxListItems)
}

// Task is a household task due today or late.
type Task struct {
	List     string `json:"list"`
	Text     string `json:"text"`
	Time     string `json:"time,omitempty"`
	Assignee string `json:"assignee,omitempty"`
	Late     bool   `json:"late,omitempty"`
}

// FromLists picks, among the lists the account has (access is checked by
// the caller), the ones their owner chose to show on the TV: the shopping
// lists with what is left to buy, and the tasks due today or late.
func FromLists(ls []*lists.List, today string) ([]ShopList, []Task) {
	shop, tasks := []ShopList{}, []Task{}
	for _, l := range ls {
		if !l.TV {
			continue
		}
		switch l.Kind {
		case lists.KindShopping:
			v := ShopList{ID: l.ID, Name: l.Name, Items: []ListItem{}}
			for _, it := range l.Items {
				if it.Done {
					continue
				}
				if len(v.Items) < MaxListItems {
					v.Items = append(v.Items, ListItem{Text: it.Text, Qty: it.Qty})
				} else {
					v.More++
				}
			}
			shop = append(shop, v)
		case lists.KindTasks:
			for _, it := range l.Items {
				if it.Done || it.Due == "" || it.Due > today {
					continue
				}
				tasks = append(tasks, Task{List: l.Name, Text: it.Text, Time: it.Time, Assignee: it.Assignee, Late: it.Due < today})
			}
		}
	}
	slices.SortStableFunc(tasks, func(a, b Task) int {
		if a.Late != b.Late {
			if a.Late {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Time, b.Time)
	})
	if len(tasks) > MaxTasks {
		tasks = tasks[:MaxTasks]
	}
	return shop, tasks
}

// Photo is a photo of a family album for the slideshow.
type Photo struct {
	Album     string `json:"album"`
	AlbumName string `json:"albumName"`
	Path      string `json:"path"`
	Date      int64  `json:"date"`
}

// PickPhotos keeps the newest photos, at most MaxPhotos, without the same
// photo twice (it may be in several albums), then mixes the albums so the
// slideshow does not show one album after the other.
func PickPhotos(in []Photo) []Photo {
	in = slices.Clone(in)
	slices.SortStableFunc(in, func(a, b Photo) int {
		switch {
		case a.Date > b.Date:
			return -1
		case a.Date < b.Date:
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	seen := map[string]bool{}
	var kept []Photo
	for _, p := range in {
		if seen[p.Path] {
			continue
		}
		seen[p.Path] = true
		kept = append(kept, p)
		if len(kept) == MaxPhotos {
			break
		}
	}
	// Round robin over the albums, each in its newest-first order.
	var order []string
	by := map[string][]Photo{}
	for _, p := range kept {
		if _, ok := by[p.Album]; !ok {
			order = append(order, p.Album)
		}
		by[p.Album] = append(by[p.Album], p)
	}
	out := make([]Photo, 0, len(kept))
	for len(out) < len(kept) {
		for _, a := range order {
			if q := by[a]; len(q) > 0 {
				out = append(out, q[0])
				by[a] = q[1:]
			}
		}
	}
	return out
}
