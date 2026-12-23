package api

import (
	"os"
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/school"
	"strataos/internal/store"
)

// The children's school profiles in the configuration backup: in its
// encrypted part only (private family data). An import adds the profiles
// missing here (and makes their Agenda calendar again); a profile that
// exists is never overwritten.

func (s *Server) schoolBackup() []school.Child {
	if _, err := os.Stat(s.schoolDir()); err != nil {
		return nil
	}
	db, err := s.schoolDB()
	if err != nil {
		return nil
	}
	all := db.All()
	for i := range all {
		all[i].Calendar = "" // made again on import
	}
	return all
}

// schoolPlan lists the profiles of a file: new ones are added, the others left.
func (s *Server) schoolPlan(list []school.Child, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "school", Items: []confbackup.Item{}}
	if len(list) == 0 {
		return sec
	}
	db, err := s.schoolDB()
	if err != nil {
		return sec
	}
	for _, c := range list {
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == c.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(c.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: c.ID, Name: c.Name, Action: confbackup.Skip, Detail: "Account " + c.Owner + " not found"})
		case db.Has(c.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: c.ID, Name: c.Name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: c.ID, Name: c.Name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) school() {
	if im.p.secrets == nil || len(im.p.secrets.School) == 0 {
		return
	}
	db, err := im.s.schoolDB()
	if err != nil {
		return
	}
	im.each("school", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.School, func(c school.Child) bool { return c.ID == it.Key })
		if i < 0 {
			return nil
		}
		c := im.p.secrets.School[i]
		c.Calendar = ""
		if err := db.Import(c); err != nil {
			return err
		}
		if got, err := db.Get(school.Who{User: c.Owner}, c.ID); err == nil {
			im.s.schoolSyncAgenda(db, got)
		}
		return nil
	})
}
