package api

import (
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/saasbackup"
	"strataos/internal/store"
)

// The Microsoft 365 and Google account backups in the configuration
// backup: in its encrypted part only, with their secrets opened (the key
// that seals them stays on this NAS). An import adds the missing ones,
// sealed again with the key of the NAS that imports them; one that exists
// is never overwritten.

func (s *Server) saasBackup() []confbackup.SaaSAccount {
	var list []store.SaaSAccount
	s.store.Read(func(st *store.State) {
		for _, a := range st.SaaSAccounts {
			list = append(list, *a)
		}
	})
	var out []confbackup.SaaSAccount
	for _, a := range list {
		sec, err := saasbackup.Open(a.ID, a.Sealed)
		if err != nil {
			continue
		}
		a.Sealed, a.History, a.Reconnect = "", nil, false
		out = append(out, confbackup.SaaSAccount{Account: a, Secrets: sec})
	}
	return out
}

func (s *Server) saasPlan(list []confbackup.SaaSAccount) confbackup.Section {
	sec := confbackup.Section{ID: "saasBackups", Items: []confbackup.Item{}}
	s.store.Read(func(st *store.State) {
		for _, x := range list {
			a := x.Account
			switch {
			case st.SaaSAccount(a.ID) != nil:
				sec.Items = append(sec.Items, confbackup.Item{Key: a.ID, Name: a.Name, Action: confbackup.Same})
			default:
				sec.Items = append(sec.Items, confbackup.Item{Key: a.ID, Name: a.Name, Action: confbackup.Create})
			}
		}
	})
	return sec
}

func (im *importer) saas() {
	if im.p.secrets == nil {
		return
	}
	im.each("saasBackups", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.SaaS, func(x confbackup.SaaSAccount) bool { return x.Account.ID == it.Key })
		if i < 0 {
			return nil
		}
		a := im.p.secrets.SaaS[i].Account
		sealed, err := saasbackup.Seal(a.ID, im.p.secrets.SaaS[i].Secrets)
		if err != nil {
			return err
		}
		a.Sealed, a.History = sealed, []store.ScheduleRun{}
		return im.s.store.Update(func(st *store.State) error {
			if st.SaaSAccount(a.ID) == nil {
				st.SaaSAccounts = append(st.SaaSAccounts, &a)
			}
			return nil
		})
	})
}
