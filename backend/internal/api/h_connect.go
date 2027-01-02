package api

import (
	"net"
	"net/http"
	"sort"
	"strings"

	"strataos/internal/proxy"
	"strataos/internal/store"
)

// "Open on my computer": the address of the NAS as computers of the local
// network reach it — its name (Windows network discovery and mDNS: wsdd2,
// avahi, nmbd) and, as a fallback, its first local IPv4 address — never the
// address of the browser bar (localhost, a domain, a tunnel or a proxy) —
// and the ports of the web interface, for the "How to use it" blocks of the
// Control Panel. Readable by every account: plain users open their shared
// folders too.

// lanCandidate is an address of a network interface.
type lanCandidate struct {
	Iface string
	IP    net.IP
}

// virtualIface: interfaces other computers of the network do not reach
// the NAS through (containers, VMs, VPNs).
func virtualIface(name string) bool {
	for _, p := range []string{"lo", "docker", "br-", "veth", "virbr", "vnet", "tap", "tun", "wg", "tailscale", "zt", "lxc", "incus", "cni", "flannel", "podman"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// lanIPv4 picks the local IPv4 addresses, private ranges first, in a
// stable order (interface name, then address).
func lanIPv4(list []lanCandidate) []string {
	type c struct {
		iface, ip string
		private   bool
	}
	var out []c
	for _, x := range list {
		ip4 := x.IP.To4()
		if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || virtualIface(x.Iface) {
			continue
		}
		// 100.64/10: carrier-grade NAT and Tailscale, not the local network.
		if ip4[0] == 100 && ip4[1]&0xc0 == 64 {
			continue
		}
		out = append(out, c{x.Iface, ip4.String(), ip4.IsPrivate()})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].private != out[j].private {
			return out[i].private
		}
		if out[i].iface != out[j].iface {
			return out[i].iface < out[j].iface
		}
		return out[i].ip < out[j].ip
	})
	ips := []string{}
	for _, x := range out {
		ips = append(ips, x.ip)
	}
	return ips
}

// localCandidates lists the IPv4 addresses of the interfaces that are up.
func localCandidates() []lanCandidate {
	var out []lanCandidate
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				out = append(out, lanCandidate{i.Name, n.IP})
			}
		}
	}
	return out
}

func (s *Server) connectRoutes() {
	s.user("GET /api/connect", func(r *http.Request) (any, error) {
		host, _ := hostname()
		// The short name: Windows and mDNS announce the first label.
		host, _, _ = strings.Cut(host, ".")
		public, httpHome := "", false
		s.store.Read(func(st *store.State) { public, httpHome = publicInterface(st), st.Settings.WebHTTP != "https" })
		return map[string]any{"hostname": host, "ips": lanIPv4(localCandidates()), "httpPort": s.httpPort, "httpsPort": s.httpsPort(), "publicUrl": public, "httpHome": httpHome}, nil
	})
}

// publicInterface is the address of the interface on the NAS's own domain,
// when everyone may open it ("" otherwise): the one of the links given to
// other people.
func publicInterface(st *store.State) string {
	if !st.Remote.Proxy.Enabled {
		return ""
	}
	for _, d := range st.Remote.Proxy.Domains {
		if d.Kind == "ui" && !d.LANOnly && len(d.AllowedIPs) == 0 && d.CertError == "" && !strings.HasPrefix(d.Host, "*") && !proxy.LocalName(d.Host) {
			return "https://" + d.Host
		}
	}
	return ""
}

// httpsPort is the HTTPS port of the web interface (7443 unless set).
func (s *Server) httpsPort() string {
	if s.certs != nil && s.certs.HTTPSPort != "" {
		return s.certs.HTTPSPort
	}
	return "7443"
}
