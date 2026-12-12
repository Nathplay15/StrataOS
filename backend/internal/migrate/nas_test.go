package migrate

import (
	"strings"
	"testing"
)

func TestParseUsersCSVDSM(t *testing.T) {
	// DSM-style export: Name, Description, Email, Groups, Status.
	csv := "Name,Description,Email,Groups,Status\n" +
		"alice,Administrator,alice@example.com,admins;users,\n" +
		"bob,,\"bob@example.com\",,DISABLED\n" +
		",no name,,,\n"
	users, warnings, err := ParseUsersCSV(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 || len(warnings) != 1 {
		t.Fatalf("users=%+v warnings=%v", users, warnings)
	}
	if users[0].Username != "alice" || users[0].FullName != "Administrator" || users[0].Email != "alice@example.com" || len(users[0].Groups) != 2 || users[0].Disabled {
		t.Errorf("alice: %+v", users[0])
	}
	if users[1].Username != "bob" || !users[1].Disabled {
		t.Errorf("bob: %+v", users[1])
	}
}

func TestParseUsersCSVTrueNAS(t *testing.T) {
	// TrueNAS-style: username, full_name, password, email.
	csv := "username,full_name,password,email\ncarol,Carol C,Secret123,carol@x.io\n"
	users, _, err := ParseUsersCSV(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Username != "carol" || users[0].Password != "Secret123" || users[0].FullName != "Carol C" {
		t.Fatalf("%+v", users[0])
	}
}

func TestParseUsersCSVErrors(t *testing.T) {
	if _, _, err := ParseUsersCSV(strings.NewReader("")); err == nil {
		t.Error("empty file accepted")
	}
	if _, _, err := ParseUsersCSV(strings.NewReader("a,b,c\n1,2,3\n")); err == nil {
		t.Error("no username column accepted")
	}
	if _, _, err := ParseUsersCSV(strings.NewReader("username\n\n")); err == nil {
		t.Error("only empty rows accepted")
	}
	if _, _, err := ParseUsersCSV(strings.NewReader("username\n\"bad\n")); err == nil {
		t.Error("broken CSV accepted")
	}
}

func TestParseSharesCSV(t *testing.T) {
	csv := "Shared Folder,Location,Comment,ACL\n" +
		"photos,/volume1/photos,Vacances,\"admin:rw;alice:ro;@backup:none;mallory:read-write\"\n" +
		"docs,,Documents,alice=rw\n"
	shares, warnings, err := ParseSharesCSV(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(shares) != 2 {
		t.Fatalf("shares=%+v warnings=%v", shares, warnings)
	}
	p := shares[0]
	if p.Name != "photos" || p.Path != "/volume1/photos" || p.Description != "Vacances" {
		t.Errorf("photos: %+v", p)
	}
	want := map[string]string{"admin": "rw", "alice": "ro", "@backup": "none", "mallory": "rw"}
	if len(p.ACL) != len(want) {
		t.Fatalf("acl=%v warnings=%v", p.ACL, warnings)
	}
	for k, v := range want {
		if p.ACL[k] != v {
			t.Errorf("acl[%s]=%q want %q", k, p.ACL[k], v)
		}
	}
	if shares[1].ACL["alice"] != "rw" {
		t.Errorf("docs acl: %v", shares[1].ACL)
	}
}

func TestParseACL(t *testing.T) {
	acl, warnings := ParseACL("alice:rw; bob:unknown; :ro; carol:read")
	if acl["alice"] != "rw" || acl["carol"] != "ro" || len(acl) != 2 || len(warnings) != 2 {
		t.Fatalf("acl=%v warnings=%v", acl, warnings)
	}
}

func TestParseSharesCSVErrors(t *testing.T) {
	if _, _, err := ParseSharesCSV(strings.NewReader("path,comment\n/x,y\n")); err == nil {
		t.Error("no name column accepted")
	}
}
