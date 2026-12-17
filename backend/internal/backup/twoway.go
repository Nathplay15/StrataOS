package backup

// Two-way sync between a folder of this NAS and a folder of another one,
// through rclone bisync over SFTP with the StrataOS SSH key. Changes, and
// deletions, go both ways; a snapshot of the local side before each run
// (Btrfs/ZFS) lets a mistaken deletion be recovered.

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strataos/internal/i18n"
	"strconv"
	"strings"
	"time"

	"strataos/internal/store"
	"strataos/internal/sys"
)

// SyncDir holds the rclone configuration and bisync state of two-way syncs.
var SyncDir = "/var/lib/strata/backup-sync"

func validateSync(t *store.BackupTask) error {
	if err := validExtras(t); err != nil {
		return err
	}
	if len(t.Sources) != 1 {
		return fmt.Errorf("choose one folder to synchronise")
	}
	src, err := localDest(t.Sources[0])
	if err != nil {
		return fmt.Errorf("the local folder must be inside a volume (/srv/strata/...)")
	}
	t.Sources[0] = src
	if err := validRemote(t, true); err != nil {
		return err
	}
	c := path.Clean(t.DestPath)
	if !strings.HasPrefix(c, "/") || c == "/" || strings.ContainsAny(c, "\n\r\x00") {
		return fmt.Errorf("the remote folder must be an absolute path, e.g. /srv/strata/main/Shared")
	}
	t.DestPath, t.DestType, t.SourceType, t.RemotePassword, t.Domain, t.Delete = c, "sftp", "", "", "", false
	if t.KeepLast == 0 && t.KeepDays == 0 {
		t.KeepLast = 7
	}
	return nil
}

func syncConf(id string) string { return filepath.Join(SyncDir, id+".conf") }
func syncWork(id string) string { return filepath.Join(SyncDir, "bisync-"+id) }

// rcloneConfig is the SFTP remote of a two-way sync (the NAS's key, or the
// password already obscured by rclone), limited to the host key algorithms
// known_hosts can verify.
func rcloneConfig(t *store.BackupTask, algos, obscured string) string {
	auth := "key_file = " + keyPath()
	if obscured != "" {
		auth = "pass = " + obscured
	}
	c := fmt.Sprintf("[strata]\ntype = sftp\nhost = %s\nuser = %s\nport = %s\n%s\nknown_hosts_file = %s\nshell_type = none\n",
		t.Host, t.User, portOr(t.Port, 22), auth, knownHostsPath())
	if algos != "" {
		c += "host_key_algorithms = " + algos + "\n"
	}
	return c
}

// bisyncArgs builds the rclone command line. resync initialises the sync:
// both sides are merged, nothing is deleted. --max-delete is a
// percentage for bisync (not a file count): rclone aborts without
// changes when more than that share of the tracked files would be
// deleted on either side.
func bisyncArgs(t *store.BackupTask, conf string, resync bool) []string {
	args := []string{"bisync", t.Sources[0], "strata:" + t.DestPath, "--config", conf, "--workdir", syncWork(t.ID),
		"--max-delete", strconv.Itoa(bisyncMaxDeletePercent),
		"--stats", "2s", "--stats-one-line", "--stats-log-level", "NOTICE", "-v", "--retries", "3"}
	if resync {
		args = append(args, "--resync")
	}
	if t.BWLimit != "" {
		args = append(args, "--bwlimit", t.BWLimit)
	}
	for _, e := range t.Excludes {
		args = append(args, "--exclude", e)
	}
	return append(args, "--exclude", ".recycle/**", "--exclude", "#recycle/**", "--exclude", ".snapshots/**", "--exclude", ".DS_Store", "--exclude", "**/@eaDir/**")
}

func writeSyncConf(ctx context.Context, t *store.BackupTask) (string, error) {
	if !sys.Has("rclone") {
		return "", fmt.Errorf("rclone is not installed (Settings → Components)")
	}
	if _, err := PublicKey(); err != nil {
		return "", err
	}
	if _, err := KnownHost(ctx, t.Host, portOr(t.Port, 22)); err != nil {
		return "", err
	}
	if err := os.MkdirAll(SyncDir, 0o700); err != nil {
		return "", err
	}
	id := t.ID
	if id == "" {
		id = "test"
	}
	conf := syncConf(id)
	algos := HostKeyAlgorithms(t.Host, portOr(t.Port, 22))
	obscured := ""
	if t.SSHPassword != "" {
		// rclone keeps passwords obscured; read from stdin, not the command line.
		out, err := sys.RunInput(t.SSHPassword, "rclone", "obscure", "-")
		if err != nil {
			return "", fmt.Errorf("rclone obscure: %w", err)
		}
		obscured = strings.TrimSpace(out)
	}
	return conf, sys.WriteFileAtomic(conf, []byte(rcloneConfig(t, algos, obscured)), 0o600)
}

var (
	syncPctRe   = regexp.MustCompile(`, ([0-9]{1,3})%`)
	syncLevelRe = regexp.MustCompile(`^(<[0-9]>)?(DEBUG|INFO|NOTICE|ERROR|CRITICAL)? *: *`)
)

// checkSyncSides refuses an initialised two-way sync whose local or
// remote side is empty or cannot be listed: that is what an unmounted
// volume (or a wrong remote path) looks like, and bisync would
// propagate the deletion of the whole other side. The first sync
// (resync) merges both sides and deletes nothing, so an empty side is
// legitimate there; the mountpoint check in runSync still applies.
func checkSyncSides(ctx context.Context, t *store.BackupTask, conf string) error {
	if !t.Synced {
		return nil
	}
	empty, err := dirEffectivelyEmpty(t.Sources[0], t.Excludes)
	if err != nil {
		return fmt.Errorf("refusing to sync %s: cannot list the local folder (%v), nothing was deleted", t.Sources[0], err)
	}
	if empty {
		return fmt.Errorf("refusing to sync %s: the local folder is empty, syncing would delete the remote side (is the volume mounted? do the exclude filters cover everything?)", t.Sources[0])
	}
	args := []string{"--config", conf, "lsf", "--max-depth", "1"}
	for _, e := range t.Excludes {
		args = append(args, "--exclude", e)
	}
	args = append(args, "--exclude", ".recycle/**", "--exclude", "#recycle/**", "--exclude", ".snapshots/**", "--exclude", ".DS_Store", "--exclude", "**/@eaDir/**", "strata:"+t.DestPath)
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 5 * time.Minute}, "rclone", args...)
	if err != nil {
		return fmt.Errorf("refusing to sync %s: cannot list the remote folder %s (%v), nothing was deleted", t.Sources[0], t.DestPath, err)
	}
	if strings.TrimSpace(out) == "" {
		return fmt.Errorf("refusing to sync %s: the remote folder %s is empty, syncing would delete the local side (is the volume mounted on the other NAS? is the remote path correct?)", t.Sources[0], t.DestPath)
	}
	return nil
}

func runSync(ctx context.Context, t *store.BackupTask, p Progress) (string, error) {
	if fi, err := os.Stat(t.Sources[0]); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s does not exist", t.Sources[0])
	}
	if err := checkMounted(t.Sources[0], "the local folder"); err != nil {
		return "", err
	}
	conf, err := writeSyncConf(ctx, t)
	if err != nil {
		return "", err
	}
	if err := checkSyncSides(ctx, t, conf); err != nil {
		return "", err
	}
	// Recovery point before anything is changed or deleted here.
	if snap, err := snapshotFolder(t.Sources[0], "sync-"+t.ID+"-", t.KeepLast, t.KeepDays, p); err != nil {
		return "", fmt.Errorf("snapshot before the sync failed: %w", err)
	} else if snap != "" {
		p.Log("%s", snap)
	}
	resync := !t.Synced
	if resync {
		p.Log("First sync: both sides are merged (nothing is deleted)")
		if err := os.RemoveAll(syncWork(t.ID)); err != nil {
			return "", err
		}
	}
	var transferred, last, firstErr string
	out := &lineWriter{fn: func(l string) {
		l = strings.TrimSpace(l)
		if l == "" {
			return
		}
		isErr := strings.Contains(l, "ERROR")
		l = syncLevelRe.ReplaceAllString(l, "")
		if m := syncPctRe.FindStringSubmatch(l); m != nil && strings.Contains(l, "ETA") {
			if n, err := strconv.Atoi(m[1]); err == nil {
				p.Set(float64(n))
			}
			transferred = l
			return
		}
		if isErr && firstErr == "" && !strings.HasPrefix(l, "Attempt ") {
			firstErr = l
		}
		last = l
		p.Log("%s", l)
	}}
	if _, err := sys.RunOpts(ctx, sys.Opts{Timeout: 48 * time.Hour, Output: out}, "rclone", bisyncArgs(t, conf, resync)...); err != nil {
		if all := firstErr + last + err.Error(); strings.Contains(all, "max-delete") || strings.Contains(all, "max deletion") {
			return "", fmt.Errorf("the sync would delete more than %d%% of the files on one side: refused, nothing was changed — check that both volumes are mounted and the remote path is correct; delete in smaller batches, or use Resync to merge both sides again", bisyncMaxDeletePercent)
		}
		if strings.Contains(firstErr+last, "--resync") {
			return "", fmt.Errorf("the two-way sync must be initialised again: use Resync (%s)", last)
		}
		if firstErr != "" {
			return "", fmt.Errorf("%s", firstErr)
		}
		return "", err
	}
	p.Set(100)
	if transferred == "" {
		return "Synced (nothing to transfer)", nil
	}
	return "Synced: " + transferred, nil
}

func testSync(ctx context.Context, t *store.BackupTask) (string, error) {
	conf, err := writeSyncConf(ctx, t)
	if err != nil {
		return "", err
	}
	if t.ID == "" {
		defer os.Remove(conf)
	}
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 45 * time.Second}, "rclone", "--config", conf, "lsf", "--max-depth", "1", "strata:"+t.DestPath)
	if err != nil {
		if strings.Contains(err.Error(), "directory not found") {
			return "Connection successful (the remote folder will be created)", nil
		}
		return "", sshFailed(t, err, "SFTP connection failed (is the StrataOS public key in ~/.ssh/authorized_keys of %s?)")
	}
	n := countLines(out)
	return fmt.Sprintf(i18n.Plural(n, "Connection successful (%d item in the remote folder)", "Connection successful (%d items in the remote folder)"), n), nil
}

// RemoveSync deletes the files StrataOS keeps for a two-way sync.
func RemoveSync(id string) {
	_ = os.Remove(syncConf(id))
	_ = os.RemoveAll(syncWork(id))
}
