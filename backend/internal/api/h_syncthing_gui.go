package api

// The web interface of the NAS's Syncthing, for its administrators only:
// Syncthing listens on the loopback, StrataOS serves it on its own HTTPS
// port (syncthing.GUIPort) with the NAS certificate, so its pages run in
// an origin of their own and never next to StrataOS's. The way in is a
// one-time link made by POST /api/syncthing/open for a signed-in
// administrator: it gives a cookie of this port only, checked on each
// request against the account (still an administrator, not disabled);
// requests go on to Syncthing with its API key, without the NAS's cookies.

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"strataos/internal/store"
	"strataos/internal/syncthing"
)

const syncthingGUICookie = "strata_syncthing"

type syncthingPass struct {
	user  string
	until time.Time
}

var stGUI = struct {
	mu       sync.Mutex
	tickets  map[string]syncthingPass // one-time links, a minute
	sessions map[string]syncthingPass // cookies, 12 hours
	serving  atomic.Bool
	kick     chan struct{}
}{tickets: map[string]syncthingPass{}, sessions: map[string]syncthingPass{}, kick: make(chan struct{}, 1)}

// syncthingGUITicket makes a one-time link token for an administrator.
func syncthingGUITicket(user string) string {
	t := token()
	stGUI.mu.Lock()
	defer stGUI.mu.Unlock()
	now := time.Now()
	for k, v := range stGUI.tickets {
		if now.After(v.until) {
			delete(stGUI.tickets, k)
		}
	}
	stGUI.tickets[t] = syncthingPass{user, now.Add(time.Minute)}
	return t
}

// syncthingGUIRedeem turns a link token into a session (once).
func syncthingGUIRedeem(t string) (string, bool) {
	stGUI.mu.Lock()
	defer stGUI.mu.Unlock()
	p, ok := stGUI.tickets[t]
	delete(stGUI.tickets, t)
	if !ok || time.Now().After(p.until) {
		return "", false
	}
	now := time.Now()
	for k, v := range stGUI.sessions {
		if now.After(v.until) {
			delete(stGUI.sessions, k)
		}
	}
	sid := token()
	stGUI.sessions[sid] = syncthingPass{p.user, now.Add(12 * time.Hour)}
	return sid, true
}

func syncthingGUISession(sid string) (string, bool) {
	stGUI.mu.Lock()
	defer stGUI.mu.Unlock()
	p, ok := stGUI.sessions[sid]
	if !ok || time.Now().After(p.until) {
		delete(stGUI.sessions, sid)
		return "", false
	}
	return p.user, true
}

// syncthingGUIServing tells whether the HTTPS port answers.
func syncthingGUIServing() bool { return stGUI.serving.Load() }

// syncthingGUIKick makes the loop check the package now (after a setup).
func syncthingGUIKick() {
	select {
	case stGUI.kick <- struct{}{}:
	default:
	}
}

// syncthingKeepCookie: Syncthing's own cookies go through; the NAS's never.
func syncthingKeepCookie(name string) bool {
	return strings.HasPrefix(name, "CSRF-Token-") || strings.HasPrefix(name, "sessionid-")
}

// syncthingGUIHandler serves the web interface to administrators.
func (s *Server) syncthingGUIHandler() http.Handler {
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			u, _ := url.Parse(syncthingBase)
			pr.SetURL(u)
			// Syncthing only answers its own (loopback) host name.
			pr.Out.Host = u.Host
			var keep []string
			for _, line := range pr.In.Header.Values("Cookie") {
				for _, c := range strings.Split(line, ";") {
					if name, _, _ := strings.Cut(strings.TrimSpace(c), "="); syncthingKeepCookie(name) {
						keep = append(keep, strings.TrimSpace(c))
					}
				}
			}
			pr.Out.Header.Del("Cookie")
			if len(keep) > 0 {
				pr.Out.Header.Set("Cookie", strings.Join(keep, "; "))
			}
			for _, h := range []string{"Authorization", "Origin", "Referer", "X-API-Key", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
				pr.Out.Header.Del(h)
			}
			if c, err := syncthingConfig(); err == nil {
				pr.Out.Header.Set("X-API-Key", c.GUI.APIKey)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			var keep []string
			for _, c := range resp.Header.Values("Set-Cookie") {
				if name, _, _ := strings.Cut(strings.TrimSpace(c), "="); syncthingKeepCookie(name) {
					keep = append(keep, c)
				}
			}
			resp.Header.Del("Set-Cookie")
			for _, c := range keep {
				resp.Header.Add("Set-Cookie", c)
			}
			resp.Header.Set("X-Frame-Options", "DENY")
			resp.Header.Set("Referrer-Policy", "no-referrer")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			syncthingGUIPage(w, http.StatusBadGateway, "Syncthing does not answer: check that it runs (App Center → Syncthing).")
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil && !s.guardAllows(ap.Addr().Unmap()) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/strataos-open" {
			sid, ok := syncthingGUIRedeem(r.URL.Query().Get("t"))
			if !ok {
				syncthingGUIPage(w, http.StatusUnauthorized, "This link was already used or is too old: open Syncthing again from StrataOS.")
				return
			}
			http.SetCookie(w, &http.Cookie{Name: syncthingGUICookie, Value: sid, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		c, err := r.Cookie(syncthingGUICookie)
		user, ok := "", false
		if err == nil {
			user, ok = syncthingGUISession(c.Value)
		}
		if ok {
			s.store.Read(func(st *store.State) {
				u := st.User(user)
				ok = u != nil && !u.Disabled && u.Role == "admin"
			})
		}
		if !ok {
			syncthingGUIPage(w, http.StatusUnauthorized, "Open Syncthing from StrataOS: App Center → Syncthing → Open (administrators only).")
			return
		}
		rp.ServeHTTP(w, r)
	})
}

// syncthingGUIPage is a plain page of this port (English: it is shown
// before anyone is known; the StrataOS page says the same in their language).
func syncthingGUIPage(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, "Syncthing on this NAS\n\n"+msg+"\n")
}

// syncthingGUIServe starts the HTTPS listener (nil without a certificate).
func (s *Server) syncthingGUIServe() *http.Server {
	addr := ":" + strconv.Itoa(syncthing.GUIPort)
	if a := os.Getenv("STRATA_SYNCTHING_HTTPS"); a != "" {
		addr = a
	}
	if s.certs == nil {
		return nil
	}
	srv := &http.Server{Addr: addr, Handler: s.syncthingGUIHandler(), ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute,
		TLSConfig: &tls.Config{GetCertificate: s.certs.GetCertificate, MinVersion: tls.VersionTLS12}}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Warn("syncthing https", "addr", addr, "err", err)
		return nil
	}
	stGUI.serving.Store(true)
	go func() {
		if err := srv.ServeTLS(ln, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Warn("syncthing https", "addr", addr, "err", err)
		}
	}()
	return srv
}

// syncthingLoop serves the web interface while the package is installed.
func (s *Server) syncthingLoop() {
	var srv *http.Server
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		on := syncthingInstalled()
		switch {
		case on && srv == nil:
			srv = s.syncthingGUIServe()
		case !on && srv != nil:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = srv.Shutdown(ctx)
			cancel()
			srv = nil
			stGUI.serving.Store(false)
		}
		select {
		case <-s.loopStop:
			if srv != nil {
				_ = srv.Close()
				stGUI.serving.Store(false)
			}
			return
		case <-t.C:
		case <-stGUI.kick:
		}
	}
}
