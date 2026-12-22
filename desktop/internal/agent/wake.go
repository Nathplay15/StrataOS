package agent

// Waking the NAS (Wake-on-LAN, NAS 0.19.1): while the NAS answers, the
// agent keeps the addresses of its cards with Wake-on-LAN on (GET
// /api/energy/wakeinfo) in the account's folder; when it sleeps or is off,
// the window sends it a magic packet on the local network.

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"strataos-sync/internal/api"
)

const (
	wakeFile  = "wake.json"
	wakeEvery = 6 * time.Hour
)

type wakeCard struct {
	Iface      string   `json:"iface"`
	MAC        string   `json:"mac"`
	Broadcasts []string `json:"broadcasts"`
}

type wakeInfo struct {
	Cards    []wakeCard `json:"cards"`
	Port     int        `json:"port"`
	Hostname string     `json:"hostname,omitempty"`
	Fetched  time.Time  `json:"fetched"`
}

func loadWake(dir string) *wakeInfo {
	b, err := os.ReadFile(filepath.Join(dir, wakeFile))
	if err != nil {
		return nil
	}
	var w wakeInfo
	if json.Unmarshal(b, &w) != nil {
		return nil
	}
	return &w
}

// refreshWake reads the wake addresses of the NAS now and then (an older
// NAS without the route keeps what was known).
func refreshWake(ctx context.Context, c *api.Client, dir string) {
	if w := loadWake(dir); w != nil && time.Since(w.Fetched) < wakeEvery {
		return
	}
	var w wakeInfo
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := c.Call(cctx, "GET", "/api/energy/wakeinfo", nil, nil, &w); err != nil {
		return
	}
	w.Fetched = time.Now()
	if b, err := json.Marshal(w); err == nil {
		_ = os.WriteFile(filepath.Join(dir, wakeFile), b, 0o600)
	}
}

// magicPacket is 6 × 0xFF then 16 × the MAC address.
func magicPacket(hw net.HardwareAddr) []byte {
	p := make([]byte, 0, 102)
	for i := 0; i < 6; i++ {
		p = append(p, 0xFF)
	}
	for i := 0; i < 16; i++ {
		p = append(p, hw...)
	}
	return p
}

// wakeTargets are the broadcast addresses of the NAS's networks, then the
// limited broadcast.
func wakeTargets(w *wakeInfo) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range w.Cards {
		for _, b := range append(c.Broadcasts, "255.255.255.255") {
			if ip := net.ParseIP(b); ip != nil && ip.To4() != nil && !seen[b] {
				seen[b] = true
				out = append(out, b)
			}
		}
	}
	return out
}

// sendWake sends the packets; it returns how many left.
func sendWake(w *wakeInfo) (int, error) {
	port := w.Port
	if port <= 0 || port > 65535 {
		port = 9
	}
	sent := 0
	var last error
	for _, c := range w.Cards {
		hw, err := net.ParseMAC(c.MAC)
		if err != nil || len(hw) != 6 {
			continue
		}
		for _, t := range wakeTargets(w) {
			conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP(t), Port: port})
			if err != nil {
				last = err
				continue
			}
			if _, err := conn.Write(magicPacket(hw)); err != nil {
				last = err
			} else {
				sent++
			}
			conn.Close()
		}
	}
	if sent == 0 && last == nil {
		last = errors.New("no network card of the NAS is known")
	}
	if sent > 0 {
		last = nil
	}
	return sent, last
}

func (a *Agent) wakeRoutes(handle func(string, func(*http.Request) (any, error))) {
	handle("POST /v1/accounts/{id}/wake", func(r *http.Request) (any, error) {
		x, err := a.account(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		w := loadWake(x.app.Store.Dir)
		if w == nil || len(w.Cards) == 0 {
			return nil, &httpError{http.StatusBadRequest, a.T("wake.unknown")}
		}
		n, err := sendWake(w)
		if err != nil {
			return nil, &httpError{http.StatusBadGateway, err.Error()}
		}
		return map[string]int{"sent": n}, nil
	})
}
