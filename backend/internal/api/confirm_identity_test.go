package api

import (
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

// Handing out a durable way in — API token, S3 key, pairing code, second
// factor — asks for the password again: a signed-in session alone, however
// it was stolen, cannot create a credential that survives it.
func TestConfirmIdentityForCredentials(t *testing.T) {
	s := newTestServer(t)
	s.tokenRoutes()
	s.s3Routes()
	s.mobileRoutes()
	s.twoFactorRoutes()
	hash, _ := hashPassword("Secret-Pass-1")
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users,
			&store.User{Username: "alice", Role: "user", PasswordHash: hash},
			&store.User{Username: "admin", Role: "admin", PasswordHash: hash},
			&store.User{Username: "oidc", Role: "user"}) // no password: identity provider
		return nil
	})
	client := func(user, role string) *jarClient {
		return &jarClient{t: t, s: s, host: testHost,
			jar: map[string]string{cookieName: s.sessions.create(user, role, "192.0.2.9", time.Hour)}}
	}
	alice := client("alice", "user")
	admin := client("admin", "admin")

	cases := []struct {
		name string
		c    *jarClient
		path string
		body map[string]any
	}{
		{"token", alice, "/api/me/tokens", map[string]any{"name": "ci", "scopes": []string{"read"}}},
		{"admin token", admin, "/api/me/tokens", map[string]any{"name": "root", "scopes": []string{"admin"}}},
		{"s3 key", alice, "/api/me/s3/keys", map[string]any{"name": "backup"}},
		{"pairing", alice, "/api/me/devices/pairing", map[string]any{}},
		{"2fa setup", alice, "/api/me/2fa/setup", map[string]any{}},
	}
	for _, tc := range cases {
		if w := tc.c.req("POST", tc.path, tc.body); w.Code != 400 || !strings.Contains(w.Body.String(), "incorrect password") {
			t.Errorf("%s without password: %d %s", tc.name, w.Code, w.Body.String())
		}
		body := map[string]any{"password": "wrong-password"}
		for k, v := range tc.body {
			body[k] = v
		}
		if w := tc.c.req("POST", tc.path, body); w.Code != 400 {
			t.Errorf("%s with a wrong password: %d %s", tc.name, w.Code, w.Body.String())
		}
		body["password"] = "Secret-Pass-1"
		if w := tc.c.req("POST", tc.path, body); w.Code != 200 {
			t.Errorf("%s with the password: %d %s", tc.name, w.Code, w.Body.String())
		}
	}
	// Nothing was created by the refused attempts: one token, one key.
	s.store.Read(func(st *store.State) {
		if u := st.User("alice"); len(u.APITokens) != 1 || len(u.S3Keys) != 1 {
			t.Errorf("alice tokens %d keys %d, want 1 and 1", len(u.APITokens), len(u.S3Keys))
		}
	})

	// An account without a password proves it by a fresh session; an old
	// one must sign in again.
	oidc := client("oidc", "user")
	if w := oidc.req("POST", "/api/me/tokens", map[string]any{"name": "ci", "scopes": []string{"read"}}); w.Code != 200 {
		t.Fatalf("fresh session, no password: %d %s", w.Code, w.Body.String())
	}
	old := s.sessions.add(&session{User: "oidc", Role: "user",
		Created: time.Now().Add(-time.Hour), Expires: time.Now().Add(time.Hour), IP: "192.0.2.9"})
	stale := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: old}}
	if w := stale.req("POST", "/api/me/tokens", map[string]any{"name": "ci2", "scopes": []string{"read"}}); w.Code != 400 ||
		!strings.Contains(w.Body.String(), "sign in again") {
		t.Fatalf("old session, no password: %d %s", w.Code, w.Body.String())
	}
}
