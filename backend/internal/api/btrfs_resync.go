package api

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// A Btrfs volume that works with a disk missing (mounted degraded) writes
// its new data with a single copy. When the missing disk comes back (it
// was unplugged, not replaced: a replacement does this itself), that data
// still has one copy only. The health watcher then rewrites it in the
// volume's profile with a soft balance, as a job, and says so in the
// events: only when the volume is complete again, mounted normally (not
// "degraded") and its profile keeps a second copy. A degraded mount writes
// into the chunks that exist (one mirror missing) as well as new "single"
// chunks: the balance converts the latter, then a scrub repairs from the
// good copy what the returning disk holds stale.

// resyncRetry: after a failed balance, the next try waits this long.
const resyncRetry = 6 * time.Hour

var resyncTried sync.Map // volume UUID → time of the last failed try

// resyncCheck is what to do with one volume.
type resyncCheck int

const (
	resyncNothing resyncCheck = iota
	resyncMark                // in use with a disk missing: remember it
	resyncClear               // nothing to restore (no redundancy, gone)
	resyncRun                 // complete again: restore the second copy
)

// resyncDecide decides for a volume from what the machine says: fs is its
// filesystem as "btrfs filesystem show" sees it (nil: not found), mounted
// and degradedMount its mount state, data and meta its profiles.
func resyncDecide(v store.Volume, fs *storage.BtrfsFS, mounted, degradedMount bool, data, meta string) resyncCheck {
	if fs == nil || !mounted {
		return resyncNothing
	}
	if fs.Missing > 0 {
		if v.DegradedSince.IsZero() {
			return resyncMark
		}
		return resyncNothing
	}
	if v.DegradedSince.IsZero() || degradedMount {
		return resyncNothing // waits for a normal mount (next start)
	}
	if fs.Total < 2 || storage.BtrfsTolerates(data) == 0 || storage.BtrfsTolerates(meta) == 0 {
		return resyncClear
	}
	return resyncRun
}

// btrfsResync runs from the health watcher.
func (s *Server) btrfsResync(list []storage.BtrfsFS) {
	var vols []store.Volume
	s.store.Read(func(st *store.State) {
		for _, v := range st.Volumes {
			if v.FSType == "btrfs" && v.UUID != "" {
				vols = append(vols, *v)
			}
		}
	})
	for _, v := range vols {
		var fs *storage.BtrfsFS
		for i := range list {
			if strings.EqualFold(list[i].UUID, v.UUID) {
				fs = &list[i]
			}
		}
		mounted := storage.IsMountpoint(v.MountPoint)
		var data, meta string
		degradedMount := false
		if mounted && fs != nil && fs.Missing == 0 && !v.DegradedSince.IsZero() {
			degradedMount = storage.MountedDegraded(v.MountPoint)
			data, meta = storage.BtrfsProfiles(v.MountPoint)
		}
		switch resyncDecide(v, fs, mounted, degradedMount, data, meta) {
		case resyncMark:
			s.setDegradedSince(v.ID, time.Now())
		case resyncClear:
			s.setDegradedSince(v.ID, time.Time{})
		case resyncRun:
			s.startResync(v, data, meta)
		}
	}
}

func (s *Server) setDegradedSince(id string, t time.Time) {
	_ = s.store.Update(func(st *store.State) error {
		for _, v := range st.Volumes {
			if v.ID == id {
				v.DegradedSince = t
			}
		}
		return nil
	})
}

// replaceRunning: a disk replacement is under way (it balances itself).
func replaceRunning() bool {
	running := false
	replaceRuns.Range(func(any, any) bool { running = true; return false })
	return running
}

var resyncMu sync.Mutex // one balance job at a time

func (s *Server) startResync(v store.Volume, data, meta string) {
	if t, ok := resyncTried.Load(v.UUID); ok && time.Since(t.(time.Time)) < resyncRetry {
		return
	}
	if replaceRunning() || storage.BtrfsBalanceRunning(v.MountPoint) || !resyncMu.TryLock() {
		return
	}
	s.jobs.Start("storage", fmt.Sprintf("Restoring the second copy on %s", v.Name), "", func(ctx context.Context, j *jobs.Job) error {
		defer resyncMu.Unlock()
		j.Logf("All the disks of %s are back: data written while one was missing gets its second copy again.", v.Name)
		err := storage.BtrfsSoftBalance(ctx, v.MountPoint, data, meta, j.Logf)
		if err == nil {
			err = storage.BtrfsScrubWait(ctx, v.MountPoint, j.Logf)
		}
		if err != nil {
			resyncTried.Store(v.UUID, time.Now())
			msg := fmt.Sprintf("The second copy of the data written on %s while a disk was missing could not be restored: %v. It is tried again in a few hours.", v.Name, err)
			s.store.Log("warning", "storage", "", msg)
			s.notify("warning", "Second copy not restored", msg)
			return err
		}
		resyncTried.Delete(v.UUID)
		s.setDegradedSince(v.ID, time.Time{})
		msg := fmt.Sprintf("All the disks of %s are back: the data written while a disk was missing has its second copy again.", v.Name)
		s.store.Log("info", "storage", "", msg)
		s.notify("info", "Second copy restored", msg)
		return nil
	})
}
