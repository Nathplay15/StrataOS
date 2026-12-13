package crypt

import (
	"strings"
	"testing"
)

func TestCipherDir(t *testing.T) {
	d, err := CipherDir("/srv/strata/main", "/srv/strata/main/Compta/2026")
	if err != nil || d != "/srv/strata/main/.strata-crypt/Compta__2026" {
		t.Errorf("CipherDir = %q, %v", d, err)
	}
	if _, err := CipherDir("/srv/strata/main", "/srv/strata/main"); err == nil {
		t.Error("volume root accepted")
	}
	if checkPass("short") == nil || checkPass("line\nbreak-long") == nil || checkPass("long enough") != nil {
		t.Error("passphrase rules")
	}
	k := "1A2B3C4D-1a2b3c4d-1a2b3c4d-1a2b3c4d-1a2b3c4d-1a2b3c4d-1a2b3c4d-1a2b3c4d"
	if n := normKey(k); !hexRe.MatchString(n) || formatKey(n) != strings.ToLower(k) {
		t.Errorf("recovery key format %q", formatKey(n))
	}
}

func TestCipherDirNoCollision(t *testing.T) {
	vol := "/srv/strata/main"
	a, err := CipherDir(vol, vol+"/a/b")
	if err != nil {
		t.Fatal(err)
	}
	b, err := CipherDir(vol, vol+"/a__b")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Errorf("a/b and a__b collide: %q", a)
	}
	if a != vol+"/.strata-crypt/a__b" {
		t.Errorf("a/b -> %q, want the historical name when no underscore", a)
	}
	if b != vol+"/.strata-crypt/a_u_ub" {
		t.Errorf("a__b -> %q", b)
	}
	// The legacy name of a/b is the historical one; of a__b it is itself.
	if l, _ := LegacyCipherDir(vol, vol+"/a/b"); l != "" {
		t.Errorf("legacy of a/b should be empty (same name), got %q", l)
	}
	if l, _ := LegacyCipherDir(vol, vol+"/a__b"); l != vol+"/.strata-crypt/a__b" {
		t.Errorf("legacy of a__b = %q", l)
	}
	// Nested path with underscores stays unique.
	c, _ := CipherDir(vol, vol+"/a_b/c_d")
	d, _ := CipherDir(vol, vol+"/a/b_c/d")
	if c == d || c != vol+"/.strata-crypt/a_ub__c_ud" || d != vol+"/.strata-crypt/a__b_uc__d" {
		t.Errorf("c=%q d=%q", c, d)
	}
}
