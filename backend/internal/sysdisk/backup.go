package sysdisk

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"strataos/internal/storage"
	"strataos/internal/sys"
)

// System backup: an archive of the whole system (root file system, StrataOS
// settings, separate /boot) on a data volume, which the installer's "Restore
// a StrataOS system backup" entry puts back on a new disk. Layout on the
// volume (restore.sh of the ISO looks for it):
//
//	<folder>/strataos-system-backup/<host>-<date>/system.tar.zst
//	                                              manifest.json

// BackupDir is the folder name the restore looks for.
const BackupDir = "strataos-system-backup"

// Manifest describes a system backup.
type Manifest struct {
	Format   int       `json:"format"` // 1
	Version  string    `json:"version"`
	Hostname string    `json:"hostname"`
	Created  time.Time `json:"created"`
	Arch     string    `json:"arch"`
	Boot     string    `json:"boot"`
	FSType   string    `json:"fsType"`
	Kernel   string    `json:"kernel,omitempty"`
	Archive  string    `json:"archive"`
	Size     int64     `json:"size"`
	SHA256   string    `json:"sha256"`
	// SigningKey is the base64 Ed25519 public key that signed manifest.json
	// (the signature itself is in manifest.sig, over the exact bytes of
	// manifest.json). KeyFingerprint is the SHA-256 of the public key, hex:
	// the operator compares it at restore time with the value shown when
	// the backup was made.
	SigningKey     string `json:"signingKey,omitempty"`
	KeyFingerprint string `json:"keyFingerprint,omitempty"`
	// Mounts: the file systems the archive holds besides "/".
	Mounts []string `json:"mounts,omitempty"`
}

const backupRoot = work + "/backup"

// CheckBackupFolder refuses a destination on the system disk or outside the
// data volumes.
func CheckBackupFolder(l Layout, folder string) (string, error) {
	folder = filepath.Clean(folder)
	if !strings.HasPrefix(folder, storage.MountRoot+"/") || strings.Contains(folder, "..") {
		return "", fmt.Errorf("choose a folder of a data volume (under %s)", storage.MountRoot)
	}
	real, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", fmt.Errorf("folder %s not found", folder)
	}
	if !strings.HasPrefix(real, storage.MountRoot+"/") {
		return "", errors.New("the folder must be on a data volume")
	}
	out, err := sys.Run("findmnt", "-n", "-o", "SOURCE,TARGET", "-T", real)
	if err != nil {
		return "", err
	}
	f := strings.Fields(out)
	if len(f) < 2 || f[1] == "/" || !strings.HasPrefix(f[1], storage.MountRoot+"/") {
		return "", errors.New("this folder is on the system disk: choose a data volume, so that the backup survives the loss of the system disk")
	}
	src := f[0]
	if i := strings.Index(src, "["); i > 0 {
		src = src[:i]
	}
	if strings.HasPrefix(src, "/dev/") {
		for _, c := range holders(mustTree(), resolveDev(src)) {
			if l.IsSystemDisk(c[0].Path) {
				return "", errors.New("this volume is on the system disk: choose a volume on another disk")
			}
		}
	}
	return real, nil
}

func mustTree() []Node { t, _ := Tree(); return t }

func resolveDev(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// Backup writes a system backup into folder (a data volume).
func Backup(ctx context.Context, logf func(string, ...any), l Layout, folder, version string) (Manifest, string, error) {
	m := Manifest{Format: 1, Version: version, Created: time.Now().UTC(), Arch: l.Arch, Boot: l.Boot, FSType: l.Root.FSType}
	m.Hostname, _ = os.Hostname()
	if k, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		m.Kernel = strings.TrimSpace(string(k))
	}
	if len(l.Problems) > 0 && l.RootOn != "md" {
		for _, p := range l.Problems {
			if strings.Contains(p, "LVM") || strings.Contains(p, "encrypted") || strings.Contains(p, "Raspberry") {
				return m, "", errors.New(p)
			}
		}
	}
	r := &Run{Ctx: ctx, Logf: logf}
	dir := filepath.Join(folder, BackupDir, fmt.Sprintf("%s-%s", safeName(m.Hostname), time.Now().Format("2006-01-02_15-04-05")))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return m, "", err
	}
	// The archive holds every secret of the NAS (password hashes, keys, the
	// StrataOS state) and sits in a shared folder: root only, without the
	// default ACLs the share would pass down.
	for _, d := range []string{filepath.Join(folder, BackupDir), dir} {
		_ = os.Chmod(d, 0o700)
		if sys.Has("setfacl") {
			if _, err := sys.Run("setfacl", "-b", "--", d); err != nil {
				return m, "", fmt.Errorf("could not restrict the access to %s: %v", d, err)
			}
		}
	}
	_ = os.MkdirAll(backupRoot, 0o700)
	if mountSource(backupRoot) != "" {
		_, _ = r.run("umount", "-R", backupRoot)
	}
	var cleanup []func()
	defer func() {
		for i := len(cleanup) - 1; i >= 0; i-- {
			cleanup[i]()
		}
	}()
	extra := []string{}
	if l.Root.FSType == "btrfs" {
		// Read-only snapshots: the archive is the system at one moment.
		top := work + "/backup-top"
		_ = os.MkdirAll(top, 0o700)
		if _, err := r.run("mount", "-t", "btrfs", "-o", "subvolid=5", l.Root.Source, top); err != nil {
			return m, "", err
		}
		cleanup = append(cleanup, func() { _, _ = r.run("umount", top) })
		stamp := time.Now().Format("20060102150405")
		snap := func(sub string) (string, error) {
			name := filepath.Join(top, ".strata-backup-"+stamp+"-"+strings.ReplaceAll(sub, "/", "_"))
			if _, err := r.run("btrfs", "subvolume", "snapshot", "-r", filepath.Join(top, sub), name); err != nil {
				return "", err
			}
			cleanup = append(cleanup, func() { _, _ = r.run("btrfs", "subvolume", "delete", name) })
			return name, nil
		}
		s, err := snap(l.Root.Subvol)
		if err != nil {
			return m, "", err
		}
		if _, err := r.run("mount", "--bind", "-o", "ro", s, backupRoot); err != nil {
			return m, "", err
		}
		cleanup = append(cleanup, func() { _, _ = r.run("umount", "-R", backupRoot) })
		for _, x := range l.Mounts {
			if x.Role != "subvol" {
				continue
			}
			s, err := snap(x.Subvol)
			if err != nil {
				return m, "", err
			}
			if _, err := r.run("mount", "--bind", "-o", "ro", s, filepath.Join(backupRoot, x.Target)); err != nil {
				return m, "", err
			}
			extra = append(extra, "."+x.Target)
		}
	} else {
		if _, err := r.run("mount", "--bind", "-o", "ro", "/", backupRoot); err != nil {
			return m, "", err
		}
		cleanup = append(cleanup, func() { _, _ = r.run("umount", "-R", backupRoot) })
	}
	for _, x := range l.Mounts {
		if x.Role == "merge" {
			if _, err := r.run("mount", "--bind", "-o", "ro", x.Target, filepath.Join(backupRoot, x.Target)); err != nil {
				return m, "", err
			}
			extra = append(extra, "."+x.Target)
		}
	}
	for _, e := range extra {
		m.Mounts = append(m.Mounts, strings.TrimPrefix(e, "."))
	}
	comp, ext := "--gzip", "tar.gz"
	if sys.Has("zstd") {
		comp, ext = "--zstd", "tar.zst"
	}
	m.Archive = "system." + ext
	archive := filepath.Join(dir, m.Archive)
	args := []string{"--create", "--file", archive, comp, "--one-file-system", "--numeric-owner", "--acls", "--xattrs", "--xattrs-include=*", "--sparse",
		"-C", backupRoot, "--exclude=./var/cache/apt/archives/*.deb", "--exclude=./run/*", "--exclude=./tmp/*", "--exclude=." + SigningKeyPath,
		// The faces of the cameras never leave the NAS (internal/camfaces).
		"--exclude=./var/lib/strata/faces"}
	for _, f := range l.SwapFiles {
		args = append(args, "--exclude=."+f)
	}
	args = append(args, ".")
	args = append(args, extra...)
	logf("$ tar %s", strings.Join(args, " "))
	if _, err := sys.RunOpts(ctx, sys.Opts{Timeout: -1, AllowCodes: []int{1}}, "tar", args...); err != nil {
		logf("  failed: %v", err)
		_ = os.RemoveAll(dir)
		return m, "", err
	}
	_ = os.Chmod(archive, 0o600)
	out, err := r.cmd(-1, "sha256sum", archive)
	if err != nil {
		_ = os.RemoveAll(dir)
		return m, "", err
	}
	m.SHA256 = strings.Fields(out)[0]
	if fi, err := os.Stat(archive); err == nil {
		m.Size = fi.Size()
	}
	priv, err := signingKey()
	if err != nil {
		return m, "", err
	}
	pub := priv.Public().(ed25519.PublicKey)
	m.SigningKey = base64.StdEncoding.EncodeToString(pub)
	m.KeyFingerprint = KeyFingerprint(pub)
	b, _ := json.MarshalIndent(m, "", "  ")
	b = append(b, '\n')
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o600); err != nil {
		return m, "", err
	}
	sig := ed25519.Sign(priv, b)
	if err := os.WriteFile(filepath.Join(dir, "manifest.sig"), []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o600); err != nil {
		return m, "", err
	}
	logf("System backup written to %s (%s), signing key fingerprint %s", dir, human(m.Size), m.KeyFingerprint)
	return m, dir, nil
}

func safeName(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' {
			b.WriteRune(c)
		}
	}
	if b.Len() == 0 {
		return "strataos"
	}
	return b.String()
}

// SigningKeyPath holds the Ed25519 private key that signs system backup
// manifests. It is deliberately excluded from the backup archive itself:
// anyone able to read a backup must not be able to sign a forged one.
// After a restore the key is absent, so the next backup generates a fresh
// key and its fingerprint changes (shown in the job log and the manifest).
const SigningKeyPath = "/var/lib/strata/system-backup-signing.key"

// KeyFingerprint is the SHA-256 of a signing public key, hex.
func KeyFingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])
}

// signingKey loads the backup signing key, generating it on first use.
func signingKey() (ed25519.PrivateKey, error) {
	return signingKeyAt(SigningKeyPath)
}

func signingKeyAt(path string) (ed25519.PrivateKey, error) {
	if b, err := os.ReadFile(path); err == nil {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(raw) != ed25519.PrivateKeySize {
			return nil, fmt.Errorf("the system backup signing key %s is unreadable; move it aside to generate a new one (the fingerprint will change)", path)
		}
		return ed25519.PrivateKey(raw), nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// O_EXCL: two backups at once must not end up with different keys.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return signingKeyAt(path)
		}
		return nil, err
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(priv) + "\n"); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return priv, nil
}

// VerifyManifest checks manifest.sig over the exact bytes of manifest.json
// against the public key the manifest carries, and that the fingerprint
// matches that key. It proves the manifest (hence the archive checksum and
// identity fields) was written by the holder of the NAS signing key; the
// operator still compares KeyFingerprint with the expected value, since a
// forged backup carries its own key.
func VerifyManifest(manifest, sigB64 []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(manifest, &m); err != nil {
		return m, err
	}
	pub, err := base64.StdEncoding.DecodeString(m.SigningKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return m, errors.New("manifest carries no valid signing key")
	}
	if KeyFingerprint(ed25519.PublicKey(pub)) != m.KeyFingerprint {
		return m, errors.New("manifest key fingerprint does not match its signing key")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigB64)))
	if err != nil || !ed25519.Verify(ed25519.PublicKey(pub), manifest, sig) {
		return m, errors.New("manifest signature is invalid")
	}
	return m, nil
}
