package api

import (
	"slices"

	"strataos/internal/budget"
	"strataos/internal/confbackup"
	"strataos/internal/store"
)

// The budgets in the configuration backup: in its encrypted part only
// (they are private family data). An import adds the budgets missing here;
// a budget that exists is never overwritten.

func (s *Server) budgetBackup() []budget.Book {
	db, err := s.budgetDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// budgetPlan lists the budgets of a file: new ones are added, the others left.
func (s *Server) budgetPlan(list []budget.Book, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "budget", Items: []confbackup.Item{}}
	db, err := s.budgetDB()
	if err != nil {
		return sec
	}
	for _, b := range list {
		name := b.Name
		if name == "" {
			name = b.ID
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == b.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(b.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: b.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + b.Owner + " not found"})
		case db.Has(b.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: b.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: b.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) budget() {
	db, err := im.s.budgetDB()
	if err != nil || im.p.secrets == nil {
		return
	}
	im.each("budget", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Budget, func(b budget.Book) bool { return b.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Budget[i])
	})
}
