package network

import (
	"os"
	"path/filepath"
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
	for _, want := range []string{"interface=wlan0", "ssid=Strata-Guest", "channel=36", "hw_mode=a", "ignore_ssid=1", "key_mgmt=SAE", "ieee80211w=2", "wpa_passphrase=pass word1", "# guest=1", "# portal=1"} {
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
		"chain fwd {\n\t\ttype filter hook forward priority filter; policy accept;",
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
	if strings.Contains(open, "drop") || strings.Contains(open, "chain input") || strings.Contains(open, "chain fwd") || strings.Contains(open, "iifname") {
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
