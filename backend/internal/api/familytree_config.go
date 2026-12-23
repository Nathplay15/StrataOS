package api

import (
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/familytree"
	"strataos/internal/store"
)

// The family trees in the configuration backup: in its encrypted part only
// (they are private family data), whole (people, families, the paths of
// the photos and the ids of the memories, sharing). An import adds the
// trees missing here; a tree that exists is never overwritten.

func (s *Server) familyTreeBackup() []familytree.Tree {
	db, err := s.familyTreeDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// familyTreePlan lists the trees of a file: new ones are added, the others left.
func (s *Server) familyTreePlan(list []familytree.Tree, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "familytree", Items: []confbackup.Item{}}
	db, err := s.familyTreeDB()
	if err != nil {
		return sec
	}
	for _, t := range list {
		name := t.Name
		if name == "" {
			name = t.ID
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == t.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(t.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: t.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + t.Owner + " not found"})
		case db.Has(t.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: t.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: t.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) familyTree() {
	db, err := im.s.familyTreeDB()
	if err != nil || im.p.secrets == nil {
		return
	}
	im.each("familytree", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.FamilyTree, func(t familytree.Tree) bool { return t.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.FamilyTree[i])
	})
}
