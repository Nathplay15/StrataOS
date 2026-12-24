package backup

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"strataos-sync/internal/engine"
)

// memNAS is a folder of the NAS in memory, with the Sync API's rules: a
// move needs its destination folder and refuses an existing destination,
// a delete takes files and empty folders only (to the recycle bin).
type memNAS struct {
	mu       sync.Mutex
	root     string // the folder followed (dest)
	files    map[string]memFile
	dirs     map[string]bool
	n        int
	recycled []string
	uploads  int
	onUpload func(rel string) // after the content is read
}

type memFile struct {
	data    []byte
	mtime   int64
	version string
}

func newMem(root string) *memNAS {
	return &memNAS{root: root, files: map[string]memFile{}, dirs: map[string]bool{"": true}}
}

func (m *memNAS) check(folder string) error {
	if folder != m.root {
		return fmt.Errorf("%w: %s", engine.ErrNotFound, folder)
	}
	return nil
}

func (m *memNAS) mkdirAll(p string) {
	for d := p; d != "." && d != ""; d = path.Dir(d) {
		m.dirs[d] = true
	}
}

func (m *memNAS) Changes(ctx context.Context, folder, cursor string, wait time.Duration) (engine.Changes, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.check(folder); err != nil {
		return engine.Changes{}, err
	}
	c := engine.Changes{Cursor: "c", Reset: true}
	for p, f := range m.files {
		c.Entries = append(c.Entries, engine.RemoteEntry{Path: p, Size: int64(len(f.data)), MTime: f.mtime, Version: f.version})
	}
	for d := range m.dirs {
		if d != "" {
			c.Entries = append(c.Entries, engine.RemoteEntry{Path: d, Dir: true})
		}
	}
	return c, nil
}

func (m *memNAS) Hashes(context.Context, string, []string) (map[string]string, error) {
	return nil, nil
}
func (m *memNAS) Download(ctx context.Context, folder, rel, version string, off int64, w io.Writer) (string, int64, error) {
	m.mu.Lock()
	f, ok := m.files[rel]
	m.mu.Unlock()
	if !ok {
		return "", 0, engine.ErrNotFound
	}
	n, err := w.Write(f.data[off:])
	return f.version, int64(n), err
}

func (m *memNAS) Upload(ctx context.Context, folder string, u engine.UploadReq) (engine.RemoteEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.check(folder); err != nil {
		return engine.RemoteEntry{}, err
	}
	cur, exists := m.files[u.Rel]
	if u.IfMatch == "" && exists || u.IfMatch != "" && u.IfMatch != "*" && (!exists || cur.version != u.IfMatch) {
		return engine.RemoteEntry{}, &engine.Conflict{Msg: "changed"}
	}
	b := make([]byte, u.Size)
	if _, err := u.Body.ReadAt(b, 0); err != nil && err != io.EOF {
		return engine.RemoteEntry{}, err
	}
	if m.onUpload != nil {
		m.onUpload(u.Rel)
	}
	m.n++
	m.uploads++
	f := memFile{data: b, mtime: u.MTime, version: fmt.Sprintf("v%d", m.n)}
	m.files[u.Rel] = f
	m.mkdirAll(path.Dir(u.Rel))
	return engine.RemoteEntry{Path: u.Rel, Size: u.Size, MTime: u.MTime, Version: f.version}, nil
}

func (m *memNAS) Commit(context.Context, string, string, string, string) (engine.RemoteEntry, error) {
	return engine.RemoteEntry{}, fmt.Errorf("not used")
}

func (m *memNAS) Mkdir(ctx context.Context, folder, rel string) (engine.RemoteEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.check(folder); err != nil {
		return engine.RemoteEntry{}, err
	}
	m.mkdirAll(rel)
	return engine.RemoteEntry{Path: rel, Dir: true}, nil
}

func (m *memNAS) Move(ctx context.Context, folder, from, to, ifMatch string) (engine.RemoteEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.files[from]
	if !ok {
		return engine.RemoteEntry{}, &engine.Conflict{Msg: "the item is gone"}
	}
	if ifMatch != "*" && ifMatch != f.version {
		return engine.RemoteEntry{}, &engine.Conflict{Msg: "changed", Current: &engine.RemoteEntry{Path: from}}
	}
	if _, exists := m.files[to]; exists {
		return engine.RemoteEntry{}, &engine.Conflict{Msg: "the destination exists", Current: &engine.RemoteEntry{Path: to}}
	}
	if !m.dirs[path.Dir(to)] && path.Dir(to) != "." {
		return engine.RemoteEntry{}, fmt.Errorf("%w: destination folder", engine.ErrNotFound)
	}
	delete(m.files, from)
	m.files[to] = f
	return engine.RemoteEntry{Path: to, Version: f.version}, nil
}

func (m *memNAS) Delete(ctx context.Context, folder, rel, ifMatch string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.files[rel]; ok {
		delete(m.files, rel)
		m.recycled = append(m.recycled, rel)
		return nil
	}
	if !m.dirs[rel] {
		return engine.ErrNotFound
	}
	for p := range m.files {
		if strings.HasPrefix(p, rel+"/") {
			return &engine.Conflict{Msg: "not empty"}
		}
	}
	for d := range m.dirs {
		if strings.HasPrefix(d, rel+"/") {
			return &engine.Conflict{Msg: "not empty"}
		}
	}
	delete(m.dirs, rel)
	return nil
}

func (m *memNAS) content(p string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.files[p]
	if !ok {
		return "<none>"
	}
	return string(f.data)
}

func (m *memNAS) history(prefix string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for p := range m.files {
		if strings.HasPrefix(p, HistoryDir+"/"+prefix) {
			out = append(out, p)
		}
	}
	return out
}

func write(t *testing.T, p, s string, mt time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mt, mt); err != nil {
		t.Fatal(err)
	}
}

const dest = "/srv/strata/main/alice/Backups/PC"

// One way: new and changed files go to the NAS, the copy replaced and
// the files deleted here go into the history, nothing comes back, nothing
// on the NAS is deleted until its time.
func TestOneWayWithHistory(t *testing.T) {
	docs := filepath.Join(t.TempDir(), "Documents")
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	now := t0.Add(time.Hour)
	write(t, filepath.Join(docs, "a.txt"), "a1", t0)
	write(t, filepath.Join(docs, "sub", "b.txt"), "b1", t0)
	write(t, filepath.Join(docs, ".DS_Store"), "junk", t0)
	nas := newMem(dest)
	r := &Runner{Remote: nas, DB: filepath.Join(t.TempDir(), "backup.db"), Now: func() time.Time { return now }}
	cfg := Config{Enabled: true, Dest: dest, Folders: []Folder{{ID: "f1", Local: docs, Name: "Documents"}}}
	ctx := context.Background()

	if err := r.Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if nas.content("Documents/a.txt") != "a1" || nas.content("Documents/sub/b.txt") != "b1" || nas.content("Documents/.DS_Store") != "<none>" {
		t.Fatalf("first run: %v", nas.files)
	}
	st := r.Status()
	if st.Files != 2 || st.LastOK != now || st.Error != "" || st.Pending != 2 {
		t.Fatalf("status: %+v", st)
	}
	// The last backup survives a restart of the agent.
	if again := (&Runner{DB: r.DB}).Status(); !again.LastOK.Equal(now) || again.Files != 2 {
		t.Fatalf("after a restart: %+v", again)
	}
	// Nothing changed: nothing sent again.
	up := nas.uploads
	now = now.Add(time.Hour)
	if err := r.Run(ctx, cfg); err != nil || nas.uploads != up {
		t.Fatalf("unchanged run sent %d files (%v)", nas.uploads-up, err)
	}

	// A change on the NAS never comes back here.
	nas.mu.Lock()
	nas.files["Documents/nas-only.txt"] = memFile{data: []byte("x"), mtime: t0.UnixMilli(), version: "n1"}
	nas.mu.Unlock()

	// a.txt changes, b.txt is deleted here.
	t1 := t0.Add(90 * time.Minute)
	write(t, filepath.Join(docs, "a.txt"), "a2", t1)
	os.Remove(filepath.Join(docs, "sub", "b.txt"))
	now = t0.Add(3 * time.Hour)
	if err := r.Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if nas.content("Documents/a.txt") != "a2" {
		t.Fatal("change not sent")
	}
	if _, err := os.Stat(filepath.Join(docs, "nas-only.txt")); err == nil {
		t.Fatal("a NAS file came to the computer")
	}
	if nas.content("Documents/nas-only.txt") != "x" {
		t.Fatal("the backup touched a file it did not send")
	}
	ha := nas.history("Documents/a.txt/")
	hb := nas.history("Documents/sub/b.txt/")
	if len(ha) != 1 || nas.content(ha[0]) != "a1" || !strings.HasSuffix(ha[0], " a.txt") {
		t.Fatalf("earlier copy of a.txt: %v", ha)
	}
	if len(hb) != 1 || nas.content(hb[0]) != "b1" || !strings.Contains(hb[0], " deleted b.txt") {
		t.Fatalf("deleted b.txt: %v", hb)
	}
	if nas.content("Documents/sub/b.txt") != "<none>" || len(nas.recycled) != 0 {
		t.Fatal("deleted file still current, or something deleted")
	}
	if r.Status().Versioned != 2 {
		t.Fatalf("versioned: %+v", r.Status())
	}

	// As it was before the change: a1 and b1. Now: a2, b deleted.
	l, err := List(ctx, nas, dest)
	if err != nil {
		t.Fatal(err)
	}
	before := TreeAt(l, "Documents", t0.Add(2*time.Hour))
	if got := describe(nas, before); got != "a.txt=a1(earlier) nas-only.txt=x sub/b.txt=b1(deleted)" {
		t.Fatalf("at 11:00: %s", got)
	}
	if got := describe(nas, TreeAt(l, "Documents", time.Time{})); got != "a.txt=a2 nas-only.txt=x sub/b.txt=b1(deleted)" {
		t.Fatalf("now: %s", got)
	}
	// Before the first backup of a.txt's content: nothing.
	if got := describe(nas, TreeAt(l, "Documents", t0.Add(-time.Minute))); got != "nas-only.txt=x" && got != "" {
		t.Fatalf("before everything: %s", got)
	}
	if vs := Versions(l, "Documents", "a.txt"); len(vs) != 2 || !vs[0].Until.IsZero() || nas.content(vs[1].NAS) != "a1" {
		t.Fatalf("versions of a.txt: %+v", vs)
	}
	if m := Moments(l, 10); len(m) != 1 || !m[0].Equal(now.Truncate(time.Second)) {
		t.Fatalf("moments: %v", m)
	}
	files, dirs := Under(before, "")
	if len(files) != 2 || dirs["sub"] != 1 {
		t.Fatalf("under: %v %v", files, dirs)
	}
	if w := Within(before, "sub"); len(w) != 1 || w[0].Rel != "sub/b.txt" {
		t.Fatalf("within: %v", w)
	}

	// The history past KeepDays goes to the recycle bin, empty folders too.
	now = now.Add(31 * 24 * time.Hour)
	if err := r.Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if len(nas.history("")) != 0 || len(nas.recycled) != 2 {
		t.Fatalf("expired history: %v, recycled %v", nas.history(""), nas.recycled)
	}
	nas.mu.Lock()
	for d := range nas.dirs {
		if strings.HasPrefix(d, HistoryDir+"/") {
			t.Errorf("empty history folder kept: %s", d)
		}
	}
	nas.mu.Unlock()
}

func describe(nas *memNAS, items []Item) string {
	var parts []string
	for _, it := range items {
		s := it.Rel + "=" + nas.content(it.NAS)
		if it.Earlier {
			s += "(earlier)"
		}
		if it.Deleted {
			s += "(deleted)"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

// A missing local folder (unplugged drive) deletes nothing on the NAS; a
// file being written is left for the next run; a file already on the NAS
// (a reinstall) is not sent again; two copies in the same second both kept.
func TestSafetyCases(t *testing.T) {
	base := t.TempDir()
	pics := filepath.Join(base, "Pictures")
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	now := t0.Add(time.Hour)
	write(t, filepath.Join(pics, "p.jpg"), "p1", t0)
	nas := newMem(dest)
	r := &Runner{Remote: nas, DB: filepath.Join(base, "b.db"), Now: func() time.Time { return now }, Settle: 10 * time.Second}
	cfg := Config{Dest: dest, Folders: []Folder{{ID: "p", Local: pics, Name: "Pictures"}}}
	ctx := context.Background()
	if err := r.Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	// Unplugged: the folder is gone, the NAS keeps everything.
	if err := os.Rename(pics, pics+".away"); err != nil {
		t.Fatal(err)
	}
	if err := r.Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if nas.content("Pictures/p.jpg") != "p1" || len(nas.history("")) != 0 {
		t.Fatal("a missing folder changed the NAS")
	}
	if st := r.Status(); len(st.Failed) != 1 {
		t.Fatalf("missing folder not reported: %+v", st)
	}
	os.Rename(pics+".away", pics)
	// Being written (changed 2 s ago): next run.
	write(t, filepath.Join(pics, "new.jpg"), "n", now.Add(-2*time.Second))
	if err := r.Run(ctx, cfg); err != nil || nas.content("Pictures/new.jpg") != "<none>" {
		t.Fatalf("file being written sent (%v)", err)
	}
	now = now.Add(time.Minute)
	if err := r.Run(ctx, cfg); err != nil || nas.content("Pictures/new.jpg") != "n" {
		t.Fatalf("settled file not sent (%v)", err)
	}
	// A new state file (reinstall): files equal on the NAS are not sent.
	r2 := &Runner{Remote: nas, DB: filepath.Join(base, "b2.db"), Now: func() time.Time { return now }}
	up := nas.uploads
	if err := r2.Run(ctx, cfg); err != nil || nas.uploads != up {
		t.Fatalf("reinstall sent %d files (%v)", nas.uploads-up, err)
	}
	// Two changes within the same second: both earlier copies kept.
	write(t, filepath.Join(pics, "p.jpg"), "p2", t0.Add(time.Minute))
	if err := r.Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(pics, "p.jpg"), "p3", t0.Add(2*time.Minute))
	if err := r.Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	h := nas.history("Pictures/p.jpg/")
	got := map[string]bool{}
	for _, p := range h {
		got[nas.content(p)] = true
	}
	if len(h) != 2 || !got["p1"] || !got["p2"] || nas.content("Pictures/p.jpg") != "p3" {
		t.Fatalf("copies in the same second: %v", h)
	}
	// Removing a folder from the backup forgets its state.
	if err := Forget(filepath.Join(base, "b.db"), "p"); err != nil {
		t.Fatal(err)
	}
}

func TestNamesAndConfig(t *testing.T) {
	if n := NameFor("/home/a/Documents", nil); n != "Documents" {
		t.Fatal(n)
	}
	if n := NameFor("/mnt/x/Documents", []string{"Documents", "documents (2)"}); n != "Documents (3)" {
		t.Fatal(n)
	}
	if n := NameFor("/x/"+HistoryDir, nil); n != HistoryDir+" (2)" {
		t.Fatal(n)
	}
	if n := NameFor("/", nil); n != "Folder" {
		t.Fatal(n)
	}
	tm := time.Date(2026, 12, 9, 10, 15, 0, 0, time.UTC)
	for _, del := range []bool{false, true} {
		got, d, ok := parseHistoryName(historyName(tm, "r d.docx", del))
		if !ok || !got.Equal(tm) || d != del {
			t.Fatalf("history name %v: %v %v %v", del, got, d, ok)
		}
	}
	for _, n := range []string{"photo.jpg", "2026 x", "20261209T101500 x"} {
		if _, _, ok := parseHistoryName(n); ok {
			t.Errorf("%q read as a history name", n)
		}
	}
	if (Config{}).Keep() != 30*24*time.Hour || (Config{KeepDays: 7}).Keep() != 7*24*time.Hour {
		t.Fatal("keep")
	}
	if (Config{}).Every() != time.Hour || (Config{EveryMin: 1}).Every() != 5*time.Minute {
		t.Fatal("every")
	}
}
