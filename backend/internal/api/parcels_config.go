package api

import (
	"os"
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/parcels"
	"strataos/internal/store"
)

// The parcels in the configuration backup: in its encrypted part only (it
// is private family data). An import adds the parcels missing here; a
// parcel that exists is never overwritten.

func (s *Server) parcelsBackup() []parcels.Parcel {
	if _, err := os.Stat(s.parcelsDir()); err != nil {
		return nil
	}
	db, err := s.parcelsDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// parcelsPlan lists the parcels of a file: new ones are added, the others left.
func (s *Server) parcelsPlan(list []parcels.Parcel, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "parcels", Items: []confbackup.Item{}}
	if len(list) == 0 {
		return sec
	}
	db, err := s.parcelsDB()
	if err != nil {
		return sec
	}
	for _, p := range list {
		name := p.Label
		if name == "" {
			name = p.Number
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

func (im *importer) parcels() {
	if im.p.secrets == nil || len(im.p.secrets.Parcels) == 0 {
		return
	}
	db, err := im.s.parcelsDB()
	if err != nil {
		return
	}
	im.each("parcels", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Parcels, func(p parcels.Parcel) bool { return p.ID == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Parcels[i])
	})
}
