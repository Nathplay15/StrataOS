// Package backup runs backup tasks: rsync mirrors, restic versioned backups, ZFS
// replication (push or pull), pulls from other NAS and two-way syncs.
package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strataos/internal/i18n"
	"strconv"
	"strings"
	"time"

	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/tlstrust"
)

// KeyDir holds the SSH identity StrataOS uses for remote destinations.
var KeyDir = "/var/lib/strata/ssh"

func keyPath() string        { return filepath.Join(KeyDir, "id_ed25519") }
func knownHostsPath() string { return filepath.Join(KeyDir, "known_hosts") }

// PublicKey returns StrataOS' SSH public key, creating the key pair on first use.
func PublicKey() (string, error) {
	if _, err := os.Stat(keyPath()); err != nil {
		if err := os.MkdirAll(KeyDir, 0o700); err != nil {
			return "", err
		}
		host, _ := os.Hostname()
		if _, err := sys.Run("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "strataos@"+host, "-f", keyPath()); err != nil {
			return "", err
		}
	}
	b, err := os.ReadFile(keyPath() + ".pub")
	return strings.TrimSpace(string(b)), err
}

var (
	hostRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-:\[\]]{0,252}$`)
	userRe = regexp.MustCompile(`^[a-z_][a-z0-9_.\-]{0,31}$`)
)

// sshArgs are the options shared by every SSH connection to a backup target:
// the NAS's key, or the task's password (see sshCmd).
func sshArgs(t *store.BackupTask) []string {
	port := t.Port
	if port == 0 {
		port = 22
	}
	auth := []string{"-i", keyPath(), "-o", "BatchMode=yes"}
	if t.SSHPassword != "" {
		auth = []string{"-o", "BatchMode=no", "-o", "PubkeyAuthentication=no", "-o", "PreferredAuthentications=password,keyboard-interactive",
			"-o", "NumberOfPasswordPrompts=1"}
	}
	return append(auth, "-p", strconv.Itoa(port), "-o", "StrictHostKeyChecking=accept-new",
		"-o", "UserKnownHostsFile="+knownHostsPath(), "-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=30")
}

// sshCmd is the whole ssh command (program and options). With a password, ssh
// runs under sshpass, which reads it from a root-only file on tmpfs: never on
// a command line, where other processes could read it.
func sshCmd(t *store.BackupTask) []string {
	cmd := append([]string{"ssh"}, sshArgs(t)...)
	if t.SSHPassword == "" {
		return cmd
	}
	return append([]string{"sshpass", "-f", passFile(t)}, cmd...)
}

func sshCommand(t *store.BackupTask) string {
	return strings.Join(sshCmd(t), " ")
}

// passFile writes the task's SSH password where sshpass reads it.
func passFile(t *store.BackupTask) string {
	id := t.ID
	if !idRe.MatchString(id) {
		id = "test"
	}
	f := filepath.Join(SecretDir, "ssh-"+id)
	_ = os.MkdirAll(SecretDir, 0o700)
	if err := sys.WriteFileAtomic(f, []byte(t.SSHPassword), 0o600); err != nil {
		slog.Error("backup SSH password not written", "task", t.Name, "err", err)
	}
	return f
}

// needSSHPass checks that password authentication can work here.
func needSSHPass(t *store.BackupTask) error {
	if t.SSHPassword == "" {
		return nil
	}
	if _, err := exec.LookPath("sshpass"); err != nil {
		return fmt.Errorf("password authentication needs the sshpass package: install it (apt install sshpass) or use the NAS's key")
	}
	return nil
}

// RemovePassFile deletes the SSH password file of a task (task deleted).
func RemovePassFile(id string) {
	if idRe.MatchString(id) {
		_ = os.Remove(filepath.Join(SecretDir, "ssh-"+id))
	}
}

// shellQuote quotes s for a POSIX shell (used for commands run on remote hosts).
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// Validate checks a task before it is saved and normalises its fields.
func Validate(t *store.BackupTask) error {
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if len(t.Sources) == 0 && len(t.VMs) == 0 && len(t.Containers) == 0 && len(t.Stacks) == 0 && len(t.MediaServers) == 0 {
		return fmt.Errorf("choose at least one source")
	}
	if t.Kind != "restic" || t.DestType == "datastore" {
		t.TLSTrust = store.TLSTrust{} // only S3 and REST repositories use it
	}
	if err := validateVMs(t); err != nil {
		return err
	}
	if err := validateContainers(t); err != nil {
		return err
	}
	if err := validateStacks(t); err != nil {
		return err
	}
	if err := validateMediaServers(t); err != nil {
		return err
	}
	if t.Kind == "sync" {
		return validateSync(t)
	}
	if IsPull(t) {
		switch t.Kind {
		case "rsync":
			return validatePull(t)
		case "zfs":
			return validateZFSPull(t)
		}
		return fmt.Errorf("this backup type cannot pull from another NAS")
	}
	if t.Kind != "zfs" {
		for i, src := range t.Sources {
			c := filepath.Clean(src)
			if !strings.HasPrefix(c, storage.MountRoot+"/") || strings.Contains(c, "\n") {
				return fmt.Errorf("sources must be folders inside /srv/strata")
			}
			t.Sources[i] = c
		}
	}
	if err := validExtras(t); err != nil {
		return err
	}
	remote := t.DestType == "ssh" || t.DestType == "sftp"
	if remote {
		if !hostRe.MatchString(t.Host) {
			return fmt.Errorf("invalid host")
		}
		if !userRe.MatchString(t.User) {
			return fmt.Errorf("invalid SSH user")
		}
		if t.Port < 0 || t.Port > 65535 {
			return fmt.Errorf("invalid port")
		}
	}
	if strings.ContainsAny(t.DestPath, "\n\r") || strings.HasPrefix(t.DestPath, "-") {
		return fmt.Errorf("invalid destination")
	}
	switch t.Kind {
	case "rsync":
		switch t.DestType {
		case "local":
			c := filepath.Clean(t.DestPath)
			if !strings.HasPrefix(c, storage.MountRoot+"/") {
				return fmt.Errorf("a local destination must be inside a volume (/srv/strata/...)")
			}
			for _, src := range t.Sources {
				if c == src || strings.HasPrefix(c, src+"/") {
					return fmt.Errorf("the destination cannot be inside a source folder")
				}
			}
			t.DestPath = c
		case "ssh":
			if !strings.HasPrefix(t.DestPath, "/") {
				return fmt.Errorf("the remote path must be absolute")
			}
			if err := needSSHPass(t); err != nil {
				return err
			}
		default:
			return fmt.Errorf("rsync destinations are local folders or SSH servers")
		}
	case "restic":
		if t.DestType == "datastore" {
			if !idRe.MatchString(t.Datastore) {
				return fmt.Errorf("choose a backup repository")
			}
			t.Password, t.SecretKey, t.VaultToken = "", "", ""
		} else {
			t.Datastore = ""
			if err := validateResticDest(t); err != nil {
				return err
			}
		}
		if t.KeepLast+t.KeepHourly+t.KeepDaily+t.KeepWeekly+t.KeepMonthly+t.KeepYearly == 0 {
			t.KeepDaily, t.KeepWeekly, t.KeepMonthly = 7, 4, 12
		}
	case "zfs":
		if len(t.Sources) != 1 || storage.ValidDS(t.Sources[0]) != nil || strings.Contains(t.Sources[0], "@") {
			return fmt.Errorf("choose one ZFS dataset to replicate")
		}
		if storage.ValidDS(t.DestPath) != nil || strings.Contains(t.DestPath, "@") {
			return fmt.Errorf("the destination must be a ZFS dataset name (pool/backup/...)")
		}
		if t.DestType != "local" && t.DestType != "ssh" {
			return fmt.Errorf("ZFS replication goes to a local pool or an SSH server")
		}
		if t.DestType == "local" && (t.DestPath == t.Sources[0] || strings.HasPrefix(t.DestPath, t.Sources[0]+"/")) {
			return fmt.Errorf("the destination cannot be inside the source dataset")
		}
		if t.KeepLast <= 0 {
			t.KeepLast = 7
		}
	default:
		return fmt.Errorf("unknown backup type %q", t.Kind)
	}
	return nil
}

// validateResticDest checks the repository of a restic task or datastore.
func validateResticDest(t *store.BackupTask) error {
	switch t.DestType {
	case "local":
		c := filepath.Clean(t.DestPath)
		if !strings.HasPrefix(c, storage.MountRoot+"/") {
			return fmt.Errorf("a local repository must be inside a volume (/srv/strata/...)")
		}
		t.DestPath = c
	case "sftp":
		if !strings.HasPrefix(t.DestPath, "/") {
			return fmt.Errorf("the remote path must be absolute")
		}
		if err := needSSHPass(t); err != nil {
			return err
		}
	case "s3":
		if t.S3Endpoint == "" || t.DestPath == "" || t.AccessKey == "" || t.SecretKey == "" {
			return fmt.Errorf("S3 needs an endpoint, a bucket and access keys")
		}
		if u, err := url.Parse(t.S3Endpoint); err != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return fmt.Errorf("the S3 endpoint must be an http(s) URL")
		}
	case "rest":
		if u, err := url.Parse(t.DestPath); err != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return fmt.Errorf("the REST server must be an http(s) URL")
		}
	case "strataos":
		if u, err := url.Parse(t.VaultURL); err != nil || u.Scheme != "https" || t.VaultToken == "" || len(t.VaultCert) != 64 {
			return fmt.Errorf("pair this NAS with the vault first")
		}
	default:
		return fmt.Errorf("unsupported restic destination")
	}
	if t.DestType == "s3" || t.DestType == "rest" {
		if err := tlstrust.Normalize(&t.TLSTrust, true); err != nil {
			return err
		}
	} else {
		t.TLSTrust = store.TLSTrust{}
	}
	if len(t.Password) < 8 {
		return fmt.Errorf("the repository password must be at least 8 characters (keep it safe: without it the backup cannot be restored)")
	}
	return nil
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// lineWriter turns command output into lines (splitting on \r too, for progress bars).
type lineWriter struct {
	buf bytes.Buffer
	fn  func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	for _, b := range p {
		if b == '\n' || b == '\r' {
			if w.buf.Len() > 0 {
				w.fn(w.buf.String())
				w.buf.Reset()
			}
			continue
		}
		w.buf.WriteByte(b)
	}
	return len(p), nil
}

// Progress reports a percentage (-1 when unknown) and log lines.
type Progress struct {
	Set func(float64)
	Log func(string, ...any)
}

// Run executes one backup and returns a summary.
func Run(ctx context.Context, t store.BackupTask, p Progress) (string, error) {
	if t.Datastore != "" {
		return runDatastore(ctx, &t, p)
	}
	if len(t.VMs) > 0 || len(t.Containers) > 0 || len(t.Stacks) > 0 || len(t.MediaServers) > 0 {
		return runWithVMs(ctx, &t, p)
	}
	switch t.Kind {
	case "rsync":
		if IsPull(&t) {
			return runPull(ctx, &t, p)
		}
		return runRsync(ctx, &t, p)
	case "restic":
		return runRestic(ctx, &t, p)
	case "zfs":
		if IsPull(&t) {
			return runZFSPull(ctx, &t, p)
		}
		return runZFS(ctx, &t, p)
	case "sync":
		return runSync(ctx, &t, p)
	}
	return "", fmt.Errorf("unknown backup type")
}

var rsyncPct = regexp.MustCompile(`\s(\d{1,3})%\s`)

func runRsync(ctx context.Context, t *store.BackupTask, p Progress) (string, error) {
	if !sys.Has("rsync") {
		return "", fmt.Errorf("rsync is not installed")
	}
	start := time.Now()
	if t.DestType == "local" {
		// Before MkdirAll: on an unmounted volume it would create the
		// destination on the system disk and the backup would land there.
		if err := checkMounted(t.DestPath, "the destination"); err != nil {
			return "", err
		}
	}
	if t.DestType == "local" {
		// What the copy would write against the free space, before writing.
		if free, ok := freeAt(t.DestPath); ok {
			var need int64
			for _, src := range t.Sources {
				if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
					continue // reported below
				}
				args := rsyncCommonArgs(t, []string{"-aHAX", "--numeric-ids"})
				args = append(args, "--", strings.TrimRight(src, "/")+"/", filepath.Join(t.DestPath, filepath.Base(src))+"/")
				n, err := rsyncWouldWrite(ctx, args)
				if err != nil {
					need = -1 // unknown: the copy itself will tell
					break
				}
				need += n
			}
			if need > 0 {
				p.Log("%s to copy, %s free on the destination", humanBytes(need), humanBytes(free))
				if err := checkSpace(need, free); err != nil {
					return "", err
				}
			}
		}
	}
	for i, src := range t.Sources {
		fi, err := os.Stat(src)
		if err != nil || !fi.IsDir() {
			return "", fmt.Errorf("source %s is missing", src)
		}
		if err := checkLocalSource(t, src, t.Delete); err != nil {
			return "", err
		}
		name := filepath.Base(src)
		args := rsyncCommonArgs(t, []string{"-aHAX", "--numeric-ids"})
		var dest string
		if t.DestType == "local" {
			if err := os.MkdirAll(t.DestPath, 0o755); err != nil {
				return "", err
			}
			if m := foreignFSMode(destFSType(t.DestPath)); m != nil {
				args = rsyncCommonArgs(t, m)
			}
			dest = filepath.Join(t.DestPath, name) + "/"
		} else {
			if _, err := PublicKey(); err != nil {
				return "", err
			}
			args = append(args, "-e", sshCommand(t), "--rsync-path=mkdir -p "+shellQuote(t.DestPath)+" && rsync")
			dest = fmt.Sprintf("%s@%s:%s/", t.User, t.Host, strings.TrimRight(t.DestPath, "/")+"/"+name)
		}
		// Files kept in the cloud (cloud tiering) are never read: the copy
		// made before they moved stays on the destination.
		if f, n := tieringRsyncFilter(src); f != "" {
			defer os.Remove(f)
			args = append(args, "--filter=. "+f)
			p.Log("%d file(s) kept in the cloud (cloud tiering) are left out; their earlier copy stays on the destination", n)
		}
		args = append(args, "--", strings.TrimRight(src, "/")+"/", dest)
		// Dry-run preflight: refuse before deleting anything when the
		// mirror would delete more than the safety limit (see guard.go).
		if err := preflightRsyncDeletes(ctx, args); err != nil {
			return "", err
		}
		p.Log("rsync %s -> %s", src, dest)
		base := float64(i) / float64(len(t.Sources)) * 100
		lw := &lineWriter{fn: func(l string) {
			if m := rsyncPct.FindStringSubmatch(" " + l + " "); m != nil {
				n, _ := strconv.Atoi(m[1])
				p.Set(base + float64(n)/float64(len(t.Sources)))
			} else if strings.TrimSpace(l) != "" {
				p.Log("%s", l)
			}
		}}
		if _, err := sys.RunOpts(ctx, sys.Opts{Output: lw, Timeout: 48 * time.Hour}, "rsync", args...); err != nil {
			// 24: files vanished during transfer (normal on a live NAS).
			if ce, ok := err.(*sys.CmdError); !ok || ce.Code != 24 {
				if ok && ce.Code == 25 {
					return "", fmt.Errorf("deletions stopped at the safety limit of %d entries: the source changed during the run — check that it is really mounted and complete; the next run refuses before deleting if more than the limit is still pending", rsyncMaxDelete)
				}
				return "", err
			}
		}
	}
	return fmt.Sprintf(i18n.Plural(len(t.Sources), "Copy of %d folder finished in %s", "Copy of %d folders finished in %s"), len(t.Sources), time.Since(start).Round(time.Second)), nil
}

// destFSType is the file system type of a local destination ("" unknown).
var destFSType = func(p string) string {
	out, err := sys.Run("findmnt", "-n", "-o", "FSTYPE", "-T", p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.Split(out, "\n")[0])
}

// foreignFSMode is the rsync mode for a USB disk formatted for Windows or
// Mac (FAT, exFAT, NTFS): they hold no Linux owners, rights, hard links,
// ACLs or extended attributes, and -a fails on every file there (rsync
// code 23, the copy never succeeds). Files, folders and dates are copied
// (symbolic links are skipped); FAT keeps times to 2 seconds.
func foreignFSMode(fstype string) []string {
	switch fstype {
	case "vfat", "msdos":
		return []string{"-rt", "--modify-window=1"}
	case "exfat", "ntfs", "ntfs3", "fuseblk":
		return []string{"-rt"}
	}
	return nil
}

// resticEnv builds the repository location and credentials for restic.
func resticEnv(t *store.BackupTask) []string {
	var repo string
	switch t.DestType {
	case "local":
		repo = t.DestPath
	case "sftp":
		repo = fmt.Sprintf("sftp:%s@%s:%s", t.User, t.Host, t.DestPath)
	case "s3":
		repo = "s3:" + strings.TrimRight(t.S3Endpoint, "/") + "/" + strings.TrimLeft(t.DestPath, "/")
	case "rest":
		repo = "rest:" + t.DestPath
	}
	env := []string{"RESTIC_REPOSITORY=" + repo, "RESTIC_PASSWORD=" + t.Password, "RESTIC_CACHE_DIR=/var/cache/strata/restic", "HOME=/root"}
	if t.DestType == "s3" {
		env = append(env, "AWS_ACCESS_KEY_ID="+t.AccessKey, "AWS_SECRET_ACCESS_KEY="+t.SecretKey)
	}
	return env
}

func resticArgs(t *store.BackupTask, args ...string) []string {
	if t.DestType == "sftp" {
		port := t.Port
		if port == 0 {
			port = 22
		}
		cmd := fmt.Sprintf("%s %s@%s -s sftp", sshCommand(t), t.User, t.Host)
		args = append([]string{"-o", "sftp.command=" + cmd}, args...)
	}
	return append(resticTLS(t), args...)
}

// resticTLS are the certificate options of an S3 or REST repository.
func resticTLS(t *store.BackupTask) []string {
	if (t.DestType != "s3" && t.DestType != "rest") || !t.TLSTrust.Set() {
		return nil
	}
	ca, err := tlstrust.CAFile(t.TLSTrust)
	if err != nil {
		slog.Warn("restic CA file", "err", err)
	}
	return tlstrust.ResticFlags(t.TLSTrust, ca)
}

// tlsAddress is the server whose certificate a repository depends on.
func tlsAddress(t *store.BackupTask) string {
	switch t.DestType {
	case "s3":
		return t.S3Endpoint
	case "rest":
		return t.DestPath
	}
	return ""
}

// explainTLS replaces a certificate error of restic by what to do about it
// (trust the certificate, or the certificate changed); nil otherwise.
func explainTLS(t *store.BackupTask, err error) error {
	addr := tlsAddress(t)
	if err == nil || addr == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return tlstrust.Explain(ctx, addr, t.TLSTrust, err.Error())
}

func restic(ctx context.Context, t *store.BackupTask, out *lineWriter, args ...string) (string, error) {
	if t.DestType == "strataos" {
		p, err := startVaultProxy(t)
		if err != nil {
			return "", err
		}
		defer p.close()
		c := *t
		c.DestType, c.DestPath = "rest", p.url
		t = &c
	}
	o := sys.Opts{Env: resticEnv(t), Timeout: 48 * time.Hour}
	// restic retries a refused certificate for many minutes: stop at the
	// first one and say what to do instead.
	rctx, stop := context.WithCancel(ctx)
	defer stop()
	var certErr string
	watch := &lineWriter{fn: func(l string) {
		if certErr == "" && tlsAddress(t) != "" && tlstrust.IsCertError(l) {
			certErr = l
			stop()
		}
		if out != nil {
			out.fn(l)
		}
	}}
	o.Output = watch
	res, err := sys.RunOpts(rctx, o, "restic", resticArgs(t, args...)...)
	if certErr != "" && ctx.Err() == nil {
		if ex := explainTLS(t, errors.New(certErr)); ex != nil {
			return res, ex
		}
		return res, fmt.Errorf("%s", certErr)
	}
	if ex := explainTLS(t, err); ex != nil {
		return res, ex
	}
	return res, err
}

// ensureRepo initialises the restic repository on first use.
func ensureRepo(ctx context.Context, t *store.BackupTask, p Progress) error {
	if !sys.Has("restic") {
		return fmt.Errorf("restic is not installed (Settings → Components)")
	}
	if t.DestType == "sftp" {
		if _, err := PublicKey(); err != nil {
			return err
		}
	}
	if _, err := restic(ctx, t, nil, "cat", "config"); err == nil {
		return nil
	}
	if t.DestType == "local" {
		_ = os.MkdirAll(t.DestPath, 0o700)
	}
	p.Log("Initialising the restic repository")
	_, err := restic(ctx, t, nil, "init")
	return err
}

func runRestic(ctx context.Context, t *store.BackupTask, p Progress) (string, error) {
	if err := ensureRepo(ctx, t, p); err != nil {
		return "", err
	}
	msg, err := resticFolders(ctx, t, p)
	if err != nil {
		return "", err
	}
	p.Set(92)
	applyRetention(ctx, t, p)
	return msg, nil
}

// applyRetention forgets the snapshots of a task its retention drops.
func applyRetention(ctx context.Context, t *store.BackupTask, p Progress) {
	forget := append([]string{"forget", "--retry-lock", "30m"}, forgetArgs(t)...)
	if t.Datastore == "" {
		forget = append(forget, "--prune") // datastores are pruned on their own schedule
	}
	if t.AppendOnly {
		p.Log("Append-only vault: old snapshots are kept (deletions are refused by the vault)")
		return
	}
	p.Log("Applying retention")
	if _, err := restic(ctx, t, nil, forget...); err != nil {
		p.Log("warning: retention failed: %v", err)
	}
}

// resticFolders backs up the folders of a task (one snapshot).
func resticFolders(ctx context.Context, t *store.BackupTask, p Progress) (string, error) {
	_ = os.MkdirAll("/var/cache/strata/restic", 0o700)
	var summary struct {
		FilesNew, FilesChanged, FilesUnmodified int
		DataAdded                               int64  `json:"data_added"`
		SnapshotID                              string `json:"snapshot_id"`
	}
	lw := &lineWriter{fn: func(l string) {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) != nil {
			if strings.TrimSpace(l) != "" {
				p.Log("%s", l)
			}
			return
		}
		switch m["message_type"] {
		case "status":
			if pd, ok := m["percent_done"].(float64); ok {
				p.Set(pd * 90)
			}
		case "summary":
			_ = json.Unmarshal([]byte(l), &summary)
			if v, ok := m["files_new"].(float64); ok {
				summary.FilesNew = int(v)
			}
			if v, ok := m["files_changed"].(float64); ok {
				summary.FilesChanged = int(v)
			}
		case "error":
			p.Log("%v", m["error"])
		}
	}}
	args := []string{"backup", "--json", "--retry-lock", "30m", "--host", hostname(), "--tag", "strata-" + t.ID, "--exclude", ".recycle", "--exclude", ".snapshots",
		"--exclude", ".strata-diskmount-*", "--exclude", ".strata-imgrestore-*"}
	for _, e := range t.Excludes {
		args = append(args, "--exclude", e)
	}
	// Files kept in the cloud (cloud tiering) are never read.
	if f, n := tieringResticExcludes(t.Sources); f != "" {
		defer os.Remove(f)
		args = append(args, "--exclude-file", f)
		p.Log("%d file(s) kept in the cloud (cloud tiering) are left out of this backup; earlier versions keep them", n)
	}
	args = append(args, "--")
	args = append(args, t.Sources...)
	if _, err := restic(ctx, t, lw, args...); err != nil {
		// Exit code 3: some files could not be read; the snapshot is still created.
		if ce, ok := err.(*sys.CmdError); !ok || ce.Code != 3 {
			return "", err
		}
		p.Log("warning: some files could not be read")
	}
	return fmt.Sprintf("Snapshot %s: %d new, %d changed, %s added", short(summary.SnapshotID), summary.FilesNew, summary.FilesChanged, humanBytes(summary.DataAdded)), nil
}

type ResticSnapshot struct {
	ID       string    `json:"id"`
	ShortID  string    `json:"short_id"`
	Time     time.Time `json:"time"`
	Paths    []string  `json:"paths"`
	Hostname string    `json:"hostname"`
	Tags     []string  `json:"tags,omitempty"`
	Summary  *struct {
		TotalBytesProcessed int64 `json:"total_bytes_processed"`
		TotalFilesProcessed int   `json:"total_files_processed"`
		DataAddedPacked     int64 `json:"data_added_packed"`
	} `json:"summary,omitempty"`
}

// Snapshots lists the restic snapshots of folders of a task, newest first
// (the snapshots of disk images are listed by ImageBackups).
func Snapshots(ctx context.Context, t store.BackupTask) ([]ResticSnapshot, error) {
	if t.Kind != "restic" {
		return nil, fmt.Errorf("only restic backups keep versions")
	}
	all, err := taskSnapshots(ctx, &t)
	if err != nil {
		return nil, err
	}
	snaps := []ResticSnapshot{}
	for _, s := range all {
		if !isImagePart(s) {
			snaps = append(snaps, s)
		}
	}
	return snaps, nil
}

// taskSnapshots lists every snapshot of a task, newest first.
func taskSnapshots(ctx context.Context, t *store.BackupTask, filter ...string) ([]ResticSnapshot, error) {
	args := []string{"--tag", "strata-" + t.ID}
	if t.Datastore != "" {
		args = append(args, "--host", hostname()) // a datastore holds other NAS too
	}
	snaps, err := allSnapshots(ctx, t, append(args, filter...)...)
	if err != nil {
		return nil, err
	}
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].Time.After(snaps[j].Time) })
	return snaps, nil
}

var snapIDRe = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

// Restore extracts a restic snapshot (or one path of it) into target.
func Restore(ctx context.Context, t store.BackupTask, snapshot, include, target string, p Progress) (string, error) {
	if !snapIDRe.MatchString(snapshot) {
		return "", fmt.Errorf("invalid snapshot id")
	}
	target = filepath.Clean(target)
	if !strings.HasPrefix(target, storage.MountRoot+"/") {
		return "", fmt.Errorf("restore into a folder of a volume (/srv/strata/...)")
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", err
	}
	args := []string{"restore", "--json", snapshot, "--target", target}
	if include != "" {
		if strings.ContainsAny(include, "\n\r") || strings.HasPrefix(include, "-") {
			return "", fmt.Errorf("invalid path")
		}
		args = append(args, "--include", include)
	}
	lw := &lineWriter{fn: func(l string) {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil {
			if pd, ok := m["percent_done"].(float64); ok {
				p.Set(pd * 100)
			}
		}
	}}
	if _, err := restic(ctx, &t, lw, args...); err != nil {
		return "", err
	}
	return "Restore finished in " + target, nil
}

// ---- ZFS replication ----

func replPrefix(t *store.BackupTask) string { return "strata-repl-" + t.ID + "-" }

// remoteZFS runs a zfs command on the replication target (locally or over SSH).
func remoteZFS(ctx context.Context, t *store.BackupTask, args ...string) (string, error) {
	if t.DestType == "local" {
		return sys.RunCtx(ctx, "zfs", args...)
	}
	return sshZFS(ctx, t, args...)
}

func runZFS(ctx context.Context, t *store.BackupTask, p Progress) (string, error) {
	if !storage.ZFSAvailable() {
		return "", fmt.Errorf("ZFS is not installed")
	}
	if t.DestType == "ssh" {
		if _, err := PublicKey(); err != nil {
			return "", err
		}
	}
	src := t.Sources[0]
	// List the destination first, and stop on any failure that is not a
	// confirmed "does not exist yet": guessing here would turn the run
	// into a full send and zfs recv -F would destroy the destination's
	// diverged snapshots. Checked before the snapshot so a refused run
	// leaves nothing behind.
	listDest := func(args ...string) (string, error) { return remoteZFS(ctx, t, args...) }
	out, destExists, err := destSnapshots(listDest, t.DestPath)
	if err != nil {
		return "", err
	}
	destSnaps := map[string]bool{}
	for _, l := range strings.Fields(out) {
		if _, s, ok := strings.Cut(l, "@"); ok {
			destSnaps[s] = true
		}
	}
	// Find the newest replication snapshot that already exists on the
	// destination, before taking a new one: a refused run (below) must
	// leave nothing behind.
	mine, err := ownSnapshots(src, t)
	if err != nil {
		return "", err
	}
	base := ""
	for _, s := range mine { // newest first
		if destSnaps[s] {
			base = s
			break
		}
	}
	if base == "" && destExists {
		// No snapshot in common with an existing destination: the full
		// recv -F would destroy whatever it holds. Only an empty dataset
		// created for this replication may receive it.
		if err := checkDestForFullRecv(listDest, t.DestPath, out); err != nil {
			return "", err
		}
	}
	snap := replPrefix(t) + time.Now().Format("20060102-150405")
	p.Log("Snapshot %s@%s", src, snap)
	if err := storage.Snapshot(src, snap, t.Recursive); err != nil {
		return "", err
	}
	sendArgs := []string{"send"}
	if t.Recursive {
		sendArgs = append(sendArgs, "-R")
	}
	if base != "" {
		sendArgs = append(sendArgs, "-I", src+"@"+base)
		p.Log("Incremental send from %s", base)
	} else {
		p.Log("Full send (first replication)")
		if !destExists {
			// Make sure the parent of the destination dataset exists,
			// and verify it before any recv -F runs.
			if err := ensureDestParent(listDest, t.DestPath); err != nil {
				_ = storage.DestroyDataset(src+"@"+snap, t.Recursive)
				return "", err
			}
		}
	}
	sendArgs = append(sendArgs, src+"@"+snap)
	// The pipe runs in bash with every value passed as a positional parameter,
	// never interpolated into the script.
	n := strconv.Itoa(len(sendArgs))
	if t.DestType == "local" {
		script := `set -o pipefail; n=$1; shift; zfs "${@:1:$n}" | zfs recv -F -u "${@: -1}"`
		args := append(append([]string{n}, sendArgs...), t.DestPath)
		return finishZFS(ctx, t, src, snap, mine, script, args, "", p)
	}
	// Over SSH the receive command is interpreted by the remote shell: quote it.
	recv := []string{"zfs", "recv", "-F", "-u", t.DestPath}
	for i, a := range recv {
		recv[i] = shellQuote(a)
	}
	script := `set -o pipefail; n=$1; shift; ssh_cmd=$1; shift; remote=$1; shift; zfs "$@" | $ssh_cmd "$remote" "$REMOTE_RECV"`
	args := append([]string{n, sshCommand(t), t.User + "@" + t.Host}, sendArgs...)
	return finishZFS(ctx, t, src, snap, mine, script, args, "REMOTE_RECV="+strings.Join(recv, " "), p)
}

func finishZFS(ctx context.Context, t *store.BackupTask, src, snap string, mine []string, script string, args []string, env string, p Progress) (string, error) {
	o := sys.Opts{Timeout: 48 * time.Hour, Output: &lineWriter{fn: func(l string) { p.Log("%s", l) }}}
	if env != "" {
		o.Env = []string{env}
	}
	if _, err := sys.RunOpts(ctx, o, "bash", append([]string{"-c", script, "strata-zfs-repl"}, args...)...); err != nil {
		// Leave the new snapshot out of the chain: it was never received.
		_ = storage.DestroyDataset(src+"@"+snap, t.Recursive)
		return "", err
	}
	// Retention: keep the newest KeepLast replication snapshots on both sides.
	all := append([]string{snap}, mine...)
	seen := map[string]bool{}
	var ordered []string
	for _, s := range all {
		if !seen[s] {
			seen[s] = true
			ordered = append(ordered, s)
		}
	}
	removed := 0
	for i, s := range ordered {
		if i < t.KeepLast {
			continue
		}
		if storage.DestroyDataset(src+"@"+s, t.Recursive) == nil {
			removed++
		}
		args := []string{"destroy"}
		if t.Recursive {
			args = append(args, "-r")
		}
		_, _ = remoteZFS(ctx, t, append(args, t.DestPath+"@"+s)...)
	}
	where := t.DestPath
	if t.DestType == "ssh" {
		where = t.Host + ":" + t.DestPath
	}
	return fmt.Sprintf("Replication of %s to %s finished (%s), %d old point(s) deleted", src, where, snap, removed), nil
}

// ownSnapshots returns this task's replication snapshots of src, newest first.
func ownSnapshots(src string, t *store.BackupTask) ([]string, error) {
	snaps, err := storage.SnapshotsOf(src)
	if err != nil {
		return nil, err
	}
	sort.Slice(snaps, func(i, j int) bool {
		return snaps[i].Creation.After(snaps[j].Creation) || (snaps[i].Creation.Equal(snaps[j].Creation) && snaps[i].Name > snaps[j].Name)
	})
	var out []string
	for _, s := range snaps {
		if _, name, ok := strings.Cut(s.Name, "@"); ok && strings.HasPrefix(name, replPrefix(t)) {
			if _, err := time.ParseInLocation("20060102-150405", strings.TrimPrefix(name, replPrefix(t)), time.Local); err != nil {
				continue
			}
			out = append(out, name)
		}
	}
	return out, nil
}

// Test checks that the destination is reachable with the stored settings.
func Test(ctx context.Context, t store.BackupTask) (string, error) {
	switch {
	case t.Kind == "sync":
		return testSync(ctx, &t)
	case IsPull(&t) && t.Kind == "zfs":
		return testZFSPull(ctx, &t)
	case IsPull(&t):
		return testPull(ctx, &t)
	case t.Kind == "restic":
		if err := ensureRepo(ctx, &t, Progress{Set: func(float64) {}, Log: func(string, ...any) {}}); err != nil {
			return "", err
		}
		return "restic repository reachable", nil
	case t.DestType == "ssh":
		if _, err := PublicKey(); err != nil {
			return "", err
		}
		cmd := "echo ok"
		if t.Kind == "zfs" {
			cmd = "zfs list -H -o name >/dev/null && echo ok"
		}
		c := sshCmd(&t)
		out, err := sys.RunCtx(ctx, c[0], append(c[1:], t.User+"@"+t.Host, cmd)...)
		if err != nil {
			return "", sshFailed(&t, err, "SSH connection failed (is the StrataOS public key in ~/.ssh/authorized_keys of %s?)")
		}
		return "SSH connection successful: " + strings.TrimSpace(out), nil
	case t.Kind == "zfs":
		if _, err := sys.RunCtx(ctx, "zfs", "list", "-H", "-o", "name", strings.SplitN(t.DestPath, "/", 2)[0]); err != nil {
			return "", fmt.Errorf("destination pool not found")
		}
		return "Pool de destination disponible", nil
	default:
		return "Destination locale valide", nil
	}
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func humanBytes(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}
