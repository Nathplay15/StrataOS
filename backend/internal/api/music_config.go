package api

import (
	"fmt"
	"slices"
	"strings"

	"strataos/internal/confbackup"
	"strataos/internal/music"
	"strataos/internal/store"
)

// The Music app in the configuration backup: the playlists and favourite
// songs, in its encrypted part only (they are private family data; the
// songs themselves are files of the shares, backed up with them). An
// import adds the playlists missing here and the missing favourites; a
// playlist that exists is never overwritten.

func (s *Server) musicBackup() *music.Backup {
	_, l, err := s.musicData()
	if err != nil {
		return nil
	}
	return l.Export()
}

// musicPlan lists the playlists and favourites of a file.
func (s *Server) musicPlan(b *music.Backup, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "music", Items: []confbackup.Item{}}
	if b == nil { // a file without music (older, or nothing to save)
		return sec
	}
	_, l, err := s.musicData()
	if err != nil {
		return sec
	}
	known := func(user string) bool {
		ok := file != nil && slices.ContainsFunc(file.Users, func(u confbackup.User) bool { return u.Username == user })
		s.store.Read(func(st *store.State) { ok = ok || st.User(user) != nil })
		return ok
	}
	for _, p := range b.Playlists {
		name := p.Name + " (" + p.Owner + ")"
		switch {
		case !known(p.Owner):
			sec.Items = append(sec.Items, confbackup.Item{Key: "playlist:" + p.ID, Name: name, Action: confbackup.Skip, Detail: "Account " + p.Owner + " not found"})
		case l.Has(p.ID):
			sec.Items = append(sec.Items, confbackup.Item{Key: "playlist:" + p.ID, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: "playlist:" + p.ID, Name: name, Action: confbackup.Create})
		}
	}
	users := make([]string, 0, len(b.Favorites))
	for u := range b.Favorites {
		users = append(users, u)
	}
	slices.Sort(users)
	for _, u := range users {
		name := fmt.Sprintf("Favourite songs of %s (%d)", u, len(b.Favorites[u]))
		if !known(u) {
			sec.Items = append(sec.Items, confbackup.Item{Key: "favorites:" + u, Name: name, Action: confbackup.Skip, Detail: "Account " + u + " not found"})
			continue
		}
		cur := l.Favorites(u)
		action := confbackup.Same
		for _, p := range b.Favorites[u] {
			if !slices.Contains(cur, p) {
				action = confbackup.Create
				break
			}
		}
		sec.Items = append(sec.Items, confbackup.Item{Key: "favorites:" + u, Name: name, Action: action})
	}
	return sec
}

func (im *importer) music() {
	_, l, err := im.s.musicData()
	if err != nil || im.p.secrets == nil || im.p.secrets.Music == nil {
		return
	}
	b := im.p.secrets.Music
	im.each("music", func(it confbackup.Item) error {
		if id, ok := strings.CutPrefix(it.Key, "playlist:"); ok {
			i := slices.IndexFunc(b.Playlists, func(p music.Playlist) bool { return p.ID == id })
			if i < 0 {
				return nil
			}
			return l.Import(b.Playlists[i])
		}
		if u, ok := strings.CutPrefix(it.Key, "favorites:"); ok {
			return l.ImportFavorites(u, b.Favorites[u])
		}
		return nil
	})
}
