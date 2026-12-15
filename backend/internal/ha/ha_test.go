package ha

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"strataos/internal/store"
)

func TestKeepalived(t *testing.T) {
	c := store.HA{Role: "primary", PeerHost: "10.0.0.2", VIP: "10.0.0.100/24", Interface: "eth0", AuthPass: "abcdef01"}
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
	p := RenderKeepalived(c, "10.0.0.1")
	for _, want := range []string{"priority 150", "nopreempt", "state BACKUP", "unicast_peer {\n        10.0.0.2", "10.0.0.100/24 dev eth0", "virtual_router_id 51"} {
		if !strings.Contains(p, want) {
			t.Errorf("primary config lacks %q", want)
		}
	}
	c.Role = "secondary"
	if s := RenderKeepalived(c, "10.0.0.2"); !strings.Contains(s, "priority 100") || !strings.Contains(s, "vrrp_startup_delay 30") {
		t.Errorf("secondary config: %s", s)
	}
	// keepalived runs as root and reads its configuration: a peer or a password
	// with a newline would inject directives — both are refused/dropped.
	bad := store.HA{PeerHost: "10.0.0.2", VIP: "10.0.0.1/24", Interface: "eth0", AuthPass: "abcdef01", Peers: []string{"10.0.0.3\n    notify /bin/sh", "10.0.0.4"}}
	if err := Validate(&bad); err == nil {
		t.Error("injected peer accepted by Validate")
	}
	p = RenderKeepalived(bad, "10.0.0.1")
	if strings.Contains(p, "notify /bin/sh") {
		t.Errorf("injected peer reached the configuration:\n%s", p)
	}
	if !strings.Contains(p, "10.0.0.4") {
		t.Errorf("valid peer dropped:\n%s", p)
	}
	for _, bad := range []store.HA{
		{PeerHost: "-oProxy", VIP: "10.0.0.1/24", Interface: "eth0", AuthPass: "abcdef01"},
		{PeerHost: "h", VIP: "10.0.0.1", Interface: "eth0", AuthPass: "abcdef01"},
		{PeerHost: "h", VIP: "10.0.0.1/24", Interface: "eth0;x", AuthPass: "abcdef01"},
		{PeerHost: "h", VIP: "10.0.0.1/24", Interface: "eth0", AuthPass: "abc\ndef01"}, // newline in the password
		{PeerHost: "h", VIP: "10.0.0.1/24", Interface: "eth0", AuthPass: "short"},
		{PeerHost: "h", VIP: "10.0.0.1/24", Interface: "eth0", AuthPass: "abcdef01", Peers: []string{"10.0.0.2\n    x"}},
	} {
		if Validate(&bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestMapPath(t *testing.T) {
	m := map[string]string{"/srv/strata/volume1": "/srv/strata/disque2", "/srv/strata/volume1/big": "/srv/strata/gros"}
	for in, want := range map[string]string{
		"/srv/strata/volume1/Docs":    "/srv/strata/disque2/Docs",
		"/srv/strata/volume1":         "/srv/strata/disque2",
		"/srv/strata/volume1/big/x":   "/srv/strata/gros/x",
		"/srv/strata/volume10/Docs":   "/srv/strata/volume10/Docs",
		"/srv/strata/other/Documents": "/srv/strata/other/Documents",
	} {
		if got := MapPath(in, m); got != want {
			t.Errorf("MapPath(%s) = %s, want %s", in, got, want)
		}
	}
	if MapPath(MapPath("/srv/strata/volume1/Docs", m), Reverse(m)) != "/srv/strata/volume1/Docs" {
		t.Error("reverse mapping")
	}
}

func TestPinCheck(t *testing.T) {
	raw := []byte("certificate bytes")
	sum := sha256.Sum256(raw)
	fp := hex.EncodeToString(sum[:])
	if err := pinCheck(fp)([][]byte{raw}, nil); err != nil {
		t.Fatalf("pinned certificate refused: %v", err)
	}
	if err := pinCheck(strings.ToUpper(fp))([][]byte{raw}, nil); err != nil {
		t.Fatalf("pinned certificate (upper case) refused: %v", err)
	}
	if pinCheck(fp)([][]byte{[]byte("another certificate")}, nil) == nil {
		t.Fatal("another certificate accepted")
	}
	// No pinned fingerprint: nothing is trusted (it used to accept anything).
	if pinCheck("")([][]byte{raw}, nil) == nil {
		t.Fatal("certificate accepted without a pin")
	}
	if pinCheck(fp)(nil, nil) == nil {
		t.Fatal("empty chain accepted")
	}
}

// A share whose volume is not mounted is an empty folder of the system
// disk: mirroring it with rsync --delete would empty the replica. The
// sync must refuse before rsync runs, and a recursive sync must refuse
// an effectively empty source even on a mounted volume (unmounted
// nested dataset). A non-recursive sync of an empty folder is
// legitimate (last file deleted) and stays allowed.
func TestSyncSourceGuards(t *testing.T) {
	root := t.TempDir()
	oldRoot, oldMount := StorageRoot, isMountpoint
	StorageRoot = root
	t.Cleanup(func() { StorageRoot, isMountpoint = oldRoot, oldMount })
	share := filepath.Join(root, "main", "Photos")
	if err := os.MkdirAll(filepath.Join(share, ".recycle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(share, ".recycle", "old.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	logf := func(string, ...any) {}

	// Volume not mounted: refused even though the folder exists.
	isMountpoint = func(string) bool { return false }
	err := SyncDirTo(context.Background(), "k", "kh", "peer", share, share, true, logf)
	if err == nil || !strings.Contains(err.Error(), "not mounted") {
		t.Fatalf("unmounted volume: %v", err)
	}
	// Mounted but effectively empty (only .recycle): recursive refused,
	// non-recursive allowed.
	isMountpoint = func(p string) bool { return p == filepath.Join(root, "main") }
	if err := checkSource(share, true); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty recursive source: %v", err)
	}
	if err := checkSource(share, false); err != nil {
		t.Fatalf("empty non-recursive source refused: %v", err)
	}
	// A real file makes the recursive source acceptable; a missing
	// folder is refused.
	if err := os.WriteFile(filepath.Join(share, "a.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkSource(share, true); err != nil {
		t.Fatalf("non-empty source refused: %v", err)
	}
	if err := checkSource(filepath.Join(root, "main", "Gone"), true); err == nil {
		t.Fatal("missing source accepted")
	}
	// The rsync line bounds deletions per run.
	args := syncArgs("k", "kh", "peer", share, "main/Photos", true)
	if !slices.Contains(args, "--delete") || !slices.Contains(args, "--max-delete=1000") {
		t.Fatalf("rsync args lack the deletion bound: %q", args)
	}
}

// The replication dry-run preflight refuses a sync that would delete
// more than the limit on the peer, before any deletion: with
// --max-delete alone each run deleted another 1000 and the replica
// emptied over successive runs. The fake rsync records its calls: on
// refusal only the dry run may have happened.
func TestSyncPreflightRefuses(t *testing.T) {
	root := t.TempDir()
	oldRoot, oldMount := StorageRoot, isMountpoint
	StorageRoot = root
	isMountpoint = func(p string) bool { return p == filepath.Join(root, "main") }
	t.Cleanup(func() { StorageRoot, isMountpoint = oldRoot, oldMount })
	share := filepath.Join(root, "main", "Photos")
	if err := os.MkdirAll(share, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(share, "a.jpg"), []byte("x"), 0o644)

	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("FAKE_LOG", log)
	bin := t.TempDir()
	script := `#!/bin/sh
echo "$@" >> "$FAKE_LOG"
case " $@ " in
  *" --dry-run "*)
    if [ "$FAKE_OVER" = "1" ]; then echo "deleting f1"; echo "Deletions stopped due to --max-delete limit" >&2; exit 25; fi
    ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(bin, "rsync"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	logf := func(string, ...any) {}

	t.Setenv("FAKE_OVER", "1")
	err := SyncDirTo(context.Background(), "k", "kh", "peer", share, share, true, logf)
	if err == nil || !strings.Contains(err.Error(), "refusing to replicate") || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Fatalf("over-limit replication accepted: %v", err)
	}
	b, _ := os.ReadFile(log)
	if lines := strings.Split(strings.TrimSpace(string(b)), "\n"); len(lines) != 1 || !strings.Contains(lines[0], "--dry-run") {
		t.Fatalf("replication reached the real transfer:\n%s", b)
	}
	// Within the limit: preflight, then the real transfer.
	t.Setenv("FAKE_OVER", "")
	_ = os.Remove(log)
	if err := SyncDirTo(context.Background(), "k", "kh", "peer", share, share, true, logf); err != nil {
		t.Fatalf("within-limit replication refused: %v", err)
	}
	b, _ = os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "--dry-run") || strings.Contains(lines[1], "--dry-run") {
		t.Fatalf("expected preflight then transfer:\n%s", b)
	}
}
