package api

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"strataos/internal/docker"
	"strataos/internal/proxy"
	"strataos/internal/store"
)

// The apps list of GET /api/remote/domains must give addresses usable from
// outside the NAS: the host the client used, not 127.0.0.1 (which only works
// on the NAS itself — the mobile launcher would open localhost on the phone).
func TestAppExternalUsesRequestHost(t *testing.T) {
	dir := t.TempDir()
	old := docker.StacksDir
	docker.StacksDir = dir
	t.Cleanup(func() { docker.StacksDir = old })
	if err := os.MkdirAll(filepath.Join(dir, "myapp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "myapp", ".strata-custom.json"), []byte(`{"name":"MyApp","webPort":8096}`), 0o600); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest("GET", "http://x/api/remote/domains", nil)
	r.Host = "nas.local:7070"
	u, err := appExternal(r, "myapp")
	if err != nil {
		t.Fatal(err)
	}
	if u.String() != "http://nas.local:8096" {
		t.Errorf("host name: got %s", u.String())
	}

	r.Host = "192.168.1.50:7070"
	u, err = appExternal(r, "myapp")
	if err != nil {
		t.Fatal(err)
	}
	if u.String() != "http://192.168.1.50:8096" {
		t.Errorf("ip: got %s", u.String())
	}

	// The proxy target itself must stay on 127.0.0.1 (the NAS proxies locally).
	u, err = appTarget("myapp")
	if err != nil {
		t.Fatal(err)
	}
	if u.String() != "http://127.0.0.1:8096" {
		t.Errorf("proxy target changed: %s", u.String())
	}
}

// Clients only get an HTTPS address for an app whose domain the
// administrator already published, and only while the proxy serves it:
// enabling this must never expose an app that was not already published.
func TestAppHTTPSURLsOnlyPublishedDomains(t *testing.T) {
	dir := t.TempDir()
	oldStacks, oldProxy := docker.StacksDir, appProxy
	docker.StacksDir = dir
	t.Cleanup(func() { docker.StacksDir, appProxy = oldStacks, oldProxy })
	if err := os.MkdirAll(filepath.Join(dir, "myapp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "myapp", ".strata-custom.json"), []byte(`{"name":"MyApp","webPort":8096}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t)
	if err := s.store.Update(func(st *store.State) error {
		st.Remote.Proxy.Enabled = true
		st.Remote.Proxy.Domains = []*store.AppDomain{
			{ID: "2", Host: "z-myapp.example.com", Kind: "app", App: "myapp"},
			{ID: "1", Host: "myapp.example.com", Kind: "app", App: "myapp"},
			{ID: "3", Host: "other.example.com", Kind: "url", Target: "http://127.0.0.1:9000"},
			{ID: "4", Host: "gone.example.com", Kind: "app", App: "not-installed"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	appProxy = nil
	if urls := s.appHTTPSURLs(); len(urls) != 0 {
		t.Errorf("no proxy running, urls = %v", urls)
	}
	cs, err := proxy.NewCertStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	appProxy = &proxy.Server{Certs: cs, HTTPAddr: "127.0.0.1:0", HTTPSAddr: "127.0.0.1:0"}
	if err := appProxy.Start(); err != nil {
		t.Fatal(err)
	}
	defer appProxy.Stop()
	if urls := s.appHTTPSURLs(); len(urls) != 1 || urls["myapp"] != "https://myapp.example.com" {
		t.Errorf("urls = %v, want only the published myapp domain", urls)
	}
	if err := s.store.Update(func(st *store.State) error { st.Remote.Proxy.Enabled = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if urls := s.appHTTPSURLs(); len(urls) != 0 {
		t.Errorf("proxy disabled, urls = %v", urls)
	}
}
