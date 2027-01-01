package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The sign-in, first setup and recovery forms refuse a request another site
// makes a visitor's browser send (a form or a no-cors fetch, which needs no
// preflight): the first setup of a new NAS must not be taken over, nor a
// browser signed in to an account it did not choose.
func TestSignInFormsRefuseCrossSite(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	s.consoleRoutes()
	s.secondFactorRoutes()
	for _, p := range []string{"/api/setup", "/api/login", "/api/login/2fa", "/api/login/recovery/check", "/api/login/recovery/reset"} {
		for _, h := range []map[string]string{
			{"Origin": "http://evil.example"},
			{"Referer": "http://evil.example/page"},
			{}, // neither, nor X-Strata
		} {
			req := httptest.NewRequest("POST", "http://nas.local:7070"+p, strings.NewReader(`{"username":"mallory","password":"Mallory-Pass-1"}`))
			req.Header.Set("Content-Type", "text/plain")
			for k, v := range h {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			s.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %v: %d %s", p, h, rec.Code, rec.Body)
			}
		}
		// The page's own requests still go through.
		req := httptest.NewRequest("POST", "http://nas.local:7070"+p, strings.NewReader(`{}`))
		req.Header.Set("Origin", "http://nas.local:7070")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		if rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "cross-origin") {
			t.Errorf("%s same origin refused: %s", p, rec.Body)
		}
	}
}
