package network

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"strataos/internal/sys"
)

// AP is the WiFi access point of the NAS (hostapd on a wireless link), with
// dnsmasq for DHCP/DNS on its own subnet. Guest isolates the clients: they get
// the Internet (NAT) but neither the LAN nor the NAS, apart from DHCP, DNS
// and, with the captive portal, the web interface the portal redirects to.
// Like every network change, the AP goes through the trial apply with rollback.
type AP struct {
	Enabled  bool   `json:"enabled,omitempty"`
	Iface    string `json:"iface,omitempty"`    // wireless link used as access point
	SSID     string `json:"ssid,omitempty"`     // network name of the hotspot
	PSK      string `json:"psk,omitempty"`      // WPA passphrase (64 hex chars = raw key)
	Channel  int    `json:"channel,omitempty"`  // 0 = auto
	Hidden   bool   `json:"hidden,omitempty"`   // the hotspot does not broadcast its name
	Security string `json:"security,omitempty"` // "", "auto", "wpa2", "wpa3" or "wpa2+wpa3"
	Guest    bool   `json:"guest,omitempty"`    // isolated: Internet only, no LAN
	Portal   bool   `json:"portal,omitempty"`   // captive portal: DNS redirected to the NAS
}

var (
	// APDir holds the hostapd configurations written by StrataOS (variable so
	// tests can point it elsewhere).
	APDir = "/etc/hostapd"
	// DNSMasqDir holds the dnsmasq configurations of the AP (variable).
	DNSMasqDir = "/etc/dnsmasq.d"
	// APSysctl enables IPv4 forwarding while an AP is up (variable).
	APSysctl = "/etc/sysctl.d/90-strata-ap.conf"
	apPrefix = "strata-ap-"
	// apMarker starts every file StrataOS writes for the AP: only those are
	// removed, and the guest/portal flags are read back from it.
	apMarker = "# Managed by StrataOS"
)

const (
	// APAddr is the address of the NAS on the AP subnet; APNet is the subnet
	// itself (dnsmasq serves DHCP/DNS there).
	APAddr = "10.99.0.1"
	APNet  = "10.99.0.0/24"
	// APTable is the nftables table of the AP (isolation + NAT), applied and
	// removed by the network package itself.
	APTable = "strata_ap"
)

// ValidateAP checks the access point against the wireless links present.
func ValidateAP(c *Config, wireless []string) error {
	ap := c.AP
	if ap == nil || !ap.Enabled {
		return nil
	}
	wl := map[string]bool{}
	for _, w := range wireless {
		wl[w] = true
	}
	if !ifNameRe.MatchString(ap.Iface) || !wl[ap.Iface] {
		return fmt.Errorf("%s: no wireless interface with this name on this machine", ap.Iface)
	}
	// The same radio cannot be station and access point at once.
	for _, w := range c.WiFi {
		if w.Enabled && w.Name == ap.Iface {
			return fmt.Errorf("%s: already connects as a client; use another wireless interface for the access point", ap.Iface)
		}
	}
	// The AP owns its link: it must not also have an IP configuration.
	for _, i := range c.Interfaces {
		if i.Name == ap.Iface {
			return fmt.Errorf("%s: the access point has its own address (%s); remove the interface from the list", ap.Iface, APAddr)
		}
	}
	if ap.SSID == "" || len(ap.SSID) > 32 {
		return fmt.Errorf("the hotspot name (SSID) is 1 to 32 bytes")
	}
	for i := 0; i < len(ap.SSID); i++ {
		if ap.SSID[i] < 0x20 || ap.SSID[i] == 0x7f || ap.SSID[i] == '"' || ap.SSID[i] == '\\' {
			return fmt.Errorf("the hotspot name contains a character hostapd cannot write safely")
		}
	}
	if !wifiSecurities[ap.Security] {
		return fmt.Errorf("unknown security %q (auto, wpa2, wpa3 or wpa2+wpa3)", ap.Security)
	}
	// An open hotspot is never offered.
	if ap.PSK == "" {
		return fmt.Errorf("the hotspot needs a password (8 to 63 characters, or a 64-digit hexadecimal key)")
	}
	if len(ap.PSK) != 64 {
		if len(ap.PSK) < 8 || len(ap.PSK) > 63 {
			return fmt.Errorf("the hotspot password is 8 to 63 characters (or a 64-digit hexadecimal key)")
		}
		for i := 0; i < len(ap.PSK); i++ {
			if ap.PSK[i] < 0x20 || ap.PSK[i] > 0x7e {
				return fmt.Errorf("the hotspot password must be printable ASCII")
			}
		}
	} else {
		for i := 0; i < len(ap.PSK); i++ {
			c := ap.PSK[i]
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return fmt.Errorf("a 64-digit hexadecimal key expected")
			}
		}
	}
	if ap.Channel != 0 && (ap.Channel < 1 || ap.Channel > 165) {
		return fmt.Errorf("channel must be 0 (auto) or 1 to 165")
	}
	return nil
}

// apHostapdFile is the hostapd configuration of one AP link.
func apHostapdFile(iface string) string { return filepath.Join(APDir, apPrefix+iface+".conf") }

// apDnsmasqFile is the dnsmasq configuration of one AP link.
func apDnsmasqFile(iface string) string { return filepath.Join(DNSMasqDir, apPrefix+iface+".conf") }

// apNetworkFile is the networkd file of one AP link (it owns the link).
func apNetworkFileName(iface string) string { return filePrefix + "ap-" + iface + ".network" }

// sysClassNet is where the kernel describes the network links (variable for tests).
var sysClassNet = "/sys/class/net"

// apSAE reports whether the radio can run a WPA3 access point with hostapd:
// not the "full MAC" chips of the Raspberry Pi boards (brcmfmac), on which
// announcing WPA3 keeps phones from joining: the mixed mode is WPA2 there.
func apSAE(iface string) bool {
	d, err := os.Readlink(filepath.Join(sysClassNet, iface, "device", "driver"))
	return err != nil || filepath.Base(d) != "brcmfmac"
}

// APProblem says why the access point of c does not run now ("" when it does,
// or when none is wanted): "stopped", or "firewall" when the rules which
// isolate the guests are missing (a guest access point then stays off).
func APProblem(c *Config) string {
	if c == nil || c.AP == nil || !c.AP.Enabled {
		return ""
	}
	if out, _ := sysRun("systemctl", "is-active", "strata-hostapd@"+c.AP.Iface+".service"); strings.TrimSpace(out) == "active" {
		return ""
	}
	if _, err := sysRun("nft", "list", "table", "inet", APTable); err != nil {
		return "firewall"
	}
	return "stopped"
}

// apHostapdConf renders the hostapd configuration of the access point.
func apHostapdConf(ap AP) string {
	var b strings.Builder
	b.WriteString(apMarker + "\n")
	if ap.Guest {
		b.WriteString("# guest=1\n")
	}
	if ap.Portal {
		b.WriteString("# portal=1\n")
	}
	fmt.Fprintf(&b, "interface=%s\ndriver=nl80211\nssid=%s\n", ap.Iface, ap.SSID)
	if ap.Channel != 0 {
		fmt.Fprintf(&b, "channel=%d\nhw_mode=%s\n", ap.Channel, map[bool]string{true: "a", false: "g"}[ap.Channel > 14])
	} else {
		b.WriteString("channel=6\nhw_mode=g\n") // hostapd needs a channel; 6 is the usual default
	}
	if ap.Hidden {
		b.WriteString("ignore_broadcast_ssid=1\n")
	}
	// hostapd's own keys (wpa_key_mgmt, ignore_broadcast_ssid): the
	// wpa_supplicant spellings (key_mgmt, ignore_ssid) are unknown to it and
	// make it refuse the whole file (the hotspot never started before 0.18.7).
	b.WriteString("wmm_enabled=1\nwpa=2\nrsn_pairwise=CCMP\n")
	switch ap.Security {
	case "wpa2":
		b.WriteString("wpa_key_mgmt=WPA-PSK\nieee80211w=0\n")
	case "wpa3":
		b.WriteString("wpa_key_mgmt=SAE\nieee80211w=2\n")
	default: // "", "auto", "wpa2+wpa3": WPA2/WPA3 transition mode
		if !apSAE(ap.Iface) {
			b.WriteString("wpa_key_mgmt=WPA-PSK\nieee80211w=0\n")
			break
		}
		b.WriteString("wpa_key_mgmt=WPA-PSK SAE\nieee80211w=1\n")
	}
	if isRawKey(ap.PSK) {
		fmt.Fprintf(&b, "wpa_psk=%s\n", strings.ToLower(ap.PSK))
	} else {
		fmt.Fprintf(&b, "wpa_passphrase=%s\n", ap.PSK) // validated printable, 8-63 chars
	}
	return b.String()
}

// apDnsmasqConf renders the dnsmasq configuration of the AP subnet: DHCP and
// DNS for the clients, and with the captive portal every name resolved to
// the NAS itself (the portal page redirects to its web interface).
func apDnsmasqConf(ap AP) string {
	var b strings.Builder
	b.WriteString(apMarker + "\n")
	fmt.Fprintf(&b, "interface=%s\nbind-interfaces\n", ap.Iface)
	fmt.Fprintf(&b, "dhcp-range=%s,10.99.0.250,255.255.255.0,12h\n", "10.99.0.10")
	fmt.Fprintf(&b, "dhcp-option=3,%s\ndhcp-option=6,%s\n", APAddr, APAddr)
	if ap.Portal {
		fmt.Fprintf(&b, "no-resolv\naddress=/#/%s\n", APAddr)
	} else {
		// Forward to the NAS's own upstream resolvers (never to a loopback
		// stub, dnsmasq would loop on itself).
		b.WriteString("no-resolv\n")
		up := upstreamDNS()
		for _, s := range up {
			fmt.Fprintf(&b, "server=%s\n", s)
		}
		if len(up) == 0 {
			b.WriteString("server=1.1.1.1\nserver=9.9.9.9\n")
		}
	}
	return b.String()
}

// upstreamDNS reads the current non-loopback nameservers of the NAS.
func upstreamDNS() []string {
	out := nameservers(ResolvConf)
	if len(out) == 0 {
		// Only the stub of systemd-resolved there: the servers it asks.
		out = nameservers(resolvedConf)
	}
	return out
}

// resolvedConf lists the servers systemd-resolved asks (variable for tests).
var resolvedConf = "/run/systemd/resolve/resolv.conf"

func nameservers(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) == 2 && f[0] == "nameserver" {
			if ip := net.ParseIP(f[1]); ip != nil && !ip.IsLoopback() {
				out = append(out, f[1])
			}
		}
	}
	return out
}

// apNetwork renders the networkd file of the AP link: a static address on the
// AP subnet, no DHCP (dnsmasq serves it).
func apNetwork(iface string) string {
	return fmt.Sprintf("# Managed by StrataOS\n[Match]\nName=%s\n\n[Network]\nAddress=%s/24\nDHCP=no\nIPv6AcceptRA=no\n", iface, APAddr)
}

// oursAP reports whether an AP file was written by StrataOS.
func oursAP(path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && strings.HasPrefix(string(b), apMarker)
}

// writeAP (re)writes the AP files (hostapd, dnsmasq, networkd, forwarding) of
// the enabled access point and removes the StrataOS ones of the others.
func writeAP(c Config) error {
	var old []string
	for _, dir := range []string{APDir, DNSMasqDir} {
		m, _ := filepath.Glob(filepath.Join(dir, apPrefix+"*.conf"))
		for _, f := range m {
			if oursAP(f) {
				old = append(old, f)
			}
		}
	}
	// networkd files of AP links.
	m, _ := filepath.Glob(filepath.Join(NetworkdDir, filePrefix+"ap-*.network"))
	for _, f := range m {
		old = append(old, f)
	}
	active := map[string]bool{}
	if c.AP != nil && c.AP.Enabled {
		active[c.AP.Iface] = true
	}
	for _, f := range old {
		base := filepath.Base(f)
		var iface string
		switch {
		case strings.HasSuffix(base, ".network"):
			iface = strings.TrimSuffix(strings.TrimPrefix(base, filePrefix+"ap-"), ".network")
		default:
			iface = strings.TrimSuffix(strings.TrimPrefix(base, apPrefix), ".conf")
		}
		if !active[iface] {
			_ = os.Remove(f)
		}
	}
	if c.AP == nil || !c.AP.Enabled {
		// Forwarding file goes away with the AP.
		_ = os.Remove(APSysctl)
		return nil
	}
	if err := os.MkdirAll(APDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(DNSMasqDir, 0o755); err != nil {
		return err
	}
	ap := *c.AP
	if err := sys.WriteFileAtomic(apHostapdFile(ap.Iface), []byte(apHostapdConf(ap)), 0o600); err != nil {
		return err
	}
	if err := sys.WriteFileAtomic(apDnsmasqFile(ap.Iface), []byte(apDnsmasqConf(ap)), 0o644); err != nil {
		return err
	}
	if err := sys.WriteFileAtomic(APSysctl, []byte("# Managed by StrataOS\nnet.ipv4.ip_forward=1\n"), 0o644); err != nil {
		return err
	}
	return nil
}

// apIfaces lists the links of a configuration that run an access point.
func apIfaces(c Config) []string {
	if c.AP != nil && c.AP.Enabled {
		return []string{c.AP.Iface}
	}
	return nil
}

// apLinks lists the links that have a StrataOS hostapd file now.
func apLinks() []string {
	var out []string
	m, _ := filepath.Glob(filepath.Join(APDir, apPrefix+"*.conf"))
	for _, f := range m {
		if oursAP(f) {
			out = append(out, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), apPrefix), ".conf"))
		}
	}
	return out
}

// apState reads the guest/portal flags back from a written hostapd file.
func apState(iface string) (guest, portal bool) {
	b, err := os.ReadFile(apHostapdFile(iface))
	if err != nil {
		return false, false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if l == "# guest=1" {
			guest = true
		}
		if l == "# portal=1" {
			portal = true
		}
	}
	return guest, portal
}

// sysRunInput runs a command feeding stdin (variable for tests).
var sysRunInput = sys.RunInput

// applyAPNFT loads the AP nftables table and verifies it is there: a
// guest hotspot must never run on a table that only exists on paper.
func applyAPNFT(ifaces []apIface) error {
	if out, err := sysRunInput(apNFT(ifaces), "nft", "-f", "-"); err != nil {
		return fmt.Errorf("nft apply: %v %s", err, strings.TrimSpace(out))
	}
	if out, err := sysRun("nft", "list", "table", "inet", APTable); err != nil {
		return fmt.Errorf("nft table %s missing after apply: %v %s", APTable, err, strings.TrimSpace(out))
	}
	return nil
}

// activateAP starts/stops the AP services (hostapd, dnsmasq, portal) to match
// the hostapd files now present, and applies or removes the AP nftables table.
//
// Fail-closed for a guest hotspot: the isolation table is applied and
// verified BEFORE hostapd (re)starts, so there is no window where guests
// reach the LAN or the NAS unfiltered. If nft fails, the guest access
// point is stopped and not started, and the failure is logged — an open
// guest AP on the LAN is never the fallback. A non-guest AP (LAN access
// is its point) still starts, without NAT until nft works again.
func activateAP(links []string) {
	active := map[string]bool{}
	for _, n := range dedupe(append(links, apLinks()...)) {
		if _, err := os.Stat(apHostapdFile(n)); err == nil {
			active[n] = true
		}
	}
	names := make([]string, 0, len(active))
	for n := range active {
		names = append(names, n)
	}
	sort.Strings(names)
	ifaces := make([]apIface, 0, len(names))
	guest := map[string]bool{}
	for _, n := range names {
		g, p := apState(n)
		ifaces = append(ifaces, apIface{name: n, guest: g, portal: p})
		guest[n] = g
	}
	// Links touched by the change but without an AP file anymore: stop them.
	for _, n := range links {
		if !active[n] {
			_, _ = sysRun("systemctl", "disable", "--now", "strata-hostapd@"+n+".service")
			_, _ = sysRun("systemctl", "disable", "--now", "strata-portal@"+n+".service")
		}
	}
	if len(active) == 0 {
		_, _ = sysRun("nft", "delete", "table", "inet", APTable) // absent: fine
	} else if err := applyAPNFT(ifaces); err != nil {
		slog.Error("AP nftables table failed, guest hotspot kept off", "error", err)
		for _, n := range names {
			if guest[n] {
				_, _ = sysRun("systemctl", "disable", "--now", "strata-hostapd@"+n+".service")
				_, _ = sysRun("systemctl", "disable", "--now", "strata-portal@"+n+".service")
				delete(active, n)
			}
		}
	} else if _, err := sysRun("sysctl", "-w", "net.ipv4.ip_forward=1"); err != nil {
		// Guests stay isolated; only their Internet access is missing.
		slog.Error("AP forwarding could not be enabled", "error", err)
	}
	anyDNS := false
	for n := range active {
		if _, err := os.Stat(apDnsmasqFile(n)); err == nil {
			anyDNS = true
		}
	}
	for n := range active {
		unit := "strata-hostapd@" + n + ".service"
		// Not started by systemd at boot: StartAP does, once the rules are
		// in place again.
		_, _ = sysRun("systemctl", "disable", unit)
		_, _ = sysRun("systemctl", "restart", unit)
		_, portal := apState(n)
		punit := "strata-portal@" + n + ".service"
		if portal {
			_, _ = sysRun("systemctl", "enable", punit)
			_, _ = sysRun("systemctl", "restart", punit)
		} else {
			_, _ = sysRun("systemctl", "disable", "--now", punit)
		}
	}
	if anyDNS {
		_, _ = sysRun("systemctl", "enable", "dnsmasq.service")
		_, _ = sysRun("systemctl", "restart", "dnsmasq.service")
	} else if len(apLinks()) == 0 {
		// Only when no other StrataOS dnsmasq file exists (lxc has its own).
		m, _ := filepath.Glob(filepath.Join(DNSMasqDir, apPrefix+"*.conf"))
		ours := false
		for _, f := range m {
			if oursAP(f) {
				ours = true
			}
		}
		if !ours {
			_, _ = sysRun("systemctl", "disable", "--now", "dnsmasq.service")
		}
	}
}

// StartAP brings the access point back when StrataOS starts. The nftables
// rules do not survive a reboot: they come first, and a guest access point
// whose isolation cannot be set stays off. An access point already running
// (StrataOS was only restarted) is left alone.
func StartAP() {
	links := apLinks()
	if len(links) == 0 {
		return
	}
	var ifaces []apIface
	for _, n := range links {
		g, p := apState(n)
		ifaces = append(ifaces, apIface{name: n, guest: g, portal: p})
	}
	err := applyAPNFT(ifaces)
	if err != nil {
		slog.Error("AP nftables table failed, guest hotspot kept off", "error", err)
	}
	for _, a := range ifaces {
		unit := "strata-hostapd@" + a.name + ".service"
		_, _ = sysRun("systemctl", "disable", unit) // enabled by versions before 0.27.1
		if err != nil && a.guest {
			_, _ = sysRun("systemctl", "stop", unit)
			continue
		}
		_, _ = sysRun("systemctl", "start", unit)
	}
}

// apIface is one access point interface and its isolation flags.
type apIface struct {
	name   string
	guest  bool // isolated: Internet only, no LAN, no NAS
	portal bool // captive portal: 80 and 7443 of the NAS stay reachable
}

// Private destinations a guest client must never reach through the NAS
// (the LAN, other internal networks, link-local and loopback).
const (
	apPriv4 = "10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10, 169.254.0.0/16"
	apPriv6 = "fc00::/7, fe80::/10, ::1/128"
)

// apNFT renders the AP nftables table: NAT for the AP subnet and, per guest
// interface, its isolation. Matching by interface (not by subnet) covers
// IPv4 and IPv6 alike. The input chain runs at priority filter, before the
// NAS firewall (filter + 5), so a guest client reaches the NAS itself only
// for DHCP, DNS, neighbor discovery and, with the captive portal, ports 80
// and 7443 — whatever the NAS firewall says. Forwarded guest traffic may
// not go to a private destination, and new connections from the LAN to a
// guest client are dropped. A non-guest AP only gets NAT.
func apNFT(ifaces []apIface) string {
	// Keep valid, unique interfaces; a guest flag wins over a plain one.
	var guests []string
	portal := map[string]bool{}
	seen := map[string]bool{}
	for _, a := range ifaces {
		if !ifNameRe.MatchString(a.name) {
			continue
		}
		if a.guest && !seen[a.name] {
			seen[a.name] = true
			guests = append(guests, a.name)
		}
		if a.guest && a.portal {
			portal[a.name] = true
		}
	}
	sort.Strings(guests)

	var b strings.Builder
	fmt.Fprintf(&b, "table inet %s\ndelete table inet %s\ntable inet %s {\n", APTable, APTable, APTable)
	fmt.Fprintf(&b, "\tset ap4 { type ipv4_addr; flags interval; elements = { %s } }\n", APNet)
	if len(guests) > 0 {
		b.WriteString("\tchain input {\n\t\ttype filter hook input priority filter; policy accept;\n")
		for _, n := range guests {
			m := fmt.Sprintf("iifname %q", n)
			fmt.Fprintf(&b, "\t\t%s ct state established,related accept\n", m)
			fmt.Fprintf(&b, "\t\t%s udp sport 68 udp dport 67 accept\n", m)
			fmt.Fprintf(&b, "\t\t%s udp sport 546 udp dport 547 accept\n", m)
			fmt.Fprintf(&b, "\t\t%s udp dport 53 accept\n\t\t%s tcp dport 53 accept\n", m, m)
			fmt.Fprintf(&b, "\t\t%s icmpv6 type { nd-router-solicit, nd-neighbor-solicit, nd-neighbor-advert } accept\n", m)
			if portal[n] {
				fmt.Fprintf(&b, "\t\t%s tcp dport { 80, 7443 } accept\n", m)
			}
			fmt.Fprintf(&b, "\t\t%s drop\n", m)
		}
		b.WriteString("\t}\n")
		b.WriteString("\tchain forward {\n\t\ttype filter hook forward priority filter; policy accept;\n")
		for _, n := range guests {
			fmt.Fprintf(&b, "\t\tiifname %q ct state established,related accept\n", n)
			fmt.Fprintf(&b, "\t\tiifname %q ip daddr { %s } drop\n", n, apPriv4)
			fmt.Fprintf(&b, "\t\tiifname %q ip6 daddr { %s } drop\n", n, apPriv6)
			// Replies to a guest client pass; new connections towards it
			// (from the LAN or anywhere else) do not.
			fmt.Fprintf(&b, "\t\toifname %q ct state established,related accept\n", n)
			fmt.Fprintf(&b, "\t\toifname %q drop\n", n)
		}
		b.WriteString("\t}\n")
	}
	b.WriteString("\tchain post {\n\t\ttype nat hook postrouting priority srcnat; policy accept;\n")
	fmt.Fprintf(&b, "\t\tip saddr @ap4 masquerade\n\t}\n}\n")
	return b.String()
}
