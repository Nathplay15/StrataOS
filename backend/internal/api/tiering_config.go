package api

import (
	"errors"
	"slices"

	"strataos/internal/confbackup"
	"strataos/internal/store"
)

// tiering applies the cloud tiering section of a configuration file: the
// bucket, the folders and the encryption key, so the files kept in the
// cloud (placeholders restored from a snapshot or a replica, or an old
// bucket) can be read back by this NAS. A NAS that already has its own
// key is never given another one.
func (im *importer) tiering() {
	f := im.p.full.Tiering
	if f == nil || im.p.secrets == nil {
		return
	}
	key := im.p.secrets.Tiering["key"]
	im.each("tiering", func(it confbackup.Item) error {
		if len(key) != 64 {
			return errors.New("encryption key missing from the file")
		}
		if err := im.s.store.Update(func(st *store.State) error {
			if st.Tiering.Key != "" && st.Tiering.Key != key {
				return errors.New("this NAS already has its own cloud tiering key")
			}
			st.Tiering.Key = key
			st.Tiering.Target = f.Target
			st.Tiering.RunHour, st.Tiering.Paused = f.RunHour, f.Paused
			for _, r := range f.Rules {
				if !slices.ContainsFunc(st.Tiering.Rules, func(x store.TieringRule) bool { return x.ID == r.ID || x.Folder == r.Folder }) {
					st.Tiering.Rules = append(st.Tiering.Rules, r)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		return im.s.tieringApply(im.ctx)
	})
}
