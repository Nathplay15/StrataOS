package api

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"strataos/internal/confbackup"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// Favourite photos and videos in the configuration backup: in its
// encrypted part only (the paths name the files). An import adds the
// favourites missing here to the accounts that exist; none is removed.

func (s *Server) photoFavoritesBackup() map[string][]string {
	out := map[string][]string{}
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if len(u.PhotoFavorites) > 0 {
				out[u.Username] = slices.Clone(u.PhotoFavorites)
			}
		}
	})
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Server) photoFavoritesPlan(all map[string][]string, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "photofavorites", Items: []confbackup.Item{}}
	users := make([]string, 0, len(all))
	for u := range all {
		users = append(users, u)
	}
	slices.Sort(users)
	for _, u := range users {
		name := fmt.Sprintf("Favourite photos and videos of %s (%d)", u, len(all[u]))
		known := file != nil && slices.ContainsFunc(file.Users, func(x confbackup.User) bool { return x.Username == u })
		var cur []string
		s.store.Read(func(st *store.State) {
			if x := st.User(u); x != nil {
				known = true
				cur = slices.Clone(x.PhotoFavorites)
			}
		})
		if !known {
			sec.Items = append(sec.Items, confbackup.Item{Key: u, Name: name, Action: confbackup.Skip, Detail: "Account " + u + " not found"})
			continue
		}
		action := confbackup.Same
		for _, p := range all[u] {
			if !slices.Contains(cur, filepath.Clean(p)) {
				action = confbackup.Create
				break
			}
		}
		sec.Items = append(sec.Items, confbackup.Item{Key: u, Name: name, Action: action})
	}
	return sec
}

func (im *importer) photoFavorites() {
	if im.p.secrets == nil {
		return
	}
	im.each("photofavorites", func(it confbackup.Item) error {
		in := im.p.secrets.PhotoFavorites[it.Key]
		var paths []string
		for _, p := range in {
			if strings.HasPrefix(filepath.Clean(p), storage.MountRoot+"/") && len(p) <= 4096 {
				paths = append(paths, p)
			}
		}
		return im.s.store.Update(func(st *store.State) error {
			u := st.User(it.Key)
			if u == nil {
				return notFound("account not found: " + it.Key)
			}
			u.PhotoFavorites, _ = store.AddFavorites(u.PhotoFavorites, paths)
			return nil
		})
	})
}
