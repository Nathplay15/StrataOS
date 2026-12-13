package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/docker"
	"strataos/internal/proxy"
	"strataos/internal/store"
)

// The exposure of an app is derived from its domains: none means local
// (the default, plain HTTP kept), a domain without Ingress means the NAS
// reverse proxy (domains created before the field keep working), a tunnel
// domain means Cloudflare Tunnel. A broken publication keeps its HTTPS
// address and reports its status instead of falling back silently.
func TestDeriveExposure(t *testing.T) {
	local := "http://192.168.1.10:8096"
	on := exposureMeta{ProxyEnabled: true, ProxyRunning: true, TunnelConfigured: true, TunnelConnected: true}
	cases := []struct {
		name    string
		domains []store.AppDomain
		meta    exposureMeta
		mode    string
		url     string
		status  string
	}{
		{"local by default", nil, on, "local", local, "ok"},
		{"legacy domain is direct", []store.AppDomain{{Host: "app.example.com", Kind: "app", App: "myapp"}}, on, "domain", "https://app.example.com", "ok"},
		{"tunnel domain", []store.AppDomain{{Host: "app.example.com", Kind: "app", App: "myapp", Ingress: "tunnel"}}, on, "tunnel", "https://app.example.com", "ok"},
		{"proxy off", []store.AppDomain{{Host: "app.example.com", Kind: "app", App: "myapp"}}, exposureMeta{}, "domain", "https://app.example.com", "proxy-off"},
		{"tunnel down", []store.AppDomain{{Host: "app.example.com", Kind: "app", App: "myapp", Ingress: "tunnel"}},
			exposureMeta{ProxyEnabled: true, ProxyRunning: true, TunnelConfigured: true}, "tunnel", "https://app.example.com", "tunnel-down"},
		{"cert error", []store.AppDomain{{Host: "app.example.com", Kind: "app", App: "myapp", CertError: "boom"}}, on, "domain", "https://app.example.com", "cert-error"},
		{"other app ignored", []store.AppDomain{{Host: "x.example.com", Kind: "app", App: "other"}}, on, "local", local, "ok"},
		{"first host wins", []store.AppDomain{
			{Host: "z.example.com", Kind: "app", App: "myapp", Ingress: "tunnel"},
			{Host: "a.example.com", Kind: "app", App: "myapp"},
		}, on, "domain", "https://a.example.com", "ok"},
	}
	for _, c := range cases {
		e := deriveExposure("myapp", c.domains, c.meta, local)
		if e.Mode != c.mode || e.URL != c.url || e.Status != c.status || e.LocalURL != local {
			t.Errorf("%s: got %+v, want mode=%s url=%s status=%s", c.name, e, c.mode, c.url, c.status)
		}
	}
}

func exposureTestServer(t *testing.T) (*Server, func(stack, body string) (int, string)) {
	t.Helper()
	dir := t.TempDir()
	oldStacks, oldProxy := docker.StacksDir, appProxy
	docker.StacksDir = dir
	t.Cleanup(func() { docker.StacksDir, appProxy = oldStacks, oldProxy })
	for stack, meta := range map[string]string{
		"myapp":  `{"name":"MyApp","webPort":8096}`,
		"noport": `{"name":"NoPort","webPort":0}`,
	} {
		if err := os.MkdirAll(filepath.Join(dir, stack), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, stack, ".strata-custom.json"), []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cs, err := proxy.NewCertStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	appProxy = &proxy.Server{Certs: cs, HTTPAddr: "127.0.0.1:0", HTTPSAddr: "127.0.0.1:0"}
	if err := appProxy.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(appProxy.Stop)
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		return nil
	})
	s.exposureRoutes()
	put := func(stack, body string) (int, string) {
		tok := s.sessions.create("admin", "admin", "127.0.0.1", time.Hour)
		req := httptest.NewRequest("PUT", "/api/apps/exposure/"+stack, strings.NewReader(body))
		req.Host = "192.168.1.10:7070"
		req.Header.Set("Origin", "http://192.168.1.10:7070")
		req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	return s, put
}

func TestExposureChoice(t *testing.T) {
	s, put := exposureTestServer(t)
	// Tunnel chosen before it is configured: actionable error, nothing written.
	if code, body := put("myapp", `{"mode":"tunnel","host":"myapp.local"}`); code != 400 || !strings.Contains(body, "Cloudflare Tunnel") {
		t.Errorf("tunnel not configured: %d %s", code, body)
	}
	// A stack without a web interface cannot be published.
	if code, body := put("noport", `{"mode":"domain","host":"noport.local"}`); code != 400 || !strings.Contains(body, "no web interface") {
		t.Errorf("no web port: %d %s", code, body)
	}
	// Unknown mode.
	if code, _ := put("myapp", `{"mode":"public","host":"myapp.local"}`); code != 400 {
		t.Errorf("unknown mode: %d", code)
	}
	// Publish through the reverse proxy; SSO configured means SSO on by default.
	if err := s.store.Update(func(st *store.State) error {
		st.SSO.Enabled, st.SSO.Issuer = true, "https://nas.example.com"
		st.Remote.Proxy.Domains = []*store.AppDomain{{ID: "x", Host: "taken.local", Kind: "url", Target: "http://127.0.0.1:9000"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if code, body := put("myapp", `{"mode":"domain","host":"taken.local"}`); code != 400 || !strings.Contains(body, "already published") {
		t.Errorf("duplicate host: %d %s", code, body)
	}
	code, body := put("myapp", `{"mode":"domain","host":"myapp.local","lanOnly":true,"allowedIPs":["192.168.1.0/24"]}`)
	if code != 200 {
		t.Fatalf("publish domain: %d %s", code, body)
	}
	var resp struct {
		Exposure appExposure `json:"exposure"`
	}
	resp = struct {
		Exposure appExposure `json:"exposure"`
	}{}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatal(err)
	}
	if e := resp.Exposure; e.Mode != "domain" || e.URL != "https://myapp.local" || e.Status != "ok" || !e.SSO || !e.LANOnly ||
		e.LocalURL != "http://192.168.1.10:8096" {
		t.Errorf("exposure after publish: %+v", e)
	}
	// Switch to Cloudflare Tunnel once configured: same host, one domain,
	// LANOnly dropped (tunnel visitors are never local), status tunnel-down
	// while the connector is not connected.
	if err := s.store.Update(func(st *store.State) error {
		st.Remote.Tunnel = store.CloudflareTunnel{Enabled: true, Token: "tok", TunnelID: "id"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	tunnelState.Lock()
	tunnelState.at, tunnelState.connected = time.Now(), false
	tunnelState.Unlock()
	code, body = put("myapp", `{"mode":"tunnel","host":"myapp.local","lanOnly":true}`)
	if code != 200 {
		t.Fatalf("publish tunnel: %d %s", code, body)
	}
	resp = struct {
		Exposure appExposure `json:"exposure"`
	}{}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatal(err)
	}
	if e := resp.Exposure; e.Mode != "tunnel" || e.Status != "tunnel-down" || e.LANOnly {
		t.Errorf("exposure after tunnel: %+v", e)
	}
	s.store.Read(func(st *store.State) {
		n := 0
		for _, d := range st.Remote.Proxy.Domains {
			if d.Kind == "app" && d.App == "myapp" {
				n++
				if d.Ingress != "tunnel" {
					t.Errorf("ingress = %q, want tunnel", d.Ingress)
				}
			}
		}
		if n != 1 {
			t.Errorf("%d domains for myapp, want exactly one main mode", n)
		}
	})
	// Back to local: the domain is removed, plain HTTP stays.
	code, body = put("myapp", `{"mode":"local"}`)
	if code != 200 {
		t.Fatalf("back to local: %d %s", code, body)
	}
	resp = struct {
		Exposure appExposure `json:"exposure"`
	}{}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatal(err)
	}
	if e := resp.Exposure; e.Mode != "local" || e.URL != "http://192.168.1.10:8096" || e.Status != "ok" {
		t.Errorf("exposure after local: %+v", e)
	}
	s.store.Read(func(st *store.State) {
		for _, d := range st.Remote.Proxy.Domains {
			if d.Kind == "app" && d.App == "myapp" {
				t.Errorf("domain left after local: %+v", d)
			}
		}
	})
}
