package garden

import (
	"slices"
	"sort"
	"time"
)

// Backup is the garden in the configuration backup: the plants and the
// journal (texts, dates, sharing), without their photos.
type Backup struct {
	Plants  []Plant `json:"plants,omitempty"`
	Entries []Entry `json:"entries,omitempty"`
}

// All returns every plant and entry, without photos (the configuration
// backup).
func (s *Store) All() *Backup {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.d.Plants)+len(s.d.Entries) == 0 {
		return nil
	}
	b := &Backup{}
	for _, p := range s.d.Plants {
		c := p.clone()
		c.Photos = []Photo{}
		b.Plants = append(b.Plants, c)
	}
	for _, e := range s.d.Entries {
		c := e.clone()
		c.Photos = []Photo{}
		b.Entries = append(b.Entries, c)
	}
	sort.Slice(b.Plants, func(i, j int) bool { return b.Plants[i].ID < b.Plants[j].ID })
	sort.Slice(b.Entries, func(i, j int) bool { return b.Entries[i].ID < b.Entries[j].ID })
	return b
}

// Has tells whether a plant or an entry exists.
func (s *Store) Has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.d.plant(id) != nil || s.d.entry(id) != nil
}

// ImportPlant adds a plant of a configuration backup (never overwriting
// one). Its content is checked like any input.
func (s *Store) ImportPlant(p Plant, now time.Time) error {
	if !idRe.MatchString(p.ID) || p.Owner == "" {
		return invalid("Invalid plant.")
	}
	name := p.Name
	if name == "" {
		name = "?"
	}
	n := &Plant{ID: p.ID, Owner: p.Owner, Photos: []Photo{}, Created: p.Created, Updated: p.Updated, UpdatedBy: p.UpdatedBy, Rev: max(p.Rev, 1)}
	in := PlantInput{Name: &name, Kind: &p.Kind, Place: &p.Place, Notes: &p.Notes,
		WaterEvery: &p.Water.Every, WaterLast: &p.Water.Last, FeedEvery: &p.Feed.Every, FeedLast: &p.Feed.Last,
		RepotEvery: &p.Repot.Every, RepotLast: &p.Repot.Last, NoRemind: &p.NoRemind}
	if err := in.apply(n, now); err != nil {
		return err
	}
	for _, c := range []struct{ src, dst *Care }{{&p.Water, &n.Water}, {&p.Feed, &n.Feed}, {&p.Repot, &n.Repot}} {
		for _, h := range c.src.History {
			if d, err := CheckDate(h, now); err == nil && d != "" && !slices.Contains(c.dst.History, d) {
				c.dst.History = append(c.dst.History, d)
			}
		}
		c.dst.History = trimHistory(c.dst.History)
		c.dst.LastBy = c.src.LastBy
	}
	sh, err := cleanShare(p.Share, n.Owner)
	if err != nil {
		return err
	}
	n.Share = sh
	if n.Created.IsZero() {
		n.Created = now.UTC().Truncate(time.Second)
	}
	if n.Updated.IsZero() {
		n.Updated = n.Created
	}
	return s.change(func(d *Data) error {
		if d.plant(n.ID) != nil {
			return nil
		}
		d.Plants = append(d.Plants, n)
		return nil
	})
}

// ImportEntry adds a journal entry of a configuration backup (never
// overwriting one; plants first: an entry about a plant that is not here
// becomes an entry about the garden).
func (s *Store) ImportEntry(e Entry, now time.Time) error {
	if !idRe.MatchString(e.ID) || e.Owner == "" {
		return invalid("Invalid journal entry.")
	}
	date, err := CheckDate(e.Date, now)
	if err != nil {
		return err
	}
	if date == "" {
		date = Today(now)
	}
	text, err := cleanField(e.Text, MaxText, true, "The text is too long ({0} characters at most).")
	if err != nil {
		return err
	}
	sh, err := cleanShare(e.Share, e.Owner)
	if err != nil {
		return err
	}
	sh.Edit = false
	n := &Entry{ID: e.ID, Owner: e.Owner, Date: date, Text: text, Plant: e.Plant, Photos: []Photo{}, Share: sh, Created: e.Created, Updated: e.Updated}
	if n.Created.IsZero() {
		n.Created = now.UTC().Truncate(time.Second)
	}
	if n.Updated.IsZero() {
		n.Updated = n.Created
	}
	return s.change(func(d *Data) error {
		if d.entry(n.ID) != nil {
			return nil
		}
		if n.Plant != "" && d.plant(n.Plant) == nil {
			n.Plant = ""
		}
		d.Entries = append(d.Entries, n)
		return nil
	})
}
