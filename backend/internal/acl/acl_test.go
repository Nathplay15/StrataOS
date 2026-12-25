package acl

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"strataos/internal/sys"
)

func TestParse(t *testing.T) {
	out := "# file: /srv/strata/main/doc.txt\n# owner: alice\nuser::rwx\nuser:bob:r-x\ngroup::r--\ngroup:staff:rw-\nmask::rwx\nother::---\n"
	es := Parse(out)
	if len(es) != 6 {
		t.Fatalf("entries: %+v", es)
	}
	if es[0].Type != "user" || es[0].Name != "" || es[0].Perms != "rwx" ||
		es[1].Name != "bob" || es[1].Perms != "r-x" ||
		es[3].Type != "group" || es[3].Name != "staff" || es[3].Perms != "rw-" ||
		es[4].Type != "mask" || es[5].Perms != "---" {
		t.Errorf("parsed: %+v", es)
	}
}

func TestValidate(t *testing.T) {
	good := []Entry{
		{Type: "user", Perms: "rwx"},
		{Type: "user", Name: "root", Perms: "r-x"},
		{Type: "group", Perms: "r-x"},
		{Type: "mask", Perms: "rwx"},
		{Type: "other", Perms: "---"},
	}
	if err := Validate(good); err != nil {
		t.Fatalf("good: %v", err)
	}
	bad := []struct {
		name string
		es   []Entry
	}{
		{"bad perms", []Entry{{Type: "user", Perms: "rwx!"}, {Type: "group", Perms: "r-x"}, {Type: "other", Perms: "---"}}},
		{"missing base", []Entry{{Type: "user", Perms: "rwx"}, {Type: "other", Perms: "---"}}},
		{"dup named", []Entry{{Type: "user", Perms: "rwx"}, {Type: "user", Name: "root", Perms: "r-x"}, {Type: "user", Name: "root", Perms: "---"}, {Type: "group", Perms: "r-x"}, {Type: "other", Perms: "---"}}},
		{"unknown user", []Entry{{Type: "user", Perms: "rwx"}, {Type: "user", Name: "no-such-user-xyz", Perms: "r-x"}, {Type: "group", Perms: "r-x"}, {Type: "other", Perms: "---"}}},
		{"bad name", []Entry{{Type: "user", Perms: "rwx"}, {Type: "user", Name: "../etc", Perms: "r-x"}, {Type: "group", Perms: "r-x"}, {Type: "other", Perms: "---"}}},
		{"mask with name", []Entry{{Type: "user", Perms: "rwx"}, {Type: "group", Perms: "r-x"}, {Type: "mask", Name: "x", Perms: "rwx"}, {Type: "other", Perms: "---"}}},
		{"empty", nil},
	}
	for _, c := range bad {
		if err := Validate(c.es); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
	// too many
	many := []Entry{{Type: "user", Perms: "rwx"}, {Type: "group", Perms: "r-x"}, {Type: "other", Perms: "---"}}
	for i := 0; i < MaxEntries; i++ {
		many = append(many, Entry{Type: "user", Name: "root", Perms: "r--"}) // dup anyway
	}
	if err := Validate(many); err == nil {
		t.Error("too many accepted")
	}
}

func TestSpec(t *testing.T) {
	es := []Entry{{Type: "user", Perms: "rwx"}, {Type: "user", Name: "root", Perms: "r-x"}, {Type: "group", Perms: "r-x"}, {Type: "mask", Perms: "rwx"}, {Type: "other", Perms: "---"}}
	s := Spec(es)
	if s != "u::rwx,u:root:r-x,g::r-x,m::rwx,o::---" {
		t.Errorf("spec: %s", s)
	}
}

func TestSet(t *testing.T) {
	var calls [][]string
	oldG, oldS := Getfacl, Setfacl
	Getfacl = func(path string) (string, error) { return "", nil }
	Setfacl = func(path string, args ...string) (string, error) {
		calls = append(calls, append([]string{path}, args...))
		return "", nil
	}
	t.Cleanup(func() { Getfacl, Setfacl = oldG, oldS })
	es := []Entry{{Type: "user", Perms: "rwx"}, {Type: "group", Perms: "r-x"}, {Type: "other", Perms: "---"}}
	if err := Set("/srv/strata/main/doc.txt", es); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0][1] != "-b" || calls[1][1] != "-m" || calls[1][2] != "u::rwx,g::r-x,o::---" {
		t.Errorf("calls: %v", calls)
	}
	// invalid entries: setfacl never runs
	calls = nil
	if err := Set("/x", []Entry{{Type: "user", Perms: "bad"}}); err == nil {
		t.Fatal("invalid accepted")
	}
	if len(calls) != 0 || !strings.Contains("", "") {
		t.Errorf("setfacl ran on invalid input: %v", calls)
	}
}

func TestEval(t *testing.T) {
	entries := []Entry{
		{Type: "user", Perms: "rwx"},                // owner
		{Type: "user", Name: "alice", Perms: "r--"}, // named user
		{Type: "group", Perms: "r-x"},               // owning group
		{Type: "group", Name: "staff", Perms: "rwx"},
		{Type: "mask", Perms: "r-x"},
		{Type: "other", Perms: "---"},
	}
	// The owner: the mask does not apply.
	if got := Eval(entries, 1000, 1000, 1000, 1000, "alice", nil); got != "rwx" {
		t.Errorf("owner: %q", got)
	}
	// A named user: limited by the mask.
	if got := Eval(entries, 1000, 1000, 1001, 1000, "alice", nil); got != "r--" {
		t.Errorf("named user: %q", got)
	}
	// The owning group, limited by the mask.
	if got := Eval(entries, 1000, 1000, 1001, 1000, "bob", nil); got != "r-x" {
		t.Errorf("owning group: %q", got)
	}
	// A named group the user is in: union with the owning group, then mask.
	if got := Eval(entries, 1000, 1000, 1002, 1000, "bob", []string{"staff"}); got != "r-x" {
		t.Errorf("named group: %q, want r-x (rwx & r-x mask)", got)
	}
	// Nobody: other.
	if got := Eval(entries, 1000, 1000, 1003, 1001, "carol", []string{"users"}); got != "---" {
		t.Errorf("other: %q", got)
	}
	// Without mask entry: mask is rwx.
	noMask := []Entry{{Type: "user", Perms: "rwx"}, {Type: "group", Name: "staff", Perms: "rwx"}, {Type: "other", Perms: "---"}}
	if got := Eval(noMask, 1000, 1000, 1002, 1001, "bob", []string{"staff"}); got != "rwx" {
		t.Errorf("no mask: %q", got)
	}
}

func TestReadAllowedCache(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(sub, "doc.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldG, oldH := Getfacl, Has
	Has = func() bool { return true }
	acls := map[string]string{
		dir: "# file: " + dir + "\nuser::rwx\ngroup::rwx\nmask::rwx\nother::r-x\n",
		sub: "# file: " + sub + "\nuser::rwx\ngroup::r-x\nuser:alice:rwx\nmask::rwx\nother::---\n",
		f:   "# file: " + f + "\nuser::rw-\nuser:alice:r--\ngroup::r--\nmask::rwx\nother::---\n",
	}
	calls := 0
	Getfacl = func(p string) (string, error) {
		calls++
		s, ok := acls[p]
		if !ok {
			return "", os.ErrNotExist
		}
		return s, nil
	}
	t.Cleanup(func() { Getfacl, Has = oldG, oldH })

	// alice is in the sub's named user entry: full path allowed.
	if !ReadAllowed(dir, "sub/doc.txt", 1001, 1001, "alice", nil) {
		t.Error("alice should read sub/doc.txt")
	}
	// bob: the sub's group entry is r-x but other is ---, and the file's group
	// is r-- ... bob is in no group of the sub: other --- → denied at sub.
	if ReadAllowed(dir, "sub/doc.txt", 1002, 1002, "bob", []string{"users"}) {
		t.Error("bob should not read sub/doc.txt (other::--- on sub)")
	}
	// The share root is evaluated too: bob gets other::r-x there.
	if !ReadAllowed(dir, ".", 1002, 1002, "bob", nil) {
		t.Error("root rel allowed for bob (other::r-x)")
	}
	// Closing the root by ACL closes everything under it: with the sub
	// and the file open to bob (other), only the root can deny him.
	acls[sub] = "# file: " + sub + "\nuser::rwx\ngroup::r-x\nmask::rwx\nother::r-x\n"
	acls[f] = "# file: " + f + "\nuser::rw-\ngroup::r--\nmask::rwx\nother::r--\n"
	acls[dir] = "# file: " + dir + "\nuser::rwx\ngroup::rwx\nmask::rwx\nother::---\n"
	if ReadAllowed(dir, "sub/doc.txt", 1002, 1002, "bob", nil) {
		t.Error("bob read through a root closed by ACL")
	}
	acls[dir] = "# file: " + dir + "\nuser::rwx\ngroup::rwx\nmask::rwx\nother::r-x\n"
	if !ReadAllowed(dir, "sub/doc.txt", 1002, 1002, "bob", nil) {
		t.Error("bob should read once the root is open again")
	}
	// Restore the original ACLs for the cache check below.
	acls[sub] = "# file: " + sub + "\nuser::rwx\ngroup::r-x\nuser:alice:rwx\nmask::rwx\nother::---\n"
	acls[f] = "# file: " + f + "\nuser::rw-\nuser:alice:r--\ngroup::r--\nmask::rwx\nother::---\n"
	// A symlink on the way is not followed.
	if err := os.Symlink(f, filepath.Join(dir, "lnk.txt")); err != nil {
		t.Fatal(err)
	}
	if ReadAllowed(dir, "lnk.txt", 1001, 1001, "alice", nil) {
		t.Error("symlink followed")
	}
	// The getfacl cache is used between calls.
	c := map[string][]Entry{}
	ReadAllowedCache(dir, "sub/doc.txt", 1001, 1001, "alice", nil, c)
	n := calls
	ReadAllowedCache(dir, "sub/doc.txt", 1001, 1001, "alice", nil, c)
	if calls != n {
		t.Errorf("cache not used: %d then %d", n, calls)
	}
}

func TestParseSkipsDefaultEntries(t *testing.T) {
	out := "# file: x\nuser::rwx\nuser:alice:r-x\ngroup::---\nmask::rwx\nother::---\ndefault:user::rwx\ndefault:user:alice:r-x\ndefault:mask::rwx\n"
	es := Parse(out)
	if len(es) != 5 {
		t.Fatalf("parsed %d entries, want the 5 access ones: %+v", len(es), es)
	}
	for _, e := range es {
		if e.Type == "default" {
			t.Fatalf("default entry kept: %+v", e)
		}
	}
}

func TestSetfaclArgsFileLast(t *testing.T) {
	got := setfaclArgs("/proc/1/fd/3", "-d", "-m", "u::rwx")
	want := []string{"-d", "-m", "u::rwx", "--", "/proc/1/fd/3"}
	if !slices.Equal(got, want) {
		t.Fatalf("setfaclArgs = %q, want %q", got, want)
	}
}

// The real tool, when present: Set and SetDefault change the rights of a
// folder (setfacl refuses options given after the file name).
func TestSetWithRealSetfacl(t *testing.T) {
	if _, err := exec.LookPath("setfacl"); err != nil {
		t.Skip("no setfacl")
	}
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip("no getfacl")
	}
	dir := t.TempDir()
	if _, err := sys.Run("setfacl", "-m", "o::r-x", "--", dir); err != nil {
		t.Skipf("no ACL support here: %v", err)
	}
	u, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	entries := []Entry{{Type: "user", Perms: "rwx"}, {Type: "user", Name: u.Username, Perms: "r-x"}, {Type: "group", Perms: "r-x"}, {Type: "mask", Perms: "r-x"}, {Type: "other", Perms: "---"}}
	if err := Set(dir, entries); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := SetDefault(dir, entries); err != nil {
		t.Fatalf("SetDefault: %v", err)
	}
	out, err := Getfacl(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"user:" + u.Username + ":r-x", "default:user:" + u.Username + ":r-x", "other::---"} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("getfacl lacks %q:\n%s", want, out)
		}
	}
}
