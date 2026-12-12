package network

import (
	"context"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"strataos/internal/sys"
)

// WiFi is one saved network of a wireless link (several entries may share
// the same Name: a profile list with priorities). The IP configuration of the
// link itself stays in Interfaces (a wlan is managed there like any other
// link); this entry only carries the credentials. The password is a secret: it
// is masked in API answers, like the other secrets of the settings.
type WiFi struct {
	Name     string `json:"name"`               // wlan0
	SSID     string `json:"ssid,omitempty"`     // network name
	PSK      string `json:"psk,omitempty"`      // WPA passphrase (64 hex chars = raw key)
	Hidden   bool   `json:"hidden,omitempty"`   // the network does not broadcast its name
	Enabled  bool   `json:"enabled,omitempty"`  // connect to it
	Priority int    `json:"priority,omitempty"` // higher connects first (0 = order of the list)
	// Security: "", "auto", "wpa2", "wpa3" or "wpa2+wpa3" (WPA3 = SAE). The
	// default lets wpa_supplicant negotiate WPA2 or WPA3.
	Security string `json:"security,omitempty"`
}

// wifiSecurities are the accepted values of WiFi.Security.
var wifiSecurities = map[string]bool{"": true, "auto": true, "wpa2": true, "wpa3": true, "wpa2+wpa3": true}

var (
	// WPAConfDir holds the wpa_supplicant configurations written by StrataOS
	// (variable so tests can point it elsewhere). Debian's
	// wpa_supplicant@<link>.service reads wpa_supplicant-<link>.conf there.
	WPAConfDir = "/etc/wpa_supplicant"
	wpaPrefix  = "wpa_supplicant-"
	// wpaOldPrefix: the files of 0.15.0–0.15.1, which nothing read.
	wpaOldPrefix = "strata-"
	// wpaMarker starts every file StrataOS writes: only those are removed.
	wpaMarker = "# Managed by StrataOS\n"
	// SysNetDir is where the kernel lists the links (variable for tests).
	SysNetDir = "/sys/class/net"
)

// Wireless lists the wireless links of the machine: a /sys/class/net entry
// with a wireless (or phy80211) directory.
func Wireless() []string {
	ents, err := os.ReadDir(SysNetDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		dir := filepath.Join(SysNetDir, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "wireless")); err == nil {
			out = append(out, e.Name())
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "phy80211")); err == nil {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// validWiFi checks one wireless entry.
func validWiFi(w WiFi) error {
	if !ifNameRe.MatchString(w.Name) {
		return fmt.Errorf("invalid interface name %q", w.Name)
	}
	if !wifiSecurities[w.Security] {
		return fmt.Errorf("%s: unknown security %q (auto, wpa2, wpa3 or wpa2+wpa3)", w.Name, w.Security)
	}
	if w.Security == "wpa3" && w.PSK == "" {
		return fmt.Errorf("%s: WPA3 needs a password (an open network cannot be WPA3)", w.Name)
	}
	if !w.Enabled {
		return nil
	}
	if w.SSID == "" || len(w.SSID) > 32 {
		return fmt.Errorf("%s: the network name (SSID) is 1 to 32 bytes", w.Name)
	}
	for i := 0; i < len(w.SSID); i++ {
		if w.SSID[i] < 0x20 || w.SSID[i] == 0x7f {
			return fmt.Errorf("%s: the network name contains control characters", w.Name)
		}
	}
	if w.PSK == "" {
		return nil // open network
	}
	if len(w.PSK) == 64 {
		if _, err := hex.DecodeString(w.PSK); err == nil {
			return nil // raw key (PMK), written unquoted
		}
	}
	if len(w.PSK) < 8 || len(w.PSK) > 63 {
		return fmt.Errorf("%s: the WiFi password is 8 to 63 characters (or a 64-digit hexadecimal key)", w.Name)
	}
	for i := 0; i < len(w.PSK); i++ {
		if w.PSK[i] < 0x20 || w.PSK[i] > 0x7e {
			return fmt.Errorf("%s: the WiFi password must be printable ASCII", w.Name)
		}
	}
	return nil
}

// ValidateWiFi checks the wireless entries against the wireless links present.
func ValidateWiFi(c *Config, wireless []string) error {
	wl := map[string]bool{}
	for _, w := range wireless {
		wl[w] = true
	}
	seen := map[string]bool{}
	for _, w := range c.WiFi {
		if err := validWiFi(w); err != nil {
			return err
		}
		if !wl[w.Name] {
			return fmt.Errorf("%s: no wireless interface with this name on this machine", w.Name)
		}
		key := w.Name + "\x00" + w.SSID
		if seen[key] {
			return fmt.Errorf("%s: the network %q is saved twice on this interface", w.Name, w.SSID)
		}
		seen[key] = true
	}
	return nil
}

// wpaValue renders a wpa_supplicant string value: quoted when safe, hexadecimal
// otherwise, so a name can never inject configuration lines.
func wpaValue(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\\' || s[i] < 0x20 || s[i] == 0x7f {
			return hex.EncodeToString([]byte(s))
		}
	}
	return `"` + s + `"`
}

// wpaPSK is the 256-bit key of a WPA passphrase for an SSID (IEEE 802.11i:
// PBKDF2-HMAC-SHA1, 4096 rounds, the SSID as salt), as wpa_passphrase
// computes it. Written as 64 hexadecimal digits, it needs no quoting and a
// passphrase of any content (quotes, backslashes, 32 characters…) is exact.
func wpaPSK(passphrase, ssid string) string {
	k, err := pbkdf2.Key(sha1.New, passphrase, []byte(ssid), 4096, 32)
	if err != nil {
		return ""
	}
	return hex.EncodeToString(k)
}

func isRawKey(psk string) bool {
	if len(psk) != 64 {
		return false
	}
	_, err := hex.DecodeString(psk)
	return err == nil
}

// keyMgmt is the wpa_supplicant key_mgmt of one saved network.
func keyMgmt(w WiFi) string {
	if w.PSK == "" {
		return "NONE"
	}
	switch w.Security {
	case "wpa2":
		return "WPA-PSK"
	case "wpa3":
		return "SAE"
	case "wpa2+wpa3":
		return "WPA-PSK SAE"
	default: // "", "auto": let wpa_supplicant negotiate WPA2 or WPA3
		return "WPA-PSK SAE"
	}
}

// wpaConf renders the wpa_supplicant configuration of one wireless link:
// one network block per enabled saved network, with its priority (higher
// connects first; 0 takes the order of the list).
func wpaConf(iface string, nets []WiFi) string {
	var b strings.Builder
	b.WriteString(wpaMarker)
	b.WriteString("ctrl_interface=DIR=/var/run/wpa_supplicant GROUP=netdev\n")
	for i, w := range nets {
		if !w.Enabled {
			continue
		}
		prio := w.Priority
		if prio <= 0 {
			prio = i + 1
		}
		b.WriteString("\nnetwork={\n")
		fmt.Fprintf(&b, "\tssid=%s\n", wpaValue(w.SSID))
		switch {
		case w.PSK == "":
			b.WriteString("\tkey_mgmt=NONE\n")
		case isRawKey(w.PSK):
			fmt.Fprintf(&b, "\tpsk=%s\n", strings.ToLower(w.PSK)) // raw key: unquoted hex
		default:
			fmt.Fprintf(&b, "\tpsk=%s\n", wpaPSK(w.PSK, w.SSID))
		}
		if w.PSK != "" {
			fmt.Fprintf(&b, "\tkey_mgmt=%s\n", keyMgmt(w))
		}
		if w.Hidden {
			b.WriteString("\tscan_ssid=1\n")
		}
		fmt.Fprintf(&b, "\tpriority=%d\n", prio)
		b.WriteString("}\n")
	}
	return b.String()
}

// ours reports whether a wpa_supplicant file was written by StrataOS.
func ours(path string) bool {
	if strings.HasPrefix(filepath.Base(path), wpaOldPrefix) {
		return true
	}
	b, err := os.ReadFile(path)
	return err == nil && strings.HasPrefix(string(b), wpaMarker)
}

// wpaFile is the configuration file of a wireless link.
func wpaFile(link string) string { return filepath.Join(WPAConfDir, wpaPrefix+link+".conf") }

// writeWPA (re)writes the wpa_supplicant configurations of the wireless links
// that have at least one enabled saved network (all of them in one file, with
// their priorities) and removes the ones (written by StrataOS) of the links
// without any. With no WiFi configured and no leftover configuration, it does
// not even create the directory.
func writeWPA(c Config) error {
	byLink := map[string][]WiFi{}
	for _, w := range c.WiFi {
		if w.Enabled {
			byLink[w.Name] = append(byLink[w.Name], w)
		}
	}
	var old []string
	for _, pre := range []string{wpaPrefix, wpaOldPrefix} {
		m, _ := filepath.Glob(filepath.Join(WPAConfDir, pre+"*.conf"))
		for _, f := range m {
			if ours(f) {
				old = append(old, f)
			}
		}
	}
	if len(byLink) == 0 && len(old) == 0 {
		return nil
	}
	if err := os.MkdirAll(WPAConfDir, 0o755); err != nil {
		return err
	}
	for _, f := range old {
		base := filepath.Base(f)
		name := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(base, wpaPrefix), wpaOldPrefix), ".conf")
		if strings.HasPrefix(base, wpaOldPrefix) || len(byLink[name]) == 0 {
			_ = os.Remove(f)
		}
	}
	for name, nets := range byLink {
		if err := sys.WriteFileAtomic(wpaFile(name), []byte(wpaConf(name, nets)), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// activateWiFi makes wpa_supplicant follow the files: restarted (so a new
// network or password applies to a running instance) where a configuration
// exists, stopped and disabled where it does not.
func activateWiFi(links []string) {
	for _, n := range dedupe(links) {
		unit := "wpa_supplicant@" + n + ".service"
		if _, err := os.Stat(wpaFile(n)); err == nil {
			_, _ = sysRun("systemctl", "enable", unit)
			_, _ = sysRun("systemctl", "restart", unit)
		} else {
			_, _ = sysRun("systemctl", "disable", "--now", unit)
		}
	}
}

// sysRun runs a command (variable for tests).
var sysRun = sys.Run

// wpaLinks lists the links that have a StrataOS wpa_supplicant file now.
func wpaLinks() []string {
	var out []string
	m, _ := filepath.Glob(filepath.Join(WPAConfDir, wpaPrefix+"*.conf"))
	for _, f := range m {
		if ours(f) {
			out = append(out, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), wpaPrefix), ".conf"))
		}
	}
	return out
}

// wifiLinks returns the enabled wireless links of a configuration.
func wifiLinks(c Config) []string {
	var out []string
	for _, w := range c.WiFi {
		if w.Enabled {
			out = append(out, w.Name)
		}
	}
	sort.Strings(out)
	return out
}

// iwRun runs the iw tool (variable for tests).
var iwRun = func(ctx context.Context, args ...string) (string, error) {
	return sys.RunCtx(ctx, "iw", args...)
}

// WiFiScan is one network seen around a wireless link.
type WiFiScan struct {
	SSID     string `json:"ssid"`
	BSSID    string `json:"bssid"`
	Signal   int    `json:"signalDbm"`
	Freq     int    `json:"freqMhz,omitempty"`
	Security string `json:"security"` // open | WEP | WPA | WPA2 | WPA3 | WPA/WPA2 | WPA2/WPA3
}

// Scan lists the networks visible from one wireless link, strongest first.
func Scan(ctx context.Context, iface string) ([]WiFiScan, error) {
	out, err := iwRun(ctx, "dev", iface, "scan")
	if err != nil {
		return nil, fmt.Errorf("the scan failed: %v", err)
	}
	bySSID := map[string]WiFiScan{}
	var cur *WiFiScan
	var privacy, rsn, wpa, sae bool
	flush := func() {
		if cur == nil || cur.SSID == "" {
			return
		}
		switch {
		case !privacy:
			cur.Security = "open"
		case rsn && sae && wpa:
			cur.Security = "WPA/WPA2" // WPA/WPA2 transition
		case rsn && sae:
			cur.Security = "WPA2/WPA3"
		case sae:
			cur.Security = "WPA3"
		case rsn && wpa:
			cur.Security = "WPA/WPA2"
		case rsn:
			cur.Security = "WPA2"
		case wpa:
			cur.Security = "WPA"
		default:
			cur.Security = "WEP"
		}
		if prev, ok := bySSID[cur.SSID]; !ok || cur.Signal > prev.Signal {
			bySSID[cur.SSID] = *cur
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "BSS ") {
			flush()
			cur = &WiFiScan{BSSID: strings.TrimSuffix(strings.Fields(line)[1], ":")}
			privacy, rsn, wpa, sae = false, false, false, false
			continue
		}
		if cur == nil {
			continue
		}
		switch {
		case strings.HasPrefix(line, "\tSSID: "):
			cur.SSID = strings.TrimPrefix(line, "\tSSID: ")
		case strings.HasPrefix(line, "\tsignal: "):
			if f, err := strconv.ParseFloat(strings.Fields(strings.TrimPrefix(line, "\tsignal: "))[0], 64); err == nil {
				cur.Signal = int(f)
			}
		case strings.HasPrefix(line, "\tfreq: "):
			cur.Freq, _ = strconv.Atoi(strings.Fields(strings.TrimPrefix(line, "\tfreq: "))[0])
		case strings.HasPrefix(line, "\tcapability:") && strings.Contains(line, "Privacy"):
			privacy = true
		case strings.HasPrefix(line, "\tRSN:"):
			rsn = true
		case strings.HasPrefix(line, "\tWPA:"):
			wpa = true
		case strings.HasPrefix(line, "\tAKM suites:") && strings.Contains(line, "SAE"):
			sae = true
		}
	}
	flush()
	res := make([]WiFiScan, 0, len(bySSID))
	for _, s := range bySSID {
		res = append(res, s)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Signal > res[j].Signal })
	if len(res) > 50 {
		res = res[:50]
	}
	return res, nil
}

// WiFiLinkStatus is the live state of one wireless link.
type WiFiLinkStatus struct {
	Connected bool   `json:"connected"`
	SSID      string `json:"ssid,omitempty"`
	Signal    int    `json:"signalDbm,omitempty"`
	Freq      int    `json:"freqMhz,omitempty"`
	State     string `json:"state"`
}

// LinkStatus reads the live state of a wireless link (iw dev <iface> link, plus
// the operational state of the kernel).
func LinkStatus(ctx context.Context, iface string) WiFiLinkStatus {
	st := WiFiLinkStatus{State: "unknown"}
	if b, err := os.ReadFile(filepath.Join(SysNetDir, iface, "operstate")); err == nil {
		st.State = strings.ToLower(strings.TrimSpace(string(b)))
	}
	out, err := iwRun(ctx, "dev", iface, "link")
	if err != nil || strings.Contains(out, "Not connected") {
		return st
	}
	st.Connected = true
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "\tSSID: "):
			st.SSID = strings.TrimPrefix(line, "\tSSID: ")
		case strings.HasPrefix(line, "\tsignal: "):
			if f, err := strconv.ParseFloat(strings.Fields(strings.TrimPrefix(line, "\tsignal: "))[0], 64); err == nil {
				st.Signal = int(f)
			}
		case strings.HasPrefix(line, "\tfreq: "):
			st.Freq, _ = strconv.Atoi(strings.Fields(strings.TrimPrefix(line, "\tfreq: "))[0])
		}
	}
	return st
}
