package api

import (
	"os"
	"path/filepath"
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/meals"
	"strataos/internal/store"
)

// The meal plans in the configuration backup: in its encrypted part only
// (private family data), plans with their sharing and meals. An import
// adds the plans missing here; a plan that exists is never overwritten.

func (s *Server) mealsBackup() []meals.Plan {
	if _, err := os.Stat(filepath.Join(s.dataDir, "meals")); err != nil {
		return nil // never used
	}
	if _, bad := mealsBroken.Load(s.dataDir); bad {
		return nil
	}
	return s.meals().All()
}

// mealsPlan lists the plans of a file: new ones are added, the others left.
func (s *Server) mealsPlan(list []meals.Plan, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "meals", Items: []confbackup.Item{}}
	db := s.meals()
	for _, p := range list {
		name := p.Name
		if name == "" {
			name = p.ID
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == p.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(p.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: p.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + p.Owner + " not found"})
		case db.Has(p.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: p.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: p.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) meals() {
	if im.p.secrets == nil {
		return
	}
	if _, bad := mealsBroken.Load(im.s.dataDir); bad {
		return
	}
	db := im.s.meals()
	im.each("meals", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Meals, func(p meals.Plan) bool { return p.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Meals[i])
	})
}
