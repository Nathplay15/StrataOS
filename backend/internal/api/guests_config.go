package api

import (
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/guests"
	"strataos/internal/store"
)

// The house books of the guest passes app in the configuration backup: in
// its encrypted part only (Wi-Fi passwords, phone numbers). The passes are
// not saved: they are temporary, and an old backup must never bring a
// revoked or expired address back. An import adds the books missing here;
// a book that exists is never overwritten.

func (s *Server) guestsBackup() []guests.Home {
	out := []guests.Home{}
	s.store.Read(func(st *store.State) {
		for _, h := range st.GuestsApp.Homes {
			c := *h
			c.Contacts, c.Users, c.Groups = slices.Clone(h.Contacts), slices.Clone(h.Users), slices.Clone(h.Groups)
			out = append(out, c)
		}
	})
	return out
}

// guestsPlan lists the books of a file: new ones are added, the others left.
func (s *Server) guestsPlan(list []guests.Home, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "guests", Items: []confbackup.Item{}}
	for _, h := range list {
		name := h.Title
		if name == "" {
			name = h.Owner
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == h.Owner })
		exists := false
		s.store.Read(func(st *store.State) {
			known = known || st.User(h.Owner) != nil
			exists = findHome(st, h.Owner) != nil
		})
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: h.Owner, Name: name, Action: confbackup.Skip, Detail: "Account " + h.Owner + " not found"})
		case exists:
			sec.Items = append(sec.Items, confbackup.Item{Key: h.Owner, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: h.Owner, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) guests() {
	if im.p.secrets == nil {
		return
	}
	im.each("guests", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.Guests, func(h guests.Home) bool { return h.Owner == it.Key })
		if i < 0 {
			return nil
		}
		h := im.p.secrets.Guests[i]
		return im.s.store.Update(func(st *store.State) error {
			if findHome(st, h.Owner) != nil || st.User(h.Owner) == nil {
				return nil
			}
			allowed := h.WiFi.Mode == guests.WiFiHotspot && st.User(h.Owner).Role == "admin"
			if err := guests.Normalize(&h, allowed); err != nil {
				return err
			}
			st.GuestsApp.Homes = append(st.GuestsApp.Homes, &h)
			return nil
		})
	})
}
