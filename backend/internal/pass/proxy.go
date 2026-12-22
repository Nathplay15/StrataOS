package pass

import (
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
)

// Proxy serves the vault over HTTPS (the listener holds the NAS
// certificate) and sends every request to the container's local port.
// Port returns that port, 0 while the vault is off: the proxy then answers
// a plain page instead.
func Proxy(port func() int, unavailable http.Handler) http.Handler {
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			p := port()
			pr.SetURL(&url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(p)})
			pr.Out.Host = pr.In.Host
			// The real client address, for Vaultwarden's rate limits and
			// logs (IP_HEADER=X-Real-IP): set here, never taken from
			// the client.
			ip, _, err := net.SplitHostPort(pr.In.RemoteAddr)
			if err != nil {
				ip = pr.In.RemoteAddr
			}
			pr.Out.Header.Del("X-Real-IP")
			pr.Out.Header.Set("X-Real-IP", ip)
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Proto", "https")
			StripNASCookies(pr.Out.Header)
		},
		// Nor can the vault set (and so replace) a cookie of the NAS.
		ModifyResponse: func(resp *http.Response) error {
			var keep []string
			for _, c := range resp.Header.Values("Set-Cookie") {
				name, _, _ := strings.Cut(strings.TrimSpace(c), "=")
				if !NASCookie(name) {
					keep = append(keep, c)
				}
			}
			resp.Header.Del("Set-Cookie")
			for _, c := range keep {
				resp.Header.Add("Set-Cookie", c)
			}
			return nil
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if port() == 0 {
			unavailable.ServeHTTP(w, r)
			return
		}
		// No HSTS here: it would apply to the whole host, plain HTTP
		// interface of the NAS included.
		rp.ServeHTTP(w, r)
	})
}

// StripNASCookies removes the cookies of the NAS interface from a request:
// cookies are per host, not per port, so the browser sends the NAS
// session to the vault's port too. The vault must never receive it.
func StripNASCookies(h http.Header) {
	var keep []string
	for _, line := range h.Values("Cookie") {
		for _, c := range strings.Split(line, ";") {
			name, _, _ := strings.Cut(strings.TrimSpace(c), "=")
			if name == "" || NASCookie(name) {
				continue
			}
			keep = append(keep, strings.TrimSpace(c))
		}
	}
	h.Del("Cookie")
	if len(keep) > 0 {
		h.Set("Cookie", strings.Join(keep, "; "))
	}
}

// NASCookie reports whether a cookie is not the vault's own: only
// Vaultwarden's cookies (VW_…) go through, whatever else the host has.
func NASCookie(name string) bool {
	return !strings.HasPrefix(name, "VW_")
}
