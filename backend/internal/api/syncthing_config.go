package api

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/mediasrv"
	"strataos/internal/store"
	"strataos/internal/syncthing"
	"strataos/internal/sys"
)

// The NAS's Syncthing in the configuration backup: in its encrypted part
// only (its private key makes its device ID), its settings and the shared
// folders it is given; not its database (Syncthing scans the folders
// again). An import onto a NAS where Syncthing is installed as a package
// gives it back its device ID, so the phones and computers paired with it
// find it again; the folders follow the shared folders of the same name.

func (s *Server) syncthingBackup() *confbackup.SyncthingBackup {
	if !syncthingInstalled() {
		return nil
	}
	b := &confbackup.SyncthingBackup{Files: map[string][]byte{}}
	for _, f := range syncthing.KeyFiles {
		if data, err := os.ReadFile(filepath.Join(syncthingHome, f)); err == nil {
			b.Files[f] = data
		}
	}
	if b.Files["config.xml"] == nil || b.Files["cert.pem"] == nil || b.Files["key.pem"] == nil {
		return nil
	}
	m := s.syncthingState()
	b.DeviceID, b.Binds, b.Folders = m.DeviceID, m.Binds, m.Folders
	return b
}

// syncthingPlan: the backup's Syncthing replaces the settings and device
// ID of this one (the same device: nothing to do).
func (s *Server) syncthingPlan(b *confbackup.SyncthingBackup) confbackup.Section {
	sec := confbackup.Section{ID: "syncthing", Items: []confbackup.Item{}}
	if b == nil || len(b.Files) == 0 {
		return sec
	}
	name := "Syncthing"
	if len(b.DeviceID) >= 7 {
		name += " (" + b.DeviceID[:7] + ")"
	}
	it := confbackup.Item{Key: "syncthing", Name: name}
	switch {
	case !syncthingInstalled():
		it.Action, it.Detail = confbackup.Skip, "Install Syncthing first (App Center → Syncthing), then import again"
	case b.DeviceID != "" && b.DeviceID == s.syncthingState().DeviceID:
		it.Action = confbackup.Same
	default:
		it.Action, it.Detail = confbackup.Update, "Its device ID and settings come back; the paired devices find the NAS again"
	}
	sec.Items = append(sec.Items, it)
	return sec
}

// syncthingRestorePlan maps the folders of the backup to the shared folders
// of this NAS with the same name: the binds kept (their folder is here) and
// the paths of config.xml to change.
func syncthingRestorePlan(b *confbackup.SyncthingBackup, shares []mediasrv.Share, exists func(string) bool) (binds []store.MediaBind, ids map[string]string, paths map[string]string) {
	ids, paths = map[string]string{}, map[string]string{}
	for _, x := range b.Binds {
		if x.Share != "" {
			i := slices.IndexFunc(shares, func(sh mediasrv.Share) bool { return sh.Name == x.Share })
			if i < 0 {
				continue
			}
			if p := shares[i].Path; p != x.Src {
				paths[x.Dst] = p
				if id, ok := b.Folders[x.Src]; ok {
					ids[p] = id
				}
				x.Src, x.Dst = p, p
			} else if id, ok := b.Folders[x.Src]; ok {
				ids[x.Src] = id
			}
		} else if !exists(x.Src) {
			continue
		}
		binds = append(binds, x)
	}
	return binds, ids, paths
}

func (im *importer) syncthing() {
	b := im.p.secrets
	if b == nil || b.Syncthing == nil {
		return
	}
	im.each("syncthing", func(it confbackup.Item) error {
		if !syncthingInstalled() {
			return errors.New("Syncthing is not installed as a package")
		}
		exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
		binds, ids, paths := syncthingRestorePlan(b.Syncthing, im.s.syncthingShares(), exists)
		if _, err := sys.RunOpts(im.ctx, sys.Opts{Output: im.j}, "systemctl", "stop", syncthing.Service); err != nil {
			return err
		}
		if err := os.MkdirAll(syncthingHome, 0o750); err != nil {
			return err
		}
		// The database of the other identity is kept aside: Syncthing
		// scans the folders again.
		stamp := time.Now().Format("20060102-150405")
		for _, d := range syncthing.DBDirs {
			if p := filepath.Join(syncthingHome, d); exists(p) {
				if err := os.Rename(p, p+".strataos-"+stamp); err != nil {
					return err
				}
			}
		}
		for _, f := range syncthing.KeyFiles {
			data, ok := b.Syncthing.Files[f]
			if !ok {
				continue
			}
			if f == "config.xml" {
				data = syncthing.RewritePaths(data, paths)
			}
			if err := os.WriteFile(filepath.Join(syncthingHome, f), data, 0o600); err != nil {
				return err
			}
		}
		if _, err := sys.RunOpts(im.ctx, sys.Opts{Output: im.j}, "chown", "-R", syncthing.User+":"+syncthing.User, syncthingHome); err != nil {
			return err
		}
		if err := im.s.syncthingUpdate(func(m *store.Syncthing) {
			m.Binds, m.Folders, m.DeviceID = binds, ids, b.Syncthing.DeviceID
		}); err != nil {
			return err
		}
		return im.s.syncthingSetup(im.ctx, im.j)
	})
}
