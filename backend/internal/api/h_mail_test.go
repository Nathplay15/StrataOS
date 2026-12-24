package api

import (
	"net/http"
	"strings"
	"testing"

	"strataos/internal/confbackup"
	"strataos/internal/store"
)

func mailServer(t *testing.T) (*Server, *jarClient, *jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.mailRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"}, &store.User{Username: "alice", Role: "user"},
			&store.User{Username: "dora", Role: "user", Source: "ldap"})
		return nil
	})
	return s, albumClient(t, s, "admin", "admin"), albumClient(t, s, "alice", "user")
}

func TestMailSettingsKeepSecrets(t *testing.T) {
	s, admin, alice := mailServer(t)
	if code, _ := alice.do("GET", "/api/mail", nil); code != http.StatusForbidden {
		t.Errorf("a user reads the mail settings: %d", code)
	}
	body := map[string]any{
		"domains":  []map[string]any{{"name": "example.com"}},
		"accounts": []map[string]any{{"user": "alice"}, {"user": "admin"}},
		"aliases":  []map[string]any{{"address": "family@example.com", "to": []string{"alice", "admin"}}},
		"relay":    map[string]any{"host": "smtp.example.net", "port": 587, "user": "me", "password": "secret"},
	}
	if code, out := admin.do("PUT", "/api/mail", body); code != 200 {
		t.Fatalf("PUT: %d %v", code, out)
	}
	var c store.Mail
	s.store.Read(func(st *store.State) { c = st.Mail })
	key := c.Domains[0].DKIMKey
	if !strings.Contains(key, "PRIVATE KEY") || c.Hostname != "mail.example.com" || c.Relay.Password != "secret" {
		t.Fatalf("saved: %+v", c)
	}
	code, out := admin.do("GET", "/api/mail", nil)
	cfg, _ := out["config"].(map[string]any)
	if code != 200 || strings.Contains(admin.req("GET", "/api/mail", nil).Body.String(), "PRIVATE KEY") || cfg["relay"].(map[string]any)["password"] != mailMask {
		t.Fatalf("GET leaks a secret: %d %v", code, cfg)
	}
	// The page sends back what it got: the key and the password stay.
	body["relay"] = map[string]any{"host": "smtp.example.net", "port": 587, "user": "me", "password": mailMask}
	if code, out := admin.do("PUT", "/api/mail", body); code != 200 {
		t.Fatalf("PUT again: %d %v", code, out)
	}
	s.store.Read(func(st *store.State) { c = st.Mail })
	if c.Domains[0].DKIMKey != key || c.Relay.Password != "secret" {
		t.Error("the DKIM key or the relay password changed")
	}
	// Another relay server needs its password typed again.
	body["relay"] = map[string]any{"host": "smtp.other.net", "user": "me", "password": mailMask}
	if code, _ := admin.do("PUT", "/api/mail", body); code != http.StatusBadRequest {
		t.Errorf("masked password for another relay: %d", code)
	}
	// Directory accounts get no mailbox; turning on needs the packages.
	body["relay"] = map[string]any{}
	body["accounts"] = []map[string]any{{"user": "dora"}}
	if code, _ := admin.do("PUT", "/api/mail", body); code != http.StatusBadRequest {
		t.Errorf("directory account accepted: %d", code)
	}
	delete(body, "accounts")
	body["enabled"] = true
	if code, _ := admin.do("PUT", "/api/mail", body); code != http.StatusBadRequest {
		t.Errorf("turned on without the packages: %d", code)
	}
	// A new DKIM key on request.
	if code, _ := admin.do("POST", "/api/mail/domains/example.com/dkim", nil); code != 200 {
		t.Errorf("new key: %d", code)
	}
	s.store.Read(func(st *store.State) { c = st.Mail })
	if c.Domains[0].DKIMKey == key {
		t.Error("the DKIM key did not change")
	}
	if code, _ := admin.do("POST", "/api/mail/domains/other.org/dkim", nil); code != http.StatusNotFound {
		t.Errorf("unknown domain: %d", code)
	}
	// The DNS records, unchecked: no outside lookup.
	code, out = admin.do("GET", "/api/mail/dns?ip=192.0.2.10", nil)
	recs, _ := out["records"].([]any)
	if code != 200 || len(recs) < 5 {
		t.Errorf("records: %d %v", code, out)
	}
}

func TestMailForgetsDeletedAccounts(t *testing.T) {
	c := store.Mail{
		Domains:    []store.MailDomain{{Name: "example.com", CatchAll: "gone"}},
		Accounts:   []store.MailAccount{{User: "alice"}, {User: "gone"}},
		Aliases:    []store.MailAlias{{Address: "a@example.com", To: []string{"gone", "alice", "x@y.org"}}},
		Postmaster: "gone",
	}
	mailForget(&c, []string{"alice"})
	if len(c.Accounts) != 1 || strings.Join(c.Aliases[0].To, ",") != "alice,x@y.org" || c.Postmaster != "" || c.Domains[0].CatchAll != "" {
		t.Errorf("%+v", c)
	}
}

func TestMailMe(t *testing.T) {
	s, _, alice := mailServer(t)
	if code, out := alice.do("GET", "/api/me/mail", nil); code != 200 || out["enabled"] != false {
		t.Errorf("off: %d %v", code, out)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Mail = store.Mail{Enabled: true, Hostname: "mail.example.com", Domains: []store.MailDomain{{Name: "example.com"}, {Name: "family.org"}},
			Accounts: []store.MailAccount{{User: "alice"}}, Aliases: []store.MailAlias{{Address: "kids@family.org", To: []string{"alice"}}}}
		return nil
	})
	code, out := alice.do("GET", "/api/me/mail", nil)
	addrs, _ := out["addresses"].([]any)
	aliases, _ := out["aliases"].([]any)
	if code != 200 || out["server"] != "mail.example.com" || len(addrs) != 2 || len(aliases) != 1 {
		t.Errorf("on: %d %v", code, out)
	}
}

func TestMailConfigBackup(t *testing.T) {
	s, _, _ := mailServer(t)
	if s.mailBackup() != nil {
		t.Error("nothing to back up yet")
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Mail = store.Mail{Hostname: "mail.example.com", Domains: []store.MailDomain{{Name: "example.com", DKIMKey: "k"}}}
		return nil
	})
	b := s.mailBackup()
	if b == nil || b.Domains[0].DKIMKey != "k" {
		t.Fatalf("backup: %+v", b)
	}
	if sec := s.mailPlan(b); len(sec.Items) != 1 || sec.Items[0].Action != confbackup.Same {
		t.Errorf("same: %+v", sec)
	}
	other := *b
	other.Aliases = []store.MailAlias{{Address: "a@example.com", To: []string{"x@y.org"}}}
	if sec := s.mailPlan(&other); sec.Items[0].Action != confbackup.Update {
		t.Errorf("update: %+v", sec)
	}
}
