package emergency

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

func open(t *testing.T) (*Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "emergency")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func TestNoPassword(t *testing.T) {
	refused := []string{
		"password: hunter2", "Mot de passe : Soleil2026", "mdp=azerty", "PIN 1234", "code PIN : 0000",
		"Passwort: geheim", "contraseña: x", "senha = abc", "wachtwoord: x", "密码：123456", "code secret: 9876",
		"carte bleue\ncode 4321",
	}
	for _, s := range refused {
		if NoPassword(s) == nil {
			t.Errorf("%q accepted", s)
		}
	}
	allowed := []string{
		"Le mot de passe est dans l'application Mots de passe", "password in Bitwarden", "code postal 75001",
		"N° adhérent 123456789", "Dr Martin, 01 23 45 67 89", "Pinson", "PIN in the vault",
	}
	for _, s := range allowed {
		if err := NoPassword(s); err != nil {
			t.Errorf("%q refused", s)
		}
	}
	e := Entry{Kind: KindAccount, Title: "Banque", Notes: "identifiant 1234567, mot de passe: x"}
	if err := e.Valid(); !errors.Is(err, ErrPassword) {
		t.Fatalf("entry with a password: %v", err)
	}
}

func TestEntryValid(t *testing.T) {
	bad := []Entry{
		{Kind: "weird", Title: "x"},
		{Kind: KindContact, Title: ""},
		{Kind: KindContact, Title: strings.Repeat("a", MaxTitle+1)},
		{Kind: KindContact, Title: "x", Email: "not an address"},
		{Kind: KindContact, Title: "x", Phone: "<script>"},
		{Kind: KindContact, Title: "x", Notes: strings.Repeat("a", MaxNotes+1)},
		{Kind: KindDocument, Title: "x"},
		{Kind: KindDocument, Title: "x", Path: "/etc/shadow"},
		{Kind: KindDocument, Title: "x", Path: "/srv/strata/../../etc/shadow"},
		{Kind: KindDocument, Title: "x", Path: "relative/file"},
	}
	for i, e := range bad {
		if e.Valid() == nil {
			t.Errorf("bad entry %d accepted: %+v", i, e)
		}
	}
	e := Entry{Kind: KindContact, Title: " Maman‮ ", Phone: "+33 6 12 34 56 78", Email: "m@example.org", Notes: "line 1\nline 2\x00", Path: "/srv/strata/x"}
	if err := e.Valid(); err != nil {
		t.Fatal(err)
	}
	if e.Title != "Maman" || e.Notes != "line 1\nline 2" || e.Path != "" {
		t.Fatalf("cleaned: %+v", e)
	}
	d := Entry{Kind: KindDocument, Title: "Carte d'identité", Path: "/srv/strata/vol1/alice/id.pdf"}
	if err := d.Valid(); err != nil {
		t.Fatal(err)
	}
}

func TestEncryptedAtRest(t *testing.T) {
	s, dir := open(t)
	if _, err := s.PutEntry("alice", Entry{Kind: KindHealth, Title: "Groupe sanguin", Notes: "O négatif TRES-SECRET-MARK"}, t0); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, keyFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", fi, err)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %v", fi.Mode())
	}
	f := s.file("alice")
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("TRES-SECRET-MARK")) || bytes.Contains(b, []byte("Groupe")) {
		t.Fatal("plain text in the vault file")
	}
	if fi, _ := os.Stat(f); fi.Mode().Perm() != 0o600 {
		t.Fatalf("vault file mode %v", fi.Mode())
	}
	// Reopened: read back.
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if v := s2.Get("alice", t0); len(v.Entries) != 1 || v.Entries[0].Notes != "O négatif TRES-SECRET-MARK" {
		t.Fatalf("reopened: %+v", v)
	}
	// A vault file copied under another account's name does not open.
	if err := os.WriteFile(s.file("bob"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	s3, _ := Open(dir)
	if s3.Has("bob") || s3.Broken != 1 {
		t.Fatalf("swapped file opened: has=%v broken=%d", s3.Has("bob"), s3.Broken)
	}
	// Another key does not open it either.
	if err := os.WriteFile(filepath.Join(dir, keyFile), bytes.Repeat([]byte{1}, keySize), 0o600); err != nil {
		t.Fatal(err)
	}
	s4, _ := Open(dir)
	if s4.Has("alice") {
		t.Fatal("opened with another key")
	}
}

func TestRequestFlow(t *testing.T) {
	s, _ := open(t)
	if _, err := s.PutEntry("alice", Entry{Kind: KindContact, Title: "Dr Martin", Phone: "01 23 45 67 89"}, t0); err != nil {
		t.Fatal(err)
	}
	// Not trusted: refused, and no vault made for an account without one.
	if _, _, err := s.Ask("alice", "bob", "", t0); !errors.Is(err, ErrNotTrusted) {
		t.Fatalf("untrusted ask: %v", err)
	}
	if _, _, err := s.Ask("nobody", "bob", "", t0); !errors.Is(err, ErrNotTrusted) || s.Has("nobody") {
		t.Fatalf("ask of a missing vault: %v", err)
	}
	if err := s.SetTrusted("alice", "bob", 1, t0); err == nil {
		t.Fatal("1 hour delay accepted")
	}
	if err := s.SetTrusted("alice", "alice", 48, t0); err == nil {
		t.Fatal("owner trusted herself")
	}
	if err := s.SetTrusted("alice", "bob", 48, t0); err != nil {
		t.Fatal(err)
	}
	// Trusted but not open: nothing to read.
	if _, _, err := s.Read("alice", "bob", t0); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("read before request: %v", err)
	}
	if _, _, err := s.Read("alice", "carl", t0); !errors.Is(err, ErrNotTrusted) {
		t.Fatalf("read by a stranger: %v", err)
	}
	req, n, err := s.Ask("alice", "bob", "Hôpital", t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(n) != 1 || n[0].To != "alice" || n[0].What != "requested" || !req.ReadyAt.Equal(t0.Add(48*time.Hour)) {
		t.Fatalf("ask: %+v %+v", req, n)
	}
	if _, _, err := s.Ask("alice", "bob", "", t0); !errors.Is(err, ErrPending) {
		t.Fatalf("second ask: %v", err)
	}
	// Still waiting one minute before the end.
	if _, _, err := s.Read("alice", "bob", t0.Add(48*time.Hour-time.Minute)); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("read before the delay: %v", err)
	}
	// The owner refuses: closed, and the person cannot ask again at once.
	n, err = s.Deny("alice", req.ID, t0.Add(time.Hour))
	if err != nil || len(n) != 1 || n[0].To != "bob" || n[0].What != Denied {
		t.Fatalf("deny: %v %+v", err, n)
	}
	if _, _, err := s.Read("alice", "bob", t0.Add(72*time.Hour)); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("read after denial: %v", err)
	}
	if _, _, err := s.Ask("alice", "bob", "", t0.Add(2*time.Hour)); !errors.Is(err, ErrCooldown) {
		t.Fatalf("ask in the cooldown: %v", err)
	}
	// Next day: asks again, and the delay runs out (Tick).
	t1 := t0.Add(26 * time.Hour)
	req, _, err = s.Ask("alice", "bob", "", t1)
	if err != nil {
		t.Fatal(err)
	}
	if n := s.Tick(t1.Add(47 * time.Hour)); len(n) != 0 {
		t.Fatalf("tick too early: %+v", n)
	}
	n = s.Tick(t1.Add(48 * time.Hour))
	if len(n) != 2 {
		t.Fatalf("tick: %+v", n)
	}
	t2 := t1.Add(49 * time.Hour)
	v, n, err := s.Read("alice", "bob", t2)
	if err != nil || len(v.Entries) != 1 || len(n) != 1 || n[0].What != "viewed" {
		t.Fatalf("read open: %v %+v", err, n)
	}
	if _, n, _ := s.Read("alice", "bob", t2.Add(time.Minute)); len(n) != 0 {
		t.Fatalf("second view told again: %+v", n)
	}
	// The owner closes the access.
	if _, err := s.Deny("alice", req.ID, t2); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Read("alice", "bob", t2); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("read after closing: %v", err)
	}
	// Journal: owner's actions, the request, the opening, the view.
	j := s.Get("alice", t2).Journal
	var whats []string
	for _, e := range j {
		whats = append(whats, e.What)
	}
	want := "added trusted requested denied requested opened viewed closed"
	if strings.Join(whats, " ") != want {
		t.Fatalf("journal %q, want %q", strings.Join(whats, " "), want)
	}
}

// A refusal pauses new requests for a day, unless the owner trusts the
// person again (their own choice).
func TestCooldownEndsWhenTrustedAgain(t *testing.T) {
	s, _ := open(t)
	if err := s.SetTrusted("alice", "bob", 48, t0); err != nil {
		t.Fatal(err)
	}
	req, _, err := s.Ask("alice", "bob", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Deny("alice", req.ID, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Ask("alice", "bob", "", t0.Add(2*time.Hour)); !errors.Is(err, ErrCooldown) {
		t.Fatalf("ask in the cooldown: %v", err)
	}
	if _, err := s.RemoveTrusted("alice", "bob", t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTrusted("alice", "bob", 48, t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Ask("alice", "bob", "", t0.Add(4*time.Hour)); err != nil {
		t.Fatalf("ask after being trusted again: %v", err)
	}
}

func TestApproveWithdrawExpireRemove(t *testing.T) {
	s, _ := open(t)
	_ = s.SetTrusted("alice", "bob", 7*24, t0)
	_ = s.SetTrusted("alice", "carl", 24, t0)
	doc, _ := s.PutEntry("alice", Entry{Kind: KindDocument, Title: "Testament", Path: "/srv/strata/v/alice/t.pdf"}, t0)
	req, _, _ := s.Ask("alice", "bob", "", t0)
	if _, err := s.File("alice", "bob", doc.ID, t0); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("file before opening: %v", err)
	}
	n, err := s.Approve("alice", req.ID, t0.Add(time.Hour))
	if err != nil || len(n) != 1 || n[0].What != "approved" {
		t.Fatalf("approve: %v %+v", err, n)
	}
	if _, err := s.Approve("alice", req.ID, t0.Add(time.Hour)); !errors.Is(err, ErrState) {
		t.Fatalf("approve twice: %v", err)
	}
	if e, err := s.File("alice", "bob", doc.ID, t0.Add(2*time.Hour)); err != nil || e.Path != doc.Path {
		t.Fatalf("file: %v", err)
	}
	if _, err := s.File("alice", "carl", doc.ID, t0.Add(2*time.Hour)); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("file for carl: %v", err)
	}
	// The access ends after OpenFor.
	if _, _, err := s.Read("alice", "bob", t0.Add(time.Hour+OpenFor)); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("read after the end: %v", err)
	}
	// Carl asks then withdraws; then is removed while asking again.
	if _, _, err := s.Ask("alice", "carl", "", t0); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Withdraw("alice", "carl", t0.Add(time.Minute)); err != nil || n[0].To != "alice" {
		t.Fatalf("withdraw: %v", err)
	}
	if _, _, err := s.Ask("alice", "carl", "", t0.Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	n, err = s.RemoveTrusted("alice", "carl", t0.Add(26*time.Hour))
	if err != nil || len(n) != 1 || n[0].What != "removed" {
		t.Fatalf("remove: %v %+v", err, n)
	}
	if got := s.Tick(t0.Add(60 * time.Hour)); len(got) != 0 {
		t.Fatalf("removed request opened: %+v", got)
	}
	if len(s.SharedWith("carl", t0)) != 0 || len(s.SharedWith("bob", t0)) != 1 {
		t.Fatal("shared lists")
	}
}

func TestForgetAndImport(t *testing.T) {
	s, dir := open(t)
	_ = s.SetTrusted("alice", "bob", 24, t0)
	_, _ = s.PutEntry("bob", Entry{Kind: KindInstruction, Title: "Chat", Notes: "nourrir"}, t0)
	_ = s.SetTrusted("bob", "alice", 24, t0)
	_, _, _ = s.Ask("alice", "bob", "", t0)
	s.ForgetUser("bob", t0.Add(time.Hour))
	if s.Has("bob") {
		t.Fatal("vault of the deleted account kept")
	}
	if _, err := os.Stat(s.file("bob")); !os.IsNotExist(err) {
		t.Fatal("vault file kept")
	}
	v := s.Get("alice", t0.Add(2*time.Hour))
	if len(v.Trusted) != 0 || v.Requests[0].State != Removed {
		t.Fatalf("deleted account still trusted: %+v", v)
	}
	// A new bob gets nothing.
	if n := s.Tick(t0.Add(48 * time.Hour)); len(n) != 0 {
		t.Fatalf("tick: %+v", n)
	}
	if len(s.SharedWith("bob", t0)) != 0 {
		t.Fatal("new bob sees alice's vault")
	}

	// Import into another NAS: added when missing, never overwriting,
	// running requests closed, bad entries dropped.
	_ = s.SetTrusted("alice", "carl", 24, t0)
	_, _ = s.PutEntry("alice", Entry{Kind: KindContact, Title: "Maman"}, t0)
	_, _, _ = s.Ask("alice", "carl", "", t0)
	all := s.All()
	if len(all) != 1 || all[0].Owner != "alice" {
		t.Fatalf("all: %+v", all)
	}
	all[0].Entries = append(all[0].Entries, Entry{ID: "x", Kind: KindAccount, Title: "Banque", Notes: "password: x"})
	other, _ := Open(filepath.Join(filepath.Dir(dir), "other"))
	if err := other.Import(all[0], t0); err != nil {
		t.Fatal(err)
	}
	got := other.Get("alice", t0)
	if len(got.Entries) != 1 || len(got.Trusted) != 1 || got.Requests[len(got.Requests)-1].State != Closed {
		t.Fatalf("imported: %+v", got)
	}
	_, _ = other.PutEntry("alice", Entry{Kind: KindContact, Title: "Papa"}, t0)
	if err := other.Import(all[0], t0); err != nil || len(other.Get("alice", t0).Entries) != 2 {
		t.Fatal("import overwrote a vault")
	}
}
