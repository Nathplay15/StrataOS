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
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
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
	proxyOnce sync.Once
	proxyErr  error
)

// ServeProxy starts the validating proxy once; the second call is a no-op.
// When it fails, downloads stay refused (aria2 has all-proxy set and the
// proxy is down: fail closed, never unfiltered).
func ServeProxy() error {
	proxyOnce.Do(func() {
		ln, err := net.Listen("tcp", ProxyAddr)
		if err != nil {
			proxyErr = err
			return
		}
		srv := &http.Server{Handler: proxyHandler{}, ReadHeaderTimeout: 10 * time.Second}
		go func() {
			if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
				slog.Warn("download proxy stopped", "err", err)
			}
		}()
		slog.Info("download proxy listening (all download traffic is checked at connect time)", "addr", ProxyAddr)
	})
	return proxyErr
}

type proxyHandler struct{}

func (proxyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
		addr = net.JoinHostPort(ips[0].String(), port)
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "no hijack", http.StatusInternalServerError)
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	target, err := proxyDial(r.Context(), "tcp", addr)
	if err != nil {
		_, _ = client.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
		_ = client.Close()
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
