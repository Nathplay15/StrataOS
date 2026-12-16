package api

import (
	"net"
	"reflect"
	"testing"
)

func TestLanIPv4(t *testing.T) {
	list := []lanCandidate{
		{"lo", net.ParseIP("127.0.0.1")},
		{"docker0", net.ParseIP("172.17.0.1")},
		{"tailscale0", net.ParseIP("100.101.102.103")},
		{"enp0s4", net.ParseIP("fe80::1")},
		{"enp0s4", net.ParseIP("203.0.113.9")},
		{"enp0s4", net.ParseIP("10.0.2.15")},
		{"wlan0", net.ParseIP("192.168.50.20")},
		{"enp0s4", net.ParseIP("169.254.3.3")},
	}
	if got, want := lanIPv4(list), []string{"10.0.2.15", "192.168.50.20", "203.0.113.9"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("lanIPv4 = %v, want %v", got, want)
	}
	if got := lanIPv4(nil); got == nil || len(got) != 0 {
		t.Fatalf("lanIPv4(nil) = %#v", got)
	}
}
