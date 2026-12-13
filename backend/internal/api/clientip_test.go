package api

import (
	"net/http/httptest"
	"testing"

	"strataos/internal/proxy"
)

func TestClientIPForwardedRefused(t *testing.T) {
	for _, tc := range []struct {
		name, peer, header, value, want string
	}{
		{"plain loopback", "127.0.0.1:1234", "", "", "127.0.0.1"},
		{"forwarded public", "127.0.0.1:1234", "Cf-Connecting-IP", "203.0.113.7", "203.0.113.7"},
		{"forwarded private", "127.0.0.1:1234", "X-Forwarded-For", "192.168.1.50", proxy.ForwardedInvalid},
		{"forwarded loopback", "127.0.0.1:1234", "Cf-Connecting-IP", "127.0.0.1", proxy.ForwardedInvalid},
		{"forwarded garbage", "[::1]:1234", "X-Forwarded-For", "garbage", proxy.ForwardedInvalid},
		{"lan peer ignores header", "192.168.1.50:1234", "X-Forwarded-For", "127.0.0.1", "192.168.1.50"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.peer
		if tc.header != "" {
			r.Header.Set(tc.header, tc.value)
		}
		if got := clientIP(r); got != tc.want {
			t.Errorf("%s: clientIP = %q, want %q", tc.name, got, tc.want)
		}
	}
}
