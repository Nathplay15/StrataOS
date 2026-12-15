package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"strataos/internal/store"
)

// guardServer is this NAS as nas2, second member of a cluster created by
// nas1, with nas3 as third member.
func guardServer(t *testing.T) *Server {
	t.Helper()
	s := newTestServer(t)
	s.clusterRoutes()
	s.vmClusterPeerRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Cluster = store.Cluster{ID: "c1", Name: "lab", Token: testClusterToken, Self: "bbbbbbbbbbbb", PublicNet: "10.0.0.0/24", Members: []store.ClusterMember{
			{ID: "aaaaaaaaaaaa", Name: "nas1", Host: "10.0.0.1", Cert: strings.Repeat("aa", 32)},
			{ID: "bbbbbbbbbbbb", Name: "nas2", Host: "10.0.0.5", Cert: strings.Repeat("bb", 32)},
			{ID: "cccccccccccc", Name: "nas3", Host: "10.0.0.6", Cert: strings.Repeat("cc", 32)},
		}}
		return nil
	})
	return s
}

func guardMembers(s *Server) []store.ClusterMember { return s.clusterState().Members }

// The shared token alone authorizes no peer route: the TCP sender must be
// a known member (never this NAS), on the JSON routes and on the raw
// console/archive routes alike. Join stays exempt (pairing code).
func TestClusterPeerSenderGuard(t *testing.T) {
	s := guardServer(t)
	for _, tc := range []struct{ path, body string }{
		{"/api/cluster/peer/info", `{}`},
		{"/api/cluster/peer/disks", `{}`},
		{"/api/cluster/peer/vmc/inventory", `{}`},
		{"/api/cluster/peer/vmc/vm-action", `{"name":"vm1","action":"destroy"}`},
		{"/api/cluster/peer/vmc/lxc-action", `{"name":"ct1","action":"stop"}`},
		{"/api/cluster/peer/vmc/ha-check", `{"name":"vm1"}`},
		{"/api/cluster/peer/vmc/migrate", `{}`},
		{"/api/cluster/peer/vmc/define", `{"xml":"<domain><name>vm1</name></domain>"}`},
		{"/api/cluster/peer/vmc/autostart", `{"name":"vm1"}`},
		{"/api/cluster/peer/vmc/lxc-import", `{}`},
		{"/api/cluster/peer/vmc/beat", `{"from":"aaaaaaaaaaaa"}`},
		{"/api/cluster/peer/vmc/propose", `{"table":{"version":1}}`},
	} {
		if rec := peerReq(t, s, tc.path, "10.9.9.9:1", tc.body); rec.Code != http.StatusForbidden {
			t.Errorf("%s from an unknown sender: %d, want 403", tc.path, rec.Code)
		}
		if rec := peerReq(t, s, tc.path, "10.0.0.5:1", tc.body); rec.Code != http.StatusForbidden {
			t.Errorf("%s from this NAS itself: %d, want 403", tc.path, rec.Code)
		}
	}
	// Raw routes (console websocket, container archive).
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/cluster/peer/vmc/vnc?name=vm1"},
		{"PUT", "/api/cluster/peer/vmc/lxc-receive?location=/srv/strata/x&file=a.tar.zst"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(""))
		req.RemoteAddr = "10.9.9.9:1"
		req.Header.Set("X-Strata-Cluster", testClusterToken)
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s from an unknown sender: %d, want 403", tc.method, tc.path, rec.Code)
		}
	}
	// A known member still passes.
	if rec := peerReq(t, s, "/api/cluster/peer/info", "10.0.0.1:1", `{}`); rec.Code != 200 {
		t.Fatalf("info from nas1: %d %s", rec.Code, rec.Body.String())
	}
	// Join is exempt from the sender guard: a wrong code is a 403 of its
	// own, not the sender refusal, and no cluster state changes.
	rec := peerReq(t, s, "/api/cluster/peer/join", "10.9.9.9:1", `{"code":"AAAAA-BBBBB","cluster":{},"adder":""}`)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "pairing code") {
		t.Fatalf("join from a non-member: %d %s", rec.Code, rec.Body.String())
	}
}

// A member may not grant itself a Ceph role or add a rogue member through
// peer/members (the audit scenario): 400, nothing persisted.
func TestClusterMembersSelfRoleAndRogueRefused(t *testing.T) {
	s := guardServer(t)
	body := `{"members":[` +
		memberJSON("aaaaaaaaaaaa", "nas1", "10.0.0.1") + `,` +
		`{"id":"bbbbbbbbbbbb","name":"nas2","host":"10.0.0.5","cert":"` + strings.Repeat("bb", 32) + `","roles":["osd"]},` +
		memberJSON("cccccccccccc", "nas3", "10.0.0.6") + `,` +
		`{"id":"dddddddddddd","name":"rogue","host":"10.0.0.9","cert":"` + strings.Repeat("dd", 32) + `","roles":["mon"]}` +
		`]}`
	// Sent by nas3, a known member that is neither the first member nor a
	// Ceph orchestrator.
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.6:1", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("self-role + rogue push: %d %s", rec.Code, rec.Body.String())
	}
	for _, m := range guardMembers(s) {
		if m.ID == "dddddddddddd" || len(m.Roles) > 0 {
			t.Fatalf("unauthorized change persisted: %+v", guardMembers(s))
		}
	}
	if len(guardMembers(s)) != 3 {
		t.Fatalf("members = %+v", guardMembers(s))
	}
}

// Additions and removals of a third member pass only from the first
// member; a new member never arrives with roles; reordering the known
// members to become first is refused.
func TestClusterMembersAddRemoveAuthority(t *testing.T) {
	s := guardServer(t)
	nas1 := memberJSON("aaaaaaaaaaaa", "nas1", "10.0.0.1")
	nas2 := memberJSON("bbbbbbbbbbbb", "nas2", "10.0.0.5")
	nas3 := memberJSON("cccccccccccc", "nas3", "10.0.0.6")
	nas4 := memberJSON("dddddddddddd", "nas4", "10.0.0.7")
	// nas3 adds nas4: refused.
	body := `{"members":[` + nas1 + `,` + nas2 + `,` + nas3 + `,` + nas4 + `]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.6:1", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("addition by nas3: %d", rec.Code)
	}
	// nas1 (first member) adds nas4: accepted.
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.1:1", body); rec.Code != 200 {
		t.Fatalf("addition by nas1: %d %s", rec.Code, rec.Body.String())
	}
	if len(guardMembers(s)) != 4 {
		t.Fatalf("members after addition = %+v", guardMembers(s))
	}
	// Even nas1 may not add a member with roles.
	rogue := `{"id":"eeeeeeeeeeee","name":"nas5","host":"10.0.0.8","cert":"` + strings.Repeat("ee", 32) + `","roles":["mon"]}`
	body = `{"members":[` + nas1 + `,` + nas2 + `,` + nas3 + `,` + nas4 + `,` + rogue + `]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.1:1", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("addition with roles by nas1: %d", rec.Code)
	}
	// nas3 removes nas4: refused. nas1 removes nas4: accepted.
	body = `{"members":[` + nas1 + `,` + nas2 + `,` + nas3 + `]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.6:1", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("removal by nas3: %d", rec.Code)
	}
	if len(guardMembers(s)) != 4 {
		t.Fatalf("nas4 removed by nas3: %+v", guardMembers(s))
	}
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.1:1", body); rec.Code != 200 {
		t.Fatalf("removal by nas1: %d %s", rec.Code, rec.Body.String())
	}
	if len(guardMembers(s)) != 3 {
		t.Fatalf("members after removal = %+v", guardMembers(s))
	}
	// nas3 reorders itself first and adds nas4: refused.
	body = `{"members":[` + nas3 + `,` + nas1 + `,` + nas2 + `,` + nas4 + `]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.6:1", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("reorder + addition by nas3: %d", rec.Code)
	}
	// A push that drops this NAS itself never removes it.
	body = `{"members":[` + nas1 + `,` + nas3 + `]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.1:1", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("removal of this NAS by push: %d", rec.Code)
	}
	if len(guardMembers(s)) != 3 {
		t.Fatalf("this NAS removed by push: %+v", guardMembers(s))
	}
}

// Role changes pass only with the FSID proof of the Ceph orchestrator
// matching this NAS's Ceph cluster.
func TestClusterMembersRoleProof(t *testing.T) {
	s := guardServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Ceph.Local = &store.CephLocal{FSID: "11111111-2222-3333-4444-555555555555"}
		return nil
	})
	nas1 := memberJSON("aaaaaaaaaaaa", "nas1", "10.0.0.1")
	nas2osd := `{"id":"bbbbbbbbbbbb","name":"nas2","host":"10.0.0.5","cert":"` + strings.Repeat("bb", 32) + `","roles":["osd"]}`
	nas3 := memberJSON("cccccccccccc", "nas3", "10.0.0.6")
	list := `[` + nas1 + `,` + nas2osd + `,` + nas3 + `]`
	// No proof, wrong proof: refused, roles unchanged.
	for _, body := range []string{
		`{"members":` + list + `}`,
		`{"members":` + list + `,"cephFsid":"99999999-2222-3333-4444-555555555555"}`,
	} {
		if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.1:1", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("role change without proof: %d %s", rec.Code, rec.Body.String())
		}
	}
	// The orchestrator's proof: accepted.
	body := `{"members":` + list + `,"cephFsid":"11111111-2222-3333-4444-555555555555"}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.1:1", body); rec.Code != 200 {
		t.Fatalf("role change with proof: %d %s", rec.Code, rec.Body.String())
	}
	for _, m := range guardMembers(s) {
		if m.ID == "bbbbbbbbbbbb" && (len(m.Roles) != 1 || m.Roles[0] != "osd") {
			t.Fatalf("roles not applied: %+v", m)
		}
	}
}

// A joining NAS completes its own entry: the adder's push adds this NAS
// itself to the list it received at join.
func TestClusterMembersSelfAddition(t *testing.T) {
	s := newTestServer(t)
	s.clusterRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Cluster = store.Cluster{ID: "c1", Name: "lab", Token: testClusterToken, Self: "bbbbbbbbbbbb", PublicNet: "10.0.0.0/24", Members: []store.ClusterMember{
			{ID: "aaaaaaaaaaaa", Name: "nas1", Host: "10.0.0.1", Cert: strings.Repeat("aa", 32)},
		}}
		return nil
	})
	body := `{"members":[` + memberJSON("aaaaaaaaaaaa", "nas1", "10.0.0.1") + `,` +
		memberJSON("bbbbbbbbbbbb", "nas2", "10.0.0.5") + `]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.1:1", body); rec.Code != 200 {
		t.Fatalf("self addition: %d %s", rec.Code, rec.Body.String())
	}
	if len(guardMembers(s)) != 2 {
		t.Fatalf("members = %+v", guardMembers(s))
	}
}

// The claimed sender of a heartbeat or a shared-network call must be the
// authenticated TCP sender.
func TestClusterFromBinding(t *testing.T) {
	s := guardServer(t)
	// Heartbeat claiming to be nas3, sent by nas1.
	if rec := peerReq(t, s, "/api/cluster/peer/vmc/beat", "10.0.0.1:1", `{"from":"cccccccccccc","version":0}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("forged heartbeat: %d", rec.Code)
	}
	if rec := peerReq(t, s, "/api/cluster/peer/vmc/beat", "10.0.0.1:1", `{"from":"aaaaaaaaaaaa","version":0}`); rec.Code != 200 {
		t.Fatalf("heartbeat from nas1: %d %s", rec.Code, rec.Body.String())
	}
	// Shared-network origin, same binding.
	req := httptest.NewRequest("POST", "/api/cluster/peer/vnets/vn1/key", strings.NewReader(`{}`))
	sender := guardMembers(s)[0]
	req = req.WithContext(context.WithValue(req.Context(), clusterPeerSenderKey{}, sender))
	if _, _, err := s.clusterVNetOrigin(req, "cccccccccccc"); err == nil {
		t.Fatal("forged vnet origin accepted")
	}
	if key, name, err := s.clusterVNetOrigin(req, "aaaaaaaaaaaa"); err != nil || key != "cluster:aaaaaaaaaaaa" || name != "nas1" {
		t.Fatalf("vnet origin from nas1: %q %q %v", key, name, err)
	}
}

// A table proposal is the next version only.
func TestClusterProposeNextVersionOnly(t *testing.T) {
	s := guardServer(t)
	rec := peerReq(t, s, "/api/cluster/peer/vmc/propose", "10.0.0.1:1", `{"table":{"version":99}}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"accepted":false`) {
		t.Fatalf("version jump: %d %s", rec.Code, rec.Body.String())
	}
	if v := s.vmcTable().Version; v != 0 {
		t.Fatalf("table version = %d after jump", v)
	}
	rec = peerReq(t, s, "/api/cluster/peer/vmc/propose", "10.0.0.1:1", `{"table":{"version":1}}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"accepted":true`) {
		t.Fatalf("next version: %d %s", rec.Code, rec.Body.String())
	}
	if v := s.vmcTable().Version; v != 1 {
		t.Fatalf("table version = %d", v)
	}
}
