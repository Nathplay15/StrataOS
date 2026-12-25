package passpolicy

import (
	"strings"
	"testing"
	"time"
)

func TestZeroPolicyIsTheOldRule(t *testing.T) {
	var p Policy
	for pw, ok := range map[string]bool{
		"short": false, "12345678": true, "password": true, "alice123": true, "a:bcdefgh": false, "abc\ndefgh": false,
		strings.Repeat("x", MaxPassword+1): false,
	} {
		if err := Check(p, "alice", pw); (err == nil) != ok {
			t.Errorf("%q: %v", pw, err)
		}
	}
	if err := Check(p, "a", "short"); err == nil || err.Error() != "password must be at least 8 characters" {
		t.Fatalf("message of the old rule changed: %v", err)
	}
}

func TestRules(t *testing.T) {
	p := Policy{MinLength: 10, Mixed: true, NoName: true, NoCommon: true}
	cases := map[string]string{
		"Abc-12":           "at least 10",
		"abcdefghijkl":     "three kinds",
		"abcdefghij1":      "three kinds",
		"Abcdefghij1":      "",
		"xx-Alice-2026":    "login name",
		"xx-ecila-2026A":   "login name",
		"Correct horse 9":  "",
		"été à la plage 2": "",
		"Password123":      "too common",
		"PASSWORD123!":     "too common",
	}
	for pw, want := range cases {
		err := Check(p, "alice", pw)
		if want == "" {
			if err != nil {
				t.Errorf("%q refused: %v", pw, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", pw, err, want)
		}
	}
	// Common passwords, any case; one repeated character.
	q := Policy{NoCommon: true}
	for _, pw := range []string{"password", "PassWord", "azertyuiop", "Motdepasse", "aaaaaaaaaaaa", "1111111111"} {
		if Check(q, "bob", pw) == nil {
			t.Errorf("%q accepted", pw)
		}
	}
	if Check(q, "bob", "Bob-Pass-12") != nil {
		t.Error("a password with the name is fine without NoName")
	}
}

func TestKinds(t *testing.T) {
	for pw, n := range map[string]int{"abc": 1, "aB": 2, "aB1": 3, "aB1!": 4, "ÉTÉ été": 3, "12-34": 2} {
		if Kinds(pw) != n {
			t.Errorf("%q: %d kinds, want %d", pw, Kinds(pw), n)
		}
	}
}

func TestNormalize(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	p := Policy{MinLength: 8, ExpiryDays: 90}
	if err := Normalize(&p, Policy{}, now); err != nil {
		t.Fatal(err)
	}
	if p.MinLength != 0 || !p.ExpirySince.Equal(now) {
		t.Fatalf("normalized: %+v", p)
	}
	// Kept while the expiry stays on.
	q := Policy{ExpiryDays: 30, WarnDays: 7}
	if err := Normalize(&q, p, now.Add(48*time.Hour)); err != nil || !q.ExpirySince.Equal(now) {
		t.Fatalf("since not kept: %+v %v", q, err)
	}
	// Turned off: cleared.
	r := Policy{WarnDays: 5, ExpirySince: now}
	if err := Normalize(&r, q, now); err != nil || !r.ExpirySince.IsZero() || r.WarnDays != 0 {
		t.Fatalf("off: %+v", r)
	}
	// Warning longer than the validity: shortened.
	w := Policy{ExpiryDays: 10, WarnDays: 30}
	if err := Normalize(&w, Policy{}, now); err != nil || w.WarnDays != 5 {
		t.Fatalf("warn: %+v %v", w, err)
	}
	for _, bad := range []Policy{{MinLength: 5}, {MinLength: 65}, {ExpiryDays: 3}, {ExpiryDays: 4000}, {WarnDays: -1}, {WarnDays: 61}} {
		b := bad
		if Normalize(&b, Policy{}, now) == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestExpiry(t *testing.T) {
	since := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	p := Policy{ExpiryDays: 30, ExpirySince: since}
	day := 24 * time.Hour
	// Changed long before the expiry was turned on: counted from it.
	if st, end := State(p, since.Add(-400*day), since.Add(10*day)); st != "" || !end.Equal(since.Add(30*day)) {
		t.Fatalf("old password: %s %v", st, end)
	}
	if st, _ := State(p, time.Time{}, since.Add(20*day)); st != "soon" {
		t.Fatalf("unknown change date, day 20: %s", st)
	}
	if st, _ := State(p, time.Time{}, since.Add(30*day)); st != "expired" {
		t.Fatalf("day 30: %s", st)
	}
	changed := since.Add(25 * day)
	if st, _ := State(p, changed, since.Add(31*day)); st != "" {
		t.Fatalf("changed recently: %s", st)
	}
	if st, _ := State(Policy{}, time.Time{}, since); st != "" {
		t.Fatalf("no expiry: %s", st)
	}
}
