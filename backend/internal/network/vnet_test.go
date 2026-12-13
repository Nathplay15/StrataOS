package network

import (
	"strings"
	"testing"
)

func vnetConfig() Config {
	return Config{
		Interfaces: []Iface{{Name: "eth0", IP: IP{Mode: "dhcp"}}},
		Virtual: []VNet{
			{ID: "iot", Kind: "nat", Bridge: "vn0", Address: "10.20.0.1/24", DHCP: true, DNS: []string{"1.1.1.1"}, Isolate: true, NASPorts: "445", Docker: true},
			{ID: "lab", Kind: "isolated", Bridge: "vn1", Address: "10.21.0.1/24", DHCP: true},
			{ID: "cams", Kind: "vlan", Bridge: "vn2", Parent: "eth0", VLAN: 42, Subnet: "10.42.0.7/24", Gateway: "10.42.0.1"},
			{ID: "site", Kind: "vxlan", Bridge: "vn3", VNI: 100, Peers: []string{"192.168.1.11", " 192.168.1.12"}, Address: "10.100.0.1/24", DHCP: true},
		},
	}
}

func TestValidateVNets(t *testing.T) {
	c := vnetConfig()
	if err := Validate(&c, phys); err != nil {
		t.Fatal(err)
	}
	if c.Virtual[2].Subnet != "10.42.0.0/24" || c.Virtual[3].Peers[1] != "192.168.1.12" {
		t.Errorf("not normalised: %+v", c.Virtual)
	}
	bad := map[string]func(*Config){
		"bad id":           func(c *Config) { c.Virtual[0].ID = "IoT!" },
		"same id":          func(c *Config) { c.Virtual[1].ID = "iot" },
		"bad bridge":       func(c *Config) { c.Virtual[0].Bridge = "br0" },
		"same bridge":      func(c *Config) { c.Virtual[1].Bridge = "vn0" },
		"bad kind":         func(c *Config) { c.Virtual[0].Kind = "mesh" },
		"nat no address":   func(c *Config) { c.Virtual[0].Address = ""; c.Virtual[0].DHCP = false; c.Virtual[0].Docker = false },
		"network address":  func(c *Config) { c.Virtual[0].Address = "10.20.0.0/24" },
		"overlap":          func(c *Config) { c.Virtual[1].Address = "10.20.0.129/25" },
		"dhcp no address":  func(c *Config) { c.Virtual[2].DHCP = true },
		"vlan id":          func(c *Config) { c.Virtual[2].VLAN = 0 },
		"vlan unmanaged":   func(c *Config) { c.Virtual[2].Parent = "eth1" },
		"vlan taken":       func(c *Config) { c.VLANs = []VLAN{{Parent: "eth0", ID: 42, IP: IP{Mode: "dhcp"}}} },
		"gateway outside":  func(c *Config) { c.Virtual[2].Gateway = "10.43.0.1" },
		"vni":              func(c *Config) { c.Virtual[3].VNI = 1 << 24 },
		"no peer":          func(c *Config) { c.Virtual[3].Peers = nil },
		"bad peer":         func(c *Config) { c.Virtual[3].Peers = []string{"nas.local"} },
		"twice the peer":   func(c *Config) { c.Virtual[3].Peers = []string{"192.168.1.11", "192.168.1.11"} },
		"mtu":              func(c *Config) { c.Virtual[3].MTU = 100 },
		"ports":            func(c *Config) { c.Virtual[0].NASPorts = "445;rm" },
		"dns":              func(c *Config) { c.Virtual[0].DNS = []string{"dns.google"} },
		"docker no subnet": func(c *Config) { c.Virtual[2].Subnet = ""; c.Virtual[2].Gateway = ""; c.Virtual[2].Docker = true },
		"docker range":     func(c *Config) { c.Virtual[0].Address = "10.20.0.200/24" },
		"label newline":    func(c *Config) { c.Virtual[0].Label = strings.Repeat("x", 100) },
	}
	for name, f := range bad {
		c := vnetConfig()
		f(&c)
		if Validate(&c, phys) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRenderVNets(t *testing.T) {
	c := vnetConfig()
	if err := Validate(&c, phys); err != nil {
		t.Fatal(err)
	}
	files := Render(c)
	want := map[string][]string{
		"05-strata-vn0.netdev":      {"Name=vn0", "Kind=bridge", "STP=no"},
		"05-strata-vn0.network":     {"RequiredForOnline=no", "ConfigureWithoutCarrier=yes", "Address=10.20.0.1/24", "IPMasquerade=ipv4", "DHCPServer=yes", "PoolOffset=64\nPoolSize=128", "EmitRouter=yes", "EmitDNS=yes\nDNS=1.1.1.1"},
		"05-strata-vn0dk.netdev":    {"Kind=veth", "[Peer]\nName=vn0dkp"},
		"05-strata-vn0dk.network":   {"Bridge=vn0"},
		"05-strata-vn0dkp.network":  {"Name=vn0dkp", "LinkLocalAddressing=no"},
		"05-strata-vn1.network":     {"Address=10.21.0.1/24", "EmitRouter=no", "EmitDNS=no"},
		"05-strata-eth0.network":    {"VLAN=eth0.42"},
		"05-strata-eth0.42.netdev":  {"Kind=vlan", "Id=42"},
		"05-strata-eth0.42.network": {"Bridge=vn2"},
		"05-strata-vn2.network":     {"LinkLocalAddressing=no"},
		"05-strata-vn3.netdev":      {"MTUBytes=1450"},
		"05-strata-vn3vx.netdev":    {"Kind=vxlan", "VNI=100", "DestinationPort=4789", "Independent=yes", "MTUBytes=1450"},
		"05-strata-vn3vx.network":   {"Bridge=vn3", "MTUBytes=1450", "[BridgeFDB]\nMACAddress=00:00:00:00:00:00\nDestination=192.168.1.11", "Destination=192.168.1.12"},
	}
	for f, subs := range want {
		for _, s := range subs {
			if !strings.Contains(files[f], s) {
				t.Errorf("%s: missing %q in\n%s", f, s, files[f])
			}
		}
	}
	for _, f := range []string{"05-strata-vn1.network", "05-strata-vn3.network"} {
		if strings.Contains(files[f], "IPMasquerade") {
			t.Errorf("%s: only NAT networks masquerade", f)
		}
	}
	if strings.Contains(files["05-strata-vn2.network"], "Address=") {
		t.Error("the NAS has no address on vn2")
	}
	// Activation covers every link, the VLAN parent included.
	l := strings.Join(links(c), " ")
	for _, n := range []string{"vn0", "vn0dk", "vn0dkp", "vn2", "eth0.42", "eth0", "vn3vx"} {
		if !strings.Contains(" "+l+" ", " "+n+" ") {
			t.Errorf("%s not activated: %s", n, l)
		}
	}
}

func TestVNetHelpers(t *testing.T) {
	c := vnetConfig()
	_ = Validate(&c, phys)
	off, size, d := c.Virtual[0].Pools()
	if off != 64 || size != 128 || d.String() != "10.20.0.192/26" {
		t.Error(off, size, d)
	}
	f := c.Virtual[2].FW()
	if f.Bridge != "vn2" || f.Uplinks[0] != "eth0.42" || f.Subnets[0] != "10.42.0.0/24" {
		t.Errorf("%+v", f)
	}
	if NextBridge(c, []string{"vn4"}) != "vn5" {
		t.Error(NextBridge(c, []string{"vn4"}))
	}
	if err := CheckVNetAddrs(c.Virtual[0], []string{"10.20.0.50/16"}); err == nil {
		t.Error("overlap with the LAN accepted")
	}
	if err := CheckVNetAddrs(VNet{Kind: "vxlan", Peers: []string{"192.168.1.11"}}, []string{"192.168.1.11/24"}); err == nil {
		t.Error("own address as peer accepted")
	}
	if err := CheckVNetAddrs(c.Virtual[0], []string{"192.168.1.10/24"}); err != nil {
		t.Error(err)
	}
	if c.Virtual[3].EffectiveMTU() != 1450 || c.Virtual[0].GatewayAddr() != "10.20.0.1" || c.Virtual[2].GatewayAddr() != "10.42.0.1" {
		t.Error("mtu or gateway")
	}
}

func TestDockerForwardRules(t *testing.T) {
	c := vnetConfig()
	r := DockerForwardRules(c, []string{"lxcbr0", "bad name"})
	var lines []string
	for _, x := range r {
		lines = append(lines, strings.Join(x, " "))
	}
	all := strings.Join(lines, "\n")
	for _, want := range []string{
		"-i vn0 -o vn0 -m comment --comment strata-vnet -j ACCEPT",
		"-i vn0 -m comment --comment strata-vnet -j ACCEPT",
		"-o vn0 -m conntrack --ctstate RELATED,ESTABLISHED -m comment --comment strata-vnet -j ACCEPT",
		"-i vn1 -o vn1 -m comment",
		"-i lxcbr0 -m comment",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in\n%s", want, all)
		}
	}
	// Not routed: an isolated network never reaches the LAN through the NAS.
	if strings.Contains(all, "-i vn1 -m") || strings.Contains(all, "bad") {
		t.Error(all)
	}
}

func TestSharedVXLAN(t *testing.T) {
	key := "YJqTsXV5pr6hSGBcIPbq1HqzaZhFzZ6vCk1cCUoT5lE="
	v := VNet{ID: "lab", Kind: "vxlan", Bridge: "vn3", VNI: 4242, Subnet: "10.77.0.0/24", Members: []string{"fleet:a_b-c123", "cluster:m2"}, Encrypt: true,
		Peers: []string{"fd53:7472:1::2"}, Local: "fd53:7472:1::1",
		WG: &VNetWG{Port: 51900, Address: "fd53:7472:1::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "192.168.1.20:51901", Address: "fd53:7472:1::2"}}}}
	if err := validVNet(&v); err != nil {
		t.Fatal(err)
	}
	if v.EffectiveMTU() != EncryptedMTU {
		t.Fatal("MTU", v.EffectiveMTU())
	}
	files := map[string]string{}
	renderVNet(files, v)
	nd := files[filePrefix+"vn3wg.netdev"]
	for _, want := range []string{"Kind=wireguard", "MTUBytes=1420", "PrivateKeyFile=" + WGKeyFile("lab"), "ListenPort=51900", "PublicKey=" + key, "Endpoint=192.168.1.20:51901", "AllowedIPs=fd53:7472:1::2/128"} {
		if !strings.Contains(nd, want) {
			t.Errorf("netdev lacks %s:\n%s", want, nd)
		}
	}
	if n := files[filePrefix+"vn3wg.network"]; !strings.Contains(n, "Address=fd53:7472:1::1/64") {
		t.Error(n)
	}
	if vx := files[filePrefix+"vn3vx.netdev"]; !strings.Contains(vx, "Local=fd53:7472:1::1") || !strings.Contains(vx, "MTUBytes=1350") {
		t.Error(vx)
	}
	if p := files[filePrefix+"vn3vx.network"]; !strings.Contains(p, "Destination=fd53:7472:1::2") {
		t.Error(p)
	}
	if l := vnetLinks(v); l[1] != "vn3wg" {
		t.Error(l)
	}
	// Members without peers yet (the first exchange fills them).
	w := VNet{ID: "lab", Kind: "vxlan", Bridge: "vn3", VNI: 9, Members: []string{"fleet:abc"}}
	if err := validVNet(&w); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]VNet{
		"member":         {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"ssh:host"}},
		"twice":          {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a", "fleet:a"}},
		"received+share": {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, OriginKey: "fleet:a", Members: []string{"fleet:b"}},
		"mtu":            {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, MTU: 1450},
		"key":            {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, WG: &VNetWG{Port: 51900, Address: "fd00::1/64", Peers: []WGPeer{{PublicKey: "nope", Endpoint: "10.0.0.2:51900", Address: "fd00::2"}}}},
		"endpoint":       {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, WG: &VNetWG{Port: 51900, Address: "fd00::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "10.0.0.2", Address: "fd00::2"}}}},
		"public mesh":    {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, WG: &VNetWG{Port: 51900, Address: "2001:db8::1/64"}},
		// Mesh conformance: peer outside the /64, own address, duplicate,
		// VXLAN peer outside the mesh, wrong/missing local address.
		"peer outside /64":  {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, Peers: []string{"fd00:1::2"}, Local: "fd00::1", WG: &VNetWG{Port: 51900, Address: "fd00::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "10.0.0.2:51900", Address: "fd00:1::2"}}}},
		"peer is own":       {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, Peers: []string{"fd00::1"}, Local: "fd00::1", WG: &VNetWG{Port: 51900, Address: "fd00::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "10.0.0.2:51900", Address: "fd00::1"}}}},
		"peer twice":        {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, Peers: []string{"fd00::2"}, Local: "fd00::1", WG: &VNetWG{Port: 51900, Address: "fd00::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "10.0.0.2:51900", Address: "fd00::2"}, {PublicKey: key, Endpoint: "10.0.0.3:51900", Address: "fd00::2"}}}},
		"vxlan peer lan":    {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, Peers: []string{"192.168.1.20"}, Local: "fd00::1", WG: &VNetWG{Port: 51900, Address: "fd00::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "10.0.0.2:51900", Address: "fd00::2"}}}},
		"vxlan peer not wg": {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, Peers: []string{"fd00::3"}, Local: "fd00::1", WG: &VNetWG{Port: 51900, Address: "fd00::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "10.0.0.2:51900", Address: "fd00::2"}}}},
		"local missing":     {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, Peers: []string{"fd00::2"}, WG: &VNetWG{Port: 51900, Address: "fd00::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "10.0.0.2:51900", Address: "fd00::2"}}}},
		"local lan":         {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, Peers: []string{"fd00::2"}, Local: "192.168.1.10", WG: &VNetWG{Port: 51900, Address: "fd00::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "10.0.0.2:51900", Address: "fd00::2"}}}},
		"local prefix":      {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, Peers: []string{"fd00::2"}, Local: "fd00::1/64", WG: &VNetWG{Port: 51900, Address: "fd00::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "10.0.0.2:51900", Address: "fd00::2"}}}},
		"local peer":        {ID: "x", Kind: "vxlan", Bridge: "vn1", VNI: 9, Members: []string{"fleet:a"}, Encrypt: true, Peers: []string{"fd00::2"}, Local: "fd00::2", WG: &VNetWG{Port: 51900, Address: "fd00::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "10.0.0.2:51900", Address: "fd00::2"}}}},
	} {
		if validVNet(&bad) == nil {
			t.Error("accepted:", name)
		}
	}
}

func TestChangedTunnels(t *testing.T) {
	old := map[string]string{filePrefix + "vn0vx.netdev": "a", filePrefix + "vn0vx.network": "peers1", filePrefix + "vn0.netdev": "b", filePrefix + "vn1vx.netdev": "same"}
	next := map[string]string{filePrefix + "vn0vx.netdev": "a", filePrefix + "vn0vx.network": "peers2", filePrefix + "vn0.netdev": "changed", filePrefix + "vn1vx.netdev": "same", filePrefix + "vn0wg.netdev": "new"}
	if got := changedTunnels(old, next); len(got) != 1 || got[0] != "vn0vx" {
		t.Fatal(got)
	}
}

// An encrypted VXLAN network without mesh keys fails closed: the VXLAN link
// is not enslaved to the bridge, so no cleartext tunnel traffic flows.
func TestVXLANEncryptWithoutKeysFailsClosed(t *testing.T) {
	v := VNet{ID: "lab", Kind: "vxlan", Bridge: "vn9", VNI: 42, Encrypt: true, Peers: []string{"192.168.1.20"}}
	files := map[string]string{}
	renderVNet(files, v)
	port := files[filePrefix+"vn9vx.network"]
	if strings.Contains(port, "Bridge=vn9") || strings.Contains(port, "BridgeFDB") {
		t.Errorf("vxlan enslaved without keys (cleartext tunnel):\n%s", port)
	}
	if !strings.Contains(port, "Name=vn9vx") {
		t.Errorf("link not configured:\n%s", port)
	}
	// With keys but tunnel ends outside the mesh (LAN peer, no local mesh
	// address), it still fails closed: no enslaving, no FDB, no WG link.
	key := "YJqTsXV5pr6hSGBcIPbq1HqzaZhFzZ6vCk1cCUoT5lE="
	v.WG = &VNetWG{Port: 51821, Address: "fd42::1/64", Peers: []WGPeer{{PublicKey: key, Endpoint: "192.168.1.20:51821", Address: "fd42::2"}}}
	for name, mut := range map[string]func(*VNet){
		"lan peer":             func(x *VNet) {},
		"mesh peer, lan local": func(x *VNet) { x.Peers, x.Local = []string{"fd42::2"}, "192.168.1.10" },
		"peer not in wg":       func(x *VNet) { x.Peers, x.Local = []string{"fd42::3"}, "fd42::1" },
		"no local":             func(x *VNet) { x.Peers, x.Local = []string{"fd42::2"}, "" },
	} {
		x := v
		mut(&x)
		files = map[string]string{}
		renderVNet(files, x)
		port = files[filePrefix+"vn9vx.network"]
		if strings.Contains(port, "Bridge=vn9") || strings.Contains(port, "BridgeFDB") || files[filePrefix+"vn9wg.netdev"] != "" {
			t.Errorf("%s: rendered open:\n%s", name, port)
		}
	}
	// Conforming mesh ends: the tunnel is enslaved and the WG link rendered.
	v.Peers, v.Local = []string{"fd42::2"}, "fd42::1"
	files = map[string]string{}
	renderVNet(files, v)
	port = files[filePrefix+"vn9vx.network"]
	if !strings.Contains(port, "Bridge=vn9") || !strings.Contains(port, "Destination=fd42::2") {
		t.Errorf("vxlan not enslaved with conforming mesh:\n%s", port)
	}
	if files[filePrefix+"vn9wg.netdev"] == "" {
		t.Error("wireguard link not rendered")
	}
}
