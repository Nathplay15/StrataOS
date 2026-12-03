package market

import (
	"context"
	"testing"
)

// A source on the LAN gets the LAN client; public, loopback and cloud
// metadata addresses never do.
func TestLanHost(t *testing.T) {
	for host, want := range map[string]bool{
		"10.0.0.5": true, "192.168.1.40": true, "172.16.3.2": true,
		"8.8.8.8": false, "127.0.0.1": false, "169.254.169.254": false, "::1": false, "0.0.0.0": false,
	} {
		if got := lanHost(context.Background(), host); got != want {
			t.Errorf("lanHost(%s) = %v, want %v", host, got, want)
		}
	}
}
