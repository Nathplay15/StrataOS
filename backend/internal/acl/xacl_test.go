package acl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func u(id uint32, p uint16) XEntry     { return XEntry{Tag: TagUser, ID: id, Perm: p} }
func g(id uint32, p uint16) XEntry     { return XEntry{Tag: TagGroup, ID: id, Perm: p} }
func base(tag uint16, p uint16) XEntry { return XEntry{Tag: tag, ID: undefinedID, Perm: p} }

const rwx, rx, rw, r, none = 7, 5, 6, 4, 0

func perm(t *testing.T, a XACL, tag uint16, id uint32) uint16 {
	t.Helper()
	p, ok := a.Get(tag, id)
	if !ok {
		t.Fatalf("no entry %#x:%d in %v", tag, id, a)
	}
	return p
}

func TestXattrRoundTrip(t *testing.T) {
	a := XACL{base(TagOther, 0), g(20, rx), u(1001, rwx), base(TagMask, rwx), base(TagUserObj, rwx), base(TagGroupObj, rx), u(1000, r)}
	b, err := DecodeXattr(a.Encode())
	if err != nil {
		t.Fatal(err)
	}
	want := []uint16{TagUserObj, TagUser, TagUser, TagGroupObj, TagGroup, TagMask, TagOther}
	for i, e := range b {
		if e.Tag != want[i] {
			t.Fatalf("order %d: %#x, want %#x (%v)", i, e.Tag, want[i], b)
		}
	}
	if b[1].ID != 1000 || b[2].ID != 1001 {
		t.Fatalf("named users not sorted by id: %v", b)
	}
	if !b.Valid() {
		t.Fatal("valid ACL reported invalid")
	}
	if _, err := DecodeXattr([]byte{1, 0, 0, 0}); err == nil {
		t.Fatal("bad version accepted")
	}
	if _, err := DecodeXattr([]byte{2, 0, 0, 0, 1}); err == nil {
		t.Fatal("truncated value accepted")
	}
}

func TestValid(t *testing.T) {
	if (XACL{base(TagUserObj, 7), base(TagGroupObj, 5), base(TagOther, 0), u(5, 7)}).Valid() {
		t.Error("named entry without mask accepted")
	}
	if (XACL{base(TagUserObj, 7), base(TagGroupObj, 5), base(TagOther, 0), base(TagMask, 7), u(5, 7), u(5, 5)}).Valid() {
		t.Error("duplicate named user accepted")
	}
	if !FromMode(0o750).Valid() {
		t.Error("mode ACL invalid")
	}
}

// The folder: alice (1001) read-only, group family (2000) read/write.
var srcAccess = XACL{base(TagUserObj, rwx), u(1001, rx), base(TagGroupObj, none), g(2000, rwx), base(TagMask, rwx), base(TagOther, none)}
var srcDefault = srcAccess

func TestMergeKeepsExtraRights(t *testing.T) {
	// A subfolder where alice could write and bob (1002) has an extra right.
	sub := XACL{base(TagUserObj, rwx), u(1001, rwx), u(1002, rwx), base(TagGroupObj, rx), base(TagMask, rwx), base(TagOther, none)}
	m := Merge(sub, srcAccess, false, false)
	if p := perm(t, m, TagUser, 1001); p != rx {
		t.Errorf("alice after merge: %o, want r-x (the folder's right replaces hers)", p)
	}
	if p := perm(t, m, TagUser, 1002); p != rwx {
		t.Errorf("bob after merge: %o, want his extra rwx kept", p)
	}
	if p := perm(t, m, TagGroup, 2000); p != rwx {
		t.Errorf("family after merge: %o, want rwx added", p)
	}
	if p := perm(t, m, TagGroupObj, 0); p != rx {
		t.Errorf("owning group changed by merge: %o", p)
	}
	if !m.Valid() || perm(t, m, TagMask, 0) != rwx {
		t.Errorf("mask not recomputed: %v", m)
	}
}

func TestMergeFileDropsExecute(t *testing.T) {
	f := FromMode(0o640)
	m := Merge(f, srcAccess, true, false)
	if p := perm(t, m, TagUser, 1001); p != r {
		t.Errorf("alice on a plain file: %o, want r--", p)
	}
	if p := perm(t, m, TagGroup, 2000); p != rw {
		t.Errorf("family on a plain file: %o, want rw-", p)
	}
	if p := perm(t, m, TagMask, 0); p != rw {
		t.Errorf("mask: %o, want rw-", p)
	}
	if p := perm(t, m, TagUserObj, 0); p != rw {
		t.Errorf("owner bits changed: %o", p)
	}
	// An executable file keeps execute.
	m = Merge(FromMode(0o750), srcAccess, true, true)
	if p := perm(t, m, TagUser, 1001); p != rx {
		t.Errorf("alice on a script: %o, want r-x", p)
	}
}

func TestMergeNothingNamed(t *testing.T) {
	f := FromMode(0o644)
	if m := Merge(f, FromMode(0o700), true, false); !sameACL(m, f) {
		t.Errorf("merge of a folder naming nobody changed the file: %v", m)
	}
}

func TestOverwriteIsExact(t *testing.T) {
	sub := XACL{base(TagUserObj, rw), u(1001, rwx), u(1002, rwx), base(TagGroupObj, rwx), base(TagMask, rwx), base(TagOther, r)}
	o := Overwrite(sub, srcAccess, true, false)
	if _, ok := o.Get(TagUser, 1002); ok {
		t.Error("bob's extra right survived overwrite")
	}
	if p := perm(t, o, TagUser, 1001); p != r {
		t.Errorf("alice: %o, want r-- (read-only on a file)", p)
	}
	if p := perm(t, o, TagUserObj, 0); p != rw {
		t.Errorf("owner bits: %o, want the file's own rw-", p)
	}
	if p := perm(t, o, TagOther, 0); p != none {
		t.Errorf("other: %o, want ---", p)
	}
	if p := perm(t, o, TagGroupObj, 0); p != none {
		t.Errorf("owning group: %o, want ---", p)
	}
	if !o.Valid() {
		t.Errorf("invalid: %v", o)
	}
}

func TestPlanDefaults(t *testing.T) {
	dirAccess := FromMode(0o2775)
	// Overwrite: the subfolder gets the folder's default ACL.
	_, nd, rm := Plan(ModeOverwrite, srcAccess, srcDefault, dirAccess, nil, unix.S_IFDIR|0o775, true)
	if rm || !sameACL(nd, srcDefault) {
		t.Errorf("overwrite default: %v rm=%v", nd, rm)
	}
	// Overwrite from a folder without default ACL removes the subfolder's.
	_, nd, rm = Plan(ModeOverwrite, srcAccess, nil, dirAccess, srcDefault, unix.S_IFDIR|0o775, true)
	if !rm || nd != nil {
		t.Errorf("overwrite without default: %v rm=%v", nd, rm)
	}
	// Merge creates a default ACL from the folder's base entries.
	_, nd, _ = Plan(ModeMerge, srcAccess, srcDefault, dirAccess, nil, unix.S_IFDIR|0o775, true)
	if p := perm(t, nd, TagUser, 1001); p != rx {
		t.Errorf("merge default alice: %o", p)
	}
	if p := perm(t, nd, TagGroupObj, 0); p != rwx {
		t.Errorf("merge default keeps the folder's own group bits: %o", p)
	}
	// None changes nothing.
	na, nd, rm := Plan(ModeNone, srcAccess, srcDefault, dirAccess, nil, unix.S_IFDIR|0o775, true)
	if !sameACL(na, dirAccess) || nd != nil || rm {
		t.Error("none changed something")
	}
}

func TestDecide(t *testing.T) {
	a := XACL{base(TagUserObj, rwx), u(1001, rx), base(TagGroupObj, none), g(2000, rwx), g(2001, r), base(TagMask, rx), base(TagOther, none)}
	cases := []struct {
		name    string
		uid     uint32
		gids    []uint32
		perm    uint16
		decided bool
	}{
		{"owner", 500, nil, rwx, true},
		{"named user, before groups", 1001, []uint32{2000}, rx, true},
		{"group limited by the mask", 1003, []uint32{2000}, rx, true},
		{"best of groups", 1004, []uint32{2001, 2000}, rx, true},
		{"only read through a group", 1005, []uint32{2001}, r, true},
		{"owning group only: undecided", 1006, []uint32{100}, 0, false},
		{"other: undecided", 1007, nil, 0, false},
	}
	for _, c := range cases {
		p, d := Decide(a, 500, c.uid, c.gids, 100)
		if p != c.perm || d != c.decided {
			t.Errorf("%s: %o %v, want %o %v", c.name, p, d, c.perm, c.decided)
		}
	}
}

func TestValidMode(t *testing.T) {
	for _, m := range []string{"", "none", "merge", "overwrite"} {
		if !ValidMode(m) {
			t.Errorf("%q refused", m)
		}
	}
	if ValidMode("replace") {
		t.Error("unknown mode accepted")
	}
}

// setXattr sets an ACL attribute on path (the test's own files: no root
// needed), skipping the test when the file system has no ACLs.
func setXattr(t *testing.T, p, name string, a XACL) {
	t.Helper()
	if err := unix.Setxattr(p, name, a.Encode(), 0); err != nil {
		if errors.Is(err, unix.EOPNOTSUPP) {
			t.Skip("no POSIX ACLs on the test file system")
		}
		t.Fatalf("setxattr %s: %v", p, err)
	}
}

func getXattr(t *testing.T, p, name string) XACL {
	t.Helper()
	buf := make([]byte, 4096)
	n, err := unix.Getxattr(p, name, buf)
	if err != nil {
		if errors.Is(err, unix.ENODATA) {
			return nil
		}
		t.Fatal(err)
	}
	a, err := DecodeXattr(buf[:n])
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestApplyTree(t *testing.T) {
	root := t.TempDir()
	me := uint32(os.Getuid())
	src := XACL{base(TagUserObj, rwx), u(me+1, rx), base(TagGroupObj, none), base(TagMask, rwx), base(TagOther, none)}
	setXattr(t, root, XattrAccess, src)
	setXattr(t, root, XattrDefault, src)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "a/b"), 0o775))
	must(os.WriteFile(filepath.Join(root, "a/b/f.txt"), []byte("x"), 0o664))
	must(os.WriteFile(filepath.Join(root, "a/linked"), []byte("x"), 0o664))
	must(os.Link(filepath.Join(root, "a/linked"), filepath.Join(root, "a/linked2")))
	must(os.MkdirAll(filepath.Join(root, "nested"), 0o775))
	must(os.WriteFile(filepath.Join(root, "nested/n.txt"), []byte("x"), 0o664))
	outside := t.TempDir()
	must(os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600))
	must(os.Symlink(filepath.Join(outside, "secret"), filepath.Join(root, "a/link")))
	// An extra right on a/b for another user (me+2).
	extra := XACL{base(TagUserObj, rwx), u(me+2, rwx), base(TagGroupObj, rx), base(TagMask, rwx), base(TagOther, rx)}
	setXattr(t, filepath.Join(root, "a/b"), XattrAccess, extra)

	// Distinct rights on what must be left alone.
	alone := XACL{base(TagUserObj, rw), u(me+3, r), base(TagGroupObj, r), base(TagMask, r), base(TagOther, none)}
	setXattr(t, filepath.Join(root, "nested/n.txt"), XattrAccess, alone)
	setXattr(t, filepath.Join(root, "a/linked"), XattrAccess, alone)
	var last [2]int
	res, err := ApplyTree(context.Background(), root, TreeOptions{
		Mode:     ModeMerge,
		Skip:     func(rel string, dir bool) bool { return rel == "nested" },
		Progress: func(d, tot int) { last = [2]int{d, tot} },
	})
	must(err)
	if res.Failed != 0 {
		t.Fatalf("failures: %+v", res)
	}
	b := getXattr(t, filepath.Join(root, "a/b"), XattrAccess)
	if p := perm(t, b, TagUser, me+1); p != rx {
		t.Errorf("merge: a/b named user %o", p)
	}
	if p := perm(t, b, TagUser, me+2); p != rwx {
		t.Errorf("merge lost the extra right on a/b: %o", p)
	}
	f := getXattr(t, filepath.Join(root, "a/b/f.txt"), XattrAccess)
	if p := perm(t, f, TagUser, me+1); p != r {
		t.Errorf("merge: file right %o, want r--", p)
	}
	if !sameACL(getXattr(t, filepath.Join(root, "nested/n.txt"), XattrAccess), alone) {
		t.Error("a skipped folder was changed")
	}
	if !sameACL(getXattr(t, filepath.Join(root, "a/linked"), XattrAccess), alone) {
		t.Error("a hard-linked file was changed")
	}
	if a := getXattr(t, filepath.Join(outside, "secret"), XattrAccess); a != nil {
		t.Error("the symlink was followed out of the folder")
	}
	if last[0] == 0 || last[1] == 0 || last[0] != last[1] {
		t.Errorf("progress %v", last)
	}

	res, err = ApplyTree(context.Background(), root, TreeOptions{Mode: ModeOverwrite})
	must(err)
	b = getXattr(t, filepath.Join(root, "a/b"), XattrAccess)
	if _, ok := b.Get(TagUser, me+2); ok {
		t.Error("overwrite kept the extra right")
	}
	if p := perm(t, b, TagOther, 0); p != none {
		t.Errorf("overwrite: other %o", p)
	}
	if d := getXattr(t, filepath.Join(root, "a/b"), XattrDefault); !sameACL(d, src) {
		t.Errorf("overwrite: default ACL %v", d)
	}
	if res.Changed == 0 {
		t.Errorf("nothing changed: %+v", res)
	}
	// A second run changes nothing.
	res, err = ApplyTree(context.Background(), root, TreeOptions{Mode: ModeOverwrite})
	must(err)
	if res.Changed != 0 {
		t.Errorf("second overwrite changed %d entries", res.Changed)
	}

	// Cancelled: stops with the context error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ApplyTree(ctx, root, TreeOptions{Mode: ModeMerge}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled apply: %v", err)
	}
}
