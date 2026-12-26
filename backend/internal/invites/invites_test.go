package invites

import (
	"strings"
	"testing"
	"time"
)

func TestTokens(t *testing.T) {
	tok, h, err := NewToken()
	if err != nil || !ValidToken(tok) || h != Hash(tok) || strings.Contains(h, tok) {
		t.Fatalf("token %q hash %q err %v", tok, h, err)
	}
	// Change the last character to a different one (a token may end with "A").
	last := "A"
	if strings.HasSuffix(tok, "A") {
		last = "B"
	}
	if !Matches(h, tok) || Matches(h, tok[:len(tok)-1]+last) {
		t.Fatal("match")
	}
	a := &Invite{ID: "a", TokenHash: Hash("x")}
	b := &Invite{ID: "b", TokenHash: h}
	if Find([]*Invite{a, b}, tok) != b || Find([]*Invite{a}, tok) != nil || Find([]*Invite{b}, "../etc") != nil {
		t.Fatal("find")
	}
	tok2, _, _ := NewToken()
	if tok2 == tok {
		t.Fatal("tokens repeat")
	}
}

func TestMakeAndState(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	v, err := Make(Request{Note: " Cousins ", Days: 3, Uses: 2, Groups: []string{"family", "family"}, QuotaGB: 50, Approval: true}, "admin", now)
	if err != nil {
		t.Fatal(err)
	}
	if v.Note != "Cousins" || !v.Expires.Equal(now.Add(72*time.Hour)) || len(v.Groups) != 1 || v.ID == "" {
		t.Fatalf("%+v", v)
	}
	if v.State(now) != Active {
		t.Fatal("active")
	}
	v.Uses = 2
	if v.State(now) != UsedUp || v.Stale(now) {
		t.Fatal("used up")
	}
	v.Uses = 0
	if v.State(now.Add(72*time.Hour)) != Expired || v.Stale(now.Add(80*time.Hour)) || !v.Stale(now.Add(72*time.Hour+Keep+time.Hour)) {
		t.Fatal("expired")
	}
	v.Revoked = now
	if v.State(now) != Revoked || !v.Stale(now.Add(Keep+time.Minute)) {
		t.Fatal("revoked")
	}
	for _, bad := range []Request{{Days: 31, Uses: 1}, {Days: -1, Uses: 1}, {Days: 1, Uses: 0}, {Days: 1, Uses: 51}, {Days: 1, Uses: 1, QuotaGB: -1}, {Days: 1, Uses: 1, Note: "a\nb"}, {Days: 1, Uses: 1, Note: strings.Repeat("x", 201)}} {
		if _, err := Make(bad, "admin", now); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if v, err := Make(Request{Uses: 1}, "admin", now); err != nil || !v.Expires.Equal(now.Add(DefaultDays*24*time.Hour)) {
		t.Fatalf("default days: %v %v", v, err)
	}
}

func TestApplicant(t *testing.T) {
	if fn, em, err := CleanApplicant(" Léa Martin ", "lea@example.org"); err != nil || fn != "Léa Martin" || em != "lea@example.org" {
		t.Fatal(fn, em, err)
	}
	for _, em := range []string{"nope", "a b@c", "<a@b>"} {
		if _, _, err := CleanApplicant("", em); err == nil {
			t.Errorf("%q accepted", em)
		}
	}
}

func TestSeal(t *testing.T) {
	Dir = t.TempDir()
	s, err := Seal("app1", "Secret-Pass-1")
	if err != nil || strings.Contains(s, "Secret") {
		t.Fatal(s, err)
	}
	if pw, err := Open("app1", s); err != nil || pw != "Secret-Pass-1" {
		t.Fatal(pw, err)
	}
	if _, err := Open("app2", s); err == nil {
		t.Fatal("opened for another application")
	}
	if _, err := Open("app1", "garbage"); err == nil {
		t.Fatal("garbage opened")
	}
}
