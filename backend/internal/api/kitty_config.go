package api

import (
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/kitty"
	"strataos/internal/store"
)

// The Kitty groups in the configuration backup: in its encrypted part only
// (they are private family data), whole (participants, expenses, rates and
// sharing). An import adds the groups missing here; a group that exists is
// never overwritten.

func (s *Server) kittyBackup() []kitty.Group {
	db, err := s.kittyDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// kittyPlan lists the groups of a file: new ones are added, the others left.
func (s *Server) kittyPlan(list []kitty.Group, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "kitty", Items: []confbackup.Item{}}
	db, err := s.kittyDB()
	if err != nil {
		return sec
	}
	for _, g := range list {
		name := g.Name
		if name == "" {
			name = g.ID
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == g.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(g.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: g.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + g.Owner + " not found"})
		case db.Has(g.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: g.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: g.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) kitty() {
	db, err := im.s.kittyDB()
	if err != nil || im.p.secrets == nil {
		return
	}
	im.each("kitty", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Kitty, func(g kitty.Group) bool { return g.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Kitty[i])
	})
}
