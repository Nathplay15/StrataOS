package api

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The OIDC flow cookie is removed with the Secure flag it was set with.
func TestClearOIDCCookieSecure(t *testing.T) {
	for _, c := range []struct {
		name   string
		tls    bool
		remote string
		proto  string
		want   bool
	}{
		{"direct https", true, "192.0.2.10:5000", "", true},
		{"plain http", false, "192.0.2.10:5000", "", false},
		{"local reverse proxy over https", false, "127.0.0.1:5000", "https", true},
		{"forged header from the LAN", false, "192.0.2.10:5000", "https", false},
	} {
		r := httptest.NewRequest("GET", "/api/login/oidc/x/callback", nil)
		r.Host, r.RemoteAddr = "nas.local:7443", c.remote
		if c.tls {
			r.TLS = &tls.ConnectionState{}
		}
		if c.proto != "" {
			r.Header.Set("X-Forwarded-Proto", c.proto)
		}
		w := httptest.NewRecorder()
		clearOIDCCookie(w, r)
		cs := w.Result().Cookies()
		if len(cs) != 1 || cs[0].Name != oidcCookie || cs[0].MaxAge >= 0 || !cs[0].HttpOnly {
			t.Fatalf("%s: cookie %+v", c.name, cs)
		}
		if cs[0].Secure != c.want {
			t.Errorf("%s: Secure = %v", c.name, cs[0].Secure)
		}
		if cs[0].SameSite != http.SameSiteLaxMode {
			t.Errorf("%s: SameSite = %v", c.name, cs[0].SameSite)
		}
	}
}
