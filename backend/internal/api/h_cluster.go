package api

// Cluster of NAS: the members that build a Ceph cluster together (and, later,
// a VM cluster). A NAS joins with a one-time code shown on it, like a high
// availability secondary; members then share a token and pin each other's
// certificate (internal/cluster).

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/ceph"
	"strataos/internal/cluster"
	"strataos/internal/ha"
	"strataos/internal/store"
	"strataos/internal/vmcluster"
)

// selfCertFingerprint is the SHA-256 of the certificate this NAS serves on
// 7443 — the value to compare out of band when adding a NAS to the cluster
// (the joining NAS shows it on GET /api/cluster/fingerprint).
func (s *Server) selfCertFingerprint() string {
	if s.certs == nil {
		return ""
	}
	c, err := s.certs.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil || c == nil || len(c.Certificate) == 0 {
		return ""
	}
	sum := sha256.Sum256(c.Certificate[0])
	return hex.EncodeToString(sum[:])
}

// clusterPairing is the one-time code shown on a NAS waiting to join.
var clusterPairing struct {
	sync.Mutex
	code    string
	expires time.Time
}

// clusterMu serializes membership changes (add, remove, leave, rotation)
// on this NAS, so two of them cannot interleave token/member pushes.
var clusterMu sync.Mutex

// rotateClusterTokenLocked pushes a fresh token to the remaining members
// (others of rest, whose Token field still holds the current token), then
// switches this NAS and pushes the member list with the new token. The
// caller holds clusterMu and has already decided rest.Members. Warnings
// name every member that did not converge; the previous token stays
// accepted on the repair endpoints for a few minutes.
func (s *Server) rotateClusterTokenLocked(ctx context.Context, rest store.Cluster) []string {
	newTok := randHex(32)
	var warn []string
	for _, m := range cluster.Others(rest) {
		if err := s.clusterCall(ctx, m, 15*time.Second, "token", map[string]string{"token": newTok}, nil); err != nil {
			warn = append(warn, m.Name+" did not get the new token: "+err.Error())
		}
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Cluster.Members = rest.Members
		st.Cluster.PrevToken, st.Cluster.PrevUntil = st.Cluster.Token, time.Now().Add(10*time.Minute)
		st.Cluster.Token = newTok
		rest = st.Cluster
		rest.Members = slices.Clone(st.Cluster.Members)
		return nil
	})
	warn = append(warn, s.pushClusterMembers(ctx, rest)...)
	s.refreshVMTrustAsync()
	return warn
}

// refreshVMTrustAsync runs refreshVMTrust in the background, tracked by
// s.bg so tests (and shutdown) can wait for it instead of racing the
// data folder cleanup.
func (s *Server) refreshVMTrustAsync() {
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		s.refreshVMTrust()
	}()
}

// refreshVMTrust rebuilds the libvirt trust list from the current members
// (a departed member's CA drops out, libvirtd restarts if it changed).
func (s *Server) refreshVMTrust() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := s.vmcEnsureTLS(ctx); err != nil {
		s.store.Log("warning", "cluster", "", "VM cluster trust refresh: "+err.Error())
	}
}

func (s *Server) clusterState() store.Cluster {
	var c store.Cluster
	s.store.Read(func(st *store.State) {
		c = st.Cluster
		c.Members = slices.Clone(st.Cluster.Members)
	})
	return c
}

// maskCluster removes the shared token.
func maskCluster(c store.Cluster) store.Cluster {
	c.Token, c.PrevToken = "", ""
	c.VMs = store.VMCluster{} // shown by /api/vmcluster
	return c
}

// clusterPeerInfo is what a member tells about itself.
type clusterPeerInfo struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	CephInstalled bool     `json:"cephInstalled"`
	CephVersion   string   `json:"cephVersion,omitempty"`
	CephNode      bool     `json:"cephNode"`
	Addr          string   `json:"addr,omitempty"`
	PrivAddr      string   `json:"privAddr,omitempty"`
	MemMB         int      `json:"memMb"`
	Daemons       []string `json:"daemons,omitempty"` // local Ceph daemons that run (mon, mgr…)
	// CephUse: Ceph storage this NAS uses (volumes, VM pools) of the cluster.
	CephUse []string `json:"cephUse,omitempty"`
}

func memTotalMB() int {
	data, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(data), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "MemTotal:" {
			var kb int
			fmt.Sscan(f[1], &kb)
			return kb / 1024
		}
	}
	return 0
}

func (s *Server) localClusterInfo() clusterPeerInfo {
	c := s.clusterState()
	host := sysHostname()
	addrs := cluster.LocalAddrs()
	info := clusterPeerInfo{ID: c.Self, Name: host, Version: s.version, CephInstalled: ceph.Installed(), MemMB: memTotalMB()}
	if info.CephInstalled {
		info.CephVersion = ceph.Version()
	}
	if c.PublicNet != "" {
		info.Addr = cluster.AddrIn(addrs, c.PublicNet)
	}
	if c.PrivateNet != "" {
		info.PrivAddr = cluster.AddrIn(addrs, c.PrivateNet)
	}
	s.store.Read(func(st *store.State) {
		info.CephNode = st.Ceph.Local != nil
		for _, v := range st.Ceph.Volumes {
			if v.Cluster == ceph.LocalCluster {
				if x := st.Volume(v.VolumeID); x != nil {
					info.CephUse = append(info.CephUse, "volume "+x.Name)
				}
			}
		}
		for _, p := range st.Ceph.VMPools {
			if p.Cluster == ceph.LocalCluster {
				info.CephUse = append(info.CephUse, "VM storage "+p.Name)
			}
		}
	})
	for _, k := range []string{"mon", "mgr", "mds"} {
		if ceph.HasDaemon(k, host) && ceph.DaemonActive(k, host) {
			info.Daemons = append(info.Daemons, k)
		}
	}
	return info
}

// clusterCall calls a member, bounded by timeout.
func (s *Server) clusterCall(ctx context.Context, m store.ClusterMember, timeout time.Duration, path string, in, out any) error {
	c := s.clusterState()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return cluster.PeerOf(c, m).Call(ctx, path, in, out)
}

// pushMembers sends the member list to every other member.
func (s *Server) pushClusterMembers(ctx context.Context, c store.Cluster) []string {
	var warn []string
	for _, m := range cluster.Others(c) {
		if err := s.clusterCall(ctx, m, 20*time.Second, "members", map[string]any{"members": c.Members}, nil); err != nil {
			warn = append(warn, m.Name+": "+err.Error())
		}
	}
	return warn
}

// setRoles records the Ceph roles of a member everywhere.
func (s *Server) setClusterRoles(ctx context.Context, id string, add, remove []string) {
	var c store.Cluster
	_ = s.store.Update(func(st *store.State) error {
		for i := range st.Cluster.Members {
			if st.Cluster.Members[i].ID != id {
				continue
			}
			r := st.Cluster.Members[i].Roles
			for _, a := range add {
				if !slices.Contains(r, a) {
					r = append(r, a)
				}
			}
			r = slices.DeleteFunc(r, func(x string) bool { return slices.Contains(remove, x) })
			slices.Sort(r)
			st.Cluster.Members[i].Roles = r
		}
		c = st.Cluster
		c.Members = slices.Clone(st.Cluster.Members)
		return nil
	})
	s.pushClusterMembers(ctx, c)
}

func (s *Server) clusterRoutes() {
	s.admin("GET /api/cluster", func(r *http.Request) (any, error) {
		c := s.clusterState()
		host := sysHostname()
		addrs := cluster.LocalAddrs()
		type memberView struct {
			store.ClusterMember
			Self   bool             `json:"self"`
			Online bool             `json:"online"`
			Error  string           `json:"error,omitempty"`
			Info   *clusterPeerInfo `json:"info,omitempty"`
		}
		out := map[string]any{"hostname": host, "fingerprint": s.selfCertFingerprint(), "networks": nonNil(cluster.Networks(addrs)), "addresses": nonNil(addrs), "cephInstalled": ceph.Installed()}
		if err := cluster.ValidDaemonName(host); err != nil {
			out["nameProblem"] = err.Error()
		}
		clusterPairing.Lock()
		if clusterPairing.code != "" && time.Now().Before(clusterPairing.expires) {
			out["pairingCode"], out["pairingExpires"] = clusterPairing.code, clusterPairing.expires
		}
		clusterPairing.Unlock()
		if c.ID == "" {
			out["cluster"] = nil
			out["members"] = []memberView{}
			return out, nil
		}
		out["cluster"] = maskCluster(c)
		list := make([]memberView, len(c.Members))
		var wg sync.WaitGroup
		for i, m := range c.Members {
			list[i] = memberView{ClusterMember: m, Self: m.ID == c.Self}
			if m.ID == c.Self {
				info := s.localClusterInfo()
				list[i].Online, list[i].Info = true, &info
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				var info clusterPeerInfo
				if err := s.clusterCall(r.Context(), m, 6*time.Second, "info", nil, &info); err != nil {
					list[i].Error = err.Error()
					return
				}
				list[i].Online, list[i].Info = true, &info
			}()
		}
		wg.Wait()
		out["members"] = list
		return out, nil
	})

	// Creates a cluster with this NAS as its first member.
	s.admin("POST /api/cluster", func(r *http.Request) (any, error) {
		var req struct {
			Name       string `json:"name"`
			PublicNet  string `json:"publicNet"`
			PrivateNet string `json:"privateNet"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Name = strings.TrimSpace(req.Name)
		if err := cluster.ValidName(req.Name); err != nil {
			return nil, badErr(err)
		}
		if err := cluster.ValidNet(req.PublicNet, false); err != nil {
			return nil, badErr(err)
		}
		if err := cluster.ValidNet(req.PrivateNet, true); err != nil {
			return nil, badErr(err)
		}
		host := sysHostname()
		if err := cluster.ValidDaemonName(host); err != nil {
			return nil, badErr(err)
		}
		addrs := cluster.LocalAddrs()
		addr := cluster.AddrIn(addrs, req.PublicNet)
		if addr == "" {
			return nil, badRequest("this NAS has no address in the network " + req.PublicNet)
		}
		priv := ""
		if req.PrivateNet != "" {
			if priv = cluster.AddrIn(addrs, req.PrivateNet); priv == "" {
				return nil, badRequest("this NAS has no address in the network " + req.PrivateNet)
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		fp, err := ha.CertFingerprint(ctx, "127.0.0.1")
		if err != nil {
			return nil, err
		}
		c := store.Cluster{ID: shortID(), Name: req.Name, Token: randHex(32), Self: shortID(), PublicNet: req.PublicNet, PrivateNet: req.PrivateNet, Created: time.Now()}
		c.Members = []store.ClusterMember{{ID: c.Self, Name: host, Host: addr, Cert: fp, Addr: addr, PrivAddr: priv, Joined: time.Now()}}
		err = s.store.Update(func(st *store.State) error {
			if st.Cluster.ID != "" {
				return badRequest("this NAS is already in a cluster")
			}
			st.Cluster = c
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "cluster", "Cluster created: "+c.Name)
		return maskCluster(c), nil
	})

	// The NAS to add shows a one-time code to type on a member.
	s.admin("POST /api/cluster/prepare", func(r *http.Request) (any, error) {
		if s.clusterState().ID != "" {
			return nil, badRequest("this NAS is already in a cluster")
		}
		host := sysHostname()
		if err := cluster.ValidDaemonName(host); err != nil {
			return nil, badErr(err)
		}
		clusterPairing.Lock()
		defer clusterPairing.Unlock()
		clusterPairing.code = pairingCode()
		clusterPairing.expires = time.Now().Add(15 * time.Minute)
		s.audit(r, "cluster", "Waiting to join a cluster")
		return map[string]any{"code": clusterPairing.code, "expires": clusterPairing.expires}, nil
	})

	// Adds a NAS to the cluster with the code it shows.
	s.admin("POST /api/cluster/members", func(r *http.Request) (any, error) {
		var req struct {
			Host string `json:"host"`
			Code string `json:"code"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Host = strings.TrimSpace(req.Host)
		if err := cluster.ValidHost(req.Host); err != nil {
			return nil, badErr(err)
		}
		c := s.clusterState()
		if c.ID == "" {
			return nil, badRequest("create the cluster first")
		}
		if len(c.Members) >= 32 {
			return nil, badRequest("too many NAS in the cluster")
		}
		for _, m := range c.Members {
			if m.Host == req.Host || m.Addr == req.Host {
				return nil, badRequest("this NAS is already a member")
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		fp, err := ha.CertFingerprint(ctx, req.Host)
		if err != nil {
			return nil, badErr(err)
		}
		var res struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Addr     string `json:"addr"`
			PrivAddr string `json:"privAddr"`
		}
		join := map[string]any{"code": strings.ToUpper(strings.TrimSpace(req.Code)), "cluster": c, "adder": c.Self}
		if err := (cluster.Peer{Host: req.Host, Cert: fp}).Call(ctx, "join", join, &res); err != nil {
			return nil, badRequest("joining refused by " + req.Host + ": " + err.Error())
		}
		m := store.ClusterMember{ID: res.ID, Name: res.Name, Host: req.Host, Cert: fp, Addr: res.Addr, PrivAddr: res.PrivAddr, Joined: time.Now()}
		err = s.store.Update(func(st *store.State) error {
			st.Cluster.Members = append(st.Cluster.Members, m)
			c = st.Cluster
			c.Members = slices.Clone(st.Cluster.Members)
			return nil
		})
		if err != nil {
			return nil, err
		}
		warn := s.pushClusterMembers(ctx, c)
		s.audit(r, "cluster", fmt.Sprintf("NAS %s (%s) added to the cluster", m.Name, m.Host))
		// The fingerprint is returned so the interface can show it: compare
		// it with the one the joining NAS displays (GET /api/cluster/fingerprint)
		// before trusting the new member.
		out := map[string]any{"member": m, "fingerprint": fp}
		if len(warn) > 0 {
			out["warning"] = strings.Join(warn, "; ")
		}
		return out, nil
	})

	// Public, like GET /api/setup: the certificate fingerprint this NAS
	// serves, to compare out of band when pairing (no secret here).
	s.public("GET /api/cluster/fingerprint", func(r *http.Request) (any, error) {
		host, _ := hostname()
		return map[string]string{"hostname": host, "fingerprint": s.selfCertFingerprint()}, nil
	})

	// Removes another member (it must not be a Ceph node any more).
	s.admin("DELETE /api/cluster/members/{id}", func(r *http.Request) (any, error) {
		clusterMu.Lock()
		defer clusterMu.Unlock()
		id := r.PathValue("id")
		c := s.clusterState()
		m, ok := cluster.Member(c, id)
		if !ok {
			return nil, notFound("member not found")
		}
		if id == c.Self {
			return nil, badRequest("to take this NAS out, use Leave the cluster")
		}
		if len(m.Roles) > 0 {
			return nil, badRequest("this NAS is still a Ceph node: remove it from Ceph first")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		warn := ""
		var info clusterPeerInfo
		if err := s.clusterCall(ctx, m, 10*time.Second, "info", nil, &info); err == nil && info.CephNode {
			return nil, badRequest("this NAS is still a Ceph node: remove it from Ceph first")
		}
		if err := s.clusterCall(ctx, m, 15*time.Second, "leave", nil, nil); err != nil {
			warn = m.Name + " could not be reached: make it leave the cluster there too"
		}
		// Rotate the shared token through the remaining members: the removed
		// member never learns the new one.
		rest := c
		rest.Members = slices.DeleteFunc(slices.Clone(c.Members), func(x store.ClusterMember) bool { return x.ID == id })
		for _, w := range s.rotateClusterTokenLocked(ctx, rest) {
			warn = strings.TrimPrefix(warn+"; "+w, "; ")
		}
		s.audit(r, "cluster", "NAS removed from the cluster: "+m.Name)
		if warn != "" {
			return map[string]string{"warning": warn}, nil
		}
		return nil, nil
	})

	// This NAS leaves the cluster (the last one dissolves it). A remaining
	// member coordinates the rotation, so this NAS never learns the new
	// token; if none answers, we stay in the cluster and say so.
	s.admin("POST /api/cluster/leave", func(r *http.Request) (any, error) {
		clusterMu.Lock()
		defer clusterMu.Unlock()
		c := s.clusterState()
		if c.ID == "" {
			return nil, badRequest("this NAS is not in a cluster")
		}
		var node bool
		s.store.Read(func(st *store.State) { node = st.Ceph.Local != nil })
		if node {
			return nil, badRequest("this NAS is a Ceph node: remove it from Ceph (or destroy the Ceph cluster) first")
		}
		if len(vmcluster.Owned(c.VMs, c.Self)) > 0 {
			return nil, badRequest("VMs of this NAS are under high availability: turn it off or move them first")
		}
		others := cluster.Others(c)
		if len(others) > 0 {
			ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
			defer cancel()
			var errs []string
			done := false
			for _, m := range others {
				var res struct {
					Warnings []string `json:"warnings"`
				}
				if err := s.clusterCall(ctx, m, 45*time.Second, "depart", nil, &res); err != nil {
					errs = append(errs, m.Name+": "+err.Error())
					continue
				}
				done = true
				for _, w := range res.Warnings {
					s.store.Log("warning", "cluster", "", "Leave rotation: "+w)
				}
				break
			}
			if !done {
				return nil, badRequest("no remaining member could coordinate the departure (" + strings.Join(errs, "; ") + "): this NAS is still in the cluster")
			}
		}
		_ = s.store.Update(func(st *store.State) error { st.Cluster = store.Cluster{}; return nil })
		vmcluster.RemoveTLS()
		s.audit(r, "cluster", "Left the cluster "+c.Name)
		return nil, nil
	})

	// Admin repair: rotate the token now and re-push the member list, to
	// converge members a partial rotation left behind.
	s.admin("POST /api/cluster/rotate", func(r *http.Request) (any, error) {
		clusterMu.Lock()
		defer clusterMu.Unlock()
		c := s.clusterState()
		if c.ID == "" {
			return nil, badRequest("this NAS is not in a cluster")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		warn := s.rotateClusterTokenLocked(ctx, c)
		s.audit(r, "cluster", "Cluster token rotated")
		if len(warn) > 0 {
			return map[string]string{"warning": strings.Join(warn, "; ")}, nil
		}
		return nil, nil
	})

	s.clusterPeerRoutes()
}

// clusterPeer registers a call from another member, authenticated by the
// cluster token (or, for join, by the one-time code).
func (s *Server) clusterPeer(pattern string, needToken bool, h func(r *http.Request) (any, error)) {
	s.mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
		repair := strings.HasSuffix(pattern, "/peer/token") || strings.HasSuffix(pattern, "/peer/members")
		if needToken && !cluster.TokenOK(s.clusterState(), r.Header.Get(cluster.Header), repair) {
			s.guardFail(clientIP(r), "cluster", "")
			writeErr(w, &Error{Status: http.StatusUnauthorized, Msg: "unknown NAS"})
			return
		}
		v, err := h(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		if v == nil {
			v = map[string]bool{"ok": true}
		}
		writeJSON(w, http.StatusOK, v)
	}))
}

func (s *Server) clusterPeerRoutes() {
	s.clusterPeer("POST /api/cluster/peer/join", false, func(r *http.Request) (any, error) {
		ip := clientIP(r)
		if !s.limiter.attempt(ip) {
			return nil, &Error{Status: http.StatusTooManyRequests, Msg: "too many attempts"}
		}
		var req struct {
			Code    string        `json:"code"`
			Cluster store.Cluster `json:"cluster"`
			Adder   string        `json:"adder"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		clusterPairing.Lock()
		valid := clusterPairing.code != "" && time.Now().Before(clusterPairing.expires) && subtle.ConstantTimeCompare([]byte(strings.ToUpper(strings.TrimSpace(req.Code))), []byte(clusterPairing.code)) == 1
		if valid {
			clusterPairing.code = ""
		}
		clusterPairing.Unlock()
		if !valid {
			s.guardFail(ip, "cluster", "")
			s.store.Log("warning", "cluster", "", "Rejected cluster join attempt from "+ip)
			return nil, &Error{Status: http.StatusForbidden, Msg: "wrong or expired pairing code"}
		}
		s.limiter.reset(ip)
		c := req.Cluster
		if c.ID == "" || !cluster.ValidToken(c.Token) || cluster.ValidName(c.Name) != nil || cluster.ValidNet(c.PublicNet, false) != nil || cluster.ValidNet(c.PrivateNet, true) != nil || cluster.ValidMemberList(c.Members) != nil {
			return nil, badRequest("invalid cluster data")
		}
		c.PrevToken, c.PrevUntil = "", time.Time{}
		if s.clusterState().ID != "" {
			return nil, badRequest("this NAS is already in a cluster")
		}
		adder, ok := cluster.Member(c, req.Adder)
		if !ok {
			return nil, badRequest("invalid cluster data")
		}
		if sender, found := cluster.SenderMember(r.Context(), ip, []store.ClusterMember{adder}); !found || sender.ID != adder.ID {
			return nil, badRequest("the sender is not the member adding this NAS")
		}
		host := sysHostname()
		if err := cluster.ValidDaemonName(host); err != nil {
			return nil, badErr(err)
		}
		for _, m := range c.Members {
			if m.Name == host {
				return nil, badRequest("a member already has the host name " + host + ": rename this NAS first")
			}
		}
		addrs := cluster.LocalAddrs()
		addr := cluster.AddrIn(addrs, c.PublicNet)
		if addr == "" {
			return nil, badRequest("this NAS has no address in the cluster network " + c.PublicNet)
		}
		priv := ""
		if c.PrivateNet != "" {
			if priv = cluster.AddrIn(addrs, c.PrivateNet); priv == "" {
				return nil, badRequest("this NAS has no address in the cluster network " + c.PrivateNet)
			}
		}
		// Pin the member that adds us ourselves, as the HA secondary does.
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		fp, err := ha.CertFingerprint(ctx, adder.Host)
		if err != nil {
			return nil, badErr(err)
		}
		if fp != adder.Cert {
			return nil, badRequest("the certificate of " + adder.Host + " does not match the one it announces")
		}
		c.Self = shortID()
		c.Members = slices.Clone(c.Members)
		err = s.store.Update(func(st *store.State) error {
			if st.Cluster.ID != "" {
				return badRequest("this NAS is already in a cluster")
			}
			st.Cluster = c
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.store.Log("info", "cluster", "", fmt.Sprintf("Joined the cluster %s (added by %s)", c.Name, adder.Name))
		return map[string]string{"id": c.Self, "name": host, "addr": addr, "privAddr": priv}, nil
	})

	s.clusterPeer("POST /api/cluster/peer/info", true, func(r *http.Request) (any, error) {
		return s.localClusterInfo(), nil
	})

	s.clusterPeer("POST /api/cluster/peer/members", true, func(r *http.Request) (any, error) {
		var req struct {
			Members []store.ClusterMember `json:"members"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := cluster.ValidMemberList(req.Members); err != nil {
			return nil, badRequest("invalid member list: " + err.Error())
		}
		senderIP, _, _ := net.SplitHostPort(r.RemoteAddr)
		sender, inList := cluster.SenderMember(r.Context(), senderIP, req.Members)
		if !inList {
			s.store.Log("warning", "cluster", "", "Member list refused: sender "+senderIP+" is not in it")
			return nil, badRequest("the sender is not in the member list")
		}
		cur := s.clusterState()
		if _, known := cluster.Member(cur, sender.ID); !known {
			return nil, badRequest("the sender is not a known member")
		}
		// Identity binding: a known member's name/host/cert/addresses cannot
		// be rewritten by a push (roles may change); only additions and
		// removals are accepted.
		for _, m := range req.Members {
			if old, ok := cluster.Member(cur, m.ID); ok {
				if old.Name != m.Name || old.Host != m.Host || old.Cert != m.Cert || old.Addr != m.Addr || old.PrivAddr != m.PrivAddr {
					return nil, badRequest("member identity of " + m.Name + " cannot be changed by a push")
				}
			}
		}
		err := s.store.Update(func(st *store.State) error {
			self := st.Cluster.Self
			if !slices.ContainsFunc(req.Members, func(m store.ClusterMember) bool { return m.ID == self }) {
				if me, ok := cluster.Member(st.Cluster, self); ok {
					req.Members = append(req.Members, me)
				}
			}
			st.Cluster.Members = req.Members
			return nil
		})
		if err == nil {
			s.refreshVMTrustAsync()
		}
		return nil, err
	})

	// Token rotation: only a known remaining member may push it, with a
	// strict hex token. The replaced token keeps working on the repair
	// endpoints for a few minutes (partial rotation can be finished).
	s.clusterPeer("POST /api/cluster/peer/token", true, func(r *http.Request) (any, error) {
		var req struct {
			Token string `json:"token"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if !cluster.ValidToken(req.Token) {
			return nil, badRequest("invalid token")
		}
		senderIP, _, _ := net.SplitHostPort(r.RemoteAddr)
		cur := s.clusterState()
		sender, ok := cluster.SenderMember(r.Context(), senderIP, cur.Members)
		if !ok || sender.ID == cur.Self {
			s.store.Log("warning", "cluster", "", "Token rotation refused: sender "+senderIP+" is not a known member")
			return nil, badRequest("the sender is not a known member")
		}
		return nil, s.store.Update(func(st *store.State) error {
			if st.Cluster.Token != req.Token {
				st.Cluster.PrevToken, st.Cluster.PrevUntil = st.Cluster.Token, time.Now().Add(10*time.Minute)
				st.Cluster.Token = req.Token
			}
			return nil
		})
	})

	// Departure coordinated by a remaining member: the leaver asks, this
	// NAS generates the new token and rotates it among the remaining
	// members only — the leaver never learns it.
	s.clusterPeer("POST /api/cluster/peer/depart", true, func(r *http.Request) (any, error) {
		senderIP, _, _ := net.SplitHostPort(r.RemoteAddr)
		cur := s.clusterState()
		sender, ok := cluster.SenderMember(r.Context(), senderIP, cur.Members)
		if !ok || sender.ID == cur.Self {
			return nil, badRequest("the sender is not a known member")
		}
		if len(sender.Roles) > 0 {
			return nil, badRequest("this NAS is still a Ceph node: remove it from Ceph first")
		}
		clusterMu.Lock()
		defer clusterMu.Unlock()
		cur = s.clusterState()
		if _, still := cluster.Member(cur, sender.ID); !still {
			return map[string]any{"warnings": []string{}}, nil // already gone
		}
		rest := cur
		rest.Members = slices.DeleteFunc(slices.Clone(cur.Members), func(x store.ClusterMember) bool { return x.ID == sender.ID })
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		warn := s.rotateClusterTokenLocked(ctx, rest)
		s.store.Log("warning", "cluster", "", "NAS left the cluster: "+sender.Name)
		if warn == nil {
			warn = []string{}
		}
		return map[string]any{"warnings": warn}, nil
	})

	s.clusterPeer("POST /api/cluster/peer/leave", true, func(r *http.Request) (any, error) {
		senderIP, _, _ := net.SplitHostPort(r.RemoteAddr)
		cur := s.clusterState()
		if sender, ok := cluster.SenderMember(r.Context(), senderIP, cur.Members); !ok || sender.ID == cur.Self {
			return nil, badRequest("the sender is not a known member")
		}
		var node bool
		s.store.Read(func(st *store.State) { node = st.Ceph.Local != nil })
		if node {
			return nil, badRequest("this NAS is still a Ceph node")
		}
		name := cur.Name
		_ = s.store.Update(func(st *store.State) error { st.Cluster = store.Cluster{}; return nil })
		vmcluster.RemoveTLS()
		s.store.Log("warning", "cluster", "", "Removed from the cluster "+name)
		return nil, nil
	})

	s.clusterPeer("POST /api/cluster/peer/disks", true, func(r *http.Request) (any, error) {
		return s.cephLocalDisks()
	})
}

// sysHostname is the short host name (the Ceph daemon name of this NAS).
func sysHostname() string {
	h, _ := hostname()
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	return h
}
