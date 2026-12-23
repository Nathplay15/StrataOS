package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/emergency"
	"strataos/internal/i18n"
	"strataos/internal/store"
)

func emergencyServer(t *testing.T) (*Server, map[string]*jarClient, *time.Time) {
	t.Helper()
	s := newTestServer(t)
	s.emergencyRoutes()
	s.uiRoutes()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	old := emergencyNow
	emergencyNow = func() time.Time { return now }
	t.Cleanup(func() { emergencyNow = old })
	hash, _ := hashPassword("Alice-Pass-1")
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user", FullName: "Alice Martin", PasswordHash: hash})
		for _, u := range []string{"bob", "carl"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		st.Users = append(st.Users, &store.User{Username: "dora", Role: "user", Disabled: true})
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		return nil
	})
	c := map[string]*jarClient{}
	for _, u := range []string{"alice", "bob", "carl"} {
		c[u] = albumClient(t, s, u, "user")
	}
	c["admin"] = albumClient(t, s, "admin", "admin")
	return s, c, &now
}

func TestEmergencyVault(t *testing.T) {
	s, c, now := emergencyServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	code, e := alice.do("POST", "/api/emergency/entries", map[string]any{"kind": "health", "title": "Groupe sanguin", "notes": "O négatif"})
	if code != http.StatusOK {
		t.Fatalf("add: %d %v", code, e)
	}
	id := e["id"].(string)
	// Passwords are refused.
	if code, out := alice.do("POST", "/api/emergency/entries", map[string]any{"kind": "account", "title": "Banque", "notes": "mot de passe : Soleil"}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "Passwords") {
		t.Fatalf("password accepted: %d %v", code, out)
	}
	// A document must be a file its owner can open.
	if code, _ := alice.do("POST", "/api/emergency/entries", map[string]any{"kind": "document", "title": "x", "path": "/srv/strata/nowhere/x.pdf"}); code != http.StatusBadRequest {
		t.Fatalf("unreadable document: %d", code)
	}
	if code, _ := alice.do("POST", "/api/emergency/entries", map[string]any{"kind": "document", "title": "x", "path": "/etc/shadow"}); code != http.StatusBadRequest {
		t.Fatalf("system file: %d", code)
	}

	// Nobody else reads or changes it, not even an administrator.
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		if code, _ := cl.do("GET", "/api/emergency/shared/alice", nil); code != http.StatusNotFound {
			t.Errorf("%s reads alice's vault: %d", name, code)
		}
		if code, _ := cl.do("PUT", "/api/emergency/entries/"+id, map[string]any{"kind": "health", "title": "pwned"}); code != http.StatusNotFound {
			t.Errorf("%s changes alice's entry: %d", name, code)
		}
		if code, _ := cl.do("DELETE", "/api/emergency/entries/"+id, nil); code != http.StatusNotFound {
			t.Errorf("%s deletes alice's entry: %d", name, code)
		}
		if code, _ := cl.do("POST", "/api/emergency/shared/alice/request", nil); code != http.StatusNotFound {
			t.Errorf("%s asks without trust: %d", name, code)
		}
		if w := cl.req("GET", "/api/emergency/files/alice/"+id, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s gets a file: %d", name, w.Code)
		}
		_, ov := cl.do("GET", "/api/emergency", nil)
		if v := ov["vault"].(map[string]any); len(v["entries"].([]any)) != 0 {
			t.Errorf("%s sees entries: %v", name, v)
		}
	}
	// Same answer for a vault that does not exist.
	if code, out := bob.do("GET", "/api/emergency/shared/nobody", nil); code != http.StatusNotFound || !strings.Contains(out["error"].(string), "No emergency vault") {
		t.Fatalf("missing vault: %d %v", code, out)
	}

	// Trusting needs the password; not oneself, not a disabled account.
	if code, _ := alice.do("PUT", "/api/emergency/trusted/bob", map[string]any{"delayHours": 48, "password": "wrong"}); code != http.StatusBadRequest {
		t.Fatalf("trusted without the password: %d", code)
	}
	for _, who := range []string{"alice", "dora", "ghost"} {
		if code, _ := alice.do("PUT", "/api/emergency/trusted/"+who, map[string]any{"delayHours": 48, "password": "Alice-Pass-1"}); code != http.StatusBadRequest {
			t.Fatalf("trusted %s: %d", who, code)
		}
	}
	if code, _ := alice.do("PUT", "/api/emergency/trusted/bob", map[string]any{"delayHours": 2, "password": "Alice-Pass-1"}); code != http.StatusBadRequest {
		t.Fatalf("2 hours delay: %d", code)
	}
	if code, out := alice.do("PUT", "/api/emergency/trusted/bob", map[string]any{"delayHours": 48, "password": "Alice-Pass-1"}); code != http.StatusOK {
		t.Fatalf("trust bob: %d %v", code, out)
	}

	// Bob sees the vault offered, without content; carl does not.
	_, ov := bob.do("GET", "/api/emergency", nil)
	sh := ov["shared"].([]any)
	if len(sh) != 1 || sh[0].(map[string]any)["name"] != "Alice Martin" || sh[0].(map[string]any)["request"] != nil {
		t.Fatalf("bob's shared list: %v", sh)
	}
	if _, ov := carl.do("GET", "/api/emergency", nil); len(ov["shared"].([]any)) != 0 {
		t.Fatal("carl sees alice's vault")
	}
	if code, _ := bob.do("GET", "/api/emergency/shared/alice", nil); code != http.StatusForbidden {
		t.Fatalf("bob reads before asking: %d", code)
	}
	// Bob asks; a second request waits for the first.
	code, rq := bob.do("POST", "/api/emergency/shared/alice/request", map[string]any{"reason": "Alice est à l'hôpital"})
	if code != http.StatusOK {
		t.Fatalf("ask: %d %v", code, rq)
	}
	if code, _ := bob.do("POST", "/api/emergency/shared/alice/request", nil); code != http.StatusConflict {
		t.Fatalf("second ask: %d", code)
	}
	// Bob cannot answer his own request; only alice can.
	rid := rq["id"].(string)
	for _, cl := range []*jarClient{bob, carl, admin} {
		if code, _ := cl.do("POST", "/api/emergency/requests/"+rid+"/approve", map[string]any{"password": "x"}); code == http.StatusOK {
			t.Fatal("approved by someone else")
		}
		if code, _ := cl.do("POST", "/api/emergency/requests/"+rid+"/deny", nil); code == http.StatusOK {
			t.Fatal("denied by someone else")
		}
	}
	*now = now.Add(47 * time.Hour)
	if code, _ := bob.do("GET", "/api/emergency/shared/alice", nil); code != http.StatusForbidden {
		t.Fatalf("bob reads before the delay: %d", code)
	}
	// Alice refuses: closed, no new request for a day.
	if code, _ := alice.do("POST", "/api/emergency/requests/"+rid+"/deny", nil); code != http.StatusOK {
		t.Fatalf("deny: %d", code)
	}
	*now = now.Add(2 * time.Hour)
	if code, _ := bob.do("GET", "/api/emergency/shared/alice", nil); code != http.StatusForbidden {
		t.Fatalf("bob reads after the refusal: %d", code)
	}
	if code, _ := bob.do("POST", "/api/emergency/shared/alice/request", nil); code != http.StatusTooManyRequests {
		t.Fatalf("ask in the cooldown: %d", code)
	}
	*now = now.Add(24 * time.Hour)
	_, rq = bob.do("POST", "/api/emergency/shared/alice/request", nil)
	rid = rq["id"].(string)
	// Opening at once needs alice's password.
	if code, _ := alice.do("POST", "/api/emergency/requests/"+rid+"/approve", map[string]any{"password": "nope"}); code != http.StatusBadRequest {
		t.Fatalf("approve without the password: %d", code)
	}
	if code, _ := alice.do("POST", "/api/emergency/requests/"+rid+"/approve", map[string]any{"password": "Alice-Pass-1"}); code != http.StatusOK {
		t.Fatalf("approve: %d", code)
	}
	code, v := bob.do("GET", "/api/emergency/shared/alice", nil)
	if code != http.StatusOK || len(v["entries"].([]any)) != 1 || v["journal"] != nil || v["trusted"] != nil || v["requests"] != nil {
		t.Fatalf("bob reads: %d %v", code, v)
	}
	// Read only for bob.
	if code, _ := bob.do("PUT", "/api/emergency/entries/"+id, map[string]any{"kind": "health", "title": "pwned"}); code != http.StatusNotFound {
		t.Fatalf("bob changes an entry: %d", code)
	}
	// The journal tells alice.
	_, ov = alice.do("GET", "/api/emergency", nil)
	j := ov["vault"].(map[string]any)["journal"].([]any)
	if j[0].(map[string]any)["what"] != "viewed" || j[0].(map[string]any)["by"] != "bob" {
		t.Fatalf("journal: %v", j[0])
	}
	// Alice takes bob out: closed at once.
	if code, _ := alice.do("DELETE", "/api/emergency/trusted/bob", nil); code != http.StatusOK {
		t.Fatalf("untrust: %d", code)
	}
	if code, _ := bob.do("GET", "/api/emergency/shared/alice", nil); code != http.StatusNotFound {
		t.Fatalf("bob reads after removal: %d", code)
	}

	// Turned off: refused for everyone, hidden from the menus; data kept.
	if code, _ := alice.do("PUT", "/api/emergency/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("settings by a user: %d", code)
	}
	if code, _ := admin.do("PUT", "/api/emergency/settings", map[string]any{"off": true}); code != http.StatusOK {
		t.Fatalf("turn off: %d", code)
	}
	if code, _ := alice.do("GET", "/api/emergency", nil); code != http.StatusForbidden {
		t.Fatalf("off: %d", code)
	}
	if _, ui := alice.do("GET", "/api/ui", nil); len(ui["appsOff"].([]any)) != 1 {
		t.Fatalf("appsOff: %v", ui["appsOff"])
	}
	_, set := admin.do("PUT", "/api/emergency/settings", map[string]any{"off": false})
	if set["vaults"].(float64) != 1 {
		t.Fatalf("settings: %v", set)
	}
	if _, ov := alice.do("GET", "/api/emergency", nil); len(ov["vault"].(map[string]any)["entries"].([]any)) != 1 {
		t.Fatal("vault lost")
	}
	_ = s
}

func TestEmergencyDelayOpensAndUserGone(t *testing.T) {
	s, c, now := emergencyServer(t)
	alice, bob := c["alice"], c["bob"]
	_, _ = alice.do("POST", "/api/emergency/entries", map[string]any{"kind": "contact", "title": "Maman", "phone": "06 12 34 56 78"})
	_, _ = alice.do("PUT", "/api/emergency/trusted/bob", map[string]any{"delayHours": 12, "password": "Alice-Pass-1"})
	if code, _ := bob.do("POST", "/api/emergency/shared/alice/request", nil); code != http.StatusOK {
		t.Fatal("ask")
	}
	*now = now.Add(12 * time.Hour)
	// Alice did nothing: the delay ran out, bob reads.
	if code, v := bob.do("GET", "/api/emergency/shared/alice", nil); code != http.StatusOK || v["until"] == nil {
		t.Fatalf("after the delay: %d %v", code, v)
	}
	// Bob ends his access himself.
	if code, _ := bob.do("POST", "/api/emergency/shared/alice/withdraw", nil); code != http.StatusOK {
		t.Fatal("withdraw")
	}
	if code, _ := bob.do("GET", "/api/emergency/shared/alice", nil); code != http.StatusForbidden {
		t.Fatal("still open after withdraw")
	}
	// Bob's account deleted and made again: the new bob gets nothing.
	s.emergencyUserGone("bob")
	if _, ov := bob.do("GET", "/api/emergency", nil); len(ov["shared"].([]any)) != 0 {
		t.Fatal("new bob is trusted")
	}
	if code, _ := bob.do("POST", "/api/emergency/shared/alice/request", nil); code != http.StatusNotFound {
		t.Fatal("new bob can ask")
	}
	// Alice's account deleted: her vault goes.
	s.emergencyUserGone("alice")
	db, _ := s.emergencyDB()
	if db.Has("alice") {
		t.Fatal("vault of a deleted account kept")
	}
}

// The vaults go into the configuration backup in its encrypted part only,
// and a restore adds them where missing.
func TestEmergencyConfigBackup(t *testing.T) {
	s, c, _ := emergencyServer(t)
	_, _ = c["alice"].do("POST", "/api/emergency/entries", map[string]any{"kind": "instruction", "title": "Chat", "notes": "MARQUE-SECRETE nourrir le chat"})
	plain, err := s.exportConfig(false, "")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(plain)
	if strings.Contains(string(b), "MARQUE-SECRETE") {
		t.Fatal("vault in the plain export")
	}
	d, err := s.exportConfig(true, "phrase-de-passe-1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(d)
	if strings.Contains(string(b), "MARQUE-SECRETE") {
		t.Fatal("vault in clear in the export")
	}
	var sec confbackup.Secrets
	if err := d.Secrets.Open("phrase-de-passe-1", &sec); err != nil {
		t.Fatal(err)
	}
	if len(sec.Emergency) != 1 || sec.Emergency[0].Owner != "alice" {
		t.Fatalf("secrets: %+v", sec.Emergency)
	}
	// Another NAS with alice: the vault is to be created there.
	s2, _, _ := emergencyServer(t)
	p := s2.emergencyPlan(sec.Emergency, nil)
	if len(p.Items) != 1 || p.Items[0].Action != confbackup.Create {
		t.Fatalf("plan: %+v", p)
	}
	db, _ := s2.emergencyDB()
	if err := db.Import(sec.Emergency[0], emergencyNow()); err != nil || len(db.Get("alice", emergencyNow()).Entries) != 1 {
		t.Fatalf("import: %v", err)
	}
	if p := s2.emergencyPlan(sec.Emergency, nil); p.Items[0].Action != confbackup.Same {
		t.Fatalf("plan after import: %+v", p)
	}
}

// Every notice has a text, translated in the languages of the NAS.
func TestEmergencyNoticeTexts(t *testing.T) {
	for _, what := range []string{"requested", "withdrawn", "opened", "approved", emergency.Denied, emergency.Closed, "removed", "viewed"} {
		for _, to := range []string{"alice", "bob"} {
			key, _ := emergencyMessage(emergency.Notice{Owner: "alice", To: to, By: "bob", What: what})
			if key == "" {
				t.Fatalf("%s: no text", what)
			}
			if fr := i18n.Key("fr", key, "Bob", "2026-12-24 10:00"); fr == key || !strings.Contains(fr, "Bob") || !strings.Contains(fr, "coffre") {
				t.Errorf("%s in French: %q", what, fr)
			}
		}
	}
	if i18n.T("de", "Emergency vault") != "Notfalltresor" {
		t.Error("subject not translated")
	}
}
