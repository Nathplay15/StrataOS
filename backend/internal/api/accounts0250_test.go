package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

// pairApp is POST /api/mobile/pair as the Android or desktop app sends it.
func pairApp(s *Server, lang string, body map[string]any) (int, map[string]any) {
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "https://"+testHost+"/api/mobile/pair", strings.NewReader(string(b)))
	r.RemoteAddr = "192.0.2.51:40000"
	r.Header.Set("Content-Type", "application/json")
	if lang != "" {
		r.Header.Set("Accept-Language", lang)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func deviceCount(s *Server, name string) (n int) {
	s.store.Read(func(st *store.State) { n = len(st.User(name).MobileDevices) })
	return n
}

// A password change is due (asked by an administrator, or expired): no new
// app or computer is paired with the old password (nor with a pairing code),
// devices paired before keep working, and the change on the web opens
// pairing again.
func TestPairingRefusedWhilePasswordChangeDue(t *testing.T) {
	s, admin, _ := accountsServer(t)
	s.mobileRoutes()
	s.tokenRoutes()
	hash, _ := hashPassword("Alice-Pass-1")
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user", PasswordHash: hash, PasswordChanged: time.Now()})
		return nil
	})
	pair := map[string]any{"username": "alice", "password": "Alice-Pass-1", "deviceName": "Phone", "app": "android"}
	// Nothing due: pairing works (and gives a device that must keep working).
	code, out := pairApp(s, "", pair)
	if code != 200 || out["token"] == nil {
		t.Fatalf("pairing: %d %v", code, out)
	}
	oldTok := out["token"].(string)

	_ = s.store.Update(func(st *store.State) error {
		st.User("alice").MustChangePassword = true
		return nil
	})
	code, out = pairApp(s, "", pair)
	if code != 403 || out["passwordChange"] != "required" || out["error"] != errPasswordChangeApp {
		t.Fatalf("pairing with a change due: %d %v", code, out)
	}
	if out["token"] != nil || deviceCount(s, "alice") != 1 {
		t.Fatalf("a device was added: %v", out)
	}
	// The apps send their language: the message comes in it.
	if code, out := pairApp(s, "fr-FR,fr;q=0.9", pair); code != 403 || !strings.Contains(out["error"].(string), "interface web") {
		t.Fatalf("french: %d %v", code, out)
	}
	// A wrong password still says only that (the state is not revealed).
	bad := map[string]any{"username": "alice", "password": "Wrong-Pass-1", "deviceName": "Phone"}
	if code, out := pairApp(s, "", bad); code != 401 || out["passwordChange"] != nil {
		t.Fatalf("wrong password: %d %v", code, out)
	}
	// A pairing code (made before the change was asked) is refused too.
	if code, out := pairApp(s, "", map[string]any{"pairingCode": mobilePairing.create("alice"), "deviceName": "Laptop", "kind": "desktop"}); code != 403 || out["passwordChange"] != "required" {
		t.Fatalf("pairing code: %d %v", code, out)
	}
	// The device paired before keeps working: its token is not the password.
	r := httptest.NewRequest("GET", "https://"+testHost+"/api/mobile/info", nil)
	r.RemoteAddr = "192.0.2.51:40000"
	r.Header.Set("Authorization", "Bearer "+oldTok)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("paired device: %d %s", w.Code, w.Body.String())
	}
	// The web session can neither make a pairing code nor an API token.
	alice := albumClient(t, s, "alice", "user")
	for _, p := range []string{"/api/me/devices/pairing", "/api/me/tokens"} {
		if code, out := alice.do("POST", p, map[string]any{"password": "Alice-Pass-1", "name": "ci", "scopes": []string{"read"}}); code != 403 || out["passwordChange"] != "required" {
			t.Fatalf("%s: %d %v", p, code, out)
		}
	}
	// Changed on the web: pairing works again, with the new password only.
	if code, out := alice.do("POST", "/api/me/password", map[string]any{"current": "Alice-Pass-1", "new": "Alice-Own-2026"}); code != 200 {
		t.Fatalf("change: %d %v", code, out)
	}
	pair["password"] = "Alice-Own-2026"
	if code, out := pairApp(s, "", pair); code != 200 || out["token"] == nil {
		t.Fatalf("after the change: %d %v", code, out)
	}

	// Expired (password expiry): the same, with the reason "expired".
	if code, out := admin.do("PUT", "/api/accounts/password-policy", map[string]any{"expiryDays": 30, "warnDays": 7}); code != 200 {
		t.Fatalf("policy: %d %v", code, out)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Settings.PasswordPolicy.ExpirySince = time.Now().Add(-40 * 24 * time.Hour)
		st.User("alice").PasswordChanged = time.Now().Add(-40 * 24 * time.Hour)
		return nil
	})
	n := deviceCount(s, "alice")
	if code, out := pairApp(s, "", pair); code != 403 || out["passwordChange"] != "expired" {
		t.Fatalf("expired: %d %v", code, out)
	}
	if deviceCount(s, "alice") != n {
		t.Fatal("a device was added with an expired password")
	}
	// Another account is not affected.
	_ = s.store.Update(func(st *store.State) error {
		st.User("admin").PasswordChanged = time.Now()
		return nil
	})
	if code, out := pairApp(s, "", map[string]any{"username": "admin", "password": "Strata-Test-2026", "deviceName": "Tablet"}); code != http.StatusOK {
		t.Fatalf("admin: %d %v", code, out)
	}
}
