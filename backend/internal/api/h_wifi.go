package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"strataos/internal/network"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// maskWiFi masks the WiFi passwords of a configuration copy, the way the other
// secrets of the settings are masked in answers (saved networks and the
// access point).
func maskWiFi(c *network.Config) {
	for i := range c.WiFi {
		if c.WiFi[i].PSK != "" {
			c.WiFi[i].PSK = "********"
		}
	}
	if c.AP != nil && c.AP.PSK != "" {
		c.AP.PSK = "********"
	}
}

// restoreMaskedWiFiPSK replaces the masked WiFi passwords of a submitted
// configuration with the saved ones (the UI sends "********" back unchanged).
// A saved network is identified by its link and SSID now that one link can
// hold several profiles.
func restoreMaskedWiFiPSK(req *network.Config, prev network.Config) {
	for i := range req.WiFi {
		if req.WiFi[i].PSK == "********" {
			for _, w := range prev.WiFi {
				if w.Name == req.WiFi[i].Name && w.SSID == req.WiFi[i].SSID {
					req.WiFi[i].PSK = w.PSK
				}
			}
		}
	}
	if req.AP != nil && req.AP.PSK == "********" && prev.AP != nil {
		req.AP.PSK = prev.AP.PSK
	}
}

// wifiRoutes: live state of the wireless links and scan. Changing the WiFi
// credentials goes through the usual PUT /api/system/network/config (applied on
// trial like every network change).
func (s *Server) wifiRoutes() {
	// Live state of every wireless link, with its saved configuration (masked).
	s.admin("GET /api/system/network/wifi", func(r *http.Request) (any, error) {
		var cfg *network.Config
		s.store.Read(func(st *store.State) { cfg = st.Network })
		out := []map[string]any{}
		for _, name := range network.Wireless() {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			st := network.LinkStatus(ctx, name)
			cancel()
			conf := map[string]any{"configured": false, "networks": []map[string]any{}}
			if cfg != nil {
				nets := []map[string]any{}
				for _, w := range cfg.WiFi {
					if w.Name == name {
						nets = append(nets, map[string]any{"ssid": w.SSID, "hidden": w.Hidden, "enabled": w.Enabled, "pskSet": w.PSK != "", "priority": w.Priority, "security": w.Security})
					}
				}
				if len(nets) > 0 {
					conf = map[string]any{"configured": true, "networks": nets}
				}
			}
			out = append(out, map[string]any{"name": name, "status": st, "config": conf})
		}
		// The access point, with its password masked like the WiFi ones.
		var ap any
		if cfg != nil && cfg.AP != nil {
			a := *cfg.AP
			if a.PSK != "" {
				a.PSK = "********"
			}
			ap = a
		}
		return map[string]any{
			"ifaces":       out,
			"ap":           ap,
			"apProblem":    network.APProblem(cfg),
			"wpaInstalled": sys.Has("wpa_supplicant"),
			"iwInstalled":  sys.Has("iw"),
			"apInstalled":  sys.Has("hostapd") && sys.Has("dnsmasq"),
		}, nil
	})

	// Networks visible from one wireless link.
	s.admin("POST /api/system/network/wifi/scan", func(r *http.Request) (any, error) {
		var req struct {
			Iface string `json:"iface"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Iface = strings.TrimSpace(req.Iface)
		wl := map[string]bool{}
		for _, w := range network.Wireless() {
			wl[w] = true
		}
		if !wl[req.Iface] {
			return nil, badRequest("not a wireless interface of this machine")
		}
		if !sys.Has("iw") {
			return nil, badRequest("iw is not installed on the NAS (apt install iw)")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		res, err := network.Scan(ctx, req.Iface)
		if err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "network", "WiFi scan on "+req.Iface)
		return map[string]any{"networks": res}, nil
	})
}
