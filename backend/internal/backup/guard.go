package backup

// Guards against a mirror emptying its replica: a source volume that is
// not mounted is an empty folder of the system disk, and rsync --delete,
// rclone bisync or zfs recv -F would faithfully propagate that emptiness
// to the copy meant to protect the data. Every destructive replication
// path checks, before deleting anything, that its source is mounted and
// (where empty cannot be told apart from unmounted) non-empty, bounds
// the deletions of one run, and treats a failed destination listing as
// a reason to stop rather than as "destination is empty".

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// rsyncMaxDelete bounds how many entries one rsync mirror run may delete
// on the destination. It is enforced twice: a dry-run preflight
// (preflightRsyncDeletes) refuses the run before anything is deleted
// when more than this many deletions are pending — with --max-delete
// alone, every scheduled run would delete another 1000 and a wrong or
// partially unmounted source would empty the replica over successive
// runs — and --max-delete itself bounds the real run if the source
// changes between the preflight and the transfer. A legitimate deletion
// of more than rsyncMaxDelete entries needs an administrator to look at
// it (the error says so): it is exactly what a lost volume looks like.
const rsyncMaxDelete = 1000

// preflightRsyncDeletes runs the mirror command as a dry run first and
// refuses it, before any deletion, when it would delete more than
// rsyncMaxDelete entries. The dry run keeps --max-delete, so rsync stops
// counting at the limit and exits 25 exactly when the limit would be
// exceeded (verified against rsync 3.2: exactly the limit exits 0); the
// "deleting" lines it prints are counted for the message. A preflight
// that cannot run at all is also a refusal: a mirror whose deletions
// cannot be counted must not delete. Exit 24 (files vanished during the
// scan, normal on a live NAS) lets the real run proceed.
func preflightRsyncDeletes(ctx context.Context, args []string) error {
	mirror := false
	dry := make([]string, 0, len(args)+2)
	for _, a := range args {
		if a == "--delete" {
			mirror = true
		}
		if strings.HasPrefix(a, "--info=") {
			a = "--info=name0,del1" // only the deletions, no progress spam
		}
		dry = append(dry, a)
	}
	if !mirror {
		return nil
	}
	dry = append([]string{"--dry-run"}, dry...)
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 48 * time.Hour}, "rsync", dry...)
	if err == nil {
		return nil
	}
	if ce, ok := err.(*sys.CmdError); ok {
		switch ce.Code {
		case 24: // vanished during the scan: the real run copes
			return nil
		case 25:
			n := 0
			for _, l := range strings.Split(out, "\n") {
				if strings.HasPrefix(l, "deleting ") {
					n++
				}
			}
			return fmt.Errorf("refusing to mirror: more than %d entries would be deleted on the destination (the preflight stopped counting at %d) and nothing was deleted — check that the source is really mounted and complete; if the mass deletion is intended, delete the excess on the destination by hand first, then run the task again", rsyncMaxDelete, n)
		}
	}
	return fmt.Errorf("refusing to mirror: cannot check the deletions beforehand (%v), nothing was deleted", err)
}

// bisyncMaxDeletePercent bounds, in percent of the tracked files, the
// deletions one bisync run may propagate on either side. Unlike the
// rclone sync --max-delete (a file count), the bisync one is a
// percentage; rclone aborts the run without changes past it. The rclone
// default is 50, tightened here so a partially unmounted source (one
// nested dataset of several) is caught too.
const bisyncMaxDeletePercent = 25

// isMountpoint is storage.IsMountpoint, replaced in tests.
var isMountpoint = storage.IsMountpoint

// checkMounted refuses a local path under the storage whose volume is
// not mounted. Paths outside the storage are left alone (validation
// keeps production paths inside; tests use temporary folders).
func checkMounted(p, what string) error {
	vol := storage.VolumeMountpoint(storage.MountRoot, p)
	if vol == "" {
		return nil
	}
	if !isMountpoint(vol) {
		return fmt.Errorf("refusing to use %s %s: the volume %s is not mounted (nothing was deleted)", what, p, vol)
	}
	return nil
}

// builtinExcludes are the folders no mirror copies (rsyncCommonArgs and
// bisyncArgs), in the same pattern language matchExclude reads: the
// recycle/snapshot folders are anchored at the root (/.recycle/ in the
// rsync line), @eaDir is excluded at any depth (@eaDir/), so a source
// holding only a nested photos/@eaDir is effectively empty too.
var builtinExcludes = []string{"/.recycle", "/#recycle", "/.snapshots", "@eaDir"}

// checkLocalSource guards one local source folder of a task: its volume
// must be mounted, and when mirror is true (the run propagates
// deletions) it must not be effectively empty.
func checkLocalSource(t *store.BackupTask, src string, mirror bool) error {
	if err := checkMounted(src, "the source"); err != nil {
		return err
	}
	if !mirror {
		return nil
	}
	empty, err := dirEffectivelyEmpty(src, t.Excludes)
	if err != nil {
		return fmt.Errorf("refusing to mirror %s: cannot list the source (%v), nothing was deleted", src, err)
	}
	if empty {
		return fmt.Errorf("refusing to mirror %s: the source is empty, mirroring it would empty the destination (is the volume mounted? do the exclude filters cover everything?)", src)
	}
	return nil
}

// dirEffectivelyEmpty reports whether dir holds no file a mirror would
// copy, the built-in excludes and the task's patterns applied. The walk
// stops at the first file found.
func dirEffectivelyEmpty(dir string, excludes []string) (bool, error) {
	patterns := append(append([]string{}, builtinExcludes...), excludes...)
	empty := true
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		for _, pat := range patterns {
			if matchExclude(pat, rel) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if !d.IsDir() {
			empty = false
			return filepath.SkipAll
		}
		return nil
	})
	return empty, err
}

// matchExclude approximates an rsync/rclone exclude pattern against a
// slash-separated relative path, like the cloud mirror guard: enough to
// tell a fully excluded source from a real one. The semantics that
// matter for the guard, because under-matching reads an excluded source
// as non-empty and lets the mirror empty the destination:
//   - no slash: matches the base name at any depth (@eaDir, *.tmp);
//   - a leading slash anchors at the root (/.recycle only at the top);
//   - otherwise a slash anchors at the root too, except "**" segments,
//     which match zero or more whole segments: **/*.tmp matches at the
//     top, one level down and deeper, **/@eaDir/** at any depth.
func matchExclude(pat, rel string) bool {
	anchored := strings.HasPrefix(pat, "/")
	pat = strings.TrimSuffix(strings.TrimPrefix(pat, "/"), "/")
	if pat == "" {
		return false
	}
	if !anchored && !strings.Contains(pat, "/") {
		ok, _ := path.Match(pat, path.Base(rel))
		return ok
	}
	return matchSegments(strings.Split(pat, "/"), strings.Split(rel, "/"))
}

// matchSegments matches pattern segments against path segments; "**"
// matches zero or more segments, other segments are path.Match globs
// (which never cross a slash).
func matchSegments(pat, rel []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(rel); i++ {
				if matchSegments(pat[1:], rel[i:]) {
					return true
				}
			}
			return false
		}
		if len(rel) == 0 {
			return false
		}
		ok, _ := path.Match(pat[0], rel[0])
		if !ok {
			return false
		}
		pat, rel = pat[1:], rel[1:]
	}
	return len(rel) == 0
}

// zfsLister runs one zfs command on the destination side (locally or
// over SSH) and returns its stdout.
type zfsLister func(args ...string) (string, error)

// destSnapshots lists the snapshots of the destination dataset dest.
// A listing failure is blocking, never read as "no snapshots": thinking
// the destination has no common snapshot turns the replication into a
// full send, and zfs recv -F then rolls the destination back and
// destroys what diverged. The one legitimate failure is a destination
// that does not exist yet (first replication); it is only accepted when
// positively confirmed: zfs says the dataset does not exist and an
// ancestor (the pool at least) answers, so an unreachable host, an
// offline pool or a permission error all stop the run before any recv.
func destSnapshots(list zfsLister, dest string) (out string, exists bool, err error) {
	out, err = list("list", "-H", "-t", "snapshot", "-o", "name", "-d", "1", dest)
	if err == nil {
		return out, true, nil
	}
	if !strings.Contains(err.Error(), "dataset does not exist") {
		return "", false, fmt.Errorf("cannot list the snapshots of the destination %s, refusing to replicate (nothing was received or deleted): %w", dest, err)
	}
	// The destination may simply not exist yet: confirm the pool (or a
	// nearer ancestor) is reachable, otherwise the error above could be
	// an offline pool wearing the same words.
	parts := strings.Split(dest, "/")
	if len(parts) < 2 {
		return "", false, fmt.Errorf("cannot list the snapshots of the destination %s, refusing to replicate (nothing was received or deleted): %w", dest, err)
	}
	for i := len(parts) - 1; i >= 1; i-- {
		if _, aerr := list("list", "-H", "-o", "name", strings.Join(parts[:i], "/")); aerr == nil {
			return "", false, nil
		}
	}
	return "", false, fmt.Errorf("cannot list the snapshots of the destination %s and its pool does not answer, refusing to replicate (nothing was received or deleted): %w", dest, err)
}

// emptyDatasetMaxReferenced bounds the referenced bytes of a dataset
// that holds nothing: an empty ZFS dataset still references its own
// metadata (tens of KiB). Anything beyond this is data a full recv -F
// would destroy.
const emptyDatasetMaxReferenced = 256 << 10

// checkDestForFullRecv refuses a full (non-incremental) receive into an
// existing destination that holds anything: with no snapshot in common,
// zfs recv -F destroys the destination's data, snapshots and child
// datasets and replaces them with the source. That is only legitimate
// into a dataset created empty for this replication. snaps is the
// destination snapshot listing destSnapshots returned. A listing failure
// here is blocking too: unknown is not empty.
func checkDestForFullRecv(list zfsLister, dest, snaps string) error {
	if strings.TrimSpace(snaps) != "" {
		return fmt.Errorf("refusing to replicate into %s: the destination already exists with snapshots but none in common with the source, a full receive would destroy them (nothing was received or deleted) — if replacing the destination is intended, destroy the dataset %s by hand first, then run the task again", dest, dest)
	}
	out, err := list("list", "-H", "-p", "-o", "name,type,referenced", "-r", "-d", "1", dest)
	if err != nil {
		return fmt.Errorf("cannot inspect the destination %s before a full receive, refusing to replicate (nothing was received or deleted): %w", dest, err)
	}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		if f[0] != dest {
			return fmt.Errorf("refusing to replicate into %s: the destination already exists with the child dataset %s but no snapshot in common with the source, a full receive would destroy it (nothing was received or deleted) — if replacing the destination is intended, destroy the dataset %s by hand first, then run the task again", dest, f[0], dest)
		}
		if f[1] != "filesystem" {
			return fmt.Errorf("refusing to replicate into %s: the destination already exists as a %s but no snapshot in common with the source, a full receive would destroy it (nothing was received or deleted)", dest, f[1])
		}
		if n, perr := strconv.ParseInt(f[2], 10, 64); perr != nil || n > emptyDatasetMaxReferenced {
			return fmt.Errorf("refusing to replicate into %s: the destination already exists and holds data but no snapshot in common with the source, a full receive would destroy that data (nothing was received or deleted) — if replacing the destination is intended, destroy the dataset %s by hand first, then run the task again", dest, dest)
		}
	}
	return nil
}

// ensureDestParent creates the parent dataset of a not-yet-existing
// destination and verifies it is really there afterwards: a creation
// failure used to be ignored and the recv -F ran anyway.
func ensureDestParent(list zfsLister, dest string) error {
	parent := path.Dir(dest)
	if parent == "." || parent == dest || !strings.Contains(dest, "/") {
		return nil
	}
	_, _ = list("create", "-p", parent) // may already exist
	if _, err := list("list", "-H", "-o", "name", parent); err != nil {
		return fmt.Errorf("the parent dataset %s of the destination cannot be created or listed, refusing to replicate: %w", parent, err)
	}
	return nil
}
