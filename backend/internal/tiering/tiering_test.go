package tiering

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestMain(m *testing.M) {
	// trusted.* needs root: the tests use a user attribute.
	XattrName = "user.strata.tier"
	os.Exit(m.Run())
}

// fakeGuard stands for fanotify and leases.
type fakeGuard struct {
	mu        sync.Mutex
	watched   map[string]bool
	busy      bool // Lease fails (file open elsewhere)
	broken    bool // LeaseIntact false (an open started)
	watchErr  error
	unwatches int
}

func newGuard() *fakeGuard { return &fakeGuard{watched: map[string]bool{}} }

func realPath(p string) string {
	if strings.HasPrefix(p, "/proc/self/fd/") {
		if t, err := os.Readlink(p); err == nil {
			return t
		}
	}
	return p
}

func (g *fakeGuard) Lease(f *os.File) error {
	if g.busy {
		return unix.EAGAIN
	}
	return nil
}
func (g *fakeGuard) LeaseIntact(f *os.File) bool { return !g.broken }
func (g *fakeGuard) Unlease(f *os.File)          {}
func (g *fakeGuard) Watch(p string) error {
	if g.watchErr != nil {
		return g.watchErr
	}
	g.mu.Lock()
	g.watched[realPath(p)] = true
	g.mu.Unlock()
	return nil
}
func (g *fakeGuard) Unwatch(p string) {
	g.mu.Lock()
	delete(g.watched, realPath(p))
	g.unwatches++
	g.mu.Unlock()
}

const testKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

type rig struct {
	dir   string
	s3    *fakeS3
	g     *fakeGuard
	e     *Engine
	rule  Rule
	clock time.Time
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	// The test folder must keep user attributes (tmpfs and ext4 do).
	probe := filepath.Join(dir, "probe")
	_ = os.WriteFile(probe, nil, 0o600)
	if err := unix.Setxattr(probe, XattrName, []byte("x"), 0); err != nil {
		t.Skipf("no user extended attributes here: %v", err)
	}
	os.Remove(probe)
	folder := filepath.Join(dir, "share")
	_ = os.MkdirAll(folder, 0o755)
	idx, err := OpenIndex(filepath.Join(dir, "state", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { idx.Close() })
	r := &rig{dir: folder, s3: newFakeS3(t), g: newGuard(), clock: time.Now()}
	r.rule = Rule{ID: "r1", Folder: folder, Days: 30, MinSize: 1000, Basis: "changed", Enabled: true}
	cfg := Config{Target: Target{Bucket: "tier", Prefix: "nas1"}, Key: testKey, Rules: []Rule{r.rule}, GraceDays: 30}
	r.e, err = NewEngine(cfg, r.s3.client(), idx, r.g)
	if err != nil {
		t.Fatal(err)
	}
	r.e.Now = func() time.Time { return r.clock }
	return r
}

// file writes a file of n random bytes, last changed age ago.
func (r *rig) file(t *testing.T, name string, n int, age time.Duration) (string, []byte) {
	t.Helper()
	p := filepath.Join(r.dir, name)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	data := make([]byte, n)
	_, _ = rand.Read(data)
	if err := os.WriteFile(p, data, 0o640); err != nil {
		t.Fatal(err)
	}
	old := r.clock.Add(-age)
	_ = os.Chtimes(p, old, old)
	return p, data
}

func meta(t *testing.T, p string) *Meta {
	t.Helper()
	m, err := ReadMeta(p)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSigV4Vector(t *testing.T) {
	// "get-vanilla" of the AWS Signature Version 4 test suite.
	req, _ := http.NewRequest(http.MethodGet, "https://example.amazonaws.com/", nil)
	req.Header.Set("X-Amz-Date", "20150830T123600Z")
	signAt(req, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", "20150830T123600Z", "us-east-1", "service",
		"AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "20150830")
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("signature\n got %s\nwant %s", got, want)
	}
}

func TestObjectURL(t *testing.T) {
	c := &S3{Endpoint: "https://s3.eu-west-3.amazonaws.com", Bucket: "b"}
	u, _ := c.objectURL("a/b", nil)
	if u.String() != "https://b.s3.eu-west-3.amazonaws.com/a/b" {
		t.Errorf("virtual host: %s", u)
	}
	c.PathStyle = true
	u, _ = c.objectURL("a/b", nil)
	if u.String() != "https://s3.eu-west-3.amazonaws.com/b/a/b" {
		t.Errorf("path style: %s", u)
	}
}

func TestStream(t *testing.T) {
	key := make([]byte, 32)
	for _, n := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 3*chunkSize + 7} {
		data := make([]byte, n)
		_, _ = rand.Read(data)
		enc, err := NewEncrypter(key, Header{Path: "a/b.txt", Size: int64(n)}, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		obj, err := io.ReadAll(enc)
		if err != nil {
			t.Fatal(err)
		}
		if int64(len(obj)) != EncryptedSize(int64(n), enc.metaLen) {
			t.Errorf("%d: size %d, expected %d", n, len(obj), EncryptedSize(int64(n), enc.metaLen))
		}
		if n > 16 && bytes.Contains(obj, data[:16]) {
			t.Errorf("%d: plain bytes in the object", n)
		}
		dec, err := NewDecrypter(key, bytes.NewReader(obj))
		if err != nil {
			t.Fatal(err)
		}
		if dec.Header.Path != "a/b.txt" {
			t.Errorf("header %+v", dec.Header)
		}
		got, err := io.ReadAll(dec)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("%d: round trip failed: %v", n, err)
		}
		// A flipped byte, a cut, a wrong key: refused.
		bad := bytes.Clone(obj)
		bad[len(bad)-1] ^= 1
		if _, err := readAllObj(key, bad); err == nil {
			t.Errorf("%d: tampered object accepted", n)
		}
		if n > chunkSize {
			cut := obj[:len(obj)-(len(obj)-EncryptedSizeHead(enc.metaLen))%(chunkSize+tagLen)]
			if _, err := readAllObj(key, cut); err == nil {
				t.Errorf("%d: object cut at a chunk boundary accepted", n)
			}
		}
		other := make([]byte, 32)
		other[0] = 1
		if _, err := readAllObj(other, obj); err == nil {
			t.Errorf("%d: wrong key accepted", n)
		}
	}
}

// EncryptedSizeHead is the size before the first chunk.
func EncryptedSizeHead(metaLen int) int { return len(magic) + saltLen + 4 + metaLen }

func readAllObj(key, obj []byte) ([]byte, error) {
	d, err := NewDecrypter(key, bytes.NewReader(obj))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(d)
}

func TestOffloadAndRecall(t *testing.T) {
	r := newRig(t)
	p, data := r.file(t, "docs/report.pdf", 300_000, 60*24*time.Hour)
	var before unix.Stat_t
	_ = unix.Stat(p, &before)
	freed, err := r.e.Offload(context.Background(), r.rule, p)
	if err != nil {
		t.Fatal(err)
	}
	if freed <= 0 {
		t.Errorf("nothing freed (%d)", freed)
	}
	var st unix.Stat_t
	_ = unix.Stat(p, &st)
	if st.Size != 300_000 || st.Mtim != before.Mtim || st.Mode != before.Mode {
		t.Errorf("placeholder attributes changed: %+v", st)
	}
	if st.Blocks >= before.Blocks {
		t.Errorf("blocks not freed: %d -> %d", before.Blocks, st.Blocks)
	}
	m := meta(t, p)
	if m == nil || m.State != stateStub || m.Size != 300_000 || !strings.HasPrefix(m.Key, "nas1/r1/") {
		t.Fatalf("meta %+v", m)
	}
	if !r.g.watched[p] {
		t.Error("placeholder not protected")
	}
	if keys := r.s3.keys(); len(keys) != 1 || keys[0] != m.Key {
		t.Fatalf("bucket %v", keys)
	}
	if strings.Contains(string(r.s3.objects[m.Key]), "report") {
		t.Error("file name readable in the cloud")
	}
	tot, _ := r.e.Idx.Totals()
	if tot["r1"].Files != 1 || tot["r1"].Bytes != 300_000 || tot["r1"].Freed != freed {
		t.Errorf("totals %+v", tot)
	}
	if !IsPlaceholder(p) {
		t.Error("IsPlaceholder false")
	}
	// Recall: the content, dates are back; the mark goes; the cloud copy
	// waits for the grace period.
	if err := r.e.RecallPath(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, data) {
		t.Fatal("content not restored")
	}
	_ = unix.Stat(p, &st)
	if st.Mtim != before.Mtim {
		t.Error("date not restored")
	}
	if meta(t, p) != nil || r.g.watched[p] {
		t.Error("still a placeholder")
	}
	if r.e.Idx.PendingPurges() != 1 {
		t.Error("cloud copy not queued for deletion")
	}
	_ = r.e.Purge(context.Background())
	if len(r.s3.keys()) != 1 {
		t.Error("cloud copy deleted before the grace period")
	}
	r.clock = r.clock.Add(31 * 24 * time.Hour)
	if err := r.e.Purge(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(r.s3.keys()) != 0 || r.e.Idx.PendingPurges() != 0 {
		t.Error("cloud copy not deleted after the grace period")
	}
}

func TestMultipart(t *testing.T) {
	old := PartSize
	PartSize = 100_000
	t.Cleanup(func() { PartSize = old })
	r := newRig(t)
	p, data := r.file(t, "big.mkv", 450_000, 90*24*time.Hour)
	if _, err := r.e.Offload(context.Background(), r.rule, p); err != nil {
		t.Fatal(err)
	}
	if r.s3.parts < 5 || r.s3.puts != 0 {
		t.Errorf("parts %d, puts %d", r.s3.parts, r.s3.puts)
	}
	if err := r.e.RecallPath(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, data) {
		t.Fatal("content not restored")
	}
}

func TestUnreachable(t *testing.T) {
	r := newRig(t)
	p, data := r.file(t, "a.bin", 50_000, 90*24*time.Hour)
	// Bucket down: the file is not touched.
	r.s3.srv.Close()
	_, err := r.e.Offload(context.Background(), r.rule, p)
	var u *UnreachableError
	if !errors.As(err, &u) {
		t.Fatalf("expected unreachable, got %v", err)
	}
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, data) || meta(t, p) != nil {
		t.Fatal("file changed although the bucket was unreachable")
	}
	// Reading it above was a use (its access time): cold again.
	old := r.clock.Add(-90 * 24 * time.Hour)
	_ = os.Chtimes(p, old, old)
	// A pass stops at once and says why.
	run := r.e.Scan(context.Background(), r.rule, true)
	if !strings.Contains(run.Err, "unreachable") || run.Moved != 0 {
		t.Errorf("run %+v", run)
	}
}

func TestRecallFailsCleanly(t *testing.T) {
	r := newRig(t)
	p, data := r.file(t, "a.bin", 200_000, 90*24*time.Hour)
	if _, err := r.e.Offload(context.Background(), r.rule, p); err != nil {
		t.Fatal(err)
	}
	m := meta(t, p)
	// Service error: the open is refused, the file stays a placeholder.
	r.s3.fail = true
	if err := r.e.RecallPath(context.Background(), p); err == nil {
		t.Fatal("recall succeeded with a failing bucket")
	}
	if m2 := meta(t, p); m2 == nil || m2.State != stateStub || m2.Key != m.Key {
		t.Fatalf("placeholder lost: %+v", m2)
	}
	ev, _ := r.e.Idx.Events(0, 10)
	if len(ev) == 0 || ev[0].Kind != "recall-failed" {
		t.Errorf("events %+v", ev)
	}
	// A damaged object: refused too, never written as the file.
	r.s3.fail = false
	r.s3.mu.Lock()
	obj := r.s3.objects[m.Key]
	obj[len(obj)-100] ^= 0xff
	r.s3.mu.Unlock()
	if err := r.e.RecallPath(context.Background(), p); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("damaged object: %v", err)
	}
	if meta(t, p) == nil {
		t.Fatal("placeholder lost after a damaged object")
	}
	var st unix.Stat_t
	_ = unix.Stat(p, &st)
	if st.Size != 200_000 {
		t.Errorf("size %d", st.Size)
	}
	// Repaired: the file comes back.
	r.s3.mu.Lock()
	obj[len(obj)-100] ^= 0xff
	r.s3.mu.Unlock()
	if err := r.e.RecallPath(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, data) {
		t.Fatal("content")
	}
}

// changingBucket changes the file while it is uploaded.
type changingBucket struct {
	*S3
	path string
}

func (c changingBucket) Upload(ctx context.Context, key string, rd io.Reader) error {
	f, _ := os.OpenFile(c.path, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("more")
	f.Close()
	return c.S3.Upload(ctx, key, rd)
}

func TestChangedOrInUse(t *testing.T) {
	r := newRig(t)
	p, _ := r.file(t, "a.bin", 50_000, 90*24*time.Hour)
	_ = r.e.SetConfig(r.e.Config(), changingBucket{S3: r.s3.client(), path: p})
	if _, err := r.e.Offload(context.Background(), r.rule, p); !errors.Is(err, ErrChanged) {
		t.Fatalf("changed file: %v", err)
	}
	if meta(t, p) != nil || len(r.s3.keys()) != 0 {
		t.Fatal("changed file moved or object left")
	}
	_ = r.e.SetConfig(r.e.Config(), r.s3.client())
	r.g.busy = true
	if _, err := r.e.Offload(context.Background(), r.rule, p); !errors.Is(err, ErrInUse) {
		t.Fatalf("file in use: %v", err)
	}
	r.g.busy = false
	r.g.broken = true
	if _, err := r.e.Offload(context.Background(), r.rule, p); !errors.Is(err, ErrInUse) {
		t.Fatalf("open during the move: %v", err)
	}
	if meta(t, p) != nil || len(r.s3.keys()) != 0 || r.g.watched[p] {
		t.Fatal("file in use moved, or object or mark left")
	}
	r.g.broken = false
	r.g.watchErr = errors.New("no fanotify")
	if _, err := r.e.Offload(context.Background(), r.rule, p); err == nil {
		t.Fatal("moved without protection")
	}
	if meta(t, p) != nil || len(r.s3.keys()) != 0 {
		t.Fatal("unprotected placeholder made")
	}
}

func TestConflict(t *testing.T) {
	r := newRig(t)
	p, data := r.file(t, "notes.txt", 20_000, 90*24*time.Hour)
	if _, err := r.e.Offload(context.Background(), r.rule, p); err != nil {
		t.Fatal(err)
	}
	// Written while the protection was stopped.
	if err := os.WriteFile(p, []byte("new text"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := r.e.RecallPath(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "new text" {
		t.Fatal("local version lost")
	}
	cp, err := os.ReadFile(filepath.Join(r.dir, "notes (cloud copy).txt"))
	if err != nil || !bytes.Equal(cp, data) {
		t.Fatalf("cloud copy not brought back: %v", err)
	}
	if meta(t, p) != nil {
		t.Error("still a placeholder")
	}
	ev, _ := r.e.Idx.Events(0, 10)
	if len(ev) == 0 || ev[len(ev)-1].Kind != "conflict" {
		t.Errorf("events %+v", ev)
	}
}

func TestRefused(t *testing.T) {
	r := newRig(t)
	p, _ := r.file(t, "a.bin", 20_000, 90*24*time.Hour)
	if _, err := r.e.Offload(context.Background(), r.rule, p); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(p, os.O_RDWR, 0)
	defer f.Close()
	if err := r.e.HandleOpen(context.Background(), f, func() bool { return true }); !errors.Is(err, ErrRefused) {
		t.Fatalf("got %v", err)
	}
	if meta(t, p) == nil {
		t.Fatal("refused open recalled the file")
	}
	// A marked file that is no longer a placeholder loses its mark.
	q, _ := r.file(t, "b.bin", 10, 0)
	r.g.watched[q] = true
	g, _ := os.OpenFile(q, os.O_RDWR, 0)
	defer g.Close()
	if err := r.e.HandleOpen(context.Background(), g, nil); err != nil || r.g.watched[q] {
		t.Errorf("mark kept: %v", err)
	}
}

func TestScan(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	old := 60 * 24 * time.Hour
	cold, coldData := r.file(t, "photos/2019/a.jpg", 5000, old)
	recent, _ := r.file(t, "photos/2026/b.jpg", 5000, 2*24*time.Hour)
	small, _ := r.file(t, "small.txt", 100, old)
	bin, _ := r.file(t, ".recycle/c.jpg", 5000, old)
	lock, _ := r.file(t, "~$doc.docx", 5000, old)
	linked, _ := r.file(t, "linked.bin", 5000, old)
	_ = os.Link(linked, filepath.Join(r.dir, "linked2.bin"))
	run := r.e.Scan(ctx, r.rule, true)
	if run.Err != "" || run.Moved != 1 {
		t.Fatalf("run %+v", run)
	}
	if meta(t, cold) == nil {
		t.Error("cold file not moved")
	}
	for _, p := range []string{recent, small, bin, lock, linked} {
		if meta(t, p) != nil {
			t.Errorf("%s moved", p)
		}
	}
	// Opened recently (basis "opened"): stays.
	r2 := r.rule
	r2.Basis = "opened"
	opened, _ := r.file(t, "opened.bin", 5000, old)
	now := r.clock
	_ = os.Chtimes(opened, now, now.Add(-old))
	if r.e.Eligible(r2, statOf(t, opened)) {
		t.Error("recently opened file eligible")
	}
	// The access times are only trusted from the rule's start.
	r2.Since = now.Add(-time.Hour)
	_ = os.Chtimes(opened, now.Add(-old), now.Add(-old))
	if r.e.Eligible(r2, statOf(t, opened)) {
		t.Error("eligible before the rule had time to see it")
	}
	os.Remove(opened)
	// Second pass: nothing more; the placeholder renamed is followed.
	moved := filepath.Join(r.dir, "photos/a-renamed.jpg")
	if err := os.Rename(cold, moved); err != nil {
		t.Fatal(err)
	}
	r.g.watched = map[string]bool{}
	run = r.e.Scan(ctx, r.rule, true)
	if run.Moved != 0 || run.Err != "" {
		t.Fatalf("second run %+v", run)
	}
	stubs, _ := r.e.Idx.Stubs("r1")
	if len(stubs) != 1 || stubs[0].Path != moved || !r.g.watched[moved] {
		t.Fatalf("renamed placeholder not followed: %+v", stubs)
	}
	// Recall all.
	n, err := r.e.RecallAll(ctx, "r1")
	if err != nil || n != 1 {
		t.Fatalf("recall all: %d %v", n, err)
	}
	got, _ := os.ReadFile(moved)
	if !bytes.Equal(got, coldData) {
		t.Fatal("content after recall all")
	}
	// A deleted placeholder: its cloud copy is deleted after the grace.
	p, _ := r.file(t, "gone.bin", 5000, old)
	if _, err := r.e.Offload(ctx, r.rule, p); err != nil {
		t.Fatal(err)
	}
	os.Remove(p)
	r.e.Scan(ctx, r.rule, false)
	if s, _ := r.e.Idx.Stubs("r1"); len(s) != 0 {
		t.Errorf("deleted placeholder still indexed: %+v", s)
	}
	if r.e.Idx.PendingPurges() != 2 {
		t.Errorf("pending purges %d", r.e.Idx.PendingPurges())
	}
}

func statOf(t *testing.T, p string) *unix.Stat_t {
	var st unix.Stat_t
	if err := unix.Lstat(p, &st); err != nil {
		t.Fatal(err)
	}
	return &st
}

func TestInterruptedStates(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	p, data := r.file(t, "a.bin", 70_000, 90*24*time.Hour)
	if _, err := r.e.Offload(ctx, r.rule, p); err != nil {
		t.Fatal(err)
	}
	// Stopped in the middle of a recall: the content comes back at the
	// next pass, whatever was half-written.
	m := meta(t, p)
	m.State = stateRecalling
	f, _ := os.OpenFile(p, os.O_RDWR, 0)
	_ = setMeta(f, m)
	_, _ = f.WriteAt([]byte("partial"), 0)
	f.Close()
	r.e.Scan(ctx, r.rule, false)
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, data) || meta(t, p) != nil {
		t.Fatal("interrupted recall not finished")
	}
}

func TestProtectAtStart(t *testing.T) {
	r := newRig(t)
	p, _ := r.file(t, "a.bin", 7000, 90*24*time.Hour)
	q, _ := r.file(t, "b.bin", 7000, 90*24*time.Hour)
	for _, x := range []string{p, q} {
		if _, err := r.e.Offload(context.Background(), r.rule, x); err != nil {
			t.Fatal(err)
		}
	}
	r.g.watched = map[string]bool{}
	os.Remove(q)
	if n := r.e.Protect(); n != 1 || !r.g.watched[p] {
		t.Fatalf("protected %d %v", n, r.g.watched)
	}
}

// A placeholder whose filesystem is not mounted where it was (a volume not
// mounted yet, a locked encrypted folder, a dataset not mounted) is not
// taken as deleted: neither a pass nor "bring everything back" forget it,
// so its cloud copy is never deleted for that.
func TestFilesystemNotMountedKeepsPlaceholders(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	p, _ := r.file(t, "vol/a.bin", 5000, 60*24*time.Hour)
	if _, err := r.e.Offload(ctx, r.rule, p); err != nil {
		t.Fatal(err)
	}
	stubs, _ := r.e.Idx.Stubs("r1")
	if len(stubs) != 1 || stubs[0].FSID == "" || !homePresent(stubs[0]) {
		t.Fatalf("filesystem not recorded: %+v", stubs)
	}
	// As if the volume was not mounted: the file is not there and the
	// folder that is there belongs to another filesystem.
	s := stubs[0]
	s.FSID = "another-filesystem"
	_ = r.e.Idx.Put(s)
	hidden := p + ".away"
	if err := os.Rename(p, hidden); err != nil {
		t.Fatal(err)
	}
	_ = unix.Removexattr(hidden, XattrName) // not found by its handle either
	r.e.Scan(ctx, r.rule, false)
	if _, err := r.e.RecallAll(ctx, "r1"); err == nil {
		t.Error("bring everything back did not say a volume is missing")
	}
	if st, _ := r.e.Idx.Stubs("r1"); len(st) != 1 || r.e.Idx.PendingPurges() != 0 {
		t.Fatalf("placeholder forgotten while its filesystem was away: %+v, purges %d", st, r.e.Idx.PendingPurges())
	}
	// Its filesystem back and the file really gone: forgotten, cloud copy
	// deleted after the grace period.
	s.FSID = fsidOf(r.dir)
	_ = r.e.Idx.Put(s)
	r.e.Scan(ctx, r.rule, false)
	if st, _ := r.e.Idx.Stubs("r1"); len(st) != 0 || r.e.Idx.PendingPurges() != 1 {
		t.Fatalf("deleted placeholder kept: %+v, purges %d", st, r.e.Idx.PendingPurges())
	}
}

// A file brought back was just opened: it does not go back to the cloud at
// the next pass, even on a volume without access times (basis "changed").
func TestRecalledFileStays(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	p, data := r.file(t, "back.bin", 5000, 90*24*time.Hour)
	if _, err := r.e.Offload(ctx, r.rule, p); err != nil {
		t.Fatal(err)
	}
	if err := r.e.RecallPath(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, data) {
		t.Fatal("content after the recall")
	}
	st := statOf(t, p)
	if r.e.Eligible(r.rule, st) {
		t.Error("a file just brought back would move to the cloud again")
	}
	if time.Unix(0, nsOf(st.Mtim)).After(r.clock.Add(-89 * 24 * time.Hour)) {
		t.Error("the recall changed the modification date")
	}
}
