package api

import (
	"os"
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/library"
	"strataos/internal/store"
)

// The home library in the configuration backup: in its encrypted part only
// (family data), without the covers. An import adds the items missing
// here; an item that exists is never overwritten.

func (s *Server) libraryBackup() []library.Item {
	if _, err := os.Stat(s.libraryDir()); err != nil {
		return nil
	}
	db, err := s.libraryDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// libraryPlan lists the items of a file: new ones are added, the others left.
func (s *Server) libraryPlan(list []library.Item, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "library", Items: []confbackup.Item{}}
	if len(list) == 0 {
		return sec
	}
	db, err := s.libraryDB()
	if err != nil {
		return sec
	}
	for _, it := range list {
		name := it.Title
		if it.Creators != "" {
			name += " (" + it.Creators + ")"
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == it.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(it.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: it.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + it.Owner + " not found"})
		case db.Has(it.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: it.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: it.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) library() {
	if im.p.secrets == nil || len(im.p.secrets.Library) == 0 {
		return
	}
	db, err := im.s.libraryDB()
	if err != nil {
		return
	}
	im.each("library", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Library, func(x library.Item) bool { return x.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Library[i])
	})
}
