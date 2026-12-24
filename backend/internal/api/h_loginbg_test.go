package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"strataos/internal/store"
)

func TestLoginBackground(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	s.loginBackgroundRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"}, &store.User{Username: "bob", Role: "user"})
		return nil
	})
	admin := s.sessions.create("admin", "admin", "192.0.2.1", time.Hour)
	bob := s.sessions.create("bob", "user", "192.0.2.2", time.Hour)
	call := func(method, path, cookie string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://"+testHost+path, bytes.NewReader(body))
		r.Header.Set("Origin", "https://"+testHost)
		r.Header.Set("X-Strata", "1")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	setup := func() map[string]any {
		var out map[string]any
		w := call("GET", "/api/setup", "", nil)
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("setup: %v %s", err, w.Body)
		}
		return out
	}

	if w := call("GET", "/api/login/background", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("no background yet: %d", w.Code)
	}
	if _, ok := setup()["loginBackground"]; ok {
		t.Fatal("version announced without an image")
	}
	// Only an administrator changes it.
	if w := call("PUT", "/api/login/background", "", pngOf(32, 16)); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous upload: %d", w.Code)
	}
	if w := call("PUT", "/api/login/background", bob, pngOf(32, 16)); w.Code != http.StatusForbidden {
		t.Fatalf("user upload: %d", w.Code)
	}
	if w := call("PUT", "/api/login/background", admin, []byte("<svg><script>alert(1)</script></svg>")); w.Code != http.StatusBadRequest {
		t.Fatalf("svg accepted: %d", w.Code)
	}
	if w := call("PUT", "/api/login/background", admin, pngOf(32, 16)); w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	if v, _ := setup()["loginBackground"].(float64); v == 0 {
		t.Fatal("version not announced")
	}
	// Anyone reads it (shown before signing in), always as a plain JPEG.
	w := call("GET", "/api/login/background", "", nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("X-Content-Type-Options") != "nosniff" || http.DetectContentType(w.Body.Bytes()) != "image/jpeg" {
		t.Fatalf("read: %d %v", w.Code, w.Header())
	}
	if w := call("DELETE", "/api/login/background", bob, nil); w.Code != http.StatusForbidden {
		t.Fatalf("user delete: %d", w.Code)
	}
	if w := call("DELETE", "/api/login/background", admin, nil); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := call("GET", "/api/login/background", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("after delete: %d", w.Code)
	}
	if _, ok := setup()["loginBackground"]; ok {
		t.Fatal("version still announced")
	}
}
