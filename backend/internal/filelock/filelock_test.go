package filelock

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newManager(t *testing.T) (*Manager, *clock, string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "locks.json")
	m, err := Open(f)
	if err != nil {
		t.Fatal(err)
	}
	// Today, not a fixed date: Open drops the locks already expired by the
	// real clock (it runs before the test sets its own).
	c := &clock{time.Now().UTC().Truncate(time.Minute)}
	m.Now = c.now
	return m, c, f
}

func TestAcquireRelease(t *testing.T) {
	m, c, _ := newManager(t)
	l, err := m.Acquire(Request{Path: "/srv/strata/v/Docs/a.odt", Owner: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if !l.Expires.Equal(c.t.Add(DefaultDuration)) || l.Source != SourceWeb {
		t.Fatalf("lock %+v", l)
	}
	if _, ok := m.BlockedFor("/srv/strata/v/Docs/a.odt", "alice"); ok {
		t.Fatal("the owner is not blocked")
	}
	if b, ok := m.BlockedFor("/srv/strata/v/Docs/a.odt", "bob"); !ok || b.Owner != "alice" {
		t.Fatal("bob must be blocked")
	}
	if _, ok := m.BlockedFor("/srv/strata/v/Docs/b.odt", "bob"); ok {
		t.Fatal("another file is free")
	}
	var le *LockedError
	if _, err := m.Acquire(Request{Path: "/srv/strata/v/Docs/a.odt", Owner: "bob"}); !errors.As(err, &le) || le.Lock.Owner != "alice" {
		t.Fatalf("bob takes alice's lock: %v", err)
	}
	// Again by alice: extended, not duplicated.
	c.t = c.t.Add(time.Hour)
	l2, err := m.Acquire(Request{Path: "/srv/strata/v/Docs/a.odt", Owner: "alice", Duration: 24 * time.Hour})
	if err != nil || !l2.Since.Equal(l.Since) || !l2.Expires.Equal(c.t.Add(24*time.Hour)) {
		t.Fatalf("extend: %+v %v", l2, err)
	}
	if _, err := m.Release("/srv/strata/v/Docs/a.odt", "bob", false); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("bob unlocks: %v", err)
	}
	if _, err := m.Release("/srv/strata/v/Docs/a.odt", "admin", true); err != nil {
		t.Fatalf("break: %v", err)
	}
	if _, err := m.Release("/srv/strata/v/Docs/a.odt", "alice", false); !errors.Is(err, ErrNotLocked) {
		t.Fatalf("released twice: %v", err)
	}
}

func TestExpiryAndPersistence(t *testing.T) {
	m, c, f := newManager(t)
	if _, err := m.Acquire(Request{Path: "/srv/strata/v/a", Owner: "alice", Duration: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(Request{Path: "/srv/strata/v/b", Owner: "alice", Source: SourceWebDAV, Token: "opaquelocktoken:1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(Request{Path: "/srv/strata/v/c", Owner: "bob", Duration: 30 * 24 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	if l, _ := m.Holder("/srv/strata/v/c"); !l.Expires.Equal(c.t.Add(MaxDuration)) {
		t.Fatalf("not capped: %v", l.Expires)
	}
	// Reloaded: WebDAV locks are memory only (like the WebDAV server's).
	m2, err := Open(f)
	if err != nil {
		t.Fatal(err)
	}
	m2.Now = c.now
	if len(m2.List(nil)) != 2 {
		t.Fatalf("reloaded %v", m2.List(nil))
	}
	if _, ok := m2.Holder("/srv/strata/v/b"); ok {
		t.Fatal("a WebDAV lock survived")
	}
	c.t = c.t.Add(2 * time.Hour)
	if _, ok := m2.Holder("/srv/strata/v/a"); ok {
		t.Fatal("expired lock still held")
	}
	exp := m2.Prune(func(p string) bool { return p != "/srv/strata/v/c" })
	if len(exp) != 1 || exp[0].Path != "/srv/strata/v/a" {
		t.Fatalf("expired: %v", exp)
	}
	if len(m2.List(nil)) != 0 {
		t.Fatalf("a missing file keeps its lock: %v", m2.List(nil))
	}
}

func TestDeepAndMove(t *testing.T) {
	m, _, _ := newManager(t)
	if _, err := m.Acquire(Request{Path: "/srv/strata/v/Docs/plans/x.dwg", Owner: "bob"}); err != nil {
		t.Fatal(err)
	}
	var le *LockedError
	// A deep lock over another person's lock is refused.
	if _, err := m.Acquire(Request{Path: "/srv/strata/v/Docs", Owner: "alice", Deep: true}); !errors.As(err, &le) {
		t.Fatalf("deep over bob's: %v", err)
	}
	if _, err := m.Acquire(Request{Path: "/srv/strata/v/Other", Owner: "alice", Deep: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.BlockedFor("/srv/strata/v/Other/sub/file", "bob"); !ok {
		t.Fatal("deep lock does not cover its content")
	}
	if _, ok := m.BlockedFor("/srv/strata/v/Others", "bob"); ok {
		t.Fatal("prefix is not a parent")
	}
	if _, ok := m.BlockedUnder("/srv/strata/v/Docs", "alice"); !ok {
		t.Fatal("folder holding bob's locked file")
	}
	if got := m.In("/srv/strata/v/Docs/plans"); got["x.dwg"].Owner != "bob" || len(got) != 1 {
		t.Fatalf("In: %v", got)
	}
	m.Move("/srv/strata/v/Docs", "/srv/strata/v/Archive")
	if _, ok := m.Holder("/srv/strata/v/Archive/plans/x.dwg"); !ok {
		t.Fatal("lock not moved")
	}
	m.Forget("/srv/strata/v/Archive")
	if _, ok := m.Holder("/srv/strata/v/Archive/plans/x.dwg"); ok {
		t.Fatal("lock not forgotten")
	}
	m.ForgetUser("alice")
	if len(m.List(nil)) != 0 {
		t.Fatal("user's locks kept")
	}
}

func TestTokens(t *testing.T) {
	m, c, _ := newManager(t)
	if _, err := m.Acquire(Request{Path: "/srv/strata/v/a", Owner: "alice", Source: SourceWebDAV, Token: "t1", Duration: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if l, ok := m.ByToken("t1"); !ok || l.Path != "/srv/strata/v/a" {
		t.Fatal("by token")
	}
	m.RefreshToken("t1", time.Hour)
	c.t = c.t.Add(30 * time.Minute)
	if _, ok := m.Holder("/srv/strata/v/a"); !ok {
		t.Fatal("refresh lost")
	}
	m.ReleaseToken("t1")
	if _, ok := m.Holder("/srv/strata/v/a"); ok {
		t.Fatal("unlock by token")
	}
}

func TestLimits(t *testing.T) {
	m, _, _ := newManager(t)
	for i := range MaxLocksPerUser {
		if _, err := m.Acquire(Request{Path: "/srv/strata/v/" + string(rune('a'+i%26)) + "/" + itoa(i), Owner: "alice"}); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := m.Acquire(Request{Path: "/srv/strata/v/one-more", Owner: "alice"}); !errors.Is(err, ErrTooMany) {
		t.Fatalf("limit: %v", err)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	s := ""
	for ; i > 0; i /= 10 {
		s = string(rune('0'+i%10)) + s
	}
	return s
}

func TestLabels(t *testing.T) {
	f := filepath.Join(t.TempDir(), "labels.json")
	s, err := OpenLabels(f)
	if err != nil {
		t.Fatal(err)
	}
	sh := "/srv/strata/v/Docs"
	if _, err := s.Create(sh, "  ", "red"); !errors.Is(err, ErrLabelName) {
		t.Fatalf("empty name: %v", err)
	}
	if _, err := s.Create(sh, "Urgent", "fuchsia"); !errors.Is(err, ErrLabelColor) {
		t.Fatalf("colour: %v", err)
	}
	urgent, err := s.Create(sh, "Urgent", "red")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(sh, "urgent", "blue"); !errors.Is(err, ErrLabelExists) {
		t.Fatalf("duplicate: %v", err)
	}
	done, _ := s.Create(sh, "Done", "green")
	if err := s.Set(sh, urgent.ID, []string{"a.txt", "/Plans/house.pdf", "Plans", "..", ""}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(sh, done.ID, []string{"a.txt"}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(sh, "nope", []string{"a.txt"}, true); !errors.Is(err, ErrLabelUnknown) {
		t.Fatalf("unknown: %v", err)
	}
	top := s.In(sh, "")
	if len(top["a.txt"]) != 2 || len(top["Plans"]) != 1 || len(top) != 2 {
		t.Fatalf("top: %v", top)
	}
	if got := s.In(sh, "Plans"); len(got["house.pdf"]) != 1 {
		t.Fatalf("Plans: %v", got)
	}
	if got := s.Find(sh, urgent.ID, ""); len(got) != 3 {
		t.Fatalf("find: %v", got)
	}
	if got := s.Find(sh, urgent.ID, "Plans"); len(got) != 2 {
		t.Fatalf("find under: %v", got)
	}
	// Rename of a folder carries its content.
	s.Move(sh, "Plans", sh, "Old plans")
	if got := s.For(sh, "Old plans/house.pdf"); len(got) != 1 {
		t.Fatalf("moved: %v", got)
	}
	// Moved to another shared folder: same label by name, created there.
	s.Move(sh, "a.txt", "/srv/strata/v/Team", "a.txt")
	if got := s.Of("/srv/strata/v/Team"); len(got) != 2 {
		t.Fatalf("labels created in the destination: %v", got)
	}
	if got := s.For("/srv/strata/v/Team", "a.txt"); len(got) != 2 {
		t.Fatalf("moved across: %v", got)
	}
	if _, err := s.Update(sh, done.ID, "Urgent", "blue"); !errors.Is(err, ErrLabelExists) {
		t.Fatalf("rename onto another: %v", err)
	}
	if l, err := s.Update(sh, done.ID, "Finished", "teal"); err != nil || l.Name != "Finished" {
		t.Fatalf("update: %v %v", l, err)
	}
	if err := s.Delete(sh, urgent.ID); err != nil {
		t.Fatal(err)
	}
	if got := s.For(sh, "Old plans/house.pdf"); len(got) != 0 {
		t.Fatalf("deleted label still on items: %v", got)
	}
	// Persistence and pruning.
	if err := s.Set(sh, done.ID, []string{"keep.txt", "gone.txt"}, true); err != nil {
		t.Fatal(err)
	}
	s2, err := OpenLabels(f)
	if err != nil {
		t.Fatal(err)
	}
	if n := s2.Prune(func(x string) bool { return x == sh }, func(_, rel string) bool { return rel != "gone.txt" }); n != 1 {
		t.Fatalf("pruned %d", n)
	}
	if s2.Has("/srv/strata/v/Team") {
		t.Fatal("removed share kept")
	}
	if got := s2.Find(sh, done.ID, ""); len(got) != 1 || got[0] != "keep.txt" {
		t.Fatalf("after prune: %v", got)
	}
	// Import only into a shared folder without labels.
	all := s2.All()
	s3, _ := OpenLabels("")
	if err := s3.Import(sh, all[sh]); err != nil {
		t.Fatal(err)
	}
	if got := s3.Find(sh, done.ID, ""); len(got) != 1 {
		t.Fatalf("import: %v", got)
	}
	_, _ = s3.Create("/x", "Mine", "red")
	_ = s3.Import("/x", all[sh])
	if got := s3.Of("/x"); len(got) != 1 || got[0].Name != "Mine" {
		t.Fatalf("import overwrote: %v", got)
	}
}

func TestParseSMBStatus(t *testing.T) {
	in := `{
  "timestamp": "2026-12-24T10:05:00.000000+0100",
  "version": "4.22.4-Debian",
  "sessions": {
    "3220627391": {"session_id": "3220627391", "server_id": {"pid": "56789", "task_id": "0", "vnn": "4294967295", "unique_id": "1"},
      "uid": 1001, "gid": 1001, "username": "alice", "groupname": "alice", "remote_machine": "192.0.2.10", "hostname": "ipv4:192.0.2.10:51234"},
    "11": {"session_id": "11", "server_id": {"pid": "60000"}, "uid": 1002, "username": "CORP\\bob", "remote_machine": "192.0.2.11"}
  },
  "open_files": {
    "/srv/strata/v/Docs/budget.ods": {
      "service_path": "/srv/strata/v/Docs", "filename": "budget.ods", "num_pending_deletes": 0,
      "opens": {
        "56789/2": {"server_id": {"pid": "56789"}, "uid": 1001, "share_file_id": 2,
          "access_mask": {"READ_DATA": true, "WRITE_DATA": true, "text": "RW", "hex": "0x0012019f"},
          "opened_at": "2026-12-24T10:02:03.105367+01:00"},
        "56789/3": {"server_id": {"pid": "56789"}, "uid": 1001, "share_file_id": 3,
          "access_mask": {"READ_DATA": true, "WRITE_DATA": false, "text": "R", "hex": "0x00120089"},
          "opened_at": "2026-12-24T10:01:00.000000+01:00"}
      }
    },
    "/srv/strata/v/Docs/notes.txt": {
      "service_path": "/srv/strata/v/Docs", "filename": "notes.txt",
      "opens": {
        "60000/1": {"server_id": {"pid": "60000"}, "uid": 1002, "access_mask": {"hex": "0x00120089"}, "opened_at": "2026-12-24T09:00:00+01:00"},
        "70000/1": {"server_id": {"pid": "70000"}, "uid": 1003, "access_mask": "0x00000002"}
      }
    }
  }
}`
	got := ParseSMBStatus([]byte(in), func(uid int) string {
		if uid == 1003 {
			return "carol"
		}
		return ""
	})
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	a := got[0]
	if a.Path != "/srv/strata/v/Docs/budget.ods" || a.User != "alice" || a.Machine != "192.0.2.10" || !a.Write || a.Since.Minute() != 1 {
		t.Fatalf("alice: %+v", a)
	}
	if got[1].User != "bob" || got[1].Write || got[2].User != "carol" || !got[2].Write {
		t.Fatalf("others: %+v", got[1:])
	}
	if ParseSMBStatus([]byte("not json"), nil) != nil {
		t.Fatal("garbage")
	}
}
