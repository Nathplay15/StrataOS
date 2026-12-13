package firewall

import (
	"os"
	"strings"
	"testing"
)

func sample() (Config, Env) {
	c := Config{
		Host: Host{Enabled: true, PolicyIn: "drop", LogDrops: true, Rules: []Rule{
			{Dir: "in", Action: "accept", Source: "lan"},
			{Dir: "in", Action: "accept", Proto: "tcp", Ports: "80,443"},
			{Dir: "in", Action: "reject", Proto: "tcp", Ports: "445", Source: "192.168.1.66"},
			{Dir: "in", Action: "accept", Proto: "udp", Ports: "51820", Disabled: true},
			{Group: "admin"},
		}},
		Groups: []Group{{Name: "admin", Rules: []Rule{
			{Dir: "in", Action: "accept", Proto: "tcp", Ports: "22", Source: "set:office"},
		}}, {Name: "web", Rules: []Rule{
			{Dir: "in", Action: "accept", Proto: "tcp", Ports: "80,443,8000-8100"},
			{Dir: "out", Action: "accept", Proto: "tcpudp", Ports: "123"},
		}}},
		IPSets: []IPSet{{Name: "office", Entries: []string{"192.168.10.0/24", "192.168.10.5", "fd00:1::/64"}}},
		Guests: []Guest{
			{Kind: "lxc", Name: "ha", Enabled: true, Isolate: true, LogDrops: true, Rules: []Rule{
				{Dir: "out", Action: "accept", Proto: "tcp", Ports: "445", Dest: "nas"},
				{Group: "web"},
				{Dir: "in", Action: "reject", Proto: "icmp"},
			}},
			{Kind: "vm", Name: "web", Enabled: true, PolicyIn: "accept", PolicyOut: "reject", MACFilter: true, Rules: []Rule{
				{Dir: "out", Action: "accept", Dest: "10.0.0.0/8, 2001:db8::/32", Log: true},
			}},
			{Kind: "docker", Name: "off", Enabled: false, Rules: []Rule{{Dir: "in", Action: "drop"}}},
		},
	}
	env := Env{
		NAS:      []string{"192.168.1.10/24", "10.0.3.1", "fe80::1"},
		WebPorts: []int{7070, 7443},
		SSHPort:  22,
		Peers:    []string{"192.168.1.11"},
		Bindings: map[string]Binding{
			"lxc:ha":   {MACs: []string{"00:16:3E:AA:BB:CC"}, Ifaces: []string{"veth1A2B3C"}},
			"vm:web":   {MACs: []string{"52:54:00:11:22:33"}, Ifaces: []string{"vnet4", "bad name"}},
			"docker:x": {MACs: []string{"02:42:ac:11:00:02"}},
		},
		VNets: []VNet{
			{ID: "iot", Bridge: "vn0", Uplinks: []string{"enp1s0.42"}, Subnets: []string{"10.42.0.0/24"}, DNS: []string{"1.1.1.1"}, NASPorts: "445", Log: true},
			{ID: "pub", Bridge: "vn1", Subnets: []string{"10.50.0.0/24"}},
		},
	}
	return c, env
}

func TestValidate(t *testing.T) {
	c, _ := sample()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []func(*Config){
		func(c *Config) { c.Host.Rules[1].Ports = "0" },
		func(c *Config) { c.Host.Rules[1].Ports = "80-80" },
		func(c *Config) { c.Host.Rules[1].Proto = "" },
		func(c *Config) { c.Host.Rules[0].Dir = "out" },
		func(c *Config) { c.Host.Rules[0].Source = "set:nope" },
		func(c *Config) { c.Host.Rules[0].Source = "192.168.1.300" },
		func(c *Config) { c.Host.Rules[0].Action = "allow" },
		func(c *Config) { c.Host.Rules[4].Group = "nope" },
		func(c *Config) { c.Groups[0].Rules = append(c.Groups[0].Rules, Rule{Group: "web"}) },
		func(c *Config) { c.Groups[1].Name = "admin" },
		func(c *Config) { c.IPSets[0].Name = "Bad Name" },
		func(c *Config) { c.IPSets[0].Entries = []string{"x"} },
		func(c *Config) { c.Guests[0].Kind = "pod" },
		func(c *Config) { c.Guests[0].Name = "a b" },
		func(c *Config) { c.Guests[1].Name = "ha"; c.Guests[1].Kind = "lxc" },
		func(c *Config) { c.Guests[0].PolicyIn = "maybe" },
	}
	for i, f := range bad {
		c, _ := sample()
		f(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("case %d: invalid configuration accepted", i)
		}
	}
}

func has(t *testing.T, text string, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if !strings.Contains(text, l) {
			t.Errorf("missing %q in:\n%s", l, text)
		}
	}
}

func hasNot(t *testing.T, text string, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if strings.Contains(text, l) {
			t.Errorf("unexpected %q", l)
		}
	}
}

func TestRenderHost(t *testing.T) {
	c, env := sample()
	h := Render(c, env).Host
	has(t, h,
		"table inet strata_host {",
		"type filter hook input priority filter + 5; policy accept;",
		"ct state established,related accept",
		// internal bridges are restricted: DHCP + DNS only, then drop
		// (after the user rules), never the web interface or SSH
		"iifname \"lxcbr*\" udp sport 68 udp dport 67 accept",
		"iifname \"lxcbr*\" udp sport 546 udp dport 547 accept",
		"iifname \"lxcbr*\" udp dport 53 accept",
		"iifname \"lxcbr*\" tcp dport 53 accept",
		"iifname \"lxcbr*\" drop",
		"iifname \"virbr*\" udp dport 53 accept",
		"iifname \"virbr*\" drop",
		// isolated virtual networks by exact bridge, with their NASPorts
		"iifname \"vn0\" udp sport 68 udp dport 67 accept",
		"iifname \"vn0\" meta l4proto { tcp, udp } th dport { 445 } accept",
		"iifname \"vn0\" drop",
		"iifname \"vn1\" drop",
		// anti-lockout (web, then SSH) before any user rule, excluding the
		// internal bridges and the virtual networks
		"iifname != \"docker*\"",
		"iifname != \"virbr*\"",
		"iifname != \"vn0\"",
		"tcp dport { 7070, 7443 } ip saddr @lan4 accept",
		"tcp dport { 7070, 7443 } ip6 saddr @lan6 accept",
		"tcp dport 22 ip saddr @lan4 accept",
		"tcp dport 22 ip6 saddr @lan6 accept",
		"ip saddr @peers4 accept",
		"elements = { 192.168.1.11 }",
		"ip saddr @lan4 accept\n\t\tip6 saddr @lan6 accept",
		"tcp dport { 80, 443 } accept",
		"ip saddr { 192.168.1.66 } tcp dport { 445 } reject",
		// group expanded, set split by family and merged
		"ip saddr @s_office4 tcp dport { 22 } accept",
		"ip6 saddr @s_office6 tcp dport { 22 } accept",
		"set s_office4 {\n\t\ttype ipv4_addr\n\t\tflags interval\n\t\telements = { 192.168.10.0/24 }",
		"elements = { fd00:1::/64 }",
		"log prefix \"strata-fw:host:in \" level info\n\t\tdrop\n\t}",
		"elements = { 10.0.3.1, 192.168.1.10 }",
	)
	hasNot(t, h, "51820",
		// no broad accept for VM or virtual-network bridges anymore
		"iifname \"virbr*\" accept", "iifname \"vn*\"",
		// a container never gets the web interface or SSH by default
		"iifname \"docker*\" tcp dport { 7070", "iifname \"docker*\" tcp dport 22",
		"tcp dport { 7070, 7443, 22 }",
	)
	if i, j := strings.Index(h, "tcp dport { 7070"), strings.Index(h, "tcp dport { 80, 443 }"); i < 0 || j < i {
		t.Error("anti-lockout must come before the user rules")
	}
	// The isolation drops come after the user rules (an explicit rule can
	// open an exception) and before the policy.
	if i, j := strings.Index(h, "tcp dport { 80, 443 } accept"), strings.Index(h, "iifname \"docker*\" drop"); i < 0 || j < i {
		t.Error("internal bridge drops must come after the user rules")
	}
	if i, j := strings.Index(h, "iifname \"docker*\" drop"), strings.Index(h, "log prefix \"strata-fw:host:in \""); i < 0 || j < i {
		t.Error("internal bridge drops must come before the policy")
	}
	c.Host.Enabled = false
	if Render(c, env).Host != "" {
		t.Error("host table rendered while off")
	}
}

func TestRenderGuests(t *testing.T) {
	c, env := sample()
	b := Render(c, env).Bridge
	has(t, b,
		"table bridge strata_fw {",
		"type filter hook prerouting priority 0; policy accept;",
		// lxc:ha is g0, vm:web is g1 (sorted keys); docker:off is disabled
		`iifname vmap { "veth1A2B3C" : jump g0_out, "vnet4" : jump g1_out }`,
		"ether saddr vmap { 00:16:3e:aa:bb:cc : jump g0_out, 52:54:00:11:22:33 : jump g1_out }",
		`oifname vmap { "veth1A2B3C" : jump g0_in, "vnet4" : jump g1_in }`,
		"ether daddr vmap { 00:16:3e:aa:bb:cc : jump g0_in, 52:54:00:11:22:33 : jump g1_in }",
		// lxc:ha: its rules, then the isolation, then the policy
		"chain g0_out {\n\t\tether type arp accept\n\t\tct state established,related accept\n\t\tmeta protocol { ip, ip6 } ct state invalid drop\n",
		"ip daddr @nas4 tcp dport { 445 } accept",
		"meta l4proto { tcp, udp } th dport { 123 } accept",
		"meta l4proto { tcp, udp } th dport 53 accept",
		"ip daddr @lan4 limit rate 10/minute burst 5 packets log prefix \"strata-fw:lxc.ha:out \" level info",
		"ip daddr @lan4 drop",
		"ip6 daddr @nas6 drop",
		// web group in rule in g0_in, icmp reject becomes a drop where it leaves the bridge
		"chain g0_in {",
		"tcp dport { 80, 443, 8000-8100 } accept",
		"meta l4proto icmp drop",
		// vm:web: MAC filter, logged rule split by family, reject policy out
		`iifname { "vnet4" } ether saddr != { 52:54:00:11:22:33 } drop`,
		"ip daddr { 10.0.0.0/8 } limit rate 10/minute",
		"ip daddr { 10.0.0.0/8 } accept",
		"ip6 daddr { 2001:db8::/32 } accept",
		"chain g1_in {",
	)
	hasNot(t, b, "bad name", "g2_", "02:42:ac:11:00:02")
	// reject stays a reject going out (prerouting), never in the in chains
	g1out := b[strings.Index(b, "chain g1_out"):strings.Index(b, "chain g1_in")]
	if !strings.Contains(g1out, "\t\treject\n") {
		t.Error("policy out reject lost: " + g1out)
	}
	g0in := b[strings.Index(b, "chain g0_in"):strings.Index(b, "chain g1_out")]
	if strings.Contains(g0in, "reject") {
		t.Error("reject in an in chain: " + g0in)
	}
	if !strings.Contains(g0in, "\t\tdrop\n") {
		t.Error("default policy in should be drop")
	}
	if i, j := strings.Index(b, "ip daddr @nas4 tcp dport { 445 } accept"), strings.Index(b, "ip daddr @nas4 drop"); j < i {
		t.Error("guest rules must come before the isolation")
	}
}

func TestRenderVNets(t *testing.T) {
	c, env := sample()
	c.Guests = nil
	b := Render(c, env).Bridge
	has(t, b,
		"chain vnets_in {\n\t\ttype filter hook input priority 0; policy accept;",
		`meta ibrname "vn0" iifname != { "enp1s0.42" } jump n0`,
		`meta ibrname "vn1" jump n1`,
		"chain vnets_fwd {\n\t\ttype filter hook forward priority 0; policy accept;",
		`meta ibrname "vn0" iifname != { "enp1s0.42" } oifname { "enp1s0.42" } jump n0`,
		"chain n0 {",
		"ip daddr { 1.1.1.1 } meta l4proto { tcp, udp } th dport 53 return",
		"ip daddr @nas4 meta l4proto { tcp, udp } th dport { 445 } return",
		"ip daddr { 10.42.0.0/24 } return",
		"log prefix \"strata-fw:vnet.iot \"",
		"ip daddr @lan4 drop",
	)
	hasNot(t, b, "chain guests_pre {\n\t\ttype filter hook prerouting priority 0; policy accept;\n\t\tiifname")
	if strings.Count(b, `meta ibrname "vn1"`) != 1 {
		t.Error("a network without uplink has no forward rule")
	}
	// Nothing to filter: no table.
	c.Guests = nil
	env.VNets = nil
	if Render(c, env).Bridge != "" {
		t.Error("empty bridge table rendered")
	}
}

func TestScript(t *testing.T) {
	s := Script(Ruleset{Host: "table inet strata_host {\n}\n"})
	has(t, s, "table bridge strata_fw\ndelete table bridge strata_fw\ntable inet strata_host\ndelete table inet strata_host\ntable inet strata_host {")
	// Optional check against the real nft (NFT_CHECK=1, needs nft and CAP_NET_ADMIN).
	if os.Getenv("NFT_CHECK_OUT") != "" {
		c, env := sample()
		_ = os.WriteFile(os.Getenv("NFT_CHECK_OUT"), []byte(Script(Render(c, env))), 0o644)
	}
}

func TestMergePrefixes(t *testing.T) {
	a, _ := parseAddr("10.0.0.0/8, 10.1.2.3, 192.168.1.0/24, 192.168.1.0/25, ::ffff:192.168.2.1", nil)
	if got := elems(a.v4); got != "10.0.0.0/8, 192.168.1.0/24, 192.168.2.1" {
		t.Error(got)
	}
}

func TestParseLog(t *testing.T) {
	text := `2026-11-05T10:00:00+0100 nas kernel: other line
2026-11-05T10:00:01+0100 nas kernel: strata-fw:lxc.ha:out IN=veth1 OUT= MACSRC=00:16:3e:aa:bb:cc SRC=10.0.3.50 DST=192.168.1.20 LEN=60 PROTO=TCP SPT=40000 DPT=7070 SYN
2026-11-05T10:00:02+0100 nas kernel: strata-fw:host:in IN=enp1s0 OUT= SRC=203.0.113.9 DST=192.168.1.10 PROTO=UDP SPT=5353 DPT=161`
	l := ParseLog(text, 10)
	if len(l) != 2 || l[0].Scope != "host" || l[0].DPort != 161 || l[1].Scope != "lxc.ha" || l[1].Dir != "out" || l[1].Src != "10.0.3.50" || l[1].Proto != "TCP" || l[1].Time != "2026-11-05T10:00:01+0100" {
		t.Fatalf("%+v", l)
	}
	if len(ParseLog(text, 1)) != 1 {
		t.Error("limit")
	}
}

func TestSetGuest(t *testing.T) {
	var c Config
	c.SetGuest(Guest{Kind: "vm", Name: "b", Enabled: true})
	c.SetGuest(Guest{Kind: "lxc", Name: "a", Enabled: true})
	c.SetGuest(Guest{Kind: "vm", Name: "b"})
	if len(c.Guests) != 1 || c.Guests[0].Name != "a" {
		t.Fatalf("%+v", c.Guests)
	}
	c.RenameGuest("lxc", "a", "z")
	if c.Guest("lxc", "z").Enabled != true {
		t.Error("rename")
	}
	c.RenameGuest("lxc", "z", "")
	if len(c.Guests) != 0 {
		t.Error("removal")
	}
}

// Every internal bridge pattern gets DHCP/DNS by default and a drop after
// the user rules; none gets the web interface or SSH. A user rule can open
// an explicit exception before the drop.
func TestRenderHostInternalBridges(t *testing.T) {
	c, env := sample()
	// An explicit exception: containers may reach SMB on the NAS.
	c.Host.Rules = append(c.Host.Rules, Rule{Dir: "in", Action: "accept", Proto: "tcp", Ports: "445", Source: "172.17.0.0/16"})
	h := Render(c, env).Host
	for _, g := range []string{"lxcbr*", "docker*", "br-*", "lxdbr*", "cni*", "podman*", "nerdctl*", "flannel*", "calico*", "weave*", "kube*", "virbr*"} {
		has(t, h,
			"iifname \""+g+"\" udp sport 68 udp dport 67 accept",
			"iifname \""+g+"\" udp sport 546 udp dport 547 accept",
			"iifname \""+g+"\" udp dport 53 accept",
			"iifname \""+g+"\" tcp dport 53 accept",
			"iifname \""+g+"\" drop",
			"iifname != \""+g+"\"",
		)
		hasNot(t, h,
			"iifname \""+g+"\" tcp dport { 7070",
			"iifname \""+g+"\" tcp dport 22",
			"iifname \""+g+"\" accept",
		)
	}
	// The exception sits before the bridge drop, so it can take effect.
	if i, j := strings.Index(h, "ip saddr { 172.17.0.0/16 } tcp dport { 445 } accept"), strings.Index(h, "iifname \"docker*\" drop"); i < 0 || j < i {
		t.Error("user exception must come before the internal bridge drop")
	}
	// Peers and ICMP also exclude the internal bridges.
	has(t, h, "iifname != \"vn1\" ip saddr @peers4 accept", "iifname != \"vn1\" ip6 saddr @peers6 accept")
	if !strings.Contains(h, "iifname != \"docker*\"") || !strings.Contains(h, "ip saddr @lan4 icmp type { echo-request") {
		t.Error("ICMP accept must exclude the internal bridges:\n" + h)
	}
	// 22 smuggled into WebPorts never reaches the web set.
	env.WebPorts = []int{7070, 22, 7443}
	h = Render(c, env).Host
	has(t, h, "tcp dport { 7070, 7443 } ip saddr @lan4 accept", "tcp dport 22 ip saddr @lan4 accept")
	hasNot(t, h, "tcp dport { 7070, 7443, 22 }", "iifname \"docker*\" tcp dport { 7070")
}

// A guest (isolated) WiFi hotspot never reaches the NAS itself: matched by
// interface (IPv4 and IPv6), its clients get DHCP, DNS and neighbor
// discovery, plus the portal ports with the captive portal — never SSH or
// the admin port. The drop comes after the user rules, and the LAN
// anti-lockout excludes the hotspot interface.
func TestRenderHostAPGuestIsolated(t *testing.T) {
	c, env := sample()
	env.APIface = "wlan0"
	env.APSubnet = "10.99.0.0/24"
	h := Render(c, env).Host
	has(t, h,
		"iifname \"wlan0\" udp sport 68 udp dport 67 accept",
		"iifname \"wlan0\" udp sport 546 udp dport 547 accept",
		"iifname \"wlan0\" udp dport 53 accept",
		"iifname \"wlan0\" tcp dport 53 accept",
		"iifname \"wlan0\" icmpv6 type { nd-router-solicit, nd-neighbor-solicit, nd-neighbor-advert } accept",
		"iifname \"wlan0\" drop",
		"iifname != \"wlan0\"",
	)
	hasNot(t, h,
		"iifname \"wlan0\" tcp dport { 80, 7443 } accept", // no portal
		"iifname \"wlan0\" tcp dport { 7070",
		"iifname \"wlan0\" tcp dport 22",
		"ip saddr 10.99.0.0/24", // the interface match covers v4 and v6
	)
	// The drop is after the user rules but the anti-lockout cannot be used
	// from the hotspot: it excludes the interface.
	if i, j := strings.Index(h, "tcp dport { 80, 443 } accept"), strings.Index(h, "iifname \"wlan0\" drop"); i < 0 || j < i {
		t.Error("the AP drop must come after the user rules")
	}
	// With the portal, only 80 and 7443 open — not 7070, not SSH.
	env.APPortal = true
	h = Render(c, env).Host
	has(t, h, "iifname \"wlan0\" tcp dport { 80, 7443 } accept", "iifname \"wlan0\" drop")
	hasNot(t, h, "iifname \"wlan0\" tcp dport { 80, 7443, 7070 }", "iifname \"wlan0\" tcp dport 22")

	// Fallback without the interface: the IPv4 subnet, excluded by source
	// from the anti-lockout, peers and ICMP.
	env.APIface = ""
	h = Render(c, env).Host
	has(t, h,
		"ip saddr 10.99.0.0/24 udp sport 68 udp dport 67 accept",
		"ip saddr 10.99.0.0/24 udp dport 53 accept",
		"ip saddr 10.99.0.0/24 tcp dport 53 accept",
		"ip saddr 10.99.0.0/24 tcp dport { 80, 7443 } accept",
		"ip saddr 10.99.0.0/24 drop",
		"ip saddr != 10.99.0.0/24 ip saddr @lan4 accept",
	)
	hasNot(t, h, "ip saddr 10.99.0.0/24 icmpv6", "ip saddr 10.99.0.0/24 udp sport 546")
}

// The guest hotspot stays isolated even when the NAS firewall is off: the
// host table is rendered with policy accept and only the AP isolation.
func TestRenderHostDisabledAPGuest(t *testing.T) {
	c, env := sample()
	c.Host.Enabled = false
	env.APIface = "wlan0"
	env.APSubnet = "10.99.0.0/24"
	env.APPortal = true
	h := Render(c, env).Host
	has(t, h,
		"table inet strata_host {",
		"type filter hook input priority filter + 5; policy accept;",
		"iif \"lo\" accept",
		"ct state established,related accept",
		"iifname \"wlan0\" udp sport 68 udp dport 67 accept",
		"iifname \"wlan0\" tcp dport 53 accept",
		"iifname \"wlan0\" tcp dport { 80, 7443 } accept",
		"iifname \"wlan0\" drop",
	)
	hasNot(t, h,
		"tcp dport 22", "@lan4 accept", "@peers4 accept", // no anti-lockout, no peers
		"tcp dport { 80, 443 } accept", // no user rules
		"iifname \"docker*\"",          // no internal bridge rules
		"log prefix \"strata-fw:host:in \"",
	)
	// Without a guest hotspot, a disabled firewall renders nothing.
	env.APIface, env.APSubnet = "", ""
	if Render(c, env).Host != "" {
		t.Error("host table rendered while off and no guest hotspot")
	}
}
