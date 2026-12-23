package api

import (
	"os"
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/store"
	"strataos/internal/upkeep"
)

// The house and car logbook in the configuration backup: in its encrypted
// part only (private family data), assets with their history, tasks and
// mileage, without the invoice files. An import adds the assets missing
// here; an asset that exists is never overwritten.

func (s *Server) upkeepBackup() []upkeep.Asset {
	if _, err := os.Stat(s.upkeepDir()); err != nil {
		return nil // never used
	}
	db, err := s.upkeepDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// upkeepPlan lists the assets of a file: new ones are added, the others left.
func (s *Server) upkeepPlan(list []upkeep.Asset, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "upkeep", Items: []confbackup.Item{}}
	if len(list) == 0 {
		return sec
	}
	db, err := s.upkeepDB()
	if err != nil {
		return sec
	}
	for _, a := range list {
		name := a.Name
		if name == "" {
			name = a.ID
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == a.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(a.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: a.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + a.Owner + " not found"})
		case db.Has(a.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: a.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: a.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) upkeep() {
	db, err := im.s.upkeepDB()
	if err != nil || im.p.secrets == nil {
		return
	}
	im.each("upkeep", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Upkeep, func(a upkeep.Asset) bool { return a.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Upkeep[i])
	})
}
