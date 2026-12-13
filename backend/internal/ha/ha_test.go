package ha

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"strataos/internal/store"
)

func TestKeepalived(t *testing.T) {
	c := store.HA{Role: "primary", PeerHost: "10.0.0.2", VIP: "10.0.0.100/24", Interface: "eth0", AuthPass: "abcdef01"}
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
	p := RenderKeepalived(c, "10.0.0.1")
	for _, want := range []string{"priority 150", "nopreempt", "state BACKUP", "unicast_peer {\n        10.0.0.2", "10.0.0.100/24 dev eth0", "virtual_router_id 51"} {
		if !strings.Contains(p, want) {
			t.Errorf("primary config lacks %q", want)
		}
	}
	c.Role = "secondary"
	if s := RenderKeepalived(c, "10.0.0.2"); !strings.Contains(s, "priority 100") || !strings.Contains(s, "vrrp_startup_delay 30") {
		t.Errorf("secondary config: %s", s)
	}
	// keepalived runs as root and reads its configuration: a peer or a password
	// with a newline would inject directives — both are refused/dropped.
	bad := store.HA{PeerHost: "10.0.0.2", VIP: "10.0.0.1/24", Interface: "eth0", AuthPass: "abcdef01", Peers: []string{"10.0.0.3\n    notify /bin/sh", "10.0.0.4"}}
	if err := Validate(&bad); err == nil {
		t.Error("injected peer accepted by Validate")
	}
	p = RenderKeepalived(bad, "10.0.0.1")
	if strings.Contains(p, "notify /bin/sh") {
		t.Errorf("injected peer reached the configuration:\n%s", p)
	}
	if !strings.Contains(p, "10.0.0.4") {
		t.Errorf("valid peer dropped:\n%s", p)
	}
	for _, bad := range []store.HA{
		{PeerHost: "-oProxy", VIP: "10.0.0.1/24", Interface: "eth0", AuthPass: "abcdef01"},
		{PeerHost: "h", VIP: "10.0.0.1", Interface: "eth0", AuthPass: "abcdef01"},
		{PeerHost: "h", VIP: "10.0.0.1/24", Interface: "eth0;x", AuthPass: "abcdef01"},
		{PeerHost: "h", VIP: "10.0.0.1/24", Interface: "eth0", AuthPass: "abc\ndef01"}, // newline in the password
		{PeerHost: "h", VIP: "10.0.0.1/24", Interface: "eth0", AuthPass: "short"},
		{PeerHost: "h", VIP: "10.0.0.1/24", Interface: "eth0", AuthPass: "abcdef01", Peers: []string{"10.0.0.2\n    x"}},
	} {
		if Validate(&bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestMapPath(t *testing.T) {
	m := map[string]string{"/srv/strata/volume1": "/srv/strata/disque2", "/srv/strata/volume1/big": "/srv/strata/gros"}
	for in, want := range map[string]string{
		"/srv/strata/volume1/Docs":    "/srv/strata/disque2/Docs",
		"/srv/strata/volume1":         "/srv/strata/disque2",
		"/srv/strata/volume1/big/x":   "/srv/strata/gros/x",
		"/srv/strata/volume10/Docs":   "/srv/strata/volume10/Docs",
		"/srv/strata/other/Documents": "/srv/strata/other/Documents",
	} {
		if got := MapPath(in, m); got != want {
			t.Errorf("MapPath(%s) = %s, want %s", in, got, want)
		}
	}
	if MapPath(MapPath("/srv/strata/volume1/Docs", m), Reverse(m)) != "/srv/strata/volume1/Docs" {
		t.Error("reverse mapping")
	}
}

func TestPinCheck(t *testing.T) {
	raw := []byte("certificate bytes")
	sum := sha256.Sum256(raw)
	fp := hex.EncodeToString(sum[:])
	if err := pinCheck(fp)([][]byte{raw}, nil); err != nil {
		t.Fatalf("pinned certificate refused: %v", err)
	}
	if err := pinCheck(strings.ToUpper(fp))([][]byte{raw}, nil); err != nil {
		t.Fatalf("pinned certificate (upper case) refused: %v", err)
	}
	if pinCheck(fp)([][]byte{[]byte("another certificate")}, nil) == nil {
		t.Fatal("another certificate accepted")
	}
	// No pinned fingerprint: nothing is trusted (it used to accept anything).
	if pinCheck("")([][]byte{raw}, nil) == nil {
		t.Fatal("certificate accepted without a pin")
	}
	if pinCheck(fp)(nil, nil) == nil {
		t.Fatal("empty chain accepted")
	}
}
