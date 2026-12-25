package api

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"strataos/internal/acl"
	"strataos/internal/store"
)

// The viewer's right is the one the file manager enforces (sharePerm), with
// its source; a full folder shows read-only, as SMB applies it.
func TestEffectiveRightMatchesSharePerm(t *testing.T) {
	perms := []string{"", "rw", "ro", "none"}
	for _, own := range perms {
		for _, g1 := range perms {
			for _, g2 := range perms {
				for _, guest := range []bool{false, true} {
					for _, full := range []bool{false, true} {
						sh := &store.Share{Name: "s", Permissions: map[string]string{}, Guest: guest, QuotaFull: full}
						if own != "" {
							sh.Permissions["alice"] = own
						}
						if g1 != "" {
							sh.Permissions["@family"] = g1
						}
						if g2 != "" {
							sh.Permissions["@work"] = g2
						}
						groups := []string{"work", "family"}
						want := sharePerm(sh, "alice", groups)
						if want == "rw" && full {
							want = "ro" // a full folder is read-only for everyone (smbList)
						}
						got, via, isOwn, capped := effectiveRight(sh, "alice", groups)
						if got != want {
							t.Errorf("own=%q family=%q work=%q guest=%v full=%v: %q, sharePerm %q", own, g1, g2, guest, full, got, want)
						}
						if isOwn != (own != "") {
							t.Errorf("own flag wrong for own=%q", own)
						}
						if !isOwn && got != "" && via == "" {
							t.Errorf("own=%q family=%q work=%q guest=%v: no source given for %q", own, g1, g2, guest, got)
						}
						if capped && !(full && want == "ro") {
							t.Errorf("capped without a full folder")
						}
					}
				}
			}
		}
	}
	// The source is the group that gives the right.
	sh := &store.Share{Permissions: map[string]string{"@family": "ro", "@work": "rw"}}
	if p, via, _, _ := effectiveRight(sh, "alice", []string{"family", "work"}); p != "rw" || via != "@work" {
		t.Errorf("best group: %s via %s", p, via)
	}
	sh = &store.Share{Permissions: map[string]string{"@family": "none", "@work": "rw"}}
	if p, via, _, _ := effectiveRight(sh, "alice", []string{"work", "family"}); p != "none" || via != "@family" {
		t.Errorf("a group's no-access wins: %s via %s", p, via)
	}
}

func setACL(t *testing.T, p string, a acl.XACL) {
	t.Helper()
	if err := unix.Setxattr(p, acl.XattrAccess, a.Encode(), 0); err != nil {
		if errors.Is(err, unix.EOPNOTSUPP) {
			t.Skip("no POSIX ACLs on the test file system")
		}
		t.Fatal(err)
	}
}

func xe(tag uint16, id uint32, p uint16) acl.XEntry {
	if tag != acl.TagUser && tag != acl.TagGroup {
		id = 0xFFFFFFFF
	}
	return acl.XEntry{Tag: tag, ID: id, Perm: p}
}

// The web interface narrows a share right by the rights set on the folders
// inside it, like the kernel does for SMB and SFTP.
func TestACLNarrow(t *testing.T) {
	root := t.TempDir()
	const alice, family = 4242, 4343
	mk := func(rel string, dir bool) string {
		p := filepath.Join(root, rel)
		var err error
		if dir {
			err = os.MkdirAll(p, 0o775)
		} else {
			err = os.WriteFile(p, []byte("x"), 0o664)
		}
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	named := func(id uint32, tag uint16, p uint16) acl.XACL {
		return acl.XACL{xe(acl.TagUserObj, 0, 7), xe(tag, id, p), xe(acl.TagGroupObj, 0, 5), xe(acl.TagMask, 0, 7), xe(acl.TagOther, 0, 5)}
	}
	setACL(t, mk("ro", true), named(alice, acl.TagUser, 5))
	setACL(t, mk("ro/f.txt", false), named(alice, acl.TagUser, 4))
	setACL(t, mk("closed", true), named(alice, acl.TagUser, 0))
	mk("closed/x.txt", false)
	setACL(t, mk("group", true), named(family, acl.TagGroup, 7))
	mk("plain", true)
	mk("plain/p.txt", false)

	cases := []struct {
		rel         string
		gids        []uint32
		read, write bool
	}{
		{"ro", nil, true, false},
		{"ro/f.txt", nil, true, false},
		{"ro/new.txt", nil, true, false}, // creating in a read-only folder
		{"closed", nil, false, false},
		{"closed/x.txt", nil, false, false},
		{"group/new.txt", []uint32{family}, true, true},
		{"plain/p.txt", nil, true, true}, // nothing names alice: the share right stays
		{"plain/new.txt", nil, true, true},
	}
	for _, c := range cases {
		r, w := aclNarrow(root, c.rel, alice, c.gids)
		if r != c.read || w != c.write {
			t.Errorf("%s: read %v write %v, want %v %v", c.rel, r, w, c.read, c.write)
		}
	}
	// A symlink on the way stops the check (physicalGrant judges it).
	if err := os.Symlink(filepath.Join(root, "closed"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if r, w := aclNarrow(root, "link/x.txt", alice, nil); !r || !w {
		t.Error("the check followed a symlink")
	}
}

func TestACLApplyRoutes(t *testing.T) {
	s := newTestServer(t)
	s.aclRoutes()
	s.shareRoutes()
	hash, _ := hashPassword("Admin-Pass-1")
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(filepath.Join(sub, "deep"), 0o775); err != nil {
		t.Fatal(err)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users,
			&store.User{Username: "admin", Role: "admin", PasswordHash: hash},
			&store.User{Username: "alice", Role: "user", FullName: "Alice"})
		st.Shares = append(st.Shares, &store.Share{Name: "Team", Path: dir, Permissions: map[string]string{"alice": "ro", "@family": "rw"}},
			&store.Share{Name: "Open", Path: "/srv/strata-test-none/open", Guest: true, Permissions: map[string]string{}})
		return nil
	})
	client := func(user, role string) *jarClient {
		return &jarClient{t: t, s: s, host: testHost,
			jar: map[string]string{cookieName: s.sessions.create(user, role, "192.0.2.9", time.Hour)}}
	}
	admin, alice := client("admin", "admin"), client("alice", "user")

	if w := alice.req("POST", "/api/files/acl/apply", map[string]any{"path": sub, "mode": "merge"}); w.Code != 403 {
		t.Errorf("apply by a user: %d", w.Code)
	}
	if w := alice.req("GET", "/api/permissions/effective?user=alice", nil); w.Code != 403 {
		t.Errorf("viewer for a user: %d", w.Code)
	}
	if w := admin.req("POST", "/api/files/acl/apply", map[string]any{"path": sub, "mode": "replace"}); w.Code != 400 {
		t.Errorf("unknown mode: %d", w.Code)
	}
	if w := admin.req("POST", "/api/files/acl/apply", map[string]any{"path": "/etc", "mode": "merge"}); w.Code != 400 {
		t.Errorf("outside a share: %d %s", w.Code, w.Body.String())
	}
	// Overwrite on the whole shared folder asks for the password.
	w := admin.req("POST", "/api/files/acl/apply", map[string]any{"path": dir, "mode": "overwrite"})
	if !strings.Contains(w.Body.String(), "incorrect password") {
		t.Errorf("overwrite on a share without password: %d %s", w.Code, w.Body.String())
	}
	// Same on a share's rights step, before anything is saved.
	w = admin.req("PUT", "/api/shares/Team", map[string]any{"name": "Team", "path": dir, "smb": true, "permissions": map[string]string{"alice": "rw"}, "apply": "overwrite"})
	if !strings.Contains(w.Body.String(), "incorrect password") {
		t.Errorf("share overwrite without password: %d %s", w.Code, w.Body.String())
	}
	var perm string
	s.store.Read(func(st *store.State) { perm = st.Share("Team").Permissions["alice"] })
	if perm != "ro" {
		t.Errorf("a refused overwrite saved the share anyway: alice %q", perm)
	}
	// Merge on a subfolder: no password, a job.
	w = admin.req("POST", "/api/files/acl/apply", map[string]any{"path": sub, "mode": "merge"})
	if w.Code != 200 {
		t.Fatalf("merge on a subfolder: %d %s", w.Code, w.Body.String())
	}
	var job struct{ ID, Status string }
	_ = json.Unmarshal(w.Body.Bytes(), &job)
	if job.ID == "" {
		t.Fatalf("no job: %s", w.Body.String())
	}
	for i := 0; i < 200 && s.jobs.Running(job.ID); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if snap, _ := s.jobs.Get(job.ID); snap.Status == "running" {
		t.Error("apply job still running")
	}
	if err := aclApplyFree(sub); err != nil {
		t.Errorf("apply still marked busy after the job: %v", err)
	}

	// The viewer: a user's right on every folder, and a folder's users.
	w = admin.req("GET", "/api/permissions/effective?user=alice", nil)
	var rows []effRight
	_ = json.Unmarshal(w.Body.Bytes(), &rows)
	got := map[string]effRight{}
	for _, r := range rows {
		got[r.Share] = r
	}
	if got["Team"].Perm != "ro" || !got["Team"].Own || got["Open"].Perm != "rw" || got["Open"].Via != "guest" {
		t.Errorf("viewer by user: %s", w.Body.String())
	}
	w = admin.req("GET", "/api/permissions/effective?share=Team", nil)
	rows = nil
	_ = json.Unmarshal(w.Body.Bytes(), &rows)
	if len(rows) != 2 || rows[1].User != "alice" || rows[1].Perm != "ro" || rows[0].User != "admin" || !rows[0].Admin || rows[0].Perm != "" {
		t.Errorf("viewer by share: %s", w.Body.String())
	}
	if w := admin.req("GET", "/api/permissions/effective", nil); w.Code != 400 {
		t.Errorf("viewer without a subject: %d", w.Code)
	}
	if w := admin.req("GET", "/api/permissions/effective?share=Nope", nil); w.Code != 404 {
		t.Errorf("viewer of an unknown share: %d", w.Code)
	}
}

func TestRightsChanged(t *testing.T) {
	a := &store.Share{Permissions: map[string]string{"alice": "ro"}}
	b := &store.Share{Permissions: map[string]string{"alice": "ro"}}
	if rightsChanged(a, b) {
		t.Error("same rights reported changed")
	}
	b.Permissions["alice"] = "rw"
	if !rightsChanged(a, b) {
		t.Error("changed right not seen")
	}
	if !rightsChanged(nil, b) {
		t.Error("a new folder always applies")
	}
	c := &store.Share{Permissions: map[string]string{"alice": "ro"}, Guest: true}
	if !rightsChanged(a, c) {
		t.Error("guest change not seen")
	}
}
