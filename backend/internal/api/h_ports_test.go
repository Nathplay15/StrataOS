package api

import (
	"strconv"
	"testing"

	"strataos/internal/firewall"
	"strataos/internal/store"
)

const ssSample = `udp   UNCONN 0      0            0.0.0.0:5353       0.0.0.0:*    users:(("avahi-daemon",pid=612,fd=12))
udp   UNCONN 0      0      192.0.2.10%eth0:68         0.0.0.0:*    users:(("systemd-network",pid=400,fd=18))
udp   UNCONN 0      0            0.0.0.0:51820      0.0.0.0:*
udp   UNCONN 0      0            0.0.0.0:41234      0.0.0.0:*    users:(("avahi-daemon",pid=612,fd=14))
tcp   LISTEN 0      50           0.0.0.0:445        0.0.0.0:*    users:(("smbd",pid=900,fd=30))
tcp   LISTEN 0      50              [::]:445           [::]:*    users:(("smbd",pid=900,fd=28))
tcp   LISTEN 0      4096       127.0.0.1:6600       0.0.0.0:*    users:(("sidecar",pid=77,fd=3))
tcp   LISTEN 0      4096           [::1]:631           [::]:*    users:(("cupsd",pid=78,fd=3))
tcp   LISTEN 0      4096               *:7070             *:*    users:(("strata",pid=500,fd=9))
tcp   LISTEN 0      4096         0.0.0.0:3001       0.0.0.0:*    users:(("docker-proxy",pid=1500,fd=4))
tcp   LISTEN 0      512                *:8096             *:*    users:(("jellyfin",pid=1700,fd=300))
`

func TestParseListeners(t *testing.T) {
	l := parseListeners(ssSample)
	got := map[string]string{}
	for _, x := range l {
		got[x.proto+":"+strconv.Itoa(x.port)] = x.prog
	}
	for k, prog := range map[string]string{"udp:5353": "avahi-daemon", "udp:51820": "", "tcp:445": "smbd", "tcp:7070": "strata", "tcp:3001": "docker-proxy", "tcp:8096": "jellyfin"} {
		if p, ok := got[k]; !ok || p != prog {
			t.Errorf("%s: %q %v, want %q", k, p, ok, prog)
		}
	}
	for _, k := range []string{"tcp:6600", "tcp:631", "udp:68"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s listed: other machines cannot reach it", k)
		}
	}
	if len(l) != 7 {
		t.Errorf("%d listeners, want 7 (IPv4 and IPv6 once): %+v", len(l), l)
	}
}

func TestPortServices(t *testing.T) {
	l := parseListeners(ssSample)
	list := portServices(portFacts{http: "7070", https: "7443", files: store.FileServices{FTPPassiveMin: 50000, FTPPassiveMax: 50050}}, l)
	on := map[string]bool{}
	for _, s := range list {
		on[s.ID] = s.On
		for _, p := range s.Ports { // what the picker puts in a rule is valid
			if err := firewall.ValidPorts(p.Ports); err != nil || (p.Proto != "tcp" && p.Proto != "udp") {
				t.Errorf("%s: %+v: %v", s.ID, p, err)
			}
		}
		if s.ID == "ftp" && s.Ports[0].Ports != "21,50000-50050" {
			t.Errorf("ftp ports: %s", s.Ports[0].Ports)
		}
	}
	for id, want := range map[string]bool{"web": true, "smb": true, "discovery": true, "vpn": true, "nfs": false, "webdav": false, "ssh": false, "ftp": false, "mail": false} {
		if on[id] != want {
			t.Errorf("%s on=%v, want %v", id, on[id], want)
		}
	}
	others := otherPrograms(list, l, map[string]bool{"tcp3001": true})
	if len(others) != 1 || others[0].Name != "jellyfin" || others[0].Ports[0].Host != 8096 {
		t.Errorf("other programs: %+v", others)
	}
}

func TestPortsRoute(t *testing.T) {
	if !inPorts("80,443,8000-8100", 8050) || inPorts("80,443", 444) || inPorts("", 1) {
		t.Error("inPorts")
	}
}
