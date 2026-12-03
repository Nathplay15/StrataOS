package api

import (
	"testing"
	"time"

	"strataos/internal/storage"
	"strataos/internal/store"
)

func TestResyncDecide(t *testing.T) {
	was := store.Volume{DegradedSince: time.Now().Add(-time.Hour)}
	fresh := store.Volume{}
	missing := &storage.BtrfsFS{Total: 2, Missing: 1}
	complete := &storage.BtrfsFS{Total: 2}
	for _, c := range []struct {
		name          string
		v             store.Volume
		fs            *storage.BtrfsFS
		mounted, degr bool
		data, meta    string
		want          resyncCheck
	}{
		{"in use with a disk missing: remembered", fresh, missing, true, true, "", "", resyncMark},
		{"already remembered", was, missing, true, true, "", "", resyncNothing},
		{"not mounted: nothing written", fresh, missing, false, false, "", "", resyncNothing},
		{"disk back, still mounted degraded: wait", was, complete, true, true, "raid1", "raid1", resyncNothing},
		{"disk back, normal mount: restore", was, complete, true, false, "raid1", "raid1", resyncRun},
		{"raid1c3", was, complete, true, false, "raid1c3", "raid1c3", resyncRun},
		{"no redundancy: nothing to restore", was, complete, true, false, "single", "dup", resyncClear},
		{"metadata without copy", was, complete, true, false, "raid1", "single", resyncClear},
		{"never degraded", fresh, complete, true, false, "raid1", "raid1", resyncNothing},
		{"filesystem not found", was, nil, true, false, "raid1", "raid1", resyncNothing},
	} {
		if got := resyncDecide(c.v, c.fs, c.mounted, c.degr, c.data, c.meta); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
