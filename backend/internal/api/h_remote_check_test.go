package api

import (
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// fakeResolver answers A queries on a local UDP port: known names get
// their address, others NXDOMAIN.
func fakeResolver(t *testing.T, names map[string]string) string {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Skip("no UDP:", err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var p dnsmessage.Parser
			h, err := p.Start(buf[:n])
			if err != nil {
				continue
			}
			q, err := p.Question()
			if err != nil {
				continue
			}
			rh := dnsmessage.Header{ID: h.ID, Response: true, RecursionDesired: h.RecursionDesired, RecursionAvailable: true}
			ip, ok := names[q.Name.String()]
			if !ok {
				rh.RCode = dnsmessage.RCodeNameError
			}
			b := dnsmessage.NewBuilder(nil, rh)
			_ = b.StartQuestions()
			_ = b.Question(q)
			_ = b.StartAnswers()
			if ok {
				_ = b.AResource(dnsmessage.ResourceHeader{Name: q.Name, Class: dnsmessage.ClassINET, TTL: 60}, dnsmessage.AResource{A: netip.MustParseAddr(ip).As4()})
			}
			out, _ := b.Finish()
			_, _ = pc.WriteTo(out, from)
		}
	}()
	return pc.LocalAddr().String()
}

func TestPublicLookupAsksTheResolverOnly(t *testing.T) {
	srv := fakeResolver(t, map[string]string{"nas.example.net.": "203.0.113.7"})
	old := publicResolvers
	publicResolvers = []string{srv}
	defer func() { publicResolvers = old }()
	ctx := context.Background()
	if l, unchecked := publicLookup(ctx, "nas.example.net"); unchecked || !slices.Equal(l, []netip.Addr{netip.MustParseAddr("203.0.113.7")}) {
		t.Fatalf("known name: %v %v", l, unchecked)
	}
	if l, unchecked := publicLookup(ctx, "missing.example.net"); unchecked || len(l) != 0 {
		t.Fatalf("unknown name: %v %v", l, unchecked)
	}
	// A name of the hosts file (localhost) is not public.
	if l, unchecked := publicLookup(ctx, "localhost"); unchecked || len(l) != 0 {
		t.Fatalf("hosts file consulted: %v %v", l, unchecked)
	}
	// No resolver answers: unchecked.
	pc, _ := net.ListenPacket("udp4", "127.0.0.1:0")
	silent := pc.LocalAddr().String()
	defer pc.Close()
	publicResolvers = []string{silent}
	c, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if l, unchecked := publicLookup(c, "nas.example.net"); !unchecked || len(l) != 0 {
		t.Fatalf("silent resolver: %v %v", l, unchecked)
	}
}

func TestHostsLookupReadsTheFileEachTime(t *testing.T) {
	p := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(p, []byte("127.0.0.1 localhost\n::1 localhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if l := hostsLookup(p, "reach.example.net"); len(l) != 0 {
		t.Fatal(l)
	}
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("127.0.0.1 other reach.example.net # added\n# 10.0.0.1 reach.example.net\n::1 reach.example.net\n")
	f.Close()
	if l := hostsLookup(p, "Reach.Example.Net."); !slices.Equal(l, []netip.Addr{netip.MustParseAddr("127.0.0.1")}) {
		t.Fatal(l)
	}
}
