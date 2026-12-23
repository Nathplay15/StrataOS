package api

import (
	"os"
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/store"
	"strataos/internal/subscriptions"
)

// The subscriptions in the configuration backup: in its encrypted part
// only (private family data), with their sharing. An import adds the
// subscriptions missing here; one that exists is never overwritten.

func (s *Server) subsBackup() []subscriptions.Sub {
	if _, err := os.Stat(s.subsDir()); err != nil {
		return nil
	}
	db, err := s.subsDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// subsPlan lists the subscriptions of a file: new ones are added, the
// others left.
func (s *Server) subsPlan(list []subscriptions.Sub, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "subscriptions", Items: []confbackup.Item{}}
	if len(list) == 0 {
		return sec
	}
	db, err := s.subsDB()
	if err != nil {
		return sec
	}
	for _, x := range list {
		name := x.Name
		if name == "" {
			name = x.ID
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == x.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(x.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: x.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + x.Owner + " not found"})
		case db.Has(x.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: x.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: x.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) subscriptions() {
	if im.p.secrets == nil || len(im.p.secrets.Subscriptions) == 0 {
		return
	}
	db, err := im.s.subsDB()
	if err != nil {
		return
	}
	im.each("subscriptions", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Subscriptions, func(x subscriptions.Sub) bool { return x.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Subscriptions[i])
	})
}
