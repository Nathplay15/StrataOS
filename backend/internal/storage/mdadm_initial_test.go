package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The first synchronisation of a new array is not a rebuild: a resync, or
// the recovery mdadm uses to build a RAID 5 created here, with no failed disk.
func TestInitialSync(t *testing.T) {
	for _, c := range []struct {
		health, action string
		failed         int
		created, want  bool
	}{
		{"rebuilding", "resync", 0, false, true},              // RAID 1/6/10 being built (or after an unclean stop)
		{"rebuilding", "recovery", 0, true, true},             // RAID 5 created here
		{"rebuilding", "recovery", 0, false, false},           // a rebuild onto a replaced disk
		{"rebuilding", "recovery (delayed)", 0, false, false}, // a rebuild waiting its turn
		{"rebuilding", "resync", 1, false, false},             // a disk failed meanwhile
		{"rebuilding", "reshape", 0, true, false},             // growing an array is not its first build
		{"degraded", "resync", 0, true, false},
		{"healthy", "check", 0, false, false},
		{"rebuilding", "", 0, true, false},
	} {
		if got := initialSync(c.health, c.action, c.failed, c.created); got != c.want {
			t.Errorf("initialSync(%q, %q, %d, %v) = %v, want %v", c.health, c.action, c.failed, c.created, got, c.want)
		}
	}
}

func TestNewArrayMarker(t *testing.T) {
	old := NewArrayDir
	NewArrayDir = t.TempDir()
	defer func() { NewArrayDir = old }()
	u := "3f1c2a4b:9d8e7f60:11223344:55667788"
	if isNewArray(u) || isNewArray("") {
		t.Fatal("no marker yet")
	}
	if err := os.WriteFile(filepath.Join(NewArrayDir, newArrayFile(u)), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !isNewArray(u) || !isNewArray("3F1C2A4B-9D8E7F60-11223344-55667788") {
		t.Fatal("marker not found (case and separators ignored)")
	}
	stale := time.Now().Add(-newArrayTTL - time.Hour)
	_ = os.Chtimes(filepath.Join(NewArrayDir, newArrayFile(u)), stale, stale)
	if isNewArray(u) {
		t.Fatal("an old marker is ignored")
	}
	forgetNewArray(u)
	if _, err := os.Stat(filepath.Join(NewArrayDir, newArrayFile(u))); !os.IsNotExist(err) {
		t.Fatal("marker kept")
	}
}
