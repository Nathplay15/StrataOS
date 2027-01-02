package network

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func apTestDirs(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	oldAP, oldDNS, oldND, oldSC, oldRes := APDir, DNSMasqDir, NetworkdDir, APSysctl, ResolvConf
	APDir = filepath.Join(dir, "hostapd")
	DNSMasqDir = filepath.Join(dir, "dnsmasq.d")
	NetworkdDir = filepath.Join(dir, "networkd")
	APSysctl = filepath.Join(dir, "sysctl.conf")
	ResolvConf = filepath.Join(dir, "resolv.conf")
	os.WriteFile(ResolvConf, []byte("nameserver 192.168.1.1\nnameserver 127.0.0.53\n"), 0o644)
	t.Cleanup(func() { APDir, DNSMasqDir, NetworkdDir, APSysctl, ResolvConf = oldAP, oldDNS, oldND, oldSC, oldRes })
}

func TestValidateAP(t *testing.T) {
	wl := []string{"wlan0"}
	good := Config{AP: &AP{Enabled: true, Iface: "wlan0", SSID: "Strata-Guest", PSK: "password123", Channel: 6, Security: "wpa2+wpa3", Guest: true, Portal: true}}
	if err := ValidateAP(&good, wl); err != nil {
		t.Fatalf("valid: %v", err)
	}
	bad := []Config{
		{AP: &AP{Enabled: true, Iface: "eth0", SSID: "x", PSK: "password123"}},                                        // not wireless
		{AP: &AP{Enabled: true, Iface: "wlan0", SSID: "", PSK: "password123"}},                                        // no ssid
		{AP: &AP{Enabled: true, Iface: "wlan0", SSID: "x", PSK: "short"}},                                             // psk too short
		{AP: &AP{Enabled: true, Iface: "wlan0", SSID: "x", PSK: "password123", Channel: 200}},                         // bad channel
		{AP: &AP{Enabled: true, Iface: "wlan0", SSID: "x"}},                                                           // open hotspot refused
		{AP: &AP{Enabled: true, Iface: "wlan0", SSID: "x", PSK: "password123", Security: "wep"}},                      // bad security
		{Interfaces: []Iface{{Name: "wlan0"}}, AP: &AP{Enabled: true, Iface: "wlan0", SSID: "x", PSK: "password123"}}, // iface also in Interfaces
		{WiFi: []WiFi{{Name: "wlan0", SSID: "Home", PSK: "password123", Enabled: true}},
			AP: &AP{Enabled: true, Iface: "wlan0", SSID: "x", PSK: "password123"}}, // STA + AP on the same radio
	}
	for i, c := range bad {
		if err := ValidateAP(&c, wl); err == nil {
			t.Errorf("case %d should fail", i)
		}
	}
	// Disabled AP is not checked.
	off := Config{AP: &AP{Enabled: false}}
	if err := ValidateAP(&off, wl); err != nil {
		t.Errorf("disabled: %v", err)
	}
}

func TestAPConfRender(t *testing.T) {
	apTestDirs(t)
	ap := AP{Enabled: true, Iface: "wlan0", SSID: "Strata-Guest", PSK: "pass word1", Channel: 36, Hidden: true, Security: "wpa3", Guest: true, Portal: true}
	c := apHostapdConf(ap)
	for _, want := range []string{"interface=wlan0", "ssid=Strata-Guest", "channel=36", "hw_mode=a", "ignore_broadcast_ssid=1", "wpa_key_mgmt=SAE", "ieee80211w=2", "wpa_passphrase=pass word1", "# guest=1", "# portal=1"} {
		if !strings.Contains(c, want) {
			t.Errorf("hostapd conf missing %q:\n%s", want, c)
		}
	}
	// A passphrase with a quote must be refused at validation, never written.
	if err := ValidateAP(&Config{AP: &AP{Enabled: true, Iface: "wlan0", SSID: "x\"y", PSK: "password123"}}, []string{"wlan0"}); err == nil {
		t.Errorf("SSID with a quote should fail validation")
	}
	d := apDnsmasqConf(ap)
	for _, want := range []string{"interface=wlan0", "dhcp-range=10.99.0.10,10.99.0.250", "dhcp-option=3,10.99.0.1", "address=/#/10.99.0.1"} {
		if !strings.Contains(d, want) {
			t.Errorf("dnsmasq conf missing %q:\n%s", want, d)
		}
	}
	// Without the portal, upstream DNS is used, never the loopback stub.
	d2 := apDnsmasqConf(AP{Iface: "wlan0"})
	if !strings.Contains(d2, "server=192.168.1.1") || strings.Contains(d2, "127.0.0.53") || strings.Contains(d2, "address=/#/") {
		t.Errorf("dnsmasq conf without portal:\n%s", d2)
	}
	n := apNetwork("wlan0")
	if !strings.Contains(n, "Name=wlan0") || !strings.Contains(n, "Address=10.99.0.1/24") {
		t.Errorf("network file:\n%s", n)
	}
}

func TestAPNFT(t *testing.T) {
	// Guest with portal: isolated by interface (v4 and v6), input chain
	// before the NAS firewall, DHCP/DNS/ND and the portal ports only.
	guest := apNFT([]apIface{{name: "wlan0", guest: true, portal: true}})
	for _, want := range []string{
		"table inet strata_ap", "10.99.0.0/24", "ip saddr @ap4 masquerade",
		"chain input {\n\t\ttype filter hook input priority filter; policy accept;",
		"iifname \"wlan0\" ct state established,related accept",
		"iifname \"wlan0\" udp sport 68 udp dport 67 accept",
		"iifname \"wlan0\" udp sport 546 udp dport 547 accept",
		"iifname \"wlan0\" udp dport 53 accept",
		"iifname \"wlan0\" tcp dport 53 accept",
		"iifname \"wlan0\" icmpv6 type { nd-router-solicit, nd-neighbor-solicit, nd-neighbor-advert } accept",
		"iifname \"wlan0\" tcp dport { 80, 7443 } accept",
		"iifname \"wlan0\" drop",
		"chain forward {\n\t\ttype filter hook forward priority filter; policy accept;",
		"iifname \"wlan0\" ct state established,related accept",
		"iifname \"wlan0\" ip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10, 169.254.0.0/16 } drop",
		"iifname \"wlan0\" ip6 daddr { fc00::/7, fe80::/10, ::1/128 } drop",
		"oifname \"wlan0\" ct state established,related accept",
		"oifname \"wlan0\" drop",
	} {
		if !strings.Contains(guest, want) {
			t.Errorf("guest nft missing %q:\n%s", want, guest)
		}
	}
	for _, bad := range []string{"7070", "tcp dport 22", "ip saddr @ap4 ip6", "ip saddr @ap4 ip daddr"} {
		if strings.Contains(guest, bad) {
			t.Errorf("guest nft must not contain %q:\n%s", bad, guest)
		}
	}
	// The input drop comes after the portal accept.
	if i, j := strings.Index(guest, "tcp dport { 80, 7443 } accept"), strings.Index(guest, "iifname \"wlan0\" drop"); i < 0 || j < i {
		t.Errorf("portal accept must come before the input drop:\n%s", guest)
	}
	// Guest without portal: no web port at all, still isolated.
	noPortal := apNFT([]apIface{{name: "wlan0", guest: true}})
	if strings.Contains(noPortal, "{ 80, 7443 }") || !strings.Contains(noPortal, "iifname \"wlan0\" drop") {
		t.Errorf("guest without portal:\n%s", noPortal)
	}
	// Non-guest: NAT only, no isolation chains.
	open := apNFT([]apIface{{name: "wlan0"}})
	if strings.Contains(open, "drop") || strings.Contains(open, "chain input") || strings.Contains(open, "chain forward") || strings.Contains(open, "iifname") {
		t.Errorf("non-guest AP must not isolate:\n%s", open)
	}
	if !strings.Contains(open, "masquerade") {
		t.Errorf("NAT missing:\n%s", open)
	}
	// Mixed interfaces: only the guest one is isolated.
	mixed := apNFT([]apIface{{name: "wlan0", guest: true}, {name: "wlan1", portal: true}})
	if !strings.Contains(mixed, "iifname \"wlan0\" drop") || strings.Contains(mixed, "wlan1") || strings.Contains(mixed, "{ 80, 7443 }") {
		t.Errorf("mixed AP interfaces:\n%s", mixed)
	}
}

func TestWriteAP(t *testing.T) {
	apTestDirs(t)
	c := Config{AP: &AP{Enabled: true, Iface: "wlan0", SSID: "Strata-Guest", PSK: "password123", Guest: true}}
	if err := writeAP(c); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{apHostapdFile("wlan0"), apDnsmasqFile("wlan0"), APSysctl} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	st, err := os.Stat(apHostapdFile("wlan0"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("hostapd conf must be 0600, got %v", st)
	}
	g, p := apState("wlan0")
	if !g || p {
		t.Errorf("apState = guest=%v portal=%v, want true,false", g, p)
	}
	if len(apLinks()) != 1 || apLinks()[0] != "wlan0" {
		t.Errorf("apLinks = %v", apLinks())
	}
	// Disabled: everything StrataOS wrote goes away.
	if err := writeAP(Config{}); err != nil {
		t.Fatal(err)
	}
	if len(apLinks()) != 0 {
		t.Errorf("apLinks after disable = %v", apLinks())
	}
	if _, err := os.Stat(apHostapdFile("wlan0")); !os.IsNotExist(err) {
		t.Errorf("hostapd conf should be removed")
	}
	if _, err := os.Stat(APSysctl); !os.IsNotExist(err) {
		t.Errorf("sysctl file should be removed")
	}
}

func TestWPAMultiProfileConf(t *testing.T) {
	c := wpaConf("wlan0", []WiFi{
		{Name: "wlan0", SSID: "Home", PSK: "password123", Enabled: true, Priority: 10, Security: "wpa2"},
		{Name: "wlan0", SSID: "Cafe", Enabled: true},
		{Name: "wlan0", SSID: "Work", PSK: "password456", Enabled: false, Security: "wpa3"},
	})
	if strings.Count(c, "network={") != 2 {
		t.Errorf("disabled profile must not be written:\n%s", c)
	}
	for _, want := range []string{"priority=10", "key_mgmt=WPA-PSK\n", "key_mgmt=NONE", "ssid=\"Home\"", "ssid=\"Cafe\""} {
		if !strings.Contains(c, want) {
			t.Errorf("conf missing %q:\n%s", want, c)
		}
	}
	// WPA3 profile: SAE.
	c2 := wpaConf("wlan0", []WiFi{{Name: "wlan0", SSID: "Corp", PSK: "password123", Enabled: true, Security: "wpa3"}})
	if !strings.Contains(c2, "key_mgmt=SAE") {
		t.Errorf("wpa3 should be SAE:\n%s", c2)
	}
	// Default security negotiates WPA2 or WPA3.
	c3 := wpaConf("wlan0", []WiFi{{Name: "wlan0", SSID: "Home", PSK: "password123", Enabled: true}})
	if !strings.Contains(c3, "key_mgmt=WPA-PSK SAE") {
		t.Errorf("auto should be WPA-PSK SAE:\n%s", c3)
	}
}

// A guest hotspot is fail-closed: the nft isolation table is applied and
// verified before hostapd starts, and when nft fails the guest AP is
// stopped and never started (no open hotspot on the LAN).
func TestActivateAPGuestFailClosed(t *testing.T) {
	apTestDirs(t)
	if err := writeAP(Config{AP: &AP{Enabled: true, Iface: "wlan0", SSID: "Guest", PSK: "password123", Guest: true, Portal: true}}); err != nil {
		t.Fatal(err)
	}
	oldRun, oldInput := sysRun, sysRunInput
	t.Cleanup(func() { sysRun, sysRunInput = oldRun, oldInput })

	var calls []string
	nftErr := error(nil)
	sysRunInput = func(stdin, name string, args ...string) (string, error) {
		calls = append(calls, name+" -f -")
		if !strings.Contains(stdin, "iifname \"wlan0\" drop") {
			t.Errorf("nft input without guest isolation:\n%s", stdin)
		}
		return "", nftErr
	}
	sysRun = func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return "", nil
	}

	// Happy path: nft first, verified, then hostapd and the portal.
	activateAP([]string{"wlan0"})
	joined := strings.Join(calls, "\n")
	iNFT := strings.Index(joined, "nft -f -")
	iList := strings.Index(joined, "nft list table inet strata_ap")
	iHostapd := strings.Index(joined, "systemctl restart strata-hostapd@wlan0.service")
	if iNFT < 0 || iList < iNFT || iHostapd < iList {
		t.Errorf("order nft < verify < hostapd expected:\n%s", joined)
	}

	// nft fails: hostapd/portal are stopped, never (re)started.
	calls = nil
	nftErr = os.ErrPermission
	activateAP([]string{"wlan0"})
	joined = strings.Join(calls, "\n")
	for _, bad := range []string{"restart strata-hostapd", "enable strata-hostapd", "restart strata-portal", "restart dnsmasq"} {
		if strings.Contains(joined, bad) {
			t.Errorf("guest AP started despite nft failure (%s):\n%s", bad, joined)
		}
	}
	for _, want := range []string{"disable --now strata-hostapd@wlan0.service", "disable --now strata-portal@wlan0.service"} {
		if !strings.Contains(joined, want) {
			t.Errorf("guest AP not stopped on nft failure (%s):\n%s", want, joined)
		}
	}

	// The table missing after a "successful" apply is a failure too.
	calls = nil
	nftErr = nil
	sysRun = func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "nft" {
			return "", os.ErrNotExist
		}
		return "", nil
	}
	activateAP([]string{"wlan0"})
	if strings.Contains(strings.Join(calls, "\n"), "restart strata-hostapd") {
		t.Errorf("guest AP started with the nft table missing:\n%s", strings.Join(calls, "\n"))
	}
}

// A non-guest AP keeps starting when nft fails (LAN access is its point;
// only NAT is missing), and removing the AP stops it before the table goes.
func TestActivateAPNonGuestAndRemoval(t *testing.T) {
	apTestDirs(t)
	if err := writeAP(Config{AP: &AP{Enabled: true, Iface: "wlan0", SSID: "Home", PSK: "password123"}}); err != nil {
		t.Fatal(err)
	}
	oldRun, oldInput := sysRun, sysRunInput
	t.Cleanup(func() { sysRun, sysRunInput = oldRun, oldInput })
	var calls []string
	sysRunInput = func(stdin, name string, args ...string) (string, error) {
		calls = append(calls, name+" -f -")
		return "", os.ErrPermission
	}
	sysRun = func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return "", nil
	}
	activateAP([]string{"wlan0"})
	if !strings.Contains(strings.Join(calls, "\n"), "restart strata-hostapd@wlan0.service") {
		t.Errorf("non-guest AP should still start:\n%s", strings.Join(calls, "\n"))
	}
	// Removal: files gone, hostapd stopped, table deleted after.
	if err := writeAP(Config{}); err != nil {
		t.Fatal(err)
	}
	calls = nil
	activateAP([]string{"wlan0"})
	joined := strings.Join(calls, "\n")
	iStop := strings.Index(joined, "disable --now strata-hostapd@wlan0.service")
	iDel := strings.Index(joined, "nft delete table inet strata_ap")
	if iStop < 0 || iDel < iStop {
		t.Errorf("removal order stop < delete table expected:\n%s", joined)
	}
}

// Every line of the hostapd file is a hostapd key: hostapd refuses the whole
// file on an unknown item, and the wpa_supplicant spellings (key_mgmt,
// ignore_ssid) used before 0.18.7 kept the hotspot from ever starting
// (checked with hostapd 2.11 of Debian 13: "unknown configuration item").
func TestAPConfOnlyHostapdKeys(t *testing.T) {
	apTestDirs(t)
	known := map[string]bool{"interface": true, "driver": true, "ssid": true, "channel": true, "hw_mode": true,
		"ignore_broadcast_ssid": true, "wmm_enabled": true, "wpa": true, "rsn_pairwise": true, "wpa_key_mgmt": true,
		"ieee80211w": true, "wpa_psk": true, "wpa_passphrase": true, "country_code": true, "ieee80211d": true,
		"ieee80211n": true, "ieee80211ac": true, "ctrl_interface": true, "sae_require_mfp": true, "auth_algs": true}
	for _, sec := range []string{"wpa2", "wpa3", "auto"} {
		for _, hidden := range []bool{false, true} {
			c := apHostapdConf(AP{Enabled: true, Iface: "wlan0", SSID: "G", PSK: "password12", Channel: 6, Hidden: hidden, Security: sec})
			for _, line := range strings.Split(c, "\n") {
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				k, _, _ := strings.Cut(line, "=")
				if !known[k] {
					t.Errorf("%s/hidden=%v: %q is not a hostapd key", sec, hidden, k)
				}
			}
		}
	}
}

// Names nft keeps for itself: a chain or set with one of them makes it refuse
// the whole table, and a guest hotspot then never starts (until 0.27.0 its
// forward chain was named "fwd").
func TestAPNFTNames(t *testing.T) {
	reserved := strings.Fields("accept add all arp bridge chain continue counter ct daddr dnat drop dup element ether expires export fib flow fwd goto hash hook icmp iif inet ip ip6 jump last limit log map mark masquerade meta netdev notrack numgen oif osf policy priority queue quota redirect reject return rt saddr set snat socket synproxy table tcp timeout tproxy type udp vlan vmap xt")
	out := apNFT([]apIface{{name: "wlan0", guest: true, portal: true}})
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) > 1 && (f[0] == "chain" || f[0] == "set") && slices.Contains(reserved, f[1]) {
			t.Errorf("nft refuses the name %q: %s", f[1], l)
		}
	}
}

// The Raspberry Pi chip cannot run a WPA3 access point: "automatic" is WPA2 there.
func TestAPSecurityOfRadio(t *testing.T) {
	old := sysClassNet
	sysClassNet = t.TempDir()
	t.Cleanup(func() { sysClassNet = old })
	for iface, drv := range map[string]string{"wlan0": "brcmfmac", "wlan1": "iwlwifi"} {
		d := filepath.Join(sysClassNet, iface, "device")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/sys/bus/drivers/"+drv, filepath.Join(d, "driver")); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ iface, sec, want string }{
		{"wlan0", "auto", "wpa_key_mgmt=WPA-PSK\nieee80211w=0\n"},
		{"wlan0", "wpa2+wpa3", "wpa_key_mgmt=WPA-PSK\n"},
		{"wlan1", "", "wpa_key_mgmt=WPA-PSK SAE\n"},
	} {
		if out := apHostapdConf(AP{Iface: c.iface, SSID: "G", PSK: "password12", Security: c.sec}); !strings.Contains(out, c.want) {
			t.Errorf("%s %q: no %q in\n%s", c.iface, c.sec, c.want, out)
		}
	}
}

func TestUpstreamDNSBehindStub(t *testing.T) {
	apTestDirs(t)
	old := resolvedConf
	resolvedConf = filepath.Join(t.TempDir(), "resolv.conf")
	t.Cleanup(func() { resolvedConf = old })
	os.WriteFile(ResolvConf, []byte("nameserver 127.0.0.53\n"), 0o644)
	os.WriteFile(resolvedConf, []byte("nameserver 192.0.2.1\n"), 0o644)
	if got := upstreamDNS(); !slices.Equal(got, []string{"192.0.2.1"}) {
		t.Fatalf("%v", got)
	}
}

// With Docker, whose forwarding policy is drop, the clients of the hotspot
// still reach the Internet.
func TestHotspotNextToDocker(t *testing.T) {
	r := DockerForwardRules(Config{AP: &AP{Enabled: true, Iface: "wlan0"}}, nil)
	if len(r) != 3 || strings.Join(r[1], " ") != "-i wlan0 -m comment --comment strata-vnet -j ACCEPT" {
		t.Fatalf("%v", r)
	}
	if r := DockerForwardRules(Config{AP: &AP{Iface: "wlan0"}}, nil); len(r) != 0 {
		t.Fatalf("hotspot off: %v", r)
	}
}

// At boot the rules come before the access point, and a guest one without its
// isolation stays off.
func TestStartAPAtBoot(t *testing.T) {
	apTestDirs(t)
	oldRun, oldInput := sysRun, sysRunInput
	t.Cleanup(func() { sysRun, sysRunInput = oldRun, oldInput })
	var calls []string
	sysRun = func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return "", nil
	}
	nftErr := error(nil)
	sysRunInput = func(in, name string, args ...string) (string, error) {
		calls = append(calls, "rules")
		return "", nftErr
	}
	StartAP()
	if len(calls) != 0 {
		t.Fatalf("no access point: %v", calls)
	}
	if err := writeAP(Config{AP: &AP{Enabled: true, Iface: "wlan0", SSID: "G", PSK: "password12", Guest: true}}); err != nil {
		t.Fatal(err)
	}
	StartAP()
	start := "systemctl start strata-hostapd@wlan0.service"
	if r, u := slices.Index(calls, "rules"), slices.Index(calls, start); r != 0 || u < 1 {
		t.Fatalf("order: %v", calls)
	}
	calls, nftErr = nil, os.ErrPermission
	StartAP()
	if slices.Contains(calls, start) || !slices.Contains(calls, "systemctl stop strata-hostapd@wlan0.service") {
		t.Fatalf("guest access point started without its isolation: %v", calls)
	}
}
