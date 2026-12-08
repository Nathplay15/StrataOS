package market

import (
	"context"
	"errors"
	"slices"
	"testing"

	"strataos/internal/netguard"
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

// A public list cannot make the NAS fetch a compose file on the LAN: the
// stack fetcher of a public source is public-only, even for an address
// whose every IP is private (security review 2026-12-08). The context is
// cancelled so that nothing on the LAN is ever contacted, fixed or not.
func TestPublicListCannotReachLAN(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, u := range []string{"https://192.168.1.1/compose.yml", "https://10.0.0.5:8443/x.yml", "https://172.16.3.2/a"} {
		if _, _, err := fetchStack(ctx, u); !errors.Is(err, netguard.ErrBlocked) {
			t.Errorf("public fetcher, %s: %v", u, err)
		}
	}
	// A ZimaOS index naming a LAN compose file: from a public source the
	// public-only fetcher is used, from a LAN mirror the LAN one.
	idx := []byte(`{"version":"2","base_url":"https://192.168.1.1/store","apps":[{"id":"x.router","compose_url":"https://192.168.1.1/admin/docker-compose.yml"}]}`)
	old := DefaultStackFetcher
	defer func() { DefaultStackFetcher = old }()
	var public []string
	DefaultStackFetcher = func(ctx context.Context, u string) ([]byte, int, error) {
		public = append(public, u)
		return fetchStack(ctx, u)
	}
	_, _ = ConvertFrom(ctx, idx, "https://8.8.8.8/index.json")
	if !slices.Contains(public, "https://192.168.1.1/admin/docker-compose.yml") {
		t.Fatalf("public list: LAN compose not fetched with the public-only fetcher: %v", public)
	}
	public = nil
	_, _ = ConvertFrom(ctx, idx, "https://192.168.1.40/index.json")
	if len(public) != 0 {
		t.Fatalf("LAN mirror: public fetcher used for %v", public)
	}
}
