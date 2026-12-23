package api

import (
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/news"
	"strataos/internal/store"
)

// The feeds of the News app in the configuration backup: in its encrypted
// part only (what someone reads is private), addresses, names, folders and
// sharing, without the articles. An import adds the feeds missing here (the
// NAS then fetches them); a feed already followed is left as it is.

func (s *Server) newsBackup() []news.Sub {
	db, err := s.newsDB()
	if err != nil {
		return nil
	}
	return db.Backup()
}

// newsPlan lists the feeds of a file: new ones are added, the others left.
func (s *Server) newsPlan(list []news.Sub, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "news", Items: []confbackup.Item{}}
	db, err := s.newsDB()
	if err != nil {
		return sec
	}
	for _, sb := range list {
		name := sb.Owner + ": " + sb.URL
		if sb.Title != "" {
			name = sb.Owner + ": " + sb.Title
		}
		known := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == sb.Owner })
		s.store.Read(func(st *store.State) { known = known || st.User(sb.Owner) != nil })
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: sb.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + sb.Owner + " not found"})
		case db.Has(sb):
			sec.Items = append(sec.Items, confbackup.Item{Key: sb.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: sb.ID, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) news() {
	db, err := im.s.newsDB()
	if err != nil || im.p.secrets == nil {
		return
	}
	added := false
	im.each("news", func(it confbackup.Item) error {
		i := slices.IndexFunc(im.p.secrets.News, func(sb news.Sub) bool { return sb.ID == it.Key })
		if i < 0 {
			return nil
		}
		added = true
		return db.Import(im.p.secrets.News[i])
	})
	if added {
		im.s.newsKick()
	}
}
