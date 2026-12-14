package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"strataos/internal/store"
)

// The plain-HTTP choice: local by default, HTTPS-only on request, anywhere
// only on explicit opt-in; loopback always passes, and the machine
// endpoints of the NAS's own containers stay reachable from the local
// network in every mode.
func TestPlainHTTPAllowed(t *testing.T) {
	s := newTestServer(t)
	setMode := func(mode string) {
		if err := s.store.Update(func(st *store.State) error { st.Settings.WebHTTP = mode; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		mode, remote, method, path string
		want                       bool
	}{
		{"", "192.168.1.20:5000", "GET", "", true},    // default: LAN HTTP works
		{"local", "10.0.0.5:5000", "GET", "", true},   //
		{"local", "100.64.1.2:5000", "GET", "", true}, // tailnet
		{"local", "203.0.113.9:5000", "GET", "", false},
		{"local", "203.0.113.9:5000", "POST", "", false},
		{"https", "192.168.1.20:5000", "GET", "", false},
		{"https", "127.0.0.1:5000", "POST", "", true}, // internal services
		{"any", "203.0.113.9:5000", "GET", "", true},
		// The NAS's own containers keep their machine endpoints in https mode.
		{"https", "172.17.0.2:5000", "POST", "/api/sso/token", true},
		{"https", "172.17.0.2:5000", "POST", "/api/office/callback", true},
		{"https", "172.17.0.2:5000", "GET", "/metrics", true},
		{"https", "203.0.113.9:5000", "POST", "/api/sso/token", false},
		{"local", "203.0.113.9:5000", "POST", "/api/sso/token", false},
	}
	for _, c := range cases {
		setMode(c.mode)
		path := c.path
		if path == "" {
			path = "/api/settings"
		}
		r := httptest.NewRequest(c.method, "http://nas.local:7070"+path, nil)
		r.RemoteAddr = c.remote
		w := httptest.NewRecorder()
		if got := s.plainHTTPAllowed(w, r); got != c.want {
			t.Errorf("mode %q from %s %s %s: got %v, want %v", c.mode, c.remote, c.method, path, got, c.want)
		}
		if !c.want && c.method == "GET" {
			if loc := w.Header().Get("Location"); loc != "https://nas.local:7443"+path {
				t.Errorf("redirect: %q", loc)
			}
		}
		if !c.want && c.method == "POST" && w.Code != http.StatusForbidden {
			t.Errorf("POST refusal code: %d", w.Code)
		}
	}
}
