package api

import (
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/journal"
	"strataos/internal/store"
)

// The journal in the configuration backup: in its encrypted part only (it
// is private family data), text, day, place, photo paths and sharing — the
// photos themselves are in the backups of their folders. An import adds the
// entries missing here; an entry that exists is never overwritten.

func (s *Server) journalBackup() []journal.Entry {
	db, err := s.journalDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// journalPlan lists the entries of a file: new ones are added, the others left.
func (s *Server) journalPlan(list []journal.Entry, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "journal", Items: []confbackup.Item{}}
	db, err := s.journalDB()
	if err != nil {
		return sec
	}
	for _, e := range list {
		name := e.Title
		if name == "" {
			name = e.Day
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == e.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(e.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: e.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + e.Owner + " not found"})
		case db.Has(e.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: e.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: e.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) journal() {
	db, err := im.s.journalDB()
	if err != nil || im.p.secrets == nil {
		return
	}
	im.each("journal", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Journal, func(e journal.Entry) bool { return e.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Journal[i])
	})
}
