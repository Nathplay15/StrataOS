// The validating proxy of the download manager: aria2 (and yt-dlp) are
// configured with all-proxy pointing here, so EVERY HTTP(S) connection they
// make — the address given, every redirect, every tracker — is checked at
// dial time by netguard: the NAS itself, loopback, link-local (cloud
// metadata), private and reserved ranges are refused. A download can never
// read an internal service's answer into a file (SSRF). The proxy binds the
// loopback interface only and never uses an upstream proxy itself.
package dl

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"strataos/internal/netguard"
)

// ProxyAddr is the loopback address the proxy listens on (a variable so tests
// can point it elsewhere). aria2's configuration gets all-proxy=http://<ProxyAddr>.
var ProxyAddr = "127.0.0.1:6801"

// Test hooks: the address checks and the dialer.
var (
	checkBlocked = netguard.Blocked
	proxyCheck   = netguard.CheckURLLAN
	proxyDial    = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return netguard.Dialer(30*time.Second).DialContext(ctx, network, addr)
	}
)

var (
	proxyMu      sync.Mutex
	proxyRunning bool
	proxyErr     error
)

// proxyToken is the credential aria2/yt-dlp present to the proxy
// (Proxy-Authorization), persisted next to the aria2 configuration (0600):
// another local process or a host-network container cannot use the proxy as
// an open forward proxy, and a squatter on the port cannot impersonate it
// to the health check below.
var (
	proxyTokenMu    sync.Mutex
	proxyTokenCache string
)

func proxyToken() (string, error) {
	proxyTokenMu.Lock()
	defer proxyTokenMu.Unlock()
	if proxyTokenCache != "" {
		return proxyTokenCache, nil
	}
	path := filepath.Join(StateDir, "proxy-token")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		proxyTokenCache = strings.TrimSpace(string(b))
		return proxyTokenCache, nil
	}
	tok, err := newToken()
	if err != nil {
		return "", err
	}
	tok += tok // 64 hex chars
	if err := os.MkdirAll(StateDir, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	proxyTokenCache = tok
	return tok, nil
}

// ProxyURL is the authenticated proxy address written into aria2's
// configuration and passed to yt-dlp.
func ProxyURL() (string, error) {
	tok, err := proxyToken()
	if err != nil {
		return "", err
	}
	return "http://strata:" + tok + "@" + ProxyAddr, nil
}

// ServeProxy starts the validating proxy; calling it again while it runs is
// a no-op, and after a failure it retries (the supervisor below also
// restarts it). When it cannot bind — another process squats the port —
// ProxyReady stays false and downloads are refused rather than sent,
// unfiltered, to the squatter: fail closed.
func ServeProxy() error {
	proxyMu.Lock()
	defer proxyMu.Unlock()
	if proxyRunning {
		return nil
	}
	tok, err := proxyToken()
	if err != nil {
		proxyErr = err
		return err
	}
	ln, err := net.Listen("tcp", ProxyAddr)
	if err != nil {
		proxyErr = err
		return err
	}
	proxyRunning, proxyErr = true, nil
	srv := &http.Server{Handler: proxyHandler{token: tok}, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() {
		err := srv.Serve(ln)
		proxyMu.Lock()
		proxyRunning = false
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			proxyErr = err
			slog.Warn("download proxy stopped, restarting", "err", err)
		}
		proxyMu.Unlock()
		time.Sleep(5 * time.Second)
		_ = ServeProxy()
	}()
	slog.Info("download proxy listening (all download traffic is checked at connect time)", "addr", ProxyAddr)
	return nil
}

// proxyReady is a variable so tests can stub the health check.
var proxyReady = ProxyReady

// ProxyReady reports whether our proxy is listening AND answers its
// authenticated health check: a squatter on the port (bind failed at
// startup, or the proxy died) makes downloads refuse, never fall through
// to whoever holds the port.
func ProxyReady() error {
	proxyMu.Lock()
	running, err := proxyRunning, proxyErr
	proxyMu.Unlock()
	if !running {
		if err == nil {
			err = errors.New("download proxy is not running")
		}
		return fmt.Errorf("download proxy unavailable (refusing unfiltered downloads): %w", err)
	}
	tok, err := proxyToken()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ProxyAddr+"/__strata_proxy_health", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("strata:"+tok)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("download proxy health check failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "strata-proxy" {
		return errors.New("download proxy health check failed: unexpected answer (port held by another process?)")
	}
	return nil
}

type proxyHandler struct{ token string }

func (h proxyHandler) authorized(r *http.Request) bool {
	if h.token == "" {
		return true // tests construct the handler directly
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("strata:"+h.token))
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("Proxy-Authorization")), []byte(want)) == 1
}

func (h proxyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(r) {
		w.Header().Set("Proxy-Authenticate", `Basic realm="strata"`)
		http.Error(w, "proxy authentication required", http.StatusProxyAuthRequired)
		return
	}
	if r.URL != nil && r.URL.Path == "/__strata_proxy_health" {
		_, _ = w.Write([]byte("strata-proxy"))
		return
	}
	if r.Method == http.MethodConnect {
		proxyConnect(w, r)
		return
	}
	if r.URL == nil || r.URL.Host == "" {
		http.Error(w, "absolute URI required", http.StatusBadRequest)
		return
	}
	// Plain HTTP proxy request: only http, only public addresses (checked
	// again on the address actually dialed by the transport).
	if r.URL.Scheme != "http" {
		http.Error(w, "only http is proxied in clear, https uses CONNECT", http.StatusBadRequest)
		return
	}
	if err := proxyCheck(r.URL, false, false); err != nil {
		http.Error(w, "blocked: "+err.Error(), http.StatusForbidden)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.Header.Del("Proxy-Connection")
	out.Header.Del("Proxy-Authorization")
	// No redirect following here: aria2 re-issues each redirect to the proxy,
	// so every hop is validated again.
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           proxyDial,
		TLSClientConfig:       &tls.Config{},
		ResponseHeaderTimeout: 30 * time.Second,
		MaxIdleConns:          8,
	}
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(out)
	if err != nil {
		http.Error(w, "blocked or unreachable: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, vv := range resp.Header {
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr != nil {
			return
		}
	}
}

// proxyConnect tunnels https (CONNECT host:port): the host is resolved and
// every resulting address must be public, then the connection is dialed
// through netguard (the address actually dialed is checked again, which
// covers DNS rebinding).
func proxyConnect(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		http.Error(w, "bad CONNECT target", http.StatusBadRequest)
		return
	}
	var addr string
	if ip, perr := netip.ParseAddr(host); perr == nil {
		if checkBlocked(ip) {
			http.Error(w, "blocked: "+netguard.ErrBlocked.Error(), http.StatusForbidden)
			return
		}
		addr = net.JoinHostPort(host, port)
	} else {
		ips, lerr := net.DefaultResolver.LookupIP(r.Context(), "ip", host)
		if lerr != nil || len(ips) == 0 {
			http.Error(w, "cannot resolve", http.StatusBadGateway)
			return
		}
		for _, ip := range ips {
			if a, ok := netip.AddrFromSlice(ip); ok && checkBlocked(a.Unmap()) {
				http.Error(w, "blocked: "+netguard.ErrBlocked.Error(), http.StatusForbidden)
				return
			}
		}
		// Try every resolved address below, not just the first (an
		// unreachable IPv6 first answer must not fail the download).
		for _, ip := range ips {
			addr = net.JoinHostPort(ip.String(), port)
			if c, derr := proxyDial(r.Context(), "tcp", addr); derr == nil {
				serveTunnel(w, r, c)
				return
			}
		}
		http.Error(w, "cannot connect", http.StatusBadGateway)
		return
	}
	target, err := proxyDial(r.Context(), "tcp", addr)
	if err != nil {
		http.Error(w, "cannot connect", http.StatusBadGateway)
		return
	}
	serveTunnel(w, r, target)
}

func serveTunnel(w http.ResponseWriter, r *http.Request, target net.Conn) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = target.Close()
		http.Error(w, "no hijack", http.StatusInternalServerError)
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		_ = target.Close()
		return
	}
	_, _ = client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
	// buf may already hold bytes the client sent right after CONNECT:
	// copying from buf drains them first, then keeps reading the connection.
	go func() {
		defer target.Close()
		defer client.Close()
		_, _ = io.Copy(target, buf)
	}()
	go func() {
		_, _ = io.Copy(client, target)
	}()
}
