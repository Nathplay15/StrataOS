package api

import (
	"slices"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/garden"
	"strataos/internal/store"
)

// The garden in the configuration backup: in its encrypted part only (it is
// private family data), the plants and the journal without their photos.
// An import adds the plants and entries missing here; one that exists is
// never overwritten.

func (s *Server) gardenBackup() *garden.Backup {
	if !s.gardenUsed() {
		return nil
	}
	db, err := s.gardenDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// gardenPlan lists the plants and entries of a file: new ones are added,
// the others left.
func (s *Server) gardenPlan(b *garden.Backup, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "garden", Items: []confbackup.Item{}}
	if b == nil {
		return sec
	}
	db, err := s.gardenDB()
	if err != nil {
		return sec
	}
	known := func(owner string) bool {
		ok := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == owner })
		s.store.Read(func(st *store.State) { ok = ok || st.User(owner) != nil })
		return ok
	}
	add := func(key, name, owner string) {
		switch {
		case !known(owner):
			sec.Items = append(sec.Items, confbackup.Item{Key: key, Name: name, Action: confbackup.Skip, Detail: "Account " + owner + " not found"})
		case db.Has(key):
			sec.Items = append(sec.Items, confbackup.Item{Key: key, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: key, Name: name, Action: confbackup.Create})
		}
	}
	for _, p := range b.Plants {
		add(p.ID, p.Name, p.Owner)
	}
	for _, e := range b.Entries {
		name := []rune(e.Date + " " + e.Text)
		if len(name) > 60 {
			name = append(name[:59], '…')
		}
		add(e.ID, string(name), e.Owner)
	}
	return sec
}

func (im *importer) garden() {
	db, err := im.s.gardenDB()
	if err != nil || im.p.secrets == nil || im.p.secrets.Garden == nil {
		return
	}
	b := im.p.secrets.Garden
	now := time.Now()
	// Plants first (the sections' items keep the file's order): an entry
	// about a plant finds it.
	im.each("garden", func(it confbackup.Item) error {
		if i := slices.IndexFunc(b.Plants, func(p garden.Plant) bool { return p.ID == it.Key }); i >= 0 {
			return db.ImportPlant(b.Plants[i], now)
		}
		if i := slices.IndexFunc(b.Entries, func(e garden.Entry) bool { return e.ID == it.Key }); i >= 0 {
			return db.ImportEntry(b.Entries[i], now)
		}
		return nil
	})
}
