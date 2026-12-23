package chat

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testStore(t *testing.T) (*Store, *[]Event) {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Accounts = func() []string { return []string{"alice", "bob", "carl", "admin"} }
	var mu sync.Mutex
	evs := &[]Event{}
	s.Notify = func(e Event) { mu.Lock(); *evs = append(*evs, e); mu.Unlock() }
	return s, evs
}

func TestFamilyAndAccess(t *testing.T) {
	s, evs := testStore(t)
	if l := s.List("bob"); len(l) != 1 || l[0].ID != FamilyID || len(l[0].Members) != 4 {
		t.Fatalf("family: %+v", l)
	}
	if l := s.List("stranger"); len(l) != 0 {
		t.Fatalf("a stranger sees %v", l)
	}
	g, err := s.CreateGroup("alice", "Vacances", []string{"bob"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Post("alice", g.ID, "Bonjour <b>bob</b>"); err != nil {
		t.Fatal(err)
	}
	// carl and the administrator are not members: they see nothing of it.
	for _, who := range []string{"carl", "admin"} {
		if _, err := s.Get(who, g.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s get: %v", who, err)
		}
		if _, err := s.History(who, g.ID, 0, 0); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s history: %v", who, err)
		}
		if _, err := s.Post(who, g.ID, "x"); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s post: %v", who, err)
		}
		if err := s.MarkRead(who, g.ID, 1); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s read: %v", who, err)
		}
		if len(s.List(who)) != 1 {
			t.Errorf("%s lists %v", who, s.List(who))
		}
	}
	// The live event of the message only goes to the members.
	for _, e := range *evs {
		if e.Conv == g.ID {
			for _, to := range e.To {
				if to != "alice" && to != "bob" {
					t.Errorf("event %s sent to %s", e.Type, to)
				}
			}
		}
	}
	// The text is kept as typed (shown as text, never as HTML).
	h, _ := s.History("bob", g.ID, 0, 0)
	if len(h) != 1 || h[0].Text != "Bonjour <b>bob</b>" {
		t.Fatalf("history: %+v", h)
	}
	// Unknown people are refused, not silently dropped.
	if _, err := s.CreateGroup("alice", "X", []string{"bobb"}); err == nil {
		t.Fatal("unknown account accepted")
	}
	if _, err := s.CreateGroup("alice", "X", nil); err == nil {
		t.Fatal("group of one accepted")
	}
}

func TestUnreadReadDelete(t *testing.T) {
	s, _ := testStore(t)
	for i := range 3 {
		if _, err := s.Post("alice", FamilyID, strings.Repeat("a", i+1)); err != nil {
			t.Fatal(err)
		}
	}
	if v, _ := s.Get("bob", FamilyID); v.Unread != 3 {
		t.Fatalf("unread %d", v.Unread)
	}
	if v, _ := s.Get("alice", FamilyID); v.Unread != 0 {
		t.Fatalf("own messages unread: %d", v.Unread)
	}
	if err := s.MarkRead("bob", FamilyID, 2); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Get("bob", FamilyID); v.Unread != 1 {
		t.Fatalf("unread after read: %d", v.Unread)
	}
	if v, _ := s.Get("alice", FamilyID); v.ReadBy["bob"] != 2 {
		t.Fatalf("readBy: %v", v.ReadBy)
	}
	if err := s.DeleteMessage("bob", FamilyID, 3); !errors.Is(err, ErrNotYours) {
		t.Fatalf("bob deletes alice's message: %v", err)
	}
	if err := s.DeleteMessage("alice", FamilyID, 3); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Get("bob", FamilyID); v.Unread != 0 {
		t.Fatalf("deleted message still unread: %d", v.Unread)
	}
	// Reopened from disk: the deletion stays.
	s2, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	s2.Accounts = s.Accounts
	h, _ := s2.History("bob", FamilyID, 0, 0)
	if len(h) != 3 || !h[2].Deleted || h[2].Text != "" || h[1].Text != "aa" {
		t.Fatalf("reloaded: %+v", h)
	}
	// Paging: before 3, one message: the second.
	h, _ = s2.History("bob", FamilyID, 3, 1)
	if len(h) != 1 || h[0].Seq != 2 {
		t.Fatalf("page: %+v", h)
	}
	h, _ = s2.Since("bob", FamilyID, 1)
	if len(h) != 2 || h[0].Seq != 2 {
		t.Fatalf("since: %+v", h)
	}
}

func TestCleanText(t *testing.T) {
	got, err := CleanText("  a\r\nb\u202e\x00c\n\n\n\n\nd  ")
	if err != nil || got != "a\nbc\n\n\nd" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := CleanText(strings.Repeat("é", MaxText+1)); err == nil {
		t.Fatal("too long accepted")
	}
	s, _ := testStore(t)
	if _, err := s.Post("alice", FamilyID, "   \n "); err == nil {
		t.Fatal("empty accepted")
	}
	if n := CleanFileName("../../etc/pass\u202ewd.txt"); n != "passwd.txt" {
		t.Fatalf("file name %q", n)
	}
}

func TestFilesAndQuota(t *testing.T) {
	s, _ := testStore(t)
	g, _ := s.CreateGroup("alice", "Photos", []string{"bob"})
	m, err := s.PostFile("alice", g.ID, "photo.png", "image/png", strings.NewReader("12345"), 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Usage("alice") != 5 {
		t.Fatalf("usage %d", s.Usage("alice"))
	}
	f, meta, err := s.OpenFile("bob", g.ID, m.File.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "12345" || meta.Name != "photo.png" {
		t.Fatalf("file %q %+v", b, meta)
	}
	if _, _, err := s.OpenFile("carl", g.ID, m.File.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("carl opens: %v", err)
	}
	if _, err := s.PostFile("alice", g.ID, "big", "", strings.NewReader("12345678901"), 10, nil); err == nil {
		t.Fatal("too large accepted")
	}
	if _, err := s.PostFile("alice", g.ID, "q", "", strings.NewReader("1"), 10, func(int64) error { return ErrQuota }); !errors.Is(err, ErrQuota) {
		t.Fatalf("quota: %v", err)
	}
	if _, err := s.PostFile("carl", g.ID, "x", "", strings.NewReader("1"), 10, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("carl posts a file: %v", err)
	}
	// Nothing left behind by the refused files.
	ents, _ := os.ReadDir(filepath.Join(s.dir, "files", g.ID))
	if len(ents) != 1 {
		t.Fatalf("files on disk: %d", len(ents))
	}
	if err := s.DeleteMessage("alice", g.ID, m.Seq); err != nil {
		t.Fatal(err)
	}
	if s.Usage("alice") != 0 {
		t.Fatalf("usage after delete %d", s.Usage("alice"))
	}
	if _, _, err := s.OpenFile("bob", g.ID, m.File.ID); err == nil {
		t.Fatal("deleted file still served")
	}
}

func TestGroupsMembersDirect(t *testing.T) {
	s, evs := testStore(t)
	g, _ := s.CreateGroup("alice", "Cousins", []string{"bob", "carl"})
	title := "Renamed"
	if _, err := s.Update("bob", g.ID, &title, nil); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob renames: %v", err)
	}
	ms := []string{"bob"}
	*evs = nil
	if _, err := s.Update("alice", g.ID, &title, &ms); err != nil {
		t.Fatal(err)
	}
	removed := false
	for _, e := range *evs {
		if e.Type == "removed" && len(e.To) == 1 && e.To[0] == "carl" {
			removed = true
		}
	}
	if !removed || s.IsMember("carl", g.ID) {
		t.Fatal("carl not removed")
	}
	if _, err := s.Update("alice", FamilyID, &title, nil); !errors.Is(err, ErrFamily) {
		t.Fatalf("family renamed: %v", err)
	}
	// The creator leaves: bob takes it over, then leaving deletes it.
	if err := s.Leave("alice", g.ID); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Get("bob", g.ID); err != nil || v.Owner != "bob" {
		t.Fatalf("after leave: %+v %v", v, err)
	}
	if err := s.Leave("bob", g.ID); err != nil {
		t.Fatal(err)
	}
	if s.IsMember("bob", g.ID) {
		t.Fatal("empty group kept")
	}
	// One to one: the same conversation both ways.
	d1, err := s.Direct("alice", "bob")
	if err != nil {
		t.Fatal(err)
	}
	d2, _ := s.Direct("bob", "alice")
	if d1.ID != d2.ID {
		t.Fatal("two direct conversations")
	}
	if _, err := s.Direct("alice", "alice"); err == nil {
		t.Fatal("direct with oneself")
	}
	if _, err := s.Direct("alice", "nobody"); err == nil {
		t.Fatal("direct with an unknown account")
	}
	// A deleted account: its direct conversations go.
	s.ForgetUser("bob")
	if s.IsMember("alice", d1.ID) {
		t.Fatal("direct conversation of a deleted account kept")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := &Limiter{Max: 2, Window: time.Minute, now: func() time.Time { return now }}
	if !l.Allow("a") || !l.Allow("a") || l.Allow("a") {
		t.Fatal("limit not applied")
	}
	if !l.Allow("b") {
		t.Fatal("other key limited")
	}
	now = now.Add(time.Minute)
	if !l.Allow("a") {
		t.Fatal("window not sliding")
	}
}

func TestBackupImport(t *testing.T) {
	s, _ := testStore(t)
	g, _ := s.CreateGroup("alice", "Cousins", []string{"bob"})
	_, _ = s.Post("alice", g.ID, "hello")
	_, _ = s.Post("bob", FamilyID, "salut")
	ex := s.Export()
	if len(ex) != 2 {
		t.Fatalf("export: %d", len(ex))
	}
	t2, _ := testStore(t)
	for _, b := range ex {
		if t2.Has(b.ID) {
			t.Fatalf("%s already there", b.ID)
		}
		if err := t2.Import(b); err != nil {
			t.Fatal(err)
		}
	}
	h, err := t2.History("bob", g.ID, 0, 0)
	if err != nil || len(h) != 1 || h[0].Text != "hello" {
		t.Fatalf("imported: %+v %v", h, err)
	}
	if v, _ := t2.Get("bob", g.ID); v.Unread != 0 {
		t.Fatal("imported messages unread")
	}
	// Never overwritten.
	_, _ = t2.Post("alice", g.ID, "new")
	_ = t2.Import(ex[0])
	if h, _ := t2.History("bob", g.ID, 0, 0); len(h) != 2 {
		t.Fatalf("overwritten: %+v", h)
	}
	bad := Backup{Conversation: Conversation{ID: "../x", Kind: Group}}
	if err := t2.Import(bad); err == nil {
		t.Fatal("bad id accepted")
	}
}
