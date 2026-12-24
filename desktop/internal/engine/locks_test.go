package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func (f *fakeRemote) Locks(ctx context.Context, folder string) ([]RemoteLock, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.locks == nil {
		return nil, errors.New("404 page not found")
	}
	return append([]RemoteLock{}, f.locks...), nil
}

func (f *fakeRemote) setLocks(l ...RemoteLock) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locks = append([]RemoteLock{}, l...)
}

func writable(t *testing.T, p string) bool {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()&0o200 != 0
}

// A file locked by someone else on the NAS is read-only here until it is
// unlocked; the owner's own locks change nothing; a file the user made
// read-only stays so.
func TestLockedFilesReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes are the read-only attribute on Windows")
	}
	h := newHarness(t)
	h.fake.put("budget.ods", "v1", t0)
	h.fake.put("plans/house.pdf", "pdf", t0)
	h.fake.put("mine.txt", "m", t0)
	h.fake.put("ro.txt", "r", t0)
	h.fake.setLocks()
	h.sync()
	p := func(rel string) string { return filepath.Join(h.local, filepath.FromSlash(rel)) }
	_ = os.Chmod(p("ro.txt"), 0o444)
	for _, f := range []string{"budget.ods", "plans/house.pdf", "mine.txt"} {
		if !writable(t, p(f)) {
			t.Fatalf("%s read-only before any lock", f)
		}
	}
	h.fake.setLocks(
		RemoteLock{Path: "budget.ods", Owner: "alice"},
		RemoteLock{Path: "plans", Owner: "bob", Deep: true},
		RemoteLock{Path: "mine.txt", Owner: "me", Mine: true},
		RemoteLock{Path: "ro.txt", Owner: "alice"},
	)
	h.sync()
	if writable(t, p("budget.ods")) || writable(t, p("plans/house.pdf")) {
		t.Fatal("locked files still writable")
	}
	if !writable(t, p("mine.txt")) {
		t.Fatal("my own lock made the file read-only")
	}
	// The lock owner saves a new version on the NAS: downloaded, still read-only.
	h.fake.put("budget.ods", "v2 by alice", t0.Add(time.Minute))
	h.sync()
	if h.read("budget.ods") != "v2 by alice" || writable(t, p("budget.ods")) {
		t.Fatalf("new version: %q writable=%v", h.read("budget.ods"), writable(t, p("budget.ods")))
	}
	// Unlocked: writable again, except the file the user had made read-only.
	h.fake.setLocks()
	h.sync()
	if !writable(t, p("budget.ods")) || !writable(t, p("plans/house.pdf")) {
		t.Fatal("unlocked files still read-only")
	}
	if writable(t, p("ro.txt")) {
		t.Fatal("the user's read-only file was made writable")
	}
	// A restart remembers what the engine made read-only.
	h.fake.setLocks(RemoteLock{Path: "budget.ods", Owner: "alice"})
	h.sync()
	if writable(t, p("budget.ods")) {
		t.Fatal("not read-only")
	}
	st := h.eng.st.readOnly("p1")
	if len(st) != 1 {
		t.Fatalf("saved: %v", st)
	}
}

// A change made while the NAS has the file locked is kept and listed as
// not synchronized, then sent once the lock is gone.
func TestLockedUploadWaits(t *testing.T) {
	h := newHarness(t)
	h.write("notes.txt", "v1", t0)
	h.fake.setLocks()
	h.sync()
	h.fake.setLocks(RemoteLock{Path: "notes.txt", Owner: "alice", Name: "Alice"})
	_ = os.Chmod(filepath.Join(h.local, "notes.txt"), 0o644)
	h.write("notes.txt", "v2 local", t0.Add(time.Minute))
	if err := h.eng.SyncOnce(context.Background()); err != nil {
		t.Fatalf("a lock is not an error: %v", err)
	}
	if c, _ := h.fake.get("notes.txt"); c != "v1" {
		t.Fatalf("uploaded through the lock: %q", c)
	}
	st := h.eng.Status().Pairs[0]
	found := false
	for _, s := range st.Skipped {
		found = found || (s.Path == "notes.txt" && strings.Contains(s.Reason, "alice"))
	}
	if !found {
		t.Fatalf("not listed: %+v", st.Skipped)
	}
	h.fake.setLocks()
	h.sync()
	h.sync()
	if c, _ := h.fake.get("notes.txt"); c != "v2 local" {
		t.Fatalf("not sent after the unlock: %q", c)
	}
}
