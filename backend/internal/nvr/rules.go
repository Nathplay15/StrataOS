package nvr

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"strataos/internal/detect"
	"strataos/internal/store"
)

// Alert rules of the local detection (0.21): "someone at the door between
// 22:00 and 07:00". A rule names the kinds of objects (person, vehicle,
// animal), optionally a camera and zones of its picture, hours and days,
// and whether only people the face recognition does not know count. A
// camera with rules notifies only the events one of them matches; a camera
// without rules notifies every person, vehicle and animal (as before).

// RuleKinds are the kinds of objects a rule can watch.
var RuleKinds = []string{"person", "vehicle", "animal"}

// MaxRules caps the alert rules.
const MaxRules = 32

// ParseClock reads "HH:MM" into minutes since midnight.
func ParseClock(s string) (int, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || len(m) != 2 || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, fmt.Errorf("invalid time %q (HH:MM)", s)
	}
	return hh*60 + mm, nil
}

// ValidateRule checks and normalizes a rule (cameras: the ids that exist).
func ValidateRule(r *store.DetectRule, cameras []string) error {
	r.Name = strings.TrimSpace(r.Name)
	if len([]rune(r.Name)) > 80 || strings.ContainsFunc(r.Name, func(c rune) bool { return c < 0x20 || c == 0x7f }) {
		return errors.New("the rule name must have at most 80 characters")
	}
	if r.Camera != "" && !slices.Contains(cameras, r.Camera) {
		return errors.New("camera not found")
	}
	var kinds []string
	for _, k := range r.Objects {
		if !slices.Contains(RuleKinds, k) {
			return fmt.Errorf("unknown object %q (person, vehicle or animal)", k)
		}
		if !slices.Contains(kinds, k) {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 {
		return errors.New("choose what the rule watches: people, vehicles or animals")
	}
	r.Objects = kinds
	zones, err := ParseZones(r.Zones)
	if err != nil {
		return err
	}
	if len(zones) > 0 && r.Camera == "" {
		return errors.New("zones need one camera")
	}
	r.Zones = ""
	if len(zones) > 0 {
		r.Zones = zonesJSON(zones)
	}
	if (r.From == "") != (r.To == "") {
		return errors.New("give both hours, or none for all day")
	}
	if r.From != "" {
		f, err := ParseClock(r.From)
		if err != nil {
			return err
		}
		t, err := ParseClock(r.To)
		if err != nil {
			return err
		}
		if f == t {
			return errors.New("the start and end hours are the same: leave both empty for all day")
		}
		r.From, r.To = fmt.Sprintf("%02d:%02d", f/60, f%60), fmt.Sprintf("%02d:%02d", t/60, t%60)
	}
	var days []int
	for _, d := range r.Days {
		if d < 0 || d > 6 {
			return errors.New("invalid day")
		}
		if !slices.Contains(days, d) {
			days = append(days, d)
		}
	}
	slices.Sort(days)
	if len(days) == 7 {
		days = nil
	}
	r.Days = days
	switch r.Who {
	case "", "unknown":
	default:
		return errors.New("who must be anyone or unknown")
	}
	if r.Who == "unknown" && !slices.Contains(r.Objects, "person") {
		r.Who = ""
	}
	return nil
}

func zonesJSON(zones []Zone) string {
	parts := make([]string, len(zones))
	for i, z := range zones {
		f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
		parts[i] = `{"x":` + f(z.X) + `,"y":` + f(z.Y) + `,"w":` + f(z.W) + `,"h":` + f(z.H) + `}`
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// Active reports whether the rule's hours and days include at.
// Across midnight, the hours after midnight belong to the day the
// window started ("Friday 22:00 to 07:00" includes Saturday 03:00).
func Active(r *store.DetectRule, at time.Time) bool {
	now := at.Hour()*60 + at.Minute()
	day := int(at.Weekday())
	if r.From != "" {
		f, err1 := ParseClock(r.From)
		t, err2 := ParseClock(r.To)
		if err1 != nil || err2 != nil {
			return false
		}
		switch {
		case f < t:
			if now < f || now >= t {
				return false
			}
		case now >= f:
		case now < t:
			day = (day + 6) % 7 // started the day before
		default:
			return false
		}
	}
	return len(r.Days) == 0 || slices.Contains(r.Days, day)
}

// RulesFor are the enabled rules that watch a camera.
func RulesFor(rules []*store.DetectRule, camera string) []*store.DetectRule {
	var out []*store.DetectRule
	for _, r := range rules {
		if r.Enabled && (r.Camera == "" || r.Camera == camera) {
			out = append(out, r)
		}
	}
	return out
}

// Seen is what the detection saw on one event, for the rules.
type Seen struct {
	// Analyzed is false when the picture could not be analyzed (no model,
	// NAS too busy, failure): the rules then match on their hours only, so
	// nothing is missed during them.
	Analyzed bool
	Objects  []detect.Object
	// Known: names of the people recognized; Unknown: faces not recognized.
	// FacesOn: the face recognition looked at this event.
	Known   []string
	Unknown int
	FacesOn bool
}

// inZones reports whether an object is in the zones: its box overlaps one
// zone by at least a fifth of the box, or its bottom center (the feet, the
// wheels) is inside one. No zones, or no box (a detector giving labels
// only): yes.
func inZones(zones []Zone, b *detect.Box) bool {
	if len(zones) == 0 || b == nil {
		return true
	}
	fx, fy := b.X+b.W/2, b.Y+b.H
	for _, z := range zones {
		if fx >= z.X && fx <= z.X+z.W && fy >= z.Y && fy <= z.Y+z.H {
			return true
		}
		ix := min(b.X+b.W, z.X+z.W) - max(b.X, z.X)
		iy := min(b.Y+b.H, z.Y+z.H) - max(b.Y, z.Y)
		if ix > 0 && iy > 0 && b.W*b.H > 0 && ix*iy >= 0.2*b.W*b.H {
			return true
		}
	}
	return false
}

// RuleMatches reports whether one rule matches an event at that time.
func RuleMatches(r *store.DetectRule, at time.Time, s Seen) bool {
	if !r.Enabled || !Active(r, at) {
		return false
	}
	if !s.Analyzed {
		return true
	}
	zones, _ := ParseZones(r.Zones)
	for _, o := range s.Objects {
		kind := detect.Kind(o.Label)
		if kind == "" || !slices.Contains(r.Objects, kind) || !inZones(zones, o.Box) {
			continue
		}
		// Only strangers: a person counts unless every face seen was known.
		if kind == "person" && r.Who == "unknown" && s.FacesOn && len(s.Known) > 0 && s.Unknown == 0 {
			continue
		}
		return true
	}
	return false
}

// Matching are the rules of a camera that match an event, in their order.
func Matching(rules []*store.DetectRule, camera string, at time.Time, s Seen) []*store.DetectRule {
	var out []*store.DetectRule
	for _, r := range RulesFor(rules, camera) {
		if RuleMatches(r, at, s) {
			out = append(out, r)
		}
	}
	return out
}
