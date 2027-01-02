package notes

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

func open(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	return s, &now
}

var (
	alice = Who{User: "alice", Groups: []string{"famille"}}
	bob   = Who{User: "bob", Groups: []string{"famille"}}
	carl  = Who{User: "carl"}
)

func TestCreateListAndAccess(t *testing.T) {
	s, _ := open(t)
	n, err := s.Create(alice, Input{Title: ptr("Courses\n"), Body: ptr("- [ ] lait"), Tags: &[]string{"#maison", "Maison", " école "}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n.Title != "Courses" || len(n.Tags) != 2 || n.Tags[0] != "maison" || n.Tags[1] != "école" {
		t.Fatalf("cleaned note: %+v", n)
	}
	if got := s.List(alice); len(got) != 1 {
		t.Fatalf("alice list: %d", len(got))
	}
	if got := s.List(bob); len(got) != 0 {
		t.Fatalf("private note listed for bob: %v", got)
	}
	if _, err := s.Get(bob, n.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob get private: %v", err)
	}
	if _, err := s.Update(bob, n.ID, 0, Input{Body: ptr("x")}, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob update private: %v", err)
	}
	if err := s.Delete(bob, n.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob delete private: %v", err)
	}

	// Reopened from disk.
	s2, err := Open(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s2.Get(alice, n.ID); err != nil || got.Body != "- [ ] lait" {
		t.Fatalf("reopened: %v %+v", err, got)
	}
	fi, err := os.Stat(s.Dir())
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("data folder mode: %v %v", err, fi.Mode())
	}
}

func TestSharing(t *testing.T) {
	s, now := open(t)
	n, _ := s.Create(alice, Input{Title: ptr("Menu")}, nil)

	// Read only with a group.
	if _, err := s.SetShare(alice, n.ID, Share{Groups: []string{"famille"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(bob, n.ID); err != nil {
		t.Fatalf("bob in the group: %v", err)
	}
	if _, err := s.Get(carl, n.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("carl not in the group: %v", err)
	}
	if _, err := s.Update(bob, n.ID, 0, Input{Body: ptr("x")}, nil); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("bob edits a read-only note: %v", err)
	}
	if _, err := s.SetShare(bob, n.ID, Share{Users: []string{"carl"}}); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob reshares: %v", err)
	}
	if err := s.Delete(bob, n.ID); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob deletes: %v", err)
	}

	// With editing, to one person: the owner is never in the list.
	if _, err := s.SetShare(alice, n.ID, Share{Users: []string{"carl", "alice", "carl"}, Edit: true}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(alice, n.ID)
	if len(got.Share.Users) != 1 || got.Share.Users[0] != "carl" {
		t.Fatalf("share list: %v", got.Share.Users)
	}
	if _, err := s.Get(bob, n.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob after the group was removed: %v", err)
	}
	up, err := s.Update(carl, n.ID, 0, Input{Body: ptr("pâtes"), Folder: ptr("Carl's"), Tags: &[]string{"x"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if up.UpdatedBy != "carl" || up.Body != "pâtes" || up.Folder != "" || len(up.Tags) != 0 {
		t.Fatalf("carl's edit (only the owner files the note): %+v", up)
	}

	// Pins are per account.
	if _, err := s.Pin(carl, n.ID, true); err != nil {
		t.Fatal(err)
	}
	// A minute later: with the same time the two notes would only be ordered
	// by their random ids.
	*now = now.Add(time.Minute)
	other, _ := s.Create(alice, Input{Title: ptr("Autre")}, nil)
	if l := s.List(alice); l[0].ID != other.ID {
		t.Fatalf("alice did not pin: newest first, got %s", l[0].Title)
	}
	_, _ = s.Pin(alice, n.ID, true)
	if l := s.List(alice); l[0].ID != n.ID {
		t.Fatalf("pinned first: got %s", l[0].Title)
	}

	// An account deleted: out of the shares, its notes gone.
	s.ForgetUser("carl")
	got, _ = s.Get(alice, n.ID)
	if got.Shared() || got.Share.Edit {
		t.Fatalf("carl still in the share: %+v", got.Share)
	}
	s.ForgetUser("alice")
	if s.Count() != 0 {
		t.Fatalf("alice's notes remain: %d", s.Count())
	}
}

func TestVersionsAndConflicts(t *testing.T) {
	s, now := open(t)
	s.Keep = func() int { return 3 }
	n, _ := s.Create(alice, Input{Title: ptr("T"), Body: ptr("v1")}, nil)

	// Saves while typing make one version.
	n, _ = s.Update(alice, n.ID, n.Rev, Input{Body: ptr("v2")}, nil)
	*now = now.Add(time.Minute)
	n, _ = s.Update(alice, n.ID, n.Rev, Input{Body: ptr("v3")}, nil)
	vs, _ := s.Versions(alice, n.ID)
	if len(vs) != 1 || vs[0].Body != "v1" {
		t.Fatalf("versions while typing: %+v", vs)
	}
	// A stale editor is refused, the note is not overwritten.
	if _, err := s.Update(alice, n.ID, n.Rev-1, Input{Body: ptr("old")}, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save: %v", err)
	}
	// After a pause, and by someone else: new versions; only 3 kept.
	for i := 4; i <= 8; i++ {
		*now = now.Add(versionGap)
		n, _ = s.Update(alice, n.ID, 0, Input{Body: ptr("v" + string(rune('0'+i)))}, nil)
	}
	vs, _ = s.Versions(alice, n.ID)
	if len(vs) != 3 || vs[0].Body != "v7" || vs[2].Body != "v5" {
		t.Fatalf("kept versions: %+v", vs)
	}
	if _, err := s.Versions(bob, n.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob reads the versions: %v", err)
	}
	// Restore: the replaced text becomes a version.
	n, err := s.Restore(alice, n.ID, vs[2].Rev)
	if err != nil || n.Body != "v5" {
		t.Fatalf("restore: %v %q", err, n.Body)
	}
	vs, _ = s.Versions(alice, n.ID)
	if vs[0].Body != "v8" {
		t.Fatalf("after restore, newest version: %q", vs[0].Body)
	}
	// Restoring for a read-only reader is refused.
	_, _ = s.SetShare(alice, n.ID, Share{Users: []string{"bob"}})
	if _, err := s.Restore(bob, n.ID, vs[0].Rev); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("bob restores: %v", err)
	}
}

func TestLimits(t *testing.T) {
	s, _ := open(t)
	if _, err := s.Create(alice, Input{Title: ptr(strings.Repeat("a", MaxTitle+1))}, nil); err == nil {
		t.Fatal("long title accepted")
	}
	if _, err := s.Create(alice, Input{Body: ptr(strings.Repeat("a", MaxBody+1))}, nil); err == nil {
		t.Fatal("long body accepted")
	}
	tags := make([]string, MaxTags+1)
	for i := range tags {
		tags[i] = "t" + string(rune('a'+i))
	}
	if _, err := s.Create(alice, Input{Tags: &tags}, nil); err == nil {
		t.Fatal("too many tags accepted")
	}
	full := func(int64) error { return ErrQuota }
	if _, err := s.Create(alice, Input{Body: ptr("x")}, full); !errors.Is(err, ErrQuota) {
		t.Fatalf("quota: %v", err)
	}
}

func TestAttachments(t *testing.T) {
	s, _ := open(t)
	n, _ := s.Create(alice, Input{Title: ptr("Photos")}, nil)
	a, err := s.AddFile(alice, n.ID, "../../etc/passwd", "image/png", strings.NewReader("PNGDATA"), 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "passwd" || a.Size != 7 {
		t.Fatalf("attachment: %+v", a)
	}
	if _, err := s.AddFile(alice, n.ID, "big", "", strings.NewReader(strings.Repeat("x", 101)), 100, nil); err == nil {
		t.Fatal("too large accepted")
	}
	if _, err := s.AddFile(bob, n.ID, "x", "", strings.NewReader("x"), 100, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob attaches to a private note: %v", err)
	}
	if _, _, err := s.OpenFile(bob, n.ID, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob reads the attachment: %v", err)
	}
	f, _, err := s.OpenFile(alice, n.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "PNGDATA" {
		t.Fatalf("content: %q", b)
	}
	if u := s.Usage("alice"); u < 7 {
		t.Fatalf("usage: %d", u)
	}
	// Only the large file left nothing behind.
	ents, _ := os.ReadDir(filepath.Join(s.Dir(), n.ID, "files"))
	if len(ents) != 1 {
		t.Fatalf("files on disk: %d", len(ents))
	}
	_, _ = s.SetShare(alice, n.ID, Share{Users: []string{"bob"}})
	if err := s.RemoveFile(bob, n.ID, a.ID); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only reader removes: %v", err)
	}
	if err := s.RemoveFile(alice, n.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenFile(alice, n.ID, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed file opens: %v", err)
	}
}

func TestSearch(t *testing.T) {
	s, _ := open(t)
	_, _ = s.Create(alice, Input{Title: ptr("Recette du gâteau"), Body: ptr("Farine, ŒUFS"), Folder: ptr("Cuisine"), Tags: &[]string{"dessert"}}, nil)
	_, _ = s.Create(alice, Input{Title: ptr("Garage"), Body: ptr("pneus")}, nil)
	_, _ = s.Create(bob, Input{Title: ptr("Gateau de bob")}, nil)
	for q, want := range map[string]int{"gateau": 1, "GÂTEAU farine": 1, "#dessert": 1, "cuisine": 1, "pneus": 1, "": 2, "absent": 0} {
		if got := len(s.Search(alice, q)); got != want {
			t.Errorf("search %q: %d, want %d", q, got, want)
		}
	}
	if f := s.Folders(alice); len(f) != 1 || f[0] != "Cuisine" {
		t.Fatalf("folders: %v", f)
	}
	if tg := s.Tags(bob); len(tg) != 0 {
		t.Fatalf("bob sees alice's tags: %v", tg)
	}
}

func TestBackupImport(t *testing.T) {
	s, _ := open(t)
	n, _ := s.Create(alice, Input{Title: ptr("Codes"), Body: ptr("wifi")}, nil)
	_, _ = s.SetShare(alice, n.ID, Share{Users: []string{"bob"}, Edit: true})
	_, _ = s.AddFile(alice, n.ID, "a.png", "image/png", strings.NewReader("x"), 10, nil)
	all := s.All()
	if len(all) != 1 || len(all[0].Files) != 0 {
		t.Fatalf("all: %+v", all)
	}
	d, _ := open(t)
	if err := d.Import(all[0]); err != nil {
		t.Fatal(err)
	}
	got, err := d.Get(bob, n.ID)
	if err != nil || got.Body != "wifi" || !got.CanEdit(bob) {
		t.Fatalf("imported: %v %+v", err, got)
	}
	// An existing note is never overwritten.
	all[0].Body = "changed"
	_ = d.Import(all[0])
	if got, _ := d.Get(alice, n.ID); got.Body != "wifi" {
		t.Fatalf("overwritten: %q", got.Body)
	}
	if err := d.Import(Note{ID: "../x", Owner: "alice"}); err == nil {
		t.Fatal("bad id imported")
	}
}

// The quota measures the space used, which takes the lock: a note that grows
// must not wait for itself (it froze the whole app until a restart).
func TestQuotaMeasuresUsage(t *testing.T) {
	s, _ := open(t)
	n, err := s.Create(alice, Input{Title: ptr("Shopping")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	limit := int64(1 << 20)
	quota := func(add int64) error {
		if s.Usage("alice")+add > limit {
			return ErrQuota
		}
		return nil
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.Update(alice, n.ID, n.Rev, Input{Body: ptr("bread, milk")}, quota)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("writing in a note blocks the notes")
	}
	limit = 1
	if _, err := s.Update(alice, n.ID, 0, Input{Body: ptr("bread, milk, eggs")}, quota); !errors.Is(err, ErrQuota) {
		t.Fatalf("full: %v", err)
	}
	if got, _ := s.Get(alice, n.ID); got.Body != "bread, milk" {
		t.Fatalf("body %q", got.Body)
	}
}
