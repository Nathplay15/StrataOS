package api

import (
	"path/filepath"
	"slices"
	"sort"

	"strataos/internal/confbackup"
	"strataos/internal/filelock"
	"strataos/internal/store"
)

// The shared labels in the configuration backup: in its encrypted part
// only (the paths name the files). An import gives a shared folder of the
// same path its labels when it has none; labels already there are kept.

func (s *Server) fileLabelsPlan(all map[string]filelock.ShareLabels, file *confbackup.Config) confbackup.Section {
	sec := confbackup.Section{ID: "filelabels", Items: []confbackup.Item{}}
	paths := make([]string, 0, len(all))
	for p := range all {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if len(all[p].Labels) == 0 {
			continue
		}
		known := file != nil && slices.ContainsFunc(file.Shares, func(sh store.Share) bool { return sh.Path == p })
		s.store.Read(func(st *store.State) {
			for _, sh := range st.Shares {
				known = known || sh.Path == p
			}
		})
		name := filepath.Base(p)
		switch {
		case !known:
			sec.Items = append(sec.Items, confbackup.Item{Key: p, Name: name, Action: confbackup.Skip, Detail: "Shared folder not found"})
		case s.fileLabels().Has(p):
			sec.Items = append(sec.Items, confbackup.Item{Key: p, Name: name, Action: confbackup.Same})
		default:
			sec.Items = append(sec.Items, confbackup.Item{Key: p, Name: name, Action: confbackup.Create})
		}
	}
	return sec
}

func (im *importer) fileLabels() {
	if im.p.secrets == nil {
		return
	}
	im.each("filelabels", func(it confbackup.Item) error {
		v, ok := im.p.secrets.FileLabels[it.Key]
		if !ok {
			return nil
		}
		return im.s.fileLabels().Import(it.Key, v)
	})
}
