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
	// A tunnel or reverse proxy on the NAS (cloudflared → http://localhost:7070)
	// connects from loopback with the visitor's public address in the
	// forwarding headers: it must pass in every mode. A LAN or Internet peer
	// claiming a forwarded address gains nothing from it.
	fwd := []struct {
		mode, remote, header, value, method string
		want                                bool
	}{
		{"", "127.0.0.1:41000", "Cf-Connecting-Ip", "203.0.113.9", "GET", true},
		{"", "127.0.0.1:41000", "Cf-Connecting-Ip", "203.0.113.9", "POST", true},
		{"local", "[::1]:41000", "X-Forwarded-For", "203.0.113.9", "POST", true},
		{"https", "127.0.0.1:41000", "X-Forwarded-For", "198.51.100.9", "GET", true},
		{"local", "203.0.113.9:5000", "X-Forwarded-For", "127.0.0.1", "GET", false},
		{"local", "203.0.113.9:5000", "X-Forwarded-For", "192.168.1.20", "POST", false},
		{"https", "192.168.1.20:5000", "X-Forwarded-For", "127.0.0.1", "GET", false},
	}
	for _, c := range fwd {
		setMode(c.mode)
		r := httptest.NewRequest(c.method, "http://nas.local:7070/api/settings", nil)
		r.RemoteAddr = c.remote
		r.Header.Set(c.header, c.value)
		w := httptest.NewRecorder()
		if got := s.plainHTTPAllowed(w, r); got != c.want {
			t.Errorf("mode %q peer %s %s: %s %s: got %v, want %v", c.mode, c.remote, c.header, c.value, c.method, got, c.want)
		}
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

// A proxy on the NAS that says the hop before it was plain HTTP
// (X-Forwarded-Proto: http) carried the visitor's request in cleartext: the
// loopback peer is then judged by the forwarded client like any other, so a
// visitor of a plain-HTTP proxy is refused as before 0.18.7, while a tunnel
// (https, or no header) still passes.
func TestPlainHTTPLoopbackProxyOverHTTP(t *testing.T) {
	s := newTestServer(t)
	cases := []struct {
		mode, fwdFor, proto, method string
		want                        bool
	}{
		{"local", "203.0.113.9", "http", "GET", false},
		{"local", "203.0.113.9", "HTTP", "POST", false},
		{"https", "203.0.113.9", "http", "GET", false},
		{"local", "192.168.1.20", "http", "POST", false}, // a private forwarded address is not believed (clientIP)
		{"https", "192.168.1.20", "http", "GET", false},
		{"local", "203.0.113.9", "https", "POST", true}, // tunnel: TLS up to the edge
		{"https", "203.0.113.9", "https", "GET", true},
		{"local", "203.0.113.9", "", "POST", true}, // no claim about the hop
		{"any", "203.0.113.9", "http", "POST", true},
	}
	for _, c := range cases {
		if err := s.store.Update(func(st *store.State) error { st.Settings.WebHTTP = c.mode; return nil }); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(c.method, "http://nas.example:7070/api/settings", nil)
		r.RemoteAddr = "127.0.0.1:41000"
		r.Header.Set("X-Forwarded-For", c.fwdFor)
		if c.proto != "" {
			r.Header.Set("X-Forwarded-Proto", c.proto)
		}
		w := httptest.NewRecorder()
		if got := s.plainHTTPAllowed(w, r); got != c.want {
			t.Errorf("mode %q for %s proto %q %s: got %v, want %v", c.mode, c.fwdFor, c.proto, c.method, got, c.want)
		}
	}
}
