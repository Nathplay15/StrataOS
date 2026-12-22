package api

import (
	"os"
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/loans"
	"strataos/internal/store"
)

// The loans in the configuration backup: in its encrypted part only (they
// are private family data), without their photos. An import adds the
// loans missing here; a loan that exists is never overwritten.

func (s *Server) loansBackup() []loans.Loan {
	if _, err := os.Stat(s.loansDir()); err != nil {
		return nil
	}
	db, err := s.loansDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// loansPlan lists the loans of a file: new ones are added, the others left.
func (s *Server) loansPlan(list []loans.Loan, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "loans", Items: []confbackup.Item{}}
	if len(list) == 0 {
		return sec
	}
	db, err := s.loansDB()
	if err != nil {
		return sec
	}
	for _, l := range list {
		name := l.What
		if l.Person != "" {
			name += " (" + l.Person + ")"
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == l.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(l.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: l.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + l.Owner + " not found"})
		case db.Has(l.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: l.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: l.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) loans() {
	if im.p.secrets == nil || len(im.p.secrets.Loans) == 0 {
		return
	}
	db, err := im.s.loansDB()
	if err != nil {
		return
	}
	im.each("loans", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Loans, func(l loans.Loan) bool { return l.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Loans[i])
	})
}
