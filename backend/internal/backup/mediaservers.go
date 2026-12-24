package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"strataos/internal/mediasrv"
	"strataos/internal/store"
	"strataos/internal/syncthing"
	"strataos/internal/sys"
)

// Media servers installed as packages (Jellyfin, Plex), and Syncthing, in backup tasks:
// each one listed in t.MediaServers is written as mediaservers/<id>/ at the
// destination (local rsync), or into the staging folder sent with the
// other folders (rsync over SSH, restic): one folder per data folder of the
// package (var_lib_jellyfin, etc_jellyfin…) and a manifest.json saying
// where each goes back. Their media are shared folders, backed up as such.
// A media server in a container is backed up with its Docker stack.

// mediaServerManifest says where the folders of a backup go back.
type mediaServerManifest struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Service string            `json:"service"`
	Folders map[string]string `json:"folders"` // folder in the backup → path on the NAS
	Date    time.Time         `json:"date"`
}

// MediaServerFolder names the backup folder of a data folder.
func MediaServerFolder(path string) string {
	return strings.ReplaceAll(strings.Trim(path, "/"), "/", "_")
}

func validateMediaServers(t *store.BackupTask) error {
	if len(t.MediaServers) == 0 {
		return nil
	}
	if t.Kind == "zfs" || t.Kind == "sync" || t.DestType == "datastore" || IsPull(t) {
		return fmt.Errorf("this backup type cannot include media servers")
	}
	seen := map[string]bool{}
	for _, id := range t.MediaServers {
		if _, ok := packagedServer(id); !ok {
			return fmt.Errorf("unknown media server %q", id)
		}
		if seen[id] {
			return fmt.Errorf("%s is listed twice", id)
		}
		seen[id] = true
	}
	if t.StackMode != "" && t.StackMode != "live" {
		return fmt.Errorf("unknown stack backup mode %q", t.StackMode)
	}
	for _, s := range t.Sources {
		if t.Kind == "rsync" && filepath.Base(s) == "mediaservers" {
			return fmt.Errorf("a source folder named \"mediaservers\" would overwrite the media server backups")
		}
	}
	return nil
}

// packagedServer is a server of t.MediaServers: Jellyfin, Plex, or
// Syncthing (its settings, device keys and database; the folders it syncs
// are shared folders, backed up as such).
func packagedServer(id string) (mediasrv.Def, bool) {
	if id == "syncthing" {
		return mediasrv.Def{ID: id, Name: "Syncthing", Service: syncthing.Service, Data: []string{syncthing.Home}}, true
	}
	if d := mediasrv.Find(id); d != nil {
		return *d, true
	}
	return mediasrv.Def{}, false
}

// mediaServerRun stops and starts a service (a variable for tests).
var mediaServerRun = func(ctx context.Context, args ...string) error {
	_, err := sys.RunOpts(ctx, sys.Opts{Timeout: 5 * time.Minute}, "systemctl", args...)
	return err
}

// mediaServerCopy copies a folder (a variable for tests).
var mediaServerCopy = func(ctx context.Context, from, to string) error {
	_, err := sys.RunOpts(ctx, sys.Opts{Timeout: 12 * time.Hour}, "rsync", "-aHAX", "--delete", from+"/", to+"/")
	return err
}

// exportMediaServers writes the media servers of a task into parent/mediaservers.
func exportMediaServers(ctx context.Context, t *store.BackupTask, parent string, p Progress) error {
	if len(t.MediaServers) == 0 {
		return nil
	}
	root := filepath.Join(parent, "mediaservers")
	for _, id := range t.MediaServers {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		d, ok := packagedServer(id)
		if !ok {
			continue
		}
		dir := filepath.Join(root, id)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		m := mediaServerManifest{ID: id, Name: d.Name, Service: d.Service, Folders: map[string]string{}, Date: time.Now()}
		var folders []string
		for _, f := range d.Data {
			if _, err := os.Stat(f); err == nil {
				folders = append(folders, f)
			}
		}
		if len(folders) == 0 {
			p.Log("Media server %s: not installed as a package, skipped", d.Name)
			continue
		}
		stop := t.StackMode != "live"
		if stop {
			p.Log("Stopping %s during the copy", d.Name)
			if err := mediaServerRun(ctx, "stop", d.Service); err != nil {
				return fmt.Errorf("%s: %w", d.Name, err)
			}
		}
		err := func() error {
			for _, f := range folders {
				name := MediaServerFolder(f)
				m.Folders[name] = f
				if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
					return err
				}
				if err := mediaServerCopy(ctx, f, filepath.Join(dir, name)); err != nil {
					return err
				}
			}
			b, _ := json.MarshalIndent(m, "", "  ")
			return os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o600)
		}()
		if stop {
			if serr := mediaServerRun(context.WithoutCancel(ctx), "start", d.Service); serr != nil && err == nil {
				err = serr
			}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", d.Name, err)
		}
		p.Log("Media server %s: %d folders copied", d.Name, len(folders))
	}
	return nil
}
