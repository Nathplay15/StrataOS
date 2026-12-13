package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"strataos/internal/cluster"
	"strataos/internal/ha"
	"strataos/internal/store"
)

// B1: pairing generates AuthPass/token before Validate, so a first pairing
// with no authPass typed by the admin validates.
func TestPairConfigGeneratedBeforeValidate(t *testing.T) {
	c := store.HA{PeerHost: "10.0.0.2", VIP: "10.0.0.50/24", Interface: "eth0", Peers: []string{"10.0.0.2"}}
	if err := ha.Validate(&c); err != nil {
		t.Fatalf("empty authPass should validate pre-generation: %v", err)
	}
	preparePairConfig(&c)
	if len(c.AuthPass) != 8 || !ha.ValidToken(c.Token) {
		t.Fatalf("generated secrets: pass=%q token=%q", c.AuthPass, c.Token)
	}
	if err := ha.Validate(&c); err != nil {
		t.Fatal(err)
	}
	if ha.ValidPeer("999.999.999.999") || ha.ValidPeer("nas.local") || ha.ValidPeer("10.0.0.2:7443") || !ha.ValidPeer("10.0.0.2") {
		t.Fatal("ValidPeer must accept plain IPv4 only")
	}
}

func clusterServer(t *testing.T) *Server {
	t.Helper()
	s := newTestServer(t)
	s.clusterRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Cluster = store.Cluster{ID: "c1", Name: "lab", Token: testClusterToken, Self: "aaaaaaaaaaaa", PublicNet: "10.0.0.0/24", Members: []store.ClusterMember{
			{ID: "aaaaaaaaaaaa", Name: "nas1", Host: "127.0.0.1", Cert: strings.Repeat("ab", 32)},
			{ID: "bbbbbbbbbbbb", Name: "nas2", Host: "10.0.0.5", Cert: strings.Repeat("cd", 32)},
			{ID: "cccccccccccc", Name: "nas3", Host: "127.0.0.2", Cert: strings.Repeat("ef", 32)},
		}}
		return nil
	})
	return s
}

// B3: token rotation needs a known sender and a strict hex token; the old
// token only survives on repair endpoints.
func TestClusterTokenSenderAndFormat(t *testing.T) {
	s := clusterServer(t)
	newTok := strings.Repeat("12", 32)
	if rec := peerReq(t, s, "/api/cluster/peer/token", "10.9.9.9:1", `{"token":"`+newTok+`"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown sender rotation: %d", rec.Code)
	}
	if rec := peerReq(t, s, "/api/cluster/peer/token", "10.0.0.5:1", `{"token":"`+strings.Repeat("zz", 32)+`"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("non-hex token: %d", rec.Code)
	}
	if rec := peerReq(t, s, "/api/cluster/peer/token", "10.0.0.5:1", "{\"token\":\""+newTok+"\\n\"}"); rec.Code != http.StatusBadRequest {
		t.Fatalf("newline token: %d", rec.Code)
	}
	if rec := peerReq(t, s, "/api/cluster/peer/token", "10.0.0.5:1", `{"token":"`+newTok+`"}`); rec.Code != 200 {
		t.Fatalf("valid rotation: %d %s", rec.Code, rec.Body.String())
	}
	// Old token: refused on data endpoint, accepted on repair endpoint.
	if rec := peerReq(t, s, "/api/cluster/peer/info", "10.0.0.5:1", `{}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old token on info: %d", rec.Code)
	}
	third := strings.Repeat("34", 32)
	if rec := peerReq(t, s, "/api/cluster/peer/token", "10.0.0.5:1", `{"token":"`+third+`"}`); rec.Code != 200 {
		t.Fatalf("repair rotation with previous token: %d %s", rec.Code, rec.Body.String())
	}
}

// B2: departure is coordinated by a remaining member; the leaver is removed
// and the token rotates without the leaver learning it.
func TestClusterDepartCoordinated(t *testing.T) {
	s := clusterServer(t)
	rec := peerReq(t, s, "/api/cluster/peer/depart", "10.0.0.5:1", `{}`)
	if rec.Code != 200 {
		t.Fatalf("depart: %d %s", rec.Code, rec.Body.String())
	}
	c := s.clusterState()
	if _, ok := cluster.Member(c, "bbbbbbbbbbbb"); ok {
		t.Fatal("leaver still a member")
	}
	if c.Token == testClusterToken || !cluster.ValidToken(c.Token) {
		t.Fatalf("token not rotated: %q", c.Token)
	}
	if strings.Contains(rec.Body.String(), c.Token) {
		t.Fatal("new token leaked to the leaver")
	}
}

// Member pushes cannot rewrite a known member's identity.
func TestClusterMembersIdentityBinding(t *testing.T) {
	s := clusterServer(t)
	body := `{"members":[` +
		`{"id":"aaaaaaaaaaaa","name":"nas1","host":"127.0.0.1","cert":"` + strings.Repeat("99", 32) + `"},` +
		`{"id":"bbbbbbbbbbbb","name":"nas2","host":"10.0.0.5","cert":"` + strings.Repeat("cd", 32) + `"}]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.5:1", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("cert rewrite accepted: %d", rec.Code)
	}
	// Roles/PrivAddr validation.
	bad := store.ClusterMember{ID: "aaaaaaaaaaaa", Name: "nas1", Host: "10.0.0.1", Cert: strings.Repeat("ab", 32), Roles: []string{"root"}}
	if cluster.ValidMember(bad) == nil {
		t.Fatal("bad role accepted")
	}
	bad.Roles, bad.PrivAddr = nil, "not-an-ip"
	if cluster.ValidMember(bad) == nil {
		t.Fatal("bad privAddr accepted")
	}
}

// HA settoken/members: only the primary, strict token.
func TestHASetTokenPrimaryOnly(t *testing.T) {
	s := newTestServer(t)
	s.haRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.HA = store.HA{Role: "secondary", PeerHost: "10.0.0.1", Token: testClusterToken, AuthPass: "abcd1234", VIP: "10.0.0.50/24", Interface: "eth0"}
		return nil
	})
	req := func(remote, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/ha/peer/settoken", strings.NewReader(body))
		r.RemoteAddr = remote
		r.Header.Set("X-Strata-HA", testClusterToken)
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, r)
		return rec
	}
	newTok := strings.Repeat("56", 32)
	if rec := req("10.0.0.9:1", `{"token":"`+newTok+`"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("non-primary rotation: %d", rec.Code)
	}
	if rec := req("10.0.0.1:1", `{"token":"short"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("short token: %d", rec.Code)
	}
	if rec := req("10.0.0.1:1", `{"token":"`+newTok+`"}`); rec.Code != 200 {
		t.Fatalf("primary rotation: %d %s", rec.Code, rec.Body.String())
	}
}
