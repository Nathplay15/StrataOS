package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"strataos/internal/docker"
	"strataos/internal/mail"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// The network ports of the NAS by service, in one place: the firewall's
// "Add services" picker and About › Ports in use read it (GET
// /api/system/ports). The known services name their ports; what really
// listens (ss) tells which are in use, and what else is.

// portSet is the ports of a service for one protocol, as a firewall rule
// writes them ("445", "20000-20100", "80,443").
type portSet struct {
	Proto string `json:"proto"` // tcp | udp
	Ports string `json:"ports"`
}

// portService is a service of the NAS; the interface names it by its ID
// (lib/ports.ts).
type portService struct {
	ID    string    `json:"id"`
	Ports []portSet `json:"ports"`
	// On: something listens on its ports now.
	On bool `json:"on"`
	// Outside: only useful when it is reached from the Internet too.
	Outside bool `json:"outside,omitempty"`
}

// portApp is an app and its ports: a Docker app (Container: the port inside
// the container, what a guest firewall sees) or another program of the NAS.
type portApp struct {
	Name  string    `json:"name"`
	Ports []appPort `json:"ports"`
}

type appPort struct {
	Host      int    `json:"host"`
	Container int    `json:"container,omitempty"`
	Proto     string `json:"proto"`
	In        string `json:"in,omitempty"` // the container publishing it
}

// listener is a listening socket other machines can reach.
type listener struct {
	proto, prog string
	port        int
}

var ssProgRe = regexp.MustCompile(`users:\(\("([^"]+)"`)

// parseListeners reads `ss -Hlntup`, without the loopback-only sockets and
// the short-lived client ports of UDP programs.
func parseListeners(out string) []listener {
	var l []listener
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || (f[0] != "tcp" && f[0] != "udp") {
			continue
		}
		i := strings.LastIndex(f[4], ":")
		if i < 0 {
			continue
		}
		port, err := strconv.Atoi(f[4][i+1:])
		if err != nil || port <= 0 {
			continue
		}
		host, _, _ := strings.Cut(strings.Trim(f[4][:i], "[]"), "%")
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && ip.IsLoopback() {
			continue
		}
		if f[0] == "udp" && (port == 68 || port == 546) {
			continue // the DHCP client
		}
		x := listener{proto: f[0], port: port}
		if m := ssProgRe.FindStringSubmatch(line); m != nil {
			x.prog = m[1]
		}
		if !slices.Contains(l, x) {
			l = append(l, x)
		}
	}
	return l
}

// inPorts tells whether a port is in a list such as "80,443,8000-8100".
func inPorts(list string, port int) bool {
	for _, f := range strings.Split(list, ",") {
		lo, hi, isRange := strings.Cut(f, "-")
		a, _ := strconv.Atoi(lo)
		b := a
		if isRange {
			b, _ = strconv.Atoi(hi)
		}
		if port >= a && port <= b {
			return true
		}
	}
	return false
}

// portFacts is what the ports of the services depend on.
type portFacts struct {
	http, https string
	files       store.FileServices
	s3          store.S3Service
	mail        store.Mail
	vpnPort     int
	iscsi       []int
}

// portServices lists the services of the NAS with their ports.
func portServices(f portFacts, l []listener) []portService {
	tcp := func(p string) portSet { return portSet{"tcp", p} }
	udp := func(p string) portSet { return portSet{"udp", p} }
	ints := func(v []int) string {
		s := make([]string, len(v))
		for i, p := range v {
			s[i] = strconv.Itoa(p)
		}
		return strings.Join(s, ",")
	}
	if len(f.iscsi) == 0 {
		f.iscsi = []int{3260}
	}
	ftp := "21"
	if f.files.FTPPassiveMin > 0 && f.files.FTPPassiveMax > f.files.FTPPassiveMin {
		ftp += fmt.Sprintf(",%d-%d", f.files.FTPPassiveMin, f.files.FTPPassiveMax)
	}
	if f.vpnPort == 0 {
		f.vpnPort = 51820
	}
	out := []portService{
		{ID: "web", Ports: []portSet{tcp(f.http + "," + f.https)}},
		{ID: "smb", Ports: []portSet{tcp("139,445")}},
		{ID: "discovery", Ports: []portSet{tcp("5357"), udp("137-138,3702,5353")}},
		{ID: "nfs", Ports: []portSet{tcp("111,2049")}},
		{ID: "webdav", Ports: []portSet{tcp(f.https)}},
		{ID: "ftp", Ports: []portSet{tcp(ftp)}},
		{ID: "ssh", Ports: []portSet{tcp("22")}},
		{ID: "dlna", Ports: []portSet{tcp("8200"), udp("1900")}},
		{ID: "iscsi", Ports: []portSet{tcp(ints(f.iscsi))}},
		{ID: "s3", Ports: []portSet{tcp(strconv.Itoa(s3Port(f.s3)))}},
		{ID: "vpn", Ports: []portSet{udp(strconv.Itoa(f.vpnPort))}, Outside: true},
		{ID: "domains", Ports: []portSet{tcp("80,443")}, Outside: true},
		{ID: "mail", Ports: []portSet{tcp(ints(mail.FirewallPorts(f.mail)))}, Outside: true},
	}
	for i := range out {
		s := &out[i]
		if s.ID == "webdav" {
			s.On = f.files.WebDAV || f.files.CalDAV
			continue
		}
		for _, x := range l {
			// 1900 alone is any UPnP program, not the DLNA server.
			if s.ID == "dlna" && x.proto == "udp" {
				continue
			}
			s.On = s.On || slices.ContainsFunc(s.Ports, func(p portSet) bool { return p.Proto == x.proto && inPorts(p.Ports, x.port) })
		}
	}
	return out
}

// otherPrograms groups what listens outside the known services and Docker,
// by program.
func otherPrograms(services []portService, l []listener, dockerPorts map[string]bool) []portApp {
	out := []portApp{}
	for _, x := range l {
		if x.prog == "docker-proxy" || dockerPorts[x.proto+strconv.Itoa(x.port)] || (x.proto == "udp" && x.port >= 32768) ||
			slices.ContainsFunc(services, func(s portService) bool {
				return s.On && slices.ContainsFunc(s.Ports, func(p portSet) bool { return p.Proto == x.proto && inPorts(p.Ports, x.port) })
			}) {
			continue
		}
		i := slices.IndexFunc(out, func(a portApp) bool { return a.Name == x.prog })
		if i < 0 {
			out = append(out, portApp{Name: x.prog})
			i = len(out) - 1
		}
		p := appPort{Host: x.port, Proto: x.proto}
		if !slices.Contains(out[i].Ports, p) {
			out[i].Ports = append(out[i].Ports, p)
		}
	}
	slices.SortFunc(out, func(a, b portApp) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// dockerAppPorts lists the running Docker apps (by project) and the ports they
// publish on the network.
func (s *Server) dockerAppPorts(ctx context.Context) []portApp {
	out := []portApp{}
	if !docker.Available() {
		return out
	}
	var list []struct {
		Names  []string          `json:"Names"`
		Labels map[string]string `json:"Labels"`
		Ports  []struct {
			IP          string `json:"IP"`
			PrivatePort int    `json:"PrivatePort"`
			PublicPort  int    `json:"PublicPort"`
			Type        string `json:"Type"`
		} `json:"Ports"`
	}
	if s.docker.Call(ctx, "GET", "/containers/json", nil, nil, &list) != nil {
		return out
	}
	for _, c := range list {
		name := c.Labels["com.docker.compose.project"]
		if name == "" && len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		in := ""
		if len(c.Names) > 0 {
			in = strings.TrimPrefix(c.Names[0], "/")
		}
		for _, p := range c.Ports {
			if ip := net.ParseIP(p.IP); p.PublicPort == 0 || (ip != nil && ip.IsLoopback()) {
				continue
			}
			i := slices.IndexFunc(out, func(a portApp) bool { return a.Name == name })
			if i < 0 {
				out = append(out, portApp{Name: name})
				i = len(out) - 1
			}
			if x := (appPort{Host: p.PublicPort, Container: p.PrivatePort, Proto: p.Type, In: in}); !slices.Contains(out[i].Ports, x) {
				out[i].Ports = append(out[i].Ports, x)
			}
		}
	}
	slices.SortFunc(out, func(a, b portApp) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (s *Server) portRoutes() {
	s.admin("GET /api/system/ports", func(r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		f := portFacts{http: firstNonEmpty(s.httpPort, "7070"), https: s.httpsPort(), iscsi: s.iscsiPorts()}
		s.store.Read(func(st *store.State) { f.files, f.s3, f.mail, f.vpnPort = st.Files, st.S3, st.Mail, st.VPN.Port })
		ss, _ := sys.RunCtx(ctx, "ss", "-Hlntup")
		l := parseListeners(ss)
		services := portServices(f, l)
		apps := s.dockerAppPorts(ctx)
		taken := map[string]bool{}
		for _, a := range apps {
			for _, p := range a.Ports {
				taken[p.Proto+strconv.Itoa(p.Host)] = true
			}
		}
		return map[string]any{"services": services, "apps": apps, "others": otherPrograms(services, l, taken)}, nil
	})
}
