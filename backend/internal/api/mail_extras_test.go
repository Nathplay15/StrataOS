package api

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/mail"
	"strataos/internal/store"
)

func TestMailVacation(t *testing.T) {
	s, admin, alice := mailServer(t)
	body := map[string]any{"enabled": true, "start": "2026-12-24", "end": "2027-01-02", "subject": "Away", "message": "Back on the 3rd."}
	// No mailbox (the mail server is off): nothing to set.
	if code, _ := alice.do("PUT", "/api/me/mail/vacation", body); code != http.StatusNotFound {
		t.Errorf("without a mailbox: %d", code)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Mail = store.Mail{Enabled: true, Hostname: "mail.example.com", Domains: []store.MailDomain{{Name: "example.com"}},
			Accounts: []store.MailAccount{{User: "alice"}}}
		return nil
	})
	// The administrator has no mailbox here: 404 too.
	if code, _ := admin.do("PUT", "/api/me/mail/vacation", body); code != http.StatusNotFound {
		t.Errorf("admin without a mailbox: %d", code)
	}
	if code, out := alice.do("PUT", "/api/me/mail/vacation", map[string]any{"enabled": true, "message": ""}); code != http.StatusBadRequest {
		t.Errorf("empty message: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/me/mail/vacation", body); code != 200 || out["enabled"] != true {
		t.Fatalf("set: %d %v", code, out)
	}
	var c store.Mail
	s.store.Read(func(st *store.State) { c = st.Mail })
	if v := c.Vacations["alice"]; !v.Enabled || v.End != "2027-01-02" || len(c.Vacations) != 1 {
		t.Fatalf("stored: %+v", c.Vacations)
	}
	code, out := alice.do("GET", "/api/me/mail", nil)
	vac, _ := out["vacation"].(map[string]any)
	if code != 200 || vac["message"] != "Back on the 3rd." || vac["state"] == "" {
		t.Errorf("read back: %d %v", code, out)
	}
	// The administrators' page never shows it, and saving it keeps it.
	if strings.Contains(admin.req("GET", "/api/mail", nil).Body.String(), "Back on the 3rd.") {
		t.Error("the administrators' page shows an account's reply")
	}
	put := map[string]any{"domains": []map[string]any{{"name": "example.com"}}, "accounts": []map[string]any{{"user": "alice"}},
		"vacations": map[string]any{"alice": map[string]any{"enabled": false, "message": "hijacked"}}, "oldCopy": "/etc"}
	if code, out := admin.do("PUT", "/api/mail", put); code != 200 {
		t.Fatalf("admin PUT: %d %v", code, out)
	}
	s.store.Read(func(st *store.State) { c = st.Mail })
	if c.Vacations["alice"].Message != "Back on the 3rd." || c.OldCopy != "" {
		t.Errorf("the page changed what it does not own: %+v %q", c.Vacations, c.OldCopy)
	}
	// Cleared when saved off and empty.
	if code, out := alice.do("PUT", "/api/me/mail/vacation", map[string]any{"enabled": false}); code != 200 {
		t.Error("turn off", code, out)
	}
	s.store.Read(func(st *store.State) { c = st.Mail })
	if _, ok := c.Vacations["alice"]; ok {
		t.Error("an empty reply stays")
	}
	// A user cannot reach another account's reply: there is no such route.
	if code, _ := alice.do("PUT", "/api/users/admin/mail/vacation", body); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Errorf("other account: %d", code)
	}
}

func TestMailVacationScripts(t *testing.T) {
	c := store.Mail{Domains: []store.MailDomain{{Name: "example.com"}},
		Aliases: []store.MailAlias{{Address: "family@example.com", To: []string{"alice"}}},
		Vacations: map[string]store.MailVacation{
			"alice": {Enabled: true, Message: "Away"},
			"bob":   {Enabled: false, Message: "Old"},
		}}
	got := mailVacationScripts(c, time.Now())
	if len(got) != 1 || !strings.Contains(got["alice"], `:addresses ["alice@example.com", "family@example.com"]`) {
		t.Errorf("%v", got)
	}
}

func TestMailFirewallButton(t *testing.T) {
	_, admin, alice := mailServer(t)
	if code, _ := alice.do("POST", "/api/mail/firewall", map[string]any{"open": true}); code != http.StatusForbidden {
		t.Errorf("a user opens ports: %d", code)
	}
	// The NAS firewall is off: nothing to open.
	if code, _ := admin.do("POST", "/api/mail/firewall", map[string]any{"open": true}); code != http.StatusBadRequest {
		t.Errorf("firewall off: %d", code)
	}
	// Closing with no rule changes nothing.
	if code, _ := admin.do("POST", "/api/mail/firewall", map[string]any{"open": false}); code != 200 {
		t.Errorf("close without a rule: %d", code)
	}
	code, out := admin.do("GET", "/api/mail", nil)
	if code != 200 || out["firewallOpen"] != false || out["moving"] != false {
		t.Errorf("GET: %d %v", code, out)
	}
}

func TestMailMoveRefusals(t *testing.T) {
	s, admin, alice := mailServer(t)
	old := pathOnVolumeFn
	pathOnVolumeFn = func(*Server, string) bool { return true }
	t.Cleanup(func() { pathOnVolumeFn = old })
	if code, _ := alice.do("POST", "/api/mail/move", map[string]any{"volume": "/srv/strata/b"}); code != http.StatusForbidden {
		t.Errorf("a user moves the mail: %d", code)
	}
	if code, _ := admin.do("POST", "/api/mail/move", map[string]any{"volume": "/etc"}); code != http.StatusBadRequest {
		t.Errorf("outside the volumes: %d", code)
	}
	dir := t.TempDir()
	_ = s.store.Update(func(st *store.State) error { st.Mail.Volume = dir; return nil })
	if code, out := admin.do("POST", "/api/mail/move", map[string]any{"volume": "/srv/strata/b"}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "no mail to move") {
		t.Errorf("no mail yet: %d %v", code, out)
	}
	if code, _ := admin.do("DELETE", "/api/mail/old-copy", nil); code != http.StatusNotFound {
		t.Errorf("no old copy: %d", code)
	}
	// While a move runs, the settings wait.
	mailMoving.Store(true)
	defer mailMoving.Store(false)
	if code, _ := admin.do("PUT", "/api/mail", map[string]any{"domains": []map[string]any{{"name": "example.com"}}}); code != http.StatusConflict {
		t.Errorf("saved during a move: %d", code)
	}
}

func TestMailMoveCopies(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync missing")
	}
	s, _, _ := mailServer(t)
	a, b := t.TempDir(), t.TempDir()
	from := filepath.Join(a, mail.Folder)
	_ = os.MkdirAll(filepath.Join(from, "alice", "Maildir", "cur"), 0o700)
	_ = os.WriteFile(filepath.Join(from, "alice", "Maildir", "cur", "1.eml"), []byte("Subject: hi\r\n\r\nhello\r\n"), 0o600)
	_ = s.store.Update(func(st *store.State) error { st.Mail.Volume = a; return nil })
	mailMoving.Store(true)
	snap := s.jobs.Start("mail", "move", "admin", func(ctx context.Context, j *jobs.Job) error { return s.mailMove(ctx, b, j) })
	for i := 0; i < 200 && s.jobs.Running(snap.ID); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	got, _ := s.jobs.Get(snap.ID)
	if got.Status != jobs.Success {
		t.Fatalf("move: %s %s\n%s", got.Status, got.Error, got.Log)
	}
	if mailMoving.Load() {
		t.Error("still moving")
	}
	var c store.Mail
	s.store.Read(func(st *store.State) { c = st.Mail })
	if c.Volume != b || c.OldCopy != filepath.Join(a, mail.OldFolder) {
		t.Errorf("switched: %+v", c)
	}
	if data, err := os.ReadFile(filepath.Join(b, mail.Folder, "alice", "Maildir", "cur", "1.eml")); err != nil || !strings.Contains(string(data), "hello") {
		t.Error("the message is not on the new volume")
	}
	if _, err := os.Stat(filepath.Join(c.OldCopy, "alice", "Maildir", "cur", "1.eml")); err != nil {
		t.Error("the old copy must stay until deleted")
	}
	if _, err := os.Stat(from); err == nil {
		t.Error("the old folder keeps its name: it would be taken for mail")
	}
	if !strings.HasPrefix(mailOldName(a), filepath.Join(a, mail.OldFolder)+"-") {
		t.Error("a second old copy gets another name")
	}
	// Only a folder named like an old copy under the volumes is deleted.
	if mailOldCopyOK(c.OldCopy) || !mailOldCopyOK("/srv/strata/tank/.strata-mail.old") || mailOldCopyOK("/srv/strata/tank") {
		t.Error("mailOldCopyOK")
	}
}
