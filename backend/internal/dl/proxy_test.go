package dl

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"testing"

	"strataos/internal/store"
)

// freeAddr returns a free loopback address for the test proxy.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// proxyClient returns an HTTP client that sends every request through the
// proxy at addr.
func proxyClient(addr string, insecure bool) *http.Client {
	tr := &http.Transport{
		Proxy: func(r *http.Request) (*url.URL, error) {
			return url.Parse("http://" + addr)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: insecure},
	}
	return &http.Client{Transport: tr}
}

// The proxy refuses the NAS itself, loopback and private addresses, both for
// plain HTTP and for CONNECT tunnels.
func TestProxyBlocksInternal(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("SECRET"))
	}))
	defer target.Close()
	proxy := httptest.NewServer(http.HandlerFunc(proxyHandler{}.ServeHTTP))
	defer proxy.Close()
	addr := proxy.Listener.Addr().String()

	c := proxyClient(addr, true)
	// Plain HTTP to loopback: refused by the proxy (403), the target is never dialed.
	resp, err := c.Get(target.URL + "/x")
	if err != nil {
		t.Fatalf("plain: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || string(body) == "SECRET" {
		t.Fatalf("plain HTTP to loopback not blocked: %d %q", resp.StatusCode, body)
	}
	// Literal private IP.
	resp, err = c.Get("http://192.168.1.1/x")
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("private IP not blocked: %d", resp.StatusCode)
		}
	}
	// Cloud metadata address.
	resp, err = c.Get("http://169.254.169.254/latest/meta-data")
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("metadata not blocked: %d", resp.StatusCode)
		}
	}
	// CONNECT to loopback: refused (the transport surfaces the proxy's 403).
	resp, err = c.Get("https://" + target.Listener.Addr().String() + "/x")
	if err != nil {
		if !strings.Contains(err.Error(), "Forbidden") && !strings.Contains(err.Error(), "403") {
			t.Fatalf("connect: %v", err)
		}
		return // blocked as expected
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("CONNECT to loopback not blocked: %d", resp.StatusCode)
	}
}

// With the checks stubbed to allow the test target (simulating a public
// address), the proxy forwards plain HTTP and CONNECT tunnels.
func TestProxyForwards(t *testing.T) {
	oldBlocked, oldURL, oldDial := checkBlocked, proxyCheck, proxyDial
	t.Cleanup(func() { checkBlocked, proxyCheck, proxyDial = oldBlocked, oldURL, oldDial })
	checkBlocked = func(ip netip.Addr) bool { return false }
	proxyCheck = func(u *url.URL, httpsOnly, allowPrivate bool) error { return nil }
	proxyDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello " + r.URL.Path))
	}))
	defer target.Close()
	tlsTarget := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("secure " + r.URL.Path))
	}))
	defer tlsTarget.Close()

	proxy := httptest.NewServer(http.HandlerFunc(proxyHandler{}.ServeHTTP))
	defer proxy.Close()
	c := proxyClient(proxy.Listener.Addr().String(), true)

	resp, err := c.Get(target.URL + "/plain")
	if err != nil {
		t.Fatalf("plain forward: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "hello /plain" {
		t.Fatalf("plain forward: %d %q", resp.StatusCode, body)
	}
	resp, err = c.Get(tlsTarget.URL + "/tun")
	if err != nil {
		t.Fatalf("CONNECT forward: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "secure /tun" {
		t.Fatalf("CONNECT forward: %d %q", resp.StatusCode, body)
	}
}

// WriteConf points aria2 at the validating proxy (all-proxy).
func TestWriteConfUsesProxy(t *testing.T) {
	dir := t.TempDir()
	oldConf, oldState := ConfPath, StateDir
	ConfPath, StateDir = dir+"/aria2.conf", dir
	t.Cleanup(func() { ConfPath, StateDir = oldConf, oldState })
	oldAddr := ProxyAddr
	ProxyAddr = "127.0.0.1:6899"
	t.Cleanup(func() { ProxyAddr = oldAddr })
	if err := WriteConf(store.DLSettings{Dir: "/srv/strata/Documents/dl"}, "/srv/strata/Documents/dl"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(ConfPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "all-proxy=http://strata:") || !strings.Contains(string(b), "@127.0.0.1:6899") {
		t.Fatalf("conf missing authenticated all-proxy:\n%s", b)
	}
	for _, want := range []string{"enable-dht=false", "enable-dht6=false", "bt-enable-lpd=false"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("conf missing %s:\n%s", want, b)
		}
	}
}

// The proxy requires its credential: no open forward proxy for other local
// processes, and the health check answers only to the token holder.
func TestProxyRequiresAuth(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(proxyHandler{token: "sekret"}.ServeHTTP))
	defer proxy.Close()
	addr := proxy.Listener.Addr().String()
	resp, err := http.Get("http://" + addr + "/__strata_proxy_health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("unauthenticated health: %d, want 407", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/__strata_proxy_health", nil)
	req.SetBasicAuth("strata", "sekret")
	// Proxy-Authorization is what a proxy client sends; BasicAuth sets
	// Authorization, so set the proxy header explicitly like aria2 does.
	req.Header.Set("Proxy-Authorization", req.Header.Get("Authorization"))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "strata-proxy" {
		t.Fatalf("authenticated health: %d %q", resp.StatusCode, body)
	}
}
