package api

import (
	"os"
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/store"
	"strataos/internal/warranty"
)

// The home inventory in the configuration backup: in its encrypted part
// only (private family data), the items and their sharing, without their
// photos and files. An import adds the items missing here; an item that
// exists is never overwritten.

func (s *Server) warrantyBackup() []warranty.Item {
	if _, err := os.Stat(s.warrantyDir()); err != nil {
		return nil
	}
	db, err := s.warrantyDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// warrantyPlan lists the items of a file: new ones are added, the others left.
func (s *Server) warrantyPlan(list []warranty.Item, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "warranty", Items: []confbackup.Item{}}
	if len(list) == 0 {
		return sec
	}
	db, err := s.warrantyDB()
	if err != nil {
		return sec
	}
	for _, it := range list {
		name := it.Name
		if name == "" {
			name = it.ID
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

func (im *importer) warranty() {
	if im.p.secrets == nil || len(im.p.secrets.Warranty) == 0 {
		return
	}
	db, err := im.s.warrantyDB()
	if err != nil {
		return
	}
	im.each("warranty", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Warranty, func(x warranty.Item) bool { return x.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Warranty[i])
	})
}
