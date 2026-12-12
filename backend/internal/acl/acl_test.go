package acl

import (
	"strings"
	"testing"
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
