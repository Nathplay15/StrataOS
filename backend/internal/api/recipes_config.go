package api

import (
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/recipes"
	"strataos/internal/store"
)

// The recipes in the configuration backup: in its encrypted part only (they
// are private family data), text, tags and sharing, without their photos.
// An import adds the recipes missing here; a recipe that exists is never
// overwritten.

func (s *Server) recipesBackup() []recipes.Recipe {
	db, err := s.recipesDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// recipesPlan lists the recipes of a file: new ones are added, the others left.
func (s *Server) recipesPlan(list []recipes.Recipe, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "recipes", Items: []confbackup.Item{}}
	db, err := s.recipesDB()
	if err != nil {
		return sec
	}
	for _, r := range list {
		name := r.Title
		if name == "" {
			name = r.ID
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == r.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(r.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: r.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + r.Owner + " not found"})
		case db.Has(r.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: r.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: r.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) recipes() {
	db, err := im.s.recipesDB()
	if err != nil || im.p.secrets == nil {
		return
	}
	im.each("recipes", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Recipes, func(r recipes.Recipe) bool { return r.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Recipes[i])
	})
}
