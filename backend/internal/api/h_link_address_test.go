package api

import (
	"testing"
	"time"

	"strataos/internal/guests"
	"strataos/internal/network"
	"strataos/internal/store"
)

// The links given to others take the NAS's domain only when everyone may
// open the interface there.
func TestPublicInterface(t *testing.T) {
	ui := func(f func(*store.AppDomain)) *store.State {
		d := &store.AppDomain{Host: "nas.example.org", Kind: "ui"}
		f(d)
		return &store.State{Remote: store.Remote{Proxy: store.AppProxy{Enabled: true, Domains: []*store.AppDomain{{Host: "app.example.org", Kind: "app"}, d}}}}
	}
	if got := publicInterface(ui(func(*store.AppDomain) {})); got != "https://nas.example.org" {
		t.Fatalf("public domain: %q", got)
	}
	for name, f := range map[string]func(*store.AppDomain){
		"home network only": func(d *store.AppDomain) { d.LANOnly = true },
		"chosen visitors":   func(d *store.AppDomain) { d.AllowedIPs = []string{"192.0.2.1"} },
		"local name":        func(d *store.AppDomain) { d.Host = "nas.local" },
		"no certificate":    func(d *store.AppDomain) { d.CertError = "refused" },
	} {
		if got := publicInterface(ui(f)); got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
	off := ui(func(*store.AppDomain) {})
	off.Remote.Proxy.Enabled = false
	if got := publicInterface(off); got != "" {
		t.Errorf("proxy off: %q", got)
	}
}

// Who gives a pass gets its Wi-Fi code to show first; nobody else does.
func TestPassWiFiCode(t *testing.T) {
	now := time.Now()
	home := &guests.Home{Owner: "boss", WiFi: guests.WiFi{Mode: guests.WiFiManual, SSID: "Box", Password: "secret-pass", Security: "WPA"}}
	st := &store.State{Users: []*store.User{{Username: "boss", Role: "admin"}}}
	st.GuestsApp.Homes = []*guests.Home{home}
	p := guests.Pass{Home: "boss", WiFi: true, Expires: now.Add(time.Hour)}
	if v := viewPass(st, p, true, now); v.WiFiCode == nil || v.WiFiCode.SSID != "Box" || v.WiFiCode.Isolated {
		t.Fatalf("manual Wi-Fi: %+v", v.WiFiCode)
	}
	if viewPass(st, p, false, now).WiFiCode != nil {
		t.Error("Wi-Fi shown to someone who does not manage the pass")
	}
	if viewPass(st, p, true, now.Add(2*time.Hour)).WiFiCode != nil {
		t.Error("Wi-Fi of an expired pass")
	}
	p.WiFi = false
	if viewPass(st, p, true, now).WiFiCode != nil {
		t.Error("Wi-Fi of a pass that does not give it")
	}
	p.WiFi = true
	home.WiFi = guests.WiFi{Mode: guests.WiFiHotspot}
	if viewPass(st, p, true, now).WiFiCode != nil {
		t.Error("code of a hotspot that is off")
	}
	st.Network = &network.Config{AP: &network.AP{Enabled: true, SSID: "Guests", PSK: "hotspot-pass", Guest: true}}
	if v := viewPass(st, p, true, now); v.WiFiCode == nil || !v.WiFiCode.Isolated {
		t.Errorf("guest hotspot: %+v", v.WiFiCode)
	}
}
