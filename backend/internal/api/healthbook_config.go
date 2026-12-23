package api

import (
	"os"
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/healthbook"
	"strataos/internal/store"
)

// The health records in the configuration backup: in its encrypted part
// only (the most private family data), the records, their entries and who
// sees them, without their scans. An import adds the records missing here;
// a record that exists is never overwritten.

func (s *Server) healthBackup() []healthbook.Record {
	if _, err := os.Stat(s.healthDir()); err != nil {
		return nil
	}
	db, err := s.healthDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// healthPlan lists the records of a file: new ones are added, the others left.
func (s *Server) healthPlan(list []healthbook.Record, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "health", Items: []confbackup.Item{}}
	if len(list) == 0 {
		return sec
	}
	db, err := s.healthDB()
	if err != nil {
		return sec
	}
	for _, rec := range list {
		name := rec.Name
		if name == "" {
			name = rec.ID
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == rec.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(rec.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: rec.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + rec.Owner + " not found"})
		case db.Has(rec.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: rec.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: rec.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) health() {
	if im.p.secrets == nil || len(im.p.secrets.Health) == 0 {
		return
	}
	db, err := im.s.healthDB()
	if err != nil {
		return
	}
	im.each("health", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Health, func(x healthbook.Record) bool { return x.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Health[i])
	})
}
