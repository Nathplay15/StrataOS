package agent

import (
	"net"
	"slices"
	"testing"
)

func TestMagicPacket(t *testing.T) {
	hw, _ := net.ParseMAC("52:54:00:12:34:56")
	p := magicPacket(hw)
	if len(p) != 102 || p[0] != 0xFF || p[5] != 0xFF || p[6] != 0x52 || p[101] != 0x56 {
		t.Fatalf("packet %x", p)
	}
}

func TestWakeTargets(t *testing.T) {
	w := &wakeInfo{Cards: []wakeCard{{MAC: "52:54:00:12:34:56", Broadcasts: []string{"192.0.2.255", "bad", "2001:db8::1"}}, {MAC: "52:54:00:12:34:57", Broadcasts: []string{"192.0.2.255"}}}}
	if got := wakeTargets(w); !slices.Equal(got, []string{"192.0.2.255", "255.255.255.255"}) {
		t.Fatalf("targets %v", got)
	}
	if _, err := sendWake(&wakeInfo{}); err == nil {
		t.Fatal("no card: an error")
	}
}
