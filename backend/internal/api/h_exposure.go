package api

// Per-app exposure choice: local (the default, plain HTTP on the LAN stays
// possible), published through the NAS reverse proxy under a domain, or
// published through Cloudflare Tunnel. The exposure is derived from the
// app domains (store.AppDomain.Ingress), never stored twice: no domain
// means local, a direct domain means the reverse proxy, a tunnel domain
// means Cloudflare Tunnel pointing at https://localhost:443 so this proxy
// still applies SSO, restrictions and cookie stripping. An external
// reverse proxy on another device targeting the container port, and direct
// local HTTP access, keep working in every mode: nothing here blocks them.

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/docker"
	"strataos/internal/jobs"
	"strataos/internal/proxy"
	"strataos/internal/remote"
	"strataos/internal/store"
)

// appExposure is the exposure of one installed app, as clients show it.
type appExposure struct {
	Mode string `json:"mode"` // local | domain | tunnel
	// URL is the address clients open: the published HTTPS name, or the
	// local HTTP address in local mode.
	URL string `json:"url,omitempty"`
	// Status: ok | proxy-off | tunnel-down | cert-error. A published app
	// whose status is not ok is shown as such; clients never fall back to
	// the local HTTP address silently.
	Status     string   `json:"status"`
	Host       string   `json:"host,omitempty"`
	SSO        bool     `json:"sso,omitempty"`
	LANOnly    bool     `json:"lanOnly,omitempty"`
	AllowedIPs []string `json:"allowedIPs,omitempty"`
	LocalURL   string   `json:"localUrl,omitempty"`
}

// exposureMeta is what the exposure choice needs to know about the NAS.
type exposureMeta struct {
	SSOConfigured    bool `json:"ssoConfigured"`
	TunnelConfigured bool `json:"tunnelConfigured"`
	TunnelConnected  bool `json:"tunnelConnected"`
	ProxyEnabled     bool `json:"proxyEnabled"`
	ProxyRunning     bool `json:"proxyRunning"`
}

// deriveExposure computes the exposure of a stack from the app domains.
// Several domains for one app stay possible (advanced settings); the main
// one is deterministic, the first host name in sorted order.
func deriveExposure(stack string, domains []store.AppDomain, meta exposureMeta, localURL string) appExposure {
	var ds []store.AppDomain
	for _, d := range domains {
		if d.Kind == "app" && d.App == stack {
			if _, err := proxy.ValidHost(d.Host); err == nil {
				ds = append(ds, d)
			}
		}
	}
	if len(ds) == 0 {
		return appExposure{Mode: "local", URL: localURL, Status: "ok", LocalURL: localURL}
	}
	slices.SortFunc(ds, func(a, b store.AppDomain) int { return strings.Compare(a.Host, b.Host) })
	d := ds[0]
	mode := "domain"
	if d.Ingress == "tunnel" {
		mode = "tunnel"
	}
	status := "ok"
	switch {
	case !meta.ProxyEnabled || !meta.ProxyRunning:
		status = "proxy-off"
	case mode == "tunnel" && !meta.TunnelConnected:
		status = "tunnel-down"
	case d.CertError != "" && !proxy.LocalName(d.Host):
		status = "cert-error"
	}
	return appExposure{
		Mode: mode, URL: "https://" + d.Host, Status: status, Host: d.Host,
		SSO: d.SSO, LANOnly: d.LANOnly, AllowedIPs: d.AllowedIPs, LocalURL: localURL,
	}
}

var tunnelState struct {
	sync.Mutex
	at        time.Time
	connected bool
}

// exposureState reads the domains and the facts the derivation needs. The
// tunnel connection is only probed when a tunnel domain exists, and the
// answer is cached briefly (GET /api/apps is polled by the clients).
func (s *Server) exposureState(ctx context.Context) ([]store.AppDomain, exposureMeta) {
	var domains []store.AppDomain
	var meta exposureMeta
	var tunnel store.CloudflareTunnel
	s.store.Read(func(st *store.State) {
		for _, d := range st.Remote.Proxy.Domains {
			domains = append(domains, *d)
		}
		meta.ProxyEnabled = st.Remote.Proxy.Enabled
		meta.SSOConfigured = st.SSO.Enabled && st.SSO.Issuer != ""
		tunnel = st.Remote.Tunnel
	})
	meta.ProxyRunning = appProxy != nil && appProxy.Running()
	meta.TunnelConfigured = tunnel.Enabled && tunnel.Token != ""
	if meta.TunnelConfigured && slices.ContainsFunc(domains, func(d store.AppDomain) bool { return d.Ingress == "tunnel" }) {
		tunnelState.Lock()
		if time.Since(tunnelState.at) > 10*time.Second {
			tunnelState.connected = remote.Tunnel(ctx, tunnel).Connected
			tunnelState.at = time.Now()
		}
		meta.TunnelConnected = tunnelState.connected
		tunnelState.Unlock()
	}
	return domains, meta
}

// appExposures derives the exposure of the given stacks. localURL is the
// plain-HTTP address of the app as this client reaches it ("" when the app
// has no web interface).
func (s *Server) appExposures(r *http.Request, stacks []string) (map[string]appExposure, exposureMeta) {
	domains, meta := s.exposureState(r.Context())
	out := map[string]appExposure{}
	seen := map[string]bool{}
	add := func(stack string) {
		if stack == "" || seen[stack] {
			return
		}
		seen[stack] = true
		local := ""
		if u, err := appExternal(r, stack); err == nil {
			local = u.String()
		}
		out[stack] = deriveExposure(stack, domains, meta, local)
	}
	for _, stack := range stacks {
		add(stack)
	}
	// A published stack that is neither in the catalog nor a custom app
	// (community app, or uninstalled since) keeps its exposure visible.
	for _, d := range domains {
		if d.Kind == "app" {
			add(d.App)
		}
	}
	return out, meta
}

// exposureRoutes registers PUT /api/apps/exposure/{stack}.
func (s *Server) exposureRoutes() {
	s.admin("PUT /api/apps/exposure/{stack}", func(r *http.Request) (any, error) {
		stack := r.PathValue("stack")
		var req struct {
			Mode       string   `json:"mode"` // local | domain | tunnel
			Host       string   `json:"host"`
			SSO        *bool    `json:"sso"` // nil: on when single sign-on is configured
			LANOnly    bool     `json:"lanOnly"`
			AllowedIPs []string `json:"allowedIPs"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if docker.ValidStack(stack) != nil {
			return nil, badRequest("unknown app")
		}
		if _, err := appTarget(stack); err != nil {
			return nil, badErr(err)
		}
		if req.Mode != "local" && req.Mode != "domain" && req.Mode != "tunnel" {
			return nil, badRequest("unknown internet access mode")
		}
		host := ""
		if req.Mode != "local" {
			h, err := proxy.ValidHost(req.Host)
			if err != nil {
				return nil, badErr(err)
			}
			host = h
		}
		ps, err := proxy.ParsePrefixes(req.AllowedIPs)
		if err != nil {
			return nil, badErr(err)
		}
		allowed := []string(nil)
		for _, p := range ps {
			allowed = append(allowed, p.String())
		}
		// Facts checked before anything is written.
		var ssoConfigured, tunnelConfigured bool
		s.store.Read(func(st *store.State) {
			ssoConfigured = st.SSO.Enabled && st.SSO.Issuer != ""
			tunnelConfigured = st.Remote.Tunnel.Enabled && st.Remote.Tunnel.Token != ""
		})
		if req.Mode == "tunnel" && !tunnelConfigured {
			return nil, badRequest("configure Cloudflare Tunnel first (Remote access, Cloudflare Tunnel tab)")
		}
		sso := ssoConfigured
		if req.SSO != nil {
			sso = *req.SSO
		}
		if req.Mode != "local" && sso && !ssoConfigured {
			return nil, badRequest("enable single sign-on first, or publish without it")
		}
		// Publishing needs the reverse proxy listening, whatever the
		// ingress: start it now so a busy port is an actionable error
		// here, not a silent broken publication.
		if req.Mode != "local" && appProxy != nil && !appProxy.Running() {
			if err := s.startProxy(r.Context()); err != nil {
				return nil, badErr(err)
			}
		}
		var removed []string
		err = s.store.Update(func(st *store.State) error {
			for _, d := range st.Remote.Proxy.Domains {
				if host != "" && d.Host == host && !(d.Kind == "app" && d.App == stack) {
					return badRequest(host + " is already published")
				}
			}
			// One main publication mode per app: the domains of this stack
			// are replaced by the chosen one (or removed for local).
			var keep *store.AppDomain
			rest := st.Remote.Proxy.Domains[:0]
			for _, d := range st.Remote.Proxy.Domains {
				if d.Kind == "app" && d.App == stack {
					if keep == nil && d.Host == host {
						keep = d
					} else {
						removed = append(removed, d.Host)
					}
					continue
				}
				rest = append(rest, d)
			}
			st.Remote.Proxy.Domains = rest
			if req.Mode == "local" {
				return nil
			}
			st.Remote.Proxy.Enabled = true
			ingress := "direct"
			if req.Mode == "tunnel" {
				ingress = "tunnel"
			}
			lanOnly := req.LANOnly && req.Mode == "domain" // tunnel visitors are never local
			if keep != nil {
				if keep.Host != host {
					keep.CertError, keep.CertTried = "", time.Time{}
				}
				keep.Host, keep.Ingress, keep.SSO = host, ingress, sso
				keep.LANOnly, keep.AllowedIPs, keep.Target = lanOnly, allowed, ""
				st.Remote.Proxy.Domains = append(st.Remote.Proxy.Domains, keep)
			} else {
				st.Remote.Proxy.Domains = append(st.Remote.Proxy.Domains, &store.AppDomain{
					ID: token()[:12], Host: host, Kind: "app", App: stack,
					Ingress: ingress, SSO: sso, LANOnly: lanOnly, AllowedIPs: allowed,
					Created: time.Now(),
				})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if appProxy != nil {
			appProxy.SetRoutes(s.proxyTable())
			for _, h := range removed {
				if h != host {
					appProxy.Certs.Remove(h)
				}
			}
		}
		switch req.Mode {
		case "local":
			s.audit(r, "remote", "App "+stack+" internet access: local only")
		case "tunnel":
			s.audit(r, "remote", "App "+stack+" internet access: Cloudflare Tunnel ("+host+")")
		default:
			s.audit(r, "remote", "App "+stack+" internet access: reverse proxy ("+host+")")
		}
		// A direct domain gets its certificate right away, like a domain
		// saved from the advanced settings. A tunnel name is served by
		// Cloudflare at the edge; the NAS certificate only has to be
		// accepted by cloudflared (No TLS Verify).
		if req.Mode == "domain" && appProxy != nil && appProxy.Running() &&
			!proxy.LocalName(host) && !wildcardServes(s.wildcardBase(), host) &&
			appProxy.Certs.NeedsCertificate(host) {
			_ = s.jobs.Start("acme", "Let's Encrypt certificate for "+host, userOf(r), func(ctx context.Context, j *jobs.Job) error {
				return s.obtainFor(ctx, host, j.Logf)
			})
		}
		exposures, meta := s.appExposures(r, []string{stack})
		return map[string]any{"exposure": exposures[stack], "exposureMeta": meta}, nil
	})
}
