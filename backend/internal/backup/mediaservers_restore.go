package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"strataos/internal/mediasrv"
	"strataos/internal/sys"
)

// Restoring a media server (0.21): a mediaservers/<id>/ folder written by a
// backup task (see exportMediaServers) goes back in place of the server's
// settings and databases. Only the folders the server is known to keep
// (mediasrv.Def.Data) can be written, whatever the manifest says. The
// server is stopped, each current folder is set aside, the backup copied
// in and given the owner of the folder it replaces, then the server is
// started again; if anything fails, the folders set aside come back.

// MediaServerManifest is the manifest.json of a media-server backup.
type MediaServerManifest = mediaServerManifest

// ReadMediaServerBackup checks a mediaservers/<id> folder for the server d
// and returns its manifest.
func ReadMediaServerBackup(dir string, d *mediasrv.Def) (MediaServerManifest, error) {
	var m MediaServerManifest
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return m, errors.New("this folder is not a media server backup")
	}
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return m, errors.New("this folder is not a media server backup (no manifest.json)")
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, errors.New("the manifest of this backup cannot be read")
	}
	if m.ID != d.ID {
		return m, fmt.Errorf("this is a backup of %s, not of %s", firstNonEmptyStr(m.Name, m.ID), d.Name)
	}
	if len(m.Folders) == 0 {
		return m, errors.New("this backup holds no folder")
	}
	for name, to := range m.Folders {
		if !slices.Contains(d.Data, to) || name != MediaServerFolder(to) {
			return m, fmt.Errorf("the backup names a folder %s cannot use: %s", d.Name, to)
		}
		fi, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !fi.IsDir() {
			return m, fmt.Errorf("the backup misses its folder %s", name)
		}
	}
	return m, nil
}

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// mediaServerChown gives to the folder to the owner of ref, or to user.
var mediaServerChown = func(ctx context.Context, path, ref, user string) error {
	args := []string{"-R", user + ":" + user, path}
	if ref != "" {
		args = []string{"-R", "--reference=" + ref, path}
	}
	_, err := sys.RunOpts(ctx, sys.Opts{Timeout: time.Hour}, "chown", args...)
	return err
}

// RestoreMediaServer puts the backup of dir back for d.
func RestoreMediaServer(ctx context.Context, d *mediasrv.Def, dir string, logf func(string, ...any)) error {
	m, err := ReadMediaServerBackup(dir, d)
	if err != nil {
		return err
	}
	logf("Restoring %s from the backup of %s", d.Name, m.Date.Local().Format("2006-01-02 15:04"))
	var targets []string
	for _, to := range m.Folders {
		targets = append(targets, to)
	}
	sort.Strings(targets)
	logf("Stopping %s", d.Name)
	if err := mediaServerRun(ctx, "stop", d.Service); err != nil {
		return fmt.Errorf("%s: %w", d.Name, err)
	}
	stamp := time.Now().Format("20060102-150405")
	type moved struct{ to, aside string }
	var done []moved
	rollback := func() {
		for i := len(done) - 1; i >= 0; i-- {
			_ = os.RemoveAll(done[i].to)
			if done[i].aside != "" {
				_ = os.Rename(done[i].aside, done[i].to)
			}
		}
	}
	restore := func() error {
		for _, to := range targets {
			if err := ctx.Err(); err != nil {
				return err
			}
			mv := moved{to: to}
			if _, err := os.Lstat(to); err == nil {
				mv.aside = to + ".strataos-before-restore-" + stamp
				if err := os.Rename(to, mv.aside); err != nil {
					return err
				}
			}
			done = append(done, mv)
			if err := os.MkdirAll(to, 0o755); err != nil {
				return err
			}
			logf("Copying %s back", to)
			if err := mediaServerCopy(ctx, filepath.Join(dir, MediaServerFolder(to)), to); err != nil {
				return err
			}
			if err := mediaServerChown(ctx, to, mv.aside, d.User); err != nil {
				return err
			}
		}
		return nil
	}
	ctxNC := context.WithoutCancel(ctx)
	if err := restore(); err != nil {
		logf("Restore failed (%v): the previous folders are put back", err)
		rollback()
		_ = mediaServerRun(ctxNC, "start", d.Service)
		return err
	}
	logf("Starting %s", d.Name)
	if err := mediaServerRun(ctxNC, "start", d.Service); err != nil {
		logf("%s does not start with the restored folders (%v): the previous folders are put back", d.Name, err)
		_ = mediaServerRun(ctxNC, "stop", d.Service)
		rollback()
		_ = mediaServerRun(ctxNC, "start", d.Service)
		return fmt.Errorf("%s did not start with the backup: nothing was changed", d.Name)
	}
	for _, mv := range done {
		if mv.aside != "" {
			_ = os.RemoveAll(mv.aside)
		}
	}
	logf("%s restored (%d folders)", d.Name, len(targets))
	return nil
}

// MediaServerStaged finds, among the paths of a version of a versioned
// backup, the folder that held the media servers of task taskID
// (<volume>/.strata-vmbackup/<task>/mediaservers, see stagedFolders).
func MediaServerStaged(paths []string, taskID string) string {
	for _, p := range paths {
		if strings.HasPrefix(p, "/") && filepath.Base(p) == "mediaservers" && filepath.Base(filepath.Dir(p)) == taskID &&
			filepath.Base(filepath.Dir(filepath.Dir(p))) == ".strata-vmbackup" {
			return p
		}
	}
	return ""
}

// MediaServerBackupDir is where a file copy to a local folder keeps the
// backup of a media server.
func MediaServerBackupDir(dest, id string) string {
	return filepath.Join(dest, "mediaservers", id)
}
