package api

import (
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/emergency"
	"strataos/internal/store"
)

// The emergency vaults in the configuration backup: in its encrypted part
// only (decrypted from the NAS key, sealed with the export passphrase; the
// key itself never leaves the NAS). An import adds the vault of an account
// that has none here; an existing vault is never overwritten, and requests
// still running are closed.

func (s *Server) emergencyBackup() []emergency.Vault {
	db, err := s.emergencyDB()
	if err != nil {
		return nil
	}
	return db.All()
}

// emergencyPlan lists the vaults of a file: new ones are added, the others left.
func (s *Server) emergencyPlan(list []emergency.Vault, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "emergency", Items: []confbackup.Item{}}
	db, err := s.emergencyDB()
	if err != nil {
		return sec
	}
	for _, v := range list {
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == v.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(v.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: v.Owner, Name: v.Owner, Action: confbackup.Skip, Detail: "Account " + v.Owner + " not found"})
		case db.Has(v.Owner):
			sec.Items = append(sec.Items, confbackup.Item{Key: v.Owner, Name: v.Owner, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: v.Owner, Name: v.Owner, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) emergency() {
	db, err := im.s.emergencyDB()
	if err != nil || im.p.secrets == nil {
		return
	}
	im.each("emergency", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Emergency, func(v emergency.Vault) bool { return v.Owner == it.Key })
		if i < 0 {
			return nil
		}
		return db.Import(im.p.secrets.Emergency[i], emergencyNow())
	})
}
