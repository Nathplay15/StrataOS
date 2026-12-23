package parental

import (
	"encoding/json"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Client is a device seen on a network of the NAS.
type Client struct {
	MAC      string   `json:"mac"`
	IPs      []string `json:"ips"`
	Hostname string   `json:"hostname,omitempty"`
	Iface    string   `json:"iface,omitempty"`
	Online   bool     `json:"online"`
	// ViaNAS: connected to the NAS's WiFi hotspot, so its traffic goes
	// through the NAS and the rules apply to it.
	ViaNAS bool `json:"viaNas"`
	// Random: a private (randomized) MAC address.
	Random bool `json:"random,omitempty"`
	// Gateway: the router (never controlled).
	Gateway bool `json:"gateway,omitempty"`
}

// LeasesFile is the dnsmasq lease file (the NAS hotspot's DHCP).
var LeasesFile = "/var/lib/misc/dnsmasq.leases"

type neighEntry struct {
	Dst    string   `json:"dst"`
	Dev    string   `json:"dev"`
	LLAddr string   `json:"lladdr"`
	State  []string `json:"state"`
}

// parseNeigh reads `ip -j neigh show`.
func parseNeigh(b []byte) []neighEntry {
	var l []neighEntry
	if json.Unmarshal(b, &l) != nil {
		return nil
	}
	return l
}

type lease struct {
	mac, ip, host string
	expiry        time.Time
}

// parseLeases reads a dnsmasq lease file: "expiry mac ip hostname clientid".
func parseLeases(text string) []lease {
	var out []lease
	for _, l := range strings.Split(text, "\n") {
		f := strings.Fields(l)
		if len(f) < 4 {
			continue
		}
		mac, err := NormMAC(f[1])
		if err != nil {
			continue
		}
		var exp time.Time
		if n, err := strconv.ParseInt(f[0], 10, 64); err == nil && n > 0 {
			exp = time.Unix(n, 0)
		}
		host := f[3]
		if host == "*" {
			host = ""
		}
		out = append(out, lease{mac: mac, ip: f[2], host: host, expiry: exp})
	}
	return out
}

type routeEntry struct {
	Dst     string `json:"dst"`
	Gateway string `json:"gateway"`
	Dev     string `json:"dev"`
}

// parseGateways reads `ip -j route show default` (and its -6 twin).
func parseGateways(b []byte) []string {
	var l []routeEntry
	if json.Unmarshal(b, &l) != nil {
		return nil
	}
	var out []string
	for _, r := range l {
		if r.Gateway != "" {
			out = append(out, r.Gateway)
		}
	}
	return out
}

// buildClients merges the neighbor table and the leases into one list.
func buildClients(neigh []neighEntry, leases []lease, gateways []string, apIfaces []string, now time.Time) []Client {
	by := map[string]*Client{}
	get := func(mac string) *Client {
		c := by[mac]
		if c == nil {
			c = &Client{MAC: mac, IPs: []string{}, Random: Randomized(mac)}
			by[mac] = c
		}
		return c
	}
	for _, n := range neigh {
		mac, err := NormMAC(n.LLAddr)
		if err != nil || slices.Contains(n.State, "FAILED") || slices.Contains(n.State, "INCOMPLETE") || slices.Contains(n.State, "NOARP") {
			continue
		}
		c := get(mac)
		if ip := net.ParseIP(n.Dst); ip != nil && !ip.IsLinkLocalUnicast() && !slices.Contains(c.IPs, n.Dst) {
			c.IPs = append(c.IPs, n.Dst)
		}
		if c.Iface == "" {
			c.Iface = n.Dev
		}
		if slices.ContainsFunc(n.State, func(s string) bool {
			return s == "REACHABLE" || s == "DELAY" || s == "PROBE" || s == "STALE" || s == "PERMANENT"
		}) {
			c.Online = true
		}
		if slices.Contains(gateways, n.Dst) {
			c.Gateway = true
		}
	}
	for _, l := range leases {
		if !l.expiry.IsZero() && l.expiry.Before(now) {
			continue
		}
		c := get(l.mac)
		if l.host != "" {
			c.Hostname = l.host
		}
		if !slices.Contains(c.IPs, l.ip) {
			c.IPs = append(c.IPs, l.ip)
		}
	}
	out := make([]Client, 0, len(by))
	for _, c := range by {
		c.ViaNAS = c.Iface != "" && slices.Contains(apIfaces, c.Iface)
		// A lease of the hotspot's DHCP without a neighbor entry yet.
		if c.Iface == "" && len(apIfaces) > 0 {
			c.ViaNAS = true
		}
		slices.Sort(c.IPs)
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b Client) int {
		if a.ViaNAS != b.ViaNAS {
			if a.ViaNAS {
				return -1
			}
			return 1
		}
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		ka, kb := a.Hostname, b.Hostname
		if ka == "" {
			ka = "~" + a.MAC
		}
		if kb == "" {
			kb = "~" + b.MAC
		}
		return strings.Compare(strings.ToLower(ka), strings.ToLower(kb))
	})
	return out
}

// Clients lists the devices the NAS sees now (neighbor table and the
// leases of its hotspot). apIfaces are the links of the NAS hotspot.
func Clients(apIfaces []string) []Client {
	var neigh []neighEntry
	if out, err := run("ip", "-j", "neigh", "show"); err == nil {
		neigh = parseNeigh([]byte(out))
	}
	var leases []lease
	if b, err := os.ReadFile(LeasesFile); err == nil && len(b) < 4<<20 {
		leases = parseLeases(string(b))
	}
	return buildClients(neigh, leases, gateways(), apIfaces, time.Now())
}

// gateways returns the addresses of the default routers.
func gateways() []string {
	var out []string
	for _, fam := range []string{"-4", "-6"} {
		if o, err := run("ip", "-j", fam, "route", "show", "default"); err == nil {
			out = append(out, parseGateways([]byte(o))...)
		}
	}
	return out
}

// ownMACs returns the MAC addresses of the NAS's interfaces (variable for
// tests).
var ownMACs = func() []string {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, i := range ifs {
		if len(i.HardwareAddr) == 6 {
			out = append(out, i.HardwareAddr.String())
		}
	}
	return out
}

// ProtectedNow lists the MAC addresses that must never be controlled: the
// NAS's own and the routers' (the clients list tells which are routers).
func ProtectedNow(clients []Client) Protected {
	p := Protected{}
	for _, m := range ownMACs() {
		p[m] = "the NAS itself"
	}
	for _, c := range clients {
		if c.Gateway {
			p[c.MAC] = "the router"
		}
	}
	return p
}

// MACOf returns the MAC address of an IP address seen by the NAS ("" when
// unknown): the device an administrator is using.
func MACOf(clients []Client, ip string) string {
	pi := net.ParseIP(ip)
	if pi == nil {
		return ""
	}
	for _, c := range clients {
		for _, a := range c.IPs {
			if x := net.ParseIP(a); x != nil && x.Equal(pi) {
				return c.MAC
			}
		}
	}
	return ""
}
