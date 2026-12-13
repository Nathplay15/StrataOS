package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestValidHost(t *testing.T) {
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"jellyfin.example.com", "jellyfin.example.com", true},
		{" Photos.Example.COM. ", "photos.example.com", true},
		{"a-b.c-d.example.co.uk", "a-b.c-d.example.co.uk", true},
		{"kuma.strata.test", "kuma.strata.test", true},
		{"localhost", "", false},
		{"example", "", false},
		{"192.168.1.10", "", false},
		{"::1", "", false},
		{"*.example.com", "", false},
		{"-bad.example.com", "", false},
		{"bad-.example.com", "", false},
		{"under_score.example.com", "", false},
		{"example.c0m", "", false},
		{"example.c", "", false},
		{"a..example.com", "", false},
		{"evil.com/path", "", false},
		{"evil.com:443", "", false},
		{strings.Repeat("a", 64) + ".com", "", false},
		{"", "", false},
	} {
		got, err := ValidHost(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("ValidHost(%q) = %q, %v", c.in, got, err)
		}
	}
}

func TestLocalName(t *testing.T) {
	for h, want := range map[string]bool{"kuma.strata.test": true, "nas.local": true, "x.home.arpa": true, "jellyfin.example.com": false, "test.com": false, "nas.lan": true} {
		if LocalName(h) != want {
			t.Errorf("LocalName(%q) != %v", h, want)
		}
	}
}

func TestParseTarget(t *testing.T) {
	for in, ok := range map[string]bool{
		"http://127.0.0.1:3001":       true,
		"http://192.168.1.20:8080/":   true,
		"https://10.0.0.5:8443/app":   true,
		"http://localhost:8096":       true,
		"http://nas-media:8096":       true,
		"http://100.101.102.103:80":   true,
		"http://8.8.8.8:80":           false,
		"ftp://127.0.0.1:21":          false,
		"http://user:pw@127.0.0.1:80": false,
		"http://127.0.0.1:99999":      false,
		"http://127.0.0.1:80/?a=b":    false,
		"127.0.0.1:80":                false,
		"http://bad_host:80":          false,
	} {
		if _, err := ParseTarget(in); (err == nil) != ok {
			t.Errorf("ParseTarget(%q): %v", in, err)
		}
	}
}

func TestLookupAndSNI(t *testing.T) {
	cs, err := NewCertStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fallback := &tls.Certificate{}
	s := &Server{Certs: cs, FallbackCert: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return fallback, nil }}
	s.SetRoutes(Table{"kuma.example.com": {Host: "kuma.example.com"}, "nas.example.com": {Host: "nas.example.com"}})
	for in, want := range map[string]string{"kuma.example.com": "kuma.example.com", "KUMA.example.com.": "kuma.example.com", "kuma.example.com:443": "kuma.example.com", "other.example.com": ""} {
		r, ok := s.lookup(in)
		if (want == "") == ok || ok && r.Host != want {
			t.Errorf("lookup(%q) = %v %v", in, r, ok)
		}
	}
	c, err := s.getCertificate(&tls.ClientHelloInfo{ServerName: "kuma.example.com"})
	if err != nil || c.Leaf == nil || c.Leaf.Subject.CommonName != "kuma.example.com" || c.Leaf.DNSNames[0] != "kuma.example.com" {
		t.Fatalf("certificate for kuma: %v %v", c, err)
	}
	if info := cs.Info("kuma.example.com"); info.Source != "self-signed" {
		t.Errorf("source = %s", info.Source)
	}
	if !cs.NeedsCertificate("kuma.example.com") {
		t.Error("a self-signed certificate must still need a real one")
	}
	again, _ := s.getCertificate(&tls.ClientHelloInfo{ServerName: "kuma.example.com"})
	if again != c {
		t.Error("certificate not cached")
	}
	if c, _ := s.getCertificate(&tls.ClientHelloInfo{ServerName: "unknown.example.com"}); c != fallback {
		t.Error("unknown name must get the fallback certificate")
	}
	if c, _ := s.getCertificate(&tls.ClientHelloInfo{}); c != fallback {
		t.Error("no SNI must get the fallback certificate")
	}
}

func TestWildcardMatch(t *testing.T) {
	for _, x := range []struct {
		base, host string
		want       bool
	}{
		{"example.com", "example.com", true},
		{"example.com", "jellyfin.example.com", true},
		{"example.com", "JELLYFIN.example.com.", true},
		{"example.com", "jellyfin.example.com:443", true},
		{"example.com", "a.b.example.com", false},
		{"example.com", "evilexample.com", false},
		{"example.com", "notexample.org", false},
		{"example.com", "", false},
		{"", "example.com", false},
	} {
		if got := WildcardMatch(x.base, x.host); got != x.want {
			t.Errorf("WildcardMatch(%q, %q) = %v", x.base, x.host, got)
		}
	}
}

func TestWildcardCertificate(t *testing.T) {
	cs, err := NewCertStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cs.GetWildcard("example.com"); err == nil {
		t.Error("no wildcard certificate must fail")
	}
	if !cs.NeedsWildcard("example.com") {
		t.Error("a missing wildcard certificate must be needed")
	}
	if _, err := selfSigned("*.example.com", cs.path("example.com", ".crt"), cs.path("example.com", ".key")); err != nil {
		t.Fatal(err)
	}
	c, err := cs.GetWildcard("example.com")
	if err != nil || c.Leaf == nil || !coversWildcard(c.Leaf, "example.com") {
		t.Fatalf("wildcard certificate: %v %v", c, err)
	}
	again, err := cs.GetWildcard("example.com")
	if err != nil || again != c {
		t.Error("wildcard certificate not cached")
	}
	if cs.NeedsWildcard("example.com") {
		t.Error("a fresh wildcard certificate must not be needed")
	}
	if _, err := selfSigned("other.example.com", cs.path("other.com", ".crt"), cs.path("other.com", ".key")); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.GetWildcard("other.com"); err == nil {
		t.Error("a certificate without the wildcard SAN must fail")
	}
}

func TestForwardedFor(t *testing.T) {
	h := http.Header{}
	h.Set("Cf-Connecting-IP", "203.0.113.7")
	if got := ForwardedFor("127.0.0.1", h); got != "203.0.113.7" {
		t.Errorf("cloudflared: %q", got)
	}
	if got := ForwardedFor("192.168.1.50", h); got != "" {
		t.Errorf("header trusted from the network: %q", got)
	}
	h = http.Header{}
	h.Add("X-Forwarded-For", "10.0.0.1, 198.51.100.4")
	if got := ForwardedFor("::1", h); got != "198.51.100.4" {
		t.Errorf("x-forwarded-for: %q", got)
	}
	h.Set("X-Forwarded-For", "garbage")
	if got := ForwardedFor("127.0.0.1", h); got != "" {
		t.Errorf("garbage accepted: %q", got)
	}
}

func TestForwardedRefused(t *testing.T) {
	for _, tc := range []struct {
		name    string
		peer    string
		headers map[string]string
		addr    string
		refused bool
	}{
		{"no header loopback", "127.0.0.1", nil, "", false},
		{"no header lan", "192.168.1.50", nil, "", false},
		{"public cf", "127.0.0.1", map[string]string{"Cf-Connecting-IP": "203.0.113.7"}, "203.0.113.7", false},
		{"private cf", "127.0.0.1", map[string]string{"Cf-Connecting-IP": "192.168.1.50"}, "", true},
		{"loopback cf", "127.0.0.1", map[string]string{"Cf-Connecting-IP": "127.0.0.1"}, "", true},
		{"garbage cf", "127.0.0.1", map[string]string{"Cf-Connecting-IP": "garbage"}, "", true},
		// A refused Cf-Connecting-IP does not fall through to XFF.
		{"garbage cf, public xff", "127.0.0.1", map[string]string{"Cf-Connecting-IP": "garbage", "X-Forwarded-For": "203.0.113.7"}, "", true},
		{"lan xff via local proxy", "127.0.0.1", map[string]string{"X-Forwarded-For": "192.168.1.50"}, "", true},
		{"loopback xff", "::1", map[string]string{"X-Forwarded-For": "203.0.113.7, ::1"}, "", true},
		{"garbage xff", "127.0.0.1", map[string]string{"X-Forwarded-For": "garbage"}, "", true},
		{"public xff", "127.0.0.1", map[string]string{"X-Forwarded-For": "10.0.0.1, 198.51.100.4"}, "198.51.100.4", false},
		// From a non-loopback peer the headers are ignored, not refused.
		{"private cf from lan", "192.168.1.50", map[string]string{"Cf-Connecting-IP": "10.0.0.1"}, "", false},
		{"garbage xff from lan", "192.168.1.50", map[string]string{"X-Forwarded-For": "garbage"}, "", false},
	} {
		h := http.Header{}
		for k, v := range tc.headers {
			h.Set(k, v)
		}
		addr, refused := ForwardedAddr(tc.peer, h)
		if addr != tc.addr || refused != tc.refused {
			t.Errorf("%s: ForwardedAddr = %q, %v; want %q, %v", tc.name, addr, refused, tc.addr, tc.refused)
		}
	}
	// RealIP: refused means invalid, never the NAS loopback; LANOnly and
	// AllowedIPs checks on it refuse.
	req := func(peer string, headers map[string]string) *http.Request {
		r := httptest.NewRequest("GET", "https://app.example.com/", nil)
		r.RemoteAddr = peer
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		return r
	}
	if ip := RealIP(req("127.0.0.1:1234", map[string]string{"X-Forwarded-For": "192.168.1.50"})); ip.IsValid() {
		t.Errorf("refused forwarded: RealIP = %v, want invalid", ip)
	} else if AddrAllowed(ip, []netip.Prefix{netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("127.0.0.0/8")}) {
		t.Error("invalid address allowed by AllowedIPs")
	}
	if ip := RealIP(req("127.0.0.1:1234", nil)); ip.String() != "127.0.0.1" {
		t.Errorf("plain loopback: %v", ip)
	}
	if ip := RealIP(req("127.0.0.1:1234", map[string]string{"Cf-Connecting-IP": "203.0.113.7"})); ip.String() != "203.0.113.7" {
		t.Errorf("forwarded public: %v", ip)
	}
	if ip := RealIP(req("192.168.1.50:1234", map[string]string{"X-Forwarded-For": "127.0.0.1"})); ip.String() != "192.168.1.50" {
		t.Errorf("lan peer with spoofed header: %v", ip)
	}
}

func TestStripCookie(t *testing.T) {
	h := http.Header{}
	h.Add("Cookie", "a=1; strata_session=secret; b=2")
	h.Add("Cookie", "strata_session=x")
	StripCookie(h, "strata_session")
	if got := h.Get("Cookie"); got != "a=1; b=2" || len(h.Values("Cookie")) != 1 {
		t.Errorf("cookie = %q", got)
	}
	h = http.Header{}
	h.Add("Set-Cookie", "strata_session=evil; Path=/")
	h.Add("Set-Cookie", "app=1; Path=/")
	StripSetCookie(h, "strata_session")
	if v := h.Values("Set-Cookie"); len(v) != 1 || v[0] != "app=1; Path=/" {
		t.Errorf("set-cookie = %v", v)
	}
}

func TestRewriteLocation(t *testing.T) {
	target, _ := url.Parse("http://127.0.0.1:8096")
	for loc, want := range map[string]string{
		"http://127.0.0.1:8096/login":        "https://app.example.com/login",
		"//localhost:8096/login":             "https://app.example.com/login",
		"http://app.example.com:8096/login":  "https://app.example.com/login",
		"https://idp.example.com/authorize":  "https://idp.example.com/authorize",
		"http://192.168.1.20:8096/login":     "http://192.168.1.20:8096/login",
		"/login?next=/":                      "/login?next=/",
		"https://app.example.com/already-ok": "https://app.example.com/already-ok",
	} {
		if got := RewriteLocation(loc, "app.example.com", target); got != want {
			t.Errorf("RewriteLocation(%q) = %q, want %q", loc, got, want)
		}
	}
}

// testServer puts the proxy in front of an app, over TLS.
func testServer(t *testing.T, app http.Handler, route *Route) (*Server, *httptest.Server, *httptest.Server) {
	t.Helper()
	backend := httptest.NewServer(app)
	t.Cleanup(backend.Close)
	cs, _ := NewCertStore(t.TempDir())
	u, _ := url.Parse(backend.URL)
	route.Target = u
	s := &Server{Certs: cs, StripCookies: []string{"strata_session", "strata_device"}, Private: func(a netip.Addr) bool { return a.IsLoopback() }}
	s.SetRoutes(Table{route.Host: route})
	front := httptest.NewUnstartedServer(s)
	front.TLS = &tls.Config{GetCertificate: s.getCertificate}
	front.StartTLS()
	t.Cleanup(front.Close)
	return s, backend, front
}

func client(front *httptest.Server) *http.Client {
	return &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: "app.example.com"},
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				return net.Dial("tcp", front.Listener.Addr().String())
			}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func TestProxyHeaders(t *testing.T) {
	var got *http.Request
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(r.Context())
		http.SetCookie(w, &http.Cookie{Name: "strata_session", Value: "fixation"})
		http.SetCookie(w, &http.Cookie{Name: "strata_device", Value: "fixation"})
		w.Header().Add("Set-Cookie", "app=1; Path=/; Domain=example.com")
		w.Header().Set("Location", "http://127.0.0.1:8096/login?next=/")
		io.WriteString(w, "hello")
	})
	_, _, front := testServer(t, app, &Route{Host: "app.example.com"})
	req, _ := http.NewRequest("GET", "https://app.example.com/path?q=1", nil)
	// From the loopback, as cloudflared does: the header names the visitor.
	req.Header.Set("Cf-Connecting-IP", "203.0.113.9")
	req.Header.Set("X-Real-IP", "6.6.6.6")
	req.Header.Set("Cookie", "strata_session=secret; strata_device=dev; app=1")
	resp, err := client(front).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "hello" {
		t.Fatalf("body %q", body)
	}
	if got.Host != "app.example.com" || got.URL.RequestURI() != "/path?q=1" {
		t.Errorf("host %q uri %q", got.Host, got.URL.RequestURI())
	}
	for k, want := range map[string]string{"X-Forwarded-For": "203.0.113.9", "X-Real-Ip": "203.0.113.9", "Cf-Connecting-Ip": "", "X-Forwarded-Proto": "https", "X-Forwarded-Host": "app.example.com", "Cookie": "app=1"} {
		if v := got.Header.Get(k); v != want {
			t.Errorf("%s = %q, want %q", k, v, want)
		}
	}
	for _, c := range resp.Cookies() {
		if c.Name == "strata_session" || c.Name == "strata_device" {
			t.Errorf("app could set the %s cookie of the interface", c.Name)
		}
		if c.Name == "app" && (!c.Secure || c.Domain != "") {
			t.Errorf("app cookie not host-only Secure: %+v", c)
		}
	}
	if loc := resp.Header.Get("Location"); loc != "https://app.example.com/login?next=/" {
		t.Errorf("Location = %q, want the HTTPS domain", loc)
	}
	if resp.Header.Get("Strict-Transport-Security") == "" {
		t.Error("no HSTS")
	}
}

func TestForwardedHeaders(t *testing.T) {
	in := httptest.NewRequest("GET", "http://app.example.com:80/", nil)
	in.RemoteAddr = "192.0.2.10:5555"
	in.Header.Set("X-Forwarded-For", "6.6.6.6")
	in.Header.Set("Cf-Connecting-IP", "6.6.6.6")
	in.Header.Set("Forwarded", "for=6.6.6.6")
	out := in.Header.Clone()
	Forwarded(out, in)
	for k, want := range map[string]string{"X-Forwarded-For": "192.0.2.10", "X-Real-Ip": "192.0.2.10", "X-Forwarded-Proto": "http", "X-Forwarded-Host": "app.example.com", "X-Forwarded-Port": "80", "Forwarded": "", "Cf-Connecting-Ip": ""} {
		if v := out.Get(k); v != want {
			t.Errorf("%s = %q, want %q", k, v, want)
		}
	}
}

func TestProxyAccessRules(t *testing.T) {
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	s, _, front := testServer(t, app, &Route{Host: "app.example.com", LANOnly: true})
	get := func() int {
		resp, err := client(front).Get("https://app.example.com/")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := get(); c != 200 {
		t.Errorf("local client refused: %d", c)
	}
	s.Private = func(netip.Addr) bool { return false }
	if c := get(); c != 403 {
		t.Errorf("LAN-only open to the Internet: %d", c)
	}
	s.Private = func(netip.Addr) bool { return true }
	s.Allow = func(netip.Addr) bool { return false }
	if c := get(); c != 403 {
		t.Errorf("blocked address served: %d", c)
	}
	s.Allow = nil
	resp, _ := client(front).Get("https://other.example.com/")
	if resp != nil && resp.StatusCode != 404 {
		t.Errorf("unknown host: %d", resp.StatusCode)
	}
}

func TestRedirect80(t *testing.T) {
	cs, _ := NewCertStore(t.TempDir())
	s := &Server{Certs: cs}
	s.SetRoutes(Table{"app.example.com": {Host: "app.example.com", Target: &url.URL{Scheme: "http", Host: "127.0.0.1:1"}}})
	cs.tokens["tok123"] = "tok123.keyauth"
	for _, c := range []struct{ host, path, code, loc, body string }{
		{"app.example.com", "/a/b?c=d", "308", "https://app.example.com/a/b?c=d", ""},
		{"app.example.com:80", "/", "308", "https://app.example.com/", ""},
		{"app.example.com", "/.well-known/acme-challenge/tok123", "200", "", "tok123.keyauth"},
		{"evil.example.com", "/", "404", "", ""},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", c.path, nil)
		r.Host = c.host
		s.serve80(w, r)
		if code := w.Code; strconv.Itoa(code) != c.code || w.Header().Get("Location") != c.loc || c.body != "" && w.Body.String() != c.body {
			t.Errorf("%s%s: %d %q %q", c.host, c.path, w.Code, w.Header().Get("Location"), w.Body.String())
		}
	}
	// The interface's own challenge handler gets the other names.
	called := false
	s.Fallback80 = func() http.Handler {
		return http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "nas.example.com"
	s.serve80(httptest.NewRecorder(), r)
	if !called {
		t.Error("fallback not called")
	}
}

func TestWebSocketUpgrade(t *testing.T) {
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "websocket" {
			http.Error(w, "no upgrade", 400)
			return
		}
		conn, rw, _ := w.(http.Hijacker).Hijack()
		defer conn.Close()
		rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		rw.Flush()
		line, _ := rw.ReadString('\n')
		rw.WriteString("echo:" + line)
		rw.Flush()
	})
	_, _, front := testServer(t, app, &Route{Host: "app.example.com"})
	conn, err := tls.Dial("tcp", front.Listener.Addr().String(), &tls.Config{InsecureSkipVerify: true, ServerName: "app.example.com", NextProtos: []string{"http/1.1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "GET /ws HTTP/1.1\r\nHost: app.example.com\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 101 {
		t.Fatalf("upgrade: %v %v", resp, err)
	}
	io.WriteString(conn, "ping\n")
	if l, _ := br.ReadString('\n'); l != "echo:ping\n" {
		t.Errorf("tunnel: %q", l)
	}
}

func TestRouteAllowedIPs(t *testing.T) {
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	ps, err := ParsePrefixes([]string{"192.0.2.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	s, _, front := testServer(t, app, &Route{Host: "app.example.com", AllowedIPs: ps})
	get := func() int {
		resp, err := client(front).Get("https://app.example.com/")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := get(); c != 403 {
		t.Errorf("address outside of the allowlist served: %d", c)
	}
	// The test client comes from the loopback.
	ps2, err := ParsePrefixes([]string{"127.0.0.0/8", "bad_ip"})
	if err == nil || ps2 != nil {
		t.Errorf("invalid entry accepted: %v %v", ps2, err)
	}
	s.SetRoutes(Table{"app.example.com": &Route{Host: "app.example.com", Target: s.routes["app.example.com"].Target, AllowedIPs: mustPrefixes(t, "127.0.0.0/8", "::1/128")}})
	if c := get(); c != 200 {
		t.Errorf("address inside of the allowlist refused: %d", c)
	}
	if p, err := ParsePrefixes([]string{"192.0.2.10"}); err != nil || len(p) != 1 || p[0].String() != "192.0.2.10/32" {
		t.Errorf("bare IP not turned into a /32: %v %v", p, err)
	}
}

func mustPrefixes(t *testing.T, list ...string) []netip.Prefix {
	t.Helper()
	ps, err := ParsePrefixes(list)
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func TestForwardAuthHeaders(t *testing.T) {
	var got *http.Request
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(r.Context())
		http.SetCookie(w, &http.Cookie{Name: FwdCookie, Value: "planted", Path: "/", Secure: true})
		io.WriteString(w, "ok")
	})
	open := &Route{Host: "open.example.com"}
	s, _, front := testServer(t, app, open)
	prot := &Route{Host: "app.example.com", Auth: true, Target: open.Target}
	s.SetRoutes(Table{"open.example.com": open, "app.example.com": prot})
	spoof := func(host string) *http.Response {
		req, _ := http.NewRequest("GET", "https://"+host+"/", nil)
		for _, h := range []string{"Remote-User", "remote-groups", "Remote-Email", "X-Forwarded-User", "X-WEBAUTH-USER", "X-Remote-User", "X-Authentik-Username", "X-Auth-Request-User", "Cf-Access-Jwt-Assertion", "Cf-Access-Authenticated-User-Email"} {
			req.Header.Set(h, "admin")
		}
		req.Header["Remote_user"] = []string{"admin"}
		req.Header["x_forwarded_user"] = []string{"admin"}
		req.Header.Set("Cookie", FwdCookie+"=stolen; app=1")
		resp, err := client(front).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp
	}
	check := func(want map[string]string) {
		t.Helper()
		for _, h := range []string{"Remote-User", "Remote-Groups", "Remote-Email", "X-Forwarded-User", "X-Webauth-User", "X-Remote-User", "X-Authentik-Username", "X-Auth-Request-User", "Cf-Access-Jwt-Assertion", "Cf-Access-Authenticated-User-Email"} {
			if got.Header.Get(h) != want[h] {
				t.Errorf("%s = %q, want %q", h, got.Header.Get(h), want[h])
			}
		}
		if got.Header.Get("Cookie") != "app=1" {
			t.Errorf("cookie passed: %q", got.Header.Get("Cookie"))
		}
		for k := range got.Header {
			if strings.Contains(strings.ToLower(k), "_user") {
				t.Errorf("underscore variant passed: %s", k)
			}
		}
	}
	// Unprotected host: spoofed identity headers never reach the app.
	resp := spoof("open.example.com")
	check(nil)
	for _, c := range resp.Cookies() {
		if c.Name == FwdCookie {
			t.Error("app set the forward-auth cookie")
		}
	}
	// Protected host without the hook: refused.
	got = nil
	if resp := spoof("app.example.com"); resp.StatusCode != 503 || got != nil {
		t.Fatalf("no hook: %d", resp.StatusCode)
	}
	// The hook refuses: the app is not reached.
	s.ForwardAuth = func(w http.ResponseWriter, r *http.Request, rt *Route) (http.Header, bool) {
		if r.Header.Get("Remote-User") != "" {
			t.Error("hook saw a spoofed header")
		}
		w.WriteHeader(401)
		return nil, true
	}
	if resp := spoof("app.example.com"); resp.StatusCode != 401 || got != nil {
		t.Fatalf("refused: %d", resp.StatusCode)
	}
	// The hook accepts: only its headers reach the app.
	s.ForwardAuth = func(w http.ResponseWriter, r *http.Request, rt *Route) (http.Header, bool) {
		return http.Header{"Remote-User": {"alice"}, "Remote-Groups": {"family"}}, false
	}
	spoof("app.example.com")
	check(map[string]string{"Remote-User": "alice", "Remote-Groups": "family"})
}

func TestProxySelfSignedOptIn(t *testing.T) {
	s := &Server{}
	tls := func(target string, self bool) bool {
		u, _ := url.Parse(target)
		tr := s.newProxy(&Route{Host: "app.example.com", Target: u, SelfSigned: self}).Transport.(*http.Transport)
		return tr.TLSClientConfig != nil && tr.TLSClientConfig.InsecureSkipVerify
	}
	if !tls("https://127.0.0.1:8443", false) {
		t.Error("loopback should skip verification")
	}
	if tls("https://192.168.1.20:8443", false) {
		t.Error("LAN target verified unless opted in")
	}
	if !tls("https://192.168.1.20:8443", true) {
		t.Error("opt-in ignored")
	}
}
