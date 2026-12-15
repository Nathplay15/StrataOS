package backup

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"strataos/internal/store"
)

// A mirror source on an unmounted volume, or effectively empty, must be
// refused before rsync --delete can empty the destination.
func TestLocalSourceGuards(t *testing.T) {
	oldMount := isMountpoint
	t.Cleanup(func() { isMountpoint = oldMount })

	isMountpoint = func(string) bool { return false }
	if err := checkMounted("/srv/strata/main/Photos", "the source"); err == nil || !strings.Contains(err.Error(), "not mounted") {
		t.Fatalf("unmounted volume accepted: %v", err)
	}
	isMountpoint = func(p string) bool { return p == "/srv/strata/main" }
	if err := checkMounted("/srv/strata/main/Photos", "the source"); err != nil {
		t.Fatalf("mounted volume refused: %v", err)
	}

	dir := t.TempDir()
	task := &store.BackupTask{Delete: true, Excludes: []string{"*.tmp"}}
	if err := checkLocalSource(task, dir, true); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty mirror source accepted: %v", err)
	}
	if err := checkLocalSource(task, dir, false); err != nil {
		t.Fatalf("empty non-mirror source refused: %v", err)
	}
	// Only excluded content is still effectively empty.
	if err := os.MkdirAll(filepath.Join(dir, ".recycle"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, ".recycle", "old"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "scratch.tmp"), []byte("x"), 0o644)
	if err := checkLocalSource(task, dir, true); err == nil {
		t.Fatal("fully excluded mirror source accepted")
	}
	_ = os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("x"), 0o644)
	if err := checkLocalSource(task, dir, true); err != nil {
		t.Fatalf("non-empty mirror source refused: %v", err)
	}
}

// The rsync mirror line bounds deletions per run; a plain copy does not
// delete at all.
func TestRsyncMaxDeleteArgs(t *testing.T) {
	mirror := &store.BackupTask{Delete: true}
	args := rsyncCommonArgs(mirror, []string{"-aHAX"})
	if !slices.Contains(args, "--delete") || !slices.Contains(args, "--max-delete=1000") {
		t.Fatalf("mirror args lack the deletion bound: %q", args)
	}
	copy := &store.BackupTask{}
	args = rsyncCommonArgs(copy, []string{"-aHAX"})
	if slices.Contains(args, "--delete") || strings.Contains(strings.Join(args, " "), "--max-delete") {
		t.Fatalf("copy args delete: %q", args)
	}
}

func fakeBin(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A mirror pull from an empty or unlistable remote source is refused:
// that is an unmounted volume on the other NAS.
func TestPullSourceGuard(t *testing.T) {
	fakeBin(t, "rsync", `#!/bin/sh
if [ "$FAKE_FAIL" = "1" ]; then echo "connection refused" >&2; exit 10; fi
echo "drwxr-xr-x 4096 2026/01/01 00:00:00 ."
if [ "$FAKE_EMPTY" != "1" ]; then echo "-rw-r--r-- 3 2026/01/01 00:00:00 file.txt"; fi
`)
	task := &store.BackupTask{SourceType: "ssh", Host: "nas2", User: "bk", Delete: true}
	ctx := context.Background()
	t.Setenv("FAKE_EMPTY", "1")
	if err := checkPullSource(ctx, task, "/volume1/photos", "", ""); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty pull source accepted: %v", err)
	}
	t.Setenv("FAKE_EMPTY", "")
	if err := checkPullSource(ctx, task, "/volume1/photos", "", ""); err != nil {
		t.Fatalf("non-empty pull source refused: %v", err)
	}
	t.Setenv("FAKE_FAIL", "1")
	if err := checkPullSource(ctx, task, "/volume1/photos", "", ""); err == nil || !strings.Contains(err.Error(), "cannot list") {
		t.Fatalf("unlistable pull source accepted: %v", err)
	}
	// Without --delete there is nothing to guard.
	task.Delete = false
	if err := checkPullSource(ctx, task, "/volume1/photos", "", ""); err != nil {
		t.Fatalf("non-mirror pull guarded: %v", err)
	}
}

// An initialised two-way sync refuses an empty side; the bisync line
// carries the percentage deletion bound.
func TestSyncSidesGuard(t *testing.T) {
	fakeBin(t, "rclone", `#!/bin/sh
if [ "$FAKE_FAIL" = "1" ]; then echo "sftp: connection refused" >&2; exit 1; fi
if [ "$FAKE_EMPTY" != "1" ]; then echo "file.txt"; fi
`)
	local := t.TempDir()
	_ = os.WriteFile(filepath.Join(local, "file.txt"), []byte("x"), 0o644)
	task := &store.BackupTask{ID: "s1", Sources: []string{local}, DestPath: "/srv/strata/main/Shared", Synced: true}
	ctx := context.Background()
	t.Setenv("FAKE_EMPTY", "1")
	if err := checkSyncSides(ctx, task, "/tmp/c.conf"); err == nil || !strings.Contains(err.Error(), "remote folder") {
		t.Fatalf("empty remote side accepted: %v", err)
	}
	t.Setenv("FAKE_EMPTY", "")
	if err := checkSyncSides(ctx, task, "/tmp/c.conf"); err != nil {
		t.Fatalf("non-empty sides refused: %v", err)
	}
	t.Setenv("FAKE_FAIL", "1")
	if err := checkSyncSides(ctx, task, "/tmp/c.conf"); err == nil || !strings.Contains(err.Error(), "cannot list") {
		t.Fatalf("unlistable remote side accepted: %v", err)
	}
	t.Setenv("FAKE_FAIL", "")
	// Empty local side, initialised: refused. Not yet initialised: the
	// resync merge deletes nothing, so it is allowed.
	empty := t.TempDir()
	task.Sources = []string{empty}
	if err := checkSyncSides(ctx, task, "/tmp/c.conf"); err == nil || !strings.Contains(err.Error(), "local folder is empty") {
		t.Fatalf("empty local side accepted: %v", err)
	}
	task.Synced = false
	if err := checkSyncSides(ctx, task, "/tmp/c.conf"); err != nil {
		t.Fatalf("first sync from empty local refused: %v", err)
	}
	args := bisyncArgs(task, "/tmp/c.conf", false)
	i := slices.Index(args, "--max-delete")
	if i < 0 || args[i+1] != "25" {
		t.Fatalf("bisync args lack the percentage deletion bound: %q", args)
	}
}

// A failed destination snapshot listing must stop a ZFS replication
// before zfs recv -F, except a confirmed not-yet-existing destination.
func TestDestSnapshotsGuard(t *testing.T) {
	// Listing works: snapshots returned, destination exists.
	ok := func(args ...string) (string, error) {
		return "backup/media@strata-repl-x-1\n", nil
	}
	out, exists, err := destSnapshots(ok, "backup/media")
	if err != nil || !exists || !strings.Contains(out, "strata-repl-x-1") {
		t.Fatalf("working listing: %q %v %v", out, exists, err)
	}
	// Listing fails for a real reason: blocking, whatever the ancestor says.
	denied := func(args ...string) (string, error) {
		if slices.Contains(args, "snapshot") {
			return "", fmt.Errorf("zfs: permission denied")
		}
		return "backup\n", nil
	}
	if _, _, err := destSnapshots(denied, "backup/media"); err == nil || !strings.Contains(err.Error(), "refusing to replicate") {
		t.Fatalf("failed listing accepted: %v", err)
	}
	// Destination does not exist yet and the pool answers: first
	// replication, allowed.
	absent := func(args ...string) (string, error) {
		if args[len(args)-1] == "backup" {
			return "backup\n", nil
		}
		return "", fmt.Errorf("zfs: cannot open 'backup/media': dataset does not exist")
	}
	if _, exists, err := destSnapshots(absent, "backup/media"); err != nil || exists {
		t.Fatalf("absent destination refused: exists=%v err=%v", exists, err)
	}
	// Destination "does not exist" but the pool does not answer either
	// (offline pool, unreachable host): blocking.
	offline := func(args ...string) (string, error) {
		return "", fmt.Errorf("zfs: cannot open '%s': dataset does not exist", args[len(args)-1])
	}
	if _, _, err := destSnapshots(offline, "backup/media"); err == nil {
		t.Fatal("offline pool accepted as first replication")
	}
	// The pool itself as destination, missing: blocking.
	if _, _, err := destSnapshots(offline, "backup"); err == nil {
		t.Fatal("missing destination pool accepted")
	}
	// Parent creation is verified afterwards.
	created := map[string]bool{}
	create := func(args ...string) (string, error) {
		if args[0] == "create" {
			created[args[len(args)-1]] = true
			return "", nil
		}
		if created[args[len(args)-1]] {
			return args[len(args)-1] + "\n", nil
		}
		return "", fmt.Errorf("zfs: dataset does not exist")
	}
	if err := ensureDestParent(create, "backup/nas/media"); err != nil {
		t.Fatalf("parent creation: %v", err)
	}
	broken := func(args ...string) (string, error) {
		return "", fmt.Errorf("zfs: permission denied")
	}
	if err := ensureDestParent(broken, "backup/nas/media"); err == nil {
		t.Fatal("uncreatable parent accepted")
	}
}

// Exclude patterns must match at the depths the mirror actually
// excludes: @eaDir nested, **/*.tmp at the top and deep, while an
// anchored /.recycle only covers the top folder. Under-matching read a
// fully excluded source as non-empty and let --delete empty the
// destination.
func TestMatchExcludeDepths(t *testing.T) {
	for _, tc := range []struct {
		pat, rel string
		want     bool
	}{
		{"@eaDir", "@eaDir", true},
		{"@eaDir", "photos/@eaDir", true},
		{"@eaDir", "photos/2024/@eaDir/thumb.jpg", false}, // the dir itself is pruned by the walk
		{"**/@eaDir/**", "photos/@eaDir/thumb.jpg", true},
		{"**/@eaDir/**", "@eaDir/thumb.jpg", true},
		{"**/*.tmp", "scratch.tmp", true},
		{"**/*.tmp", "a/scratch.tmp", true},
		{"**/*.tmp", "a/b/c/scratch.tmp", true},
		{"**/*.tmp", "a/b/keep.txt", false},
		{"*.tmp", "a/b/scratch.tmp", true},
		{"/.recycle", ".recycle", true},
		{"/.recycle", "photos/.recycle", false},
		{".recycle/**", ".recycle/old.jpg", true},
		{".recycle/**", "photos/.recycle/old.jpg", false},
		{"a/*.tmp", "a/b/scratch.tmp", false},
		{"a/**/*.tmp", "a/scratch.tmp", true},
		{"a/**/*.tmp", "a/b/c/scratch.tmp", true},
	} {
		if got := matchExclude(tc.pat, tc.rel); got != tc.want {
			t.Errorf("matchExclude(%q, %q) = %v, want %v", tc.pat, tc.rel, got, tc.want)
		}
	}
	// A source holding only nested @eaDir metadata, or only deep *.tmp
	// files under a **/*.tmp exclude, is effectively empty.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "photos", "@eaDir"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "photos", "@eaDir", "thumb.jpg"), []byte("x"), 0o644)
	if empty, err := dirEffectivelyEmpty(dir, nil); err != nil || !empty {
		t.Fatalf("nested @eaDir only: empty=%v err=%v", empty, err)
	}
	dir2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir2, "a", "b", "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir2, "a", "b", "c", "scratch.tmp"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir2, "top.tmp"), []byte("x"), 0o644)
	if empty, err := dirEffectivelyEmpty(dir2, []string{"**/*.tmp"}); err != nil || !empty {
		t.Fatalf("deep **/*.tmp only: empty=%v err=%v", empty, err)
	}
	// A nested .recycle is copied by the mirror (only /.recycle/ is
	// excluded): it makes the source non-empty.
	_ = os.MkdirAll(filepath.Join(dir2, "photos", ".recycle"), 0o755)
	_ = os.WriteFile(filepath.Join(dir2, "photos", ".recycle", "old.jpg"), []byte("x"), 0o644)
	if empty, err := dirEffectivelyEmpty(dir2, []string{"**/*.tmp"}); err != nil || empty {
		t.Fatalf("nested .recycle: empty=%v err=%v", empty, err)
	}
}

// The dry-run preflight refuses a mirror that would delete more than
// the limit, before anything is deleted: with --max-delete alone each
// run deleted another 1000 and the replica emptied over successive
// runs. Real rsync, real files.
func TestPreflightRsyncDeletes(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not installed")
	}
	src, dst := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(src, "keep.txt"), []byte("x"), 0o644)
	for i := 0; i < rsyncMaxDelete+1; i++ {
		_ = os.WriteFile(filepath.Join(dst, fmt.Sprintf("f%04d", i)), []byte("x"), 0o644)
	}
	args := []string{"-a", "--delete", "--max-delete=1000", "--info=progress2", "--", src + "/", dst + "/"}
	err := preflightRsyncDeletes(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "refusing to mirror") || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Fatalf("over-limit mirror accepted by the preflight: %v", err)
	}
	if ents, _ := os.ReadDir(dst); len(ents) != rsyncMaxDelete+1 {
		t.Fatalf("preflight deleted files: %d left", len(ents))
	}
	// Within the limit the preflight passes (and still deletes nothing:
	// it is a dry run).
	dst2 := t.TempDir()
	for i := 0; i < 3; i++ {
		_ = os.WriteFile(filepath.Join(dst2, fmt.Sprintf("f%d", i)), []byte("x"), 0o644)
	}
	args[len(args)-1] = dst2 + "/"
	if err := preflightRsyncDeletes(context.Background(), args); err != nil {
		t.Fatalf("within-limit mirror refused: %v", err)
	}
	if ents, _ := os.ReadDir(dst2); len(ents) != 3 {
		t.Fatalf("dry run deleted files: %d left", len(ents))
	}
	// A plain copy (no --delete) is not preflighted.
	if err := preflightRsyncDeletes(context.Background(), []string{"-a", "--", src + "/", dst + "/"}); err != nil {
		t.Fatalf("copy preflighted: %v", err)
	}
}

// A push mirror over the deletion limit is refused by runRsync itself,
// destination intact.
func TestRunRsyncPreflightRefuses(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not installed")
	}
	src := filepath.Join(t.TempDir(), "Photos")
	dst := t.TempDir()
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(src, "keep.txt"), []byte("x"), 0o644)
	inner := filepath.Join(dst, "Photos")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < rsyncMaxDelete+1; i++ {
		_ = os.WriteFile(filepath.Join(inner, fmt.Sprintf("f%04d", i)), []byte("x"), 0o644)
	}
	task := &store.BackupTask{Kind: "rsync", Sources: []string{src}, DestType: "local", DestPath: dst, Delete: true}
	p := Progress{Set: func(float64) {}, Log: func(string, ...any) {}}
	if _, err := runRsync(context.Background(), task, p); err == nil || !strings.Contains(err.Error(), "refusing to mirror") {
		t.Fatalf("over-limit push accepted: %v", err)
	}
	if ents, _ := os.ReadDir(inner); len(ents) != rsyncMaxDelete+1 {
		t.Fatalf("push deleted despite the refusal: %d left", len(ents))
	}
}

// A pull mirror over the deletion limit never reaches the real transfer:
// the fake rsync records its calls, only the listing and the dry run may
// happen.
func TestRunPullPreflightRefuses(t *testing.T) {
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("FAKE_LOG", log)
	fakeBin(t, "rsync", `#!/bin/sh
echo "$@" >> "$FAKE_LOG"
case " $@ " in
  *" --list-only "*) echo "drwxr-xr-x 4096 2026/01/01 00:00:00 ."; echo "-rw-r--r-- 3 2026/01/01 00:00:00 file.txt"; exit 0 ;;
  *" --dry-run "*) echo "deleting f1"; echo "Deletions stopped due to --max-delete limit" >&2; exit 25 ;;
esac
exit 0
`)
	oldKey := KeyDir
	KeyDir = t.TempDir()
	t.Cleanup(func() { KeyDir = oldKey })
	_ = os.WriteFile(filepath.Join(KeyDir, "id_ed25519"), []byte("key"), 0o600)
	_ = os.WriteFile(filepath.Join(KeyDir, "id_ed25519.pub"), []byte("ssh-ed25519 AAAA"), 0o644)
	task := &store.BackupTask{Kind: "rsync", SourceType: "ssh", Host: "nas2", User: "bk",
		Sources: []string{"/volume1/photos"}, DestPath: t.TempDir(), Delete: true}
	p := Progress{Set: func(float64) {}, Log: func(string, ...any) {}}
	if _, err := runPull(context.Background(), task, p); err == nil || !strings.Contains(err.Error(), "refusing to mirror") {
		t.Fatalf("over-limit pull accepted: %v", err)
	}
	b, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[1], "--dry-run") {
		t.Fatalf("pull reached the real transfer:\n%s", b)
	}
}

// A full ZFS receive into an existing destination with no snapshot in
// common is refused when the destination holds data, snapshots, child
// datasets or is a volume; an empty dataset created for the replication
// is allowed.
func TestDestForFullRecvGuard(t *testing.T) {
	list := func(out string, err error) zfsLister {
		return func(args ...string) (string, error) { return out, err }
	}
	empty := "backup/media\tfilesystem\t24576\n"
	if err := checkDestForFullRecv(list(empty, nil), "backup/media", ""); err != nil {
		t.Fatalf("empty destination refused: %v", err)
	}
	if err := checkDestForFullRecv(list(empty, nil), "backup/media", "backup/media@old-1\n"); err == nil || !strings.Contains(err.Error(), "snapshots but none in common") {
		t.Fatalf("destination with snapshots accepted: %v", err)
	}
	data := "backup/media\tfilesystem\t1073741824\n"
	if err := checkDestForFullRecv(list(data, nil), "backup/media", ""); err == nil || !strings.Contains(err.Error(), "holds data") {
		t.Fatalf("destination with data accepted: %v", err)
	}
	child := empty + "backup/media/photos\tfilesystem\t24576\n"
	if err := checkDestForFullRecv(list(child, nil), "backup/media", ""); err == nil || !strings.Contains(err.Error(), "child dataset") {
		t.Fatalf("destination with a child dataset accepted: %v", err)
	}
	vol := "backup/media\tvolume\t24576\n"
	if err := checkDestForFullRecv(list(vol, nil), "backup/media", ""); err == nil || !strings.Contains(err.Error(), "volume") {
		t.Fatalf("volume destination accepted: %v", err)
	}
	if err := checkDestForFullRecv(list("", fmt.Errorf("permission denied")), "backup/media", ""); err == nil || !strings.Contains(err.Error(), "refusing to replicate") {
		t.Fatalf("uninspectable destination accepted: %v", err)
	}
}
