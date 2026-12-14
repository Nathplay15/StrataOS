package api

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// Parallel requests on one session: refreshRole mutates the session it was
// handed while other requests read theirs and saveLocked marshals the map.
// sessions.get must hand out copies (run with -race).
func TestSessionsGetCopies(t *testing.T) {
	s := newSessions("")
	tok := s.create("alice", "admin", "192.168.1.2", time.Hour)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				ss := s.get(tok)
				if ss == nil {
					t.Error("session lost")
					return
				}
				ss.Role = "user"
				ss.RoleAt = time.Now()
				_ = s.list("")
				if j%10 == 0 {
					s.create("bob", "user", "192.168.1.3", time.Hour)
				}
			}
		}()
	}
	wg.Wait()
	if ss := s.get(tok); ss == nil || ss.Role != "admin" {
		t.Errorf("stored session mutated through a copy: %+v", ss)
	}
}

func TestCookieSecure(t *testing.T) {
	for _, c := range []struct {
		remote, proto string
		tls, want     bool
	}{
		{"192.168.1.2:1234", "", false, false},      // plain HTTP local: user's choice
		{"192.168.1.2:1234", "https", false, true},  // local reverse proxy
		{"127.0.0.1:1234", "https", false, true},    // Cloudflare Tunnel
		{"100.64.0.5:1234", "https", false, true},   // tailnet proxy
		{"203.0.113.9:1234", "https", false, false}, // public peer: header not trusted
		{"203.0.113.9:1234", "", true, true},        // direct TLS
		{"192.168.1.2:1234", "http", false, false},  // proxy says plain HTTP
	} {
		r := httptest.NewRequest(http.MethodGet, "http://nas/", nil)
		r.RemoteAddr = c.remote
		if c.proto != "" {
			r.Header.Set("X-Forwarded-Proto", c.proto)
		}
		if c.tls {
			r = httptest.NewRequest(http.MethodGet, "https://nas/", nil)
			r.RemoteAddr = c.remote
		}
		if got := cookieSecure(r); got != c.want {
			t.Errorf("remote=%s proto=%q tls=%v: cookieSecure=%v, want %v", c.remote, c.proto, c.tls, got, c.want)
		}
	}
}
