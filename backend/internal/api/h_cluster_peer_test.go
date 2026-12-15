package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"strataos/internal/cluster"
	"strataos/internal/store"
)

const testClusterToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func peerReq(t *testing.T, s *Server, path, remoteAddr, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.RemoteAddr = remoteAddr
	req.Header.Set("X-Strata-Cluster", testClusterToken)
	req.Header.Set("X-Strata", "1")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

func memberJSON(id, name, host string) string {
	cert := strings.Repeat(id[:2], 32)
	return `{"id":"` + id + `","name":"` + name + `","host":"` + host + `","cert":"` + cert + `"}`
}

// The peer member list is fully validated: format of every field, unique IDs,
// and the sender's address must be in the list — no arbitrary list, no
// keepalived-style injection through a host name.
func TestClusterPeerMembersValidated(t *testing.T) {
	s := newTestServer(t)
	s.clusterRoutes()
	self := memberJSON("aaaaaaaaaaaa", "nas1", "10.0.0.1")
	_ = s.store.Update(func(st *store.State) error {
		st.Cluster = store.Cluster{ID: "c1", Name: "lab", Token: testClusterToken, Self: "aaaaaaaaaaaa", PublicNet: "10.0.0.0/24"}
		st.Cluster.Members = []store.ClusterMember{
			{ID: "aaaaaaaaaaaa", Name: "nas1", Host: "10.0.0.1", Cert: strings.Repeat("aa", 32)},
			{ID: "bbbbbbbbbbbb", Name: "nas2", Host: "10.0.0.5", Cert: strings.Repeat("bb", 32)},
		}
		return nil
	})
	// Valid list, sender 10.0.0.5 in it: accepted.
	body := `{"members":[` + self + `,` + memberJSON("bbbbbbbbbbbb", "nas2", "10.0.0.5") + `]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.5:4321", body); rec.Code != 200 {
		t.Fatalf("valid list refused: %d %s", rec.Code, rec.Body.String())
	}
	var n int
	s.store.Read(func(st *store.State) { n = len(st.Cluster.Members) })
	if n != 2 {
		t.Fatalf("members = %d, want 2", n)
	}
	// Sender not in the list: refused.
	body = `{"members":[` + self + `,` + memberJSON("cccccccccccc", "nas3", "10.0.0.9") + `]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.5:4321", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("sender not in list accepted: %d", rec.Code)
	}
	// Injection through a host name (newline → keepalived directive): refused.
	body = `{"members":[` + self + `,{"id":"dddddddddddd","name":"evil","host":"10.0.0.5\n    notify /bin/sh","cert":"` + strings.Repeat("ab", 32) + `"}]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.5:4321", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("injected host accepted: %d", rec.Code)
	}
	// Duplicate IDs, sent by this NAS itself: refused (a peer call never
	// comes from this NAS, the sender guard answers first).
	body = `{"members":[` + self + `,` + self + `]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.1:4321", body); rec.Code != http.StatusForbidden {
		t.Fatalf("duplicate IDs accepted: %d", rec.Code)
	}
	// Bad cert / bad ID: refused.
	body = `{"members":[` + self + `,{"id":"xyz","name":"x","host":"10.0.0.5","cert":"` + strings.Repeat("ab", 32) + `"}]}`
	if rec := peerReq(t, s, "/api/cluster/peer/members", "10.0.0.5:4321", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad ID accepted: %d", rec.Code)
	}
	// Wrong token: 401.
	req := httptest.NewRequest("POST", "/api/cluster/peer/members", strings.NewReader(body))
	req.RemoteAddr = "10.0.0.5:4321"
	req.Header.Set("X-Strata-Cluster", strings.Repeat("ff", 32))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", rec.Code)
	}
}

// The token route rotates the shared token (member removal pushes it).
func TestClusterPeerTokenRotation(t *testing.T) {
	s := newTestServer(t)
	s.clusterRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Cluster = store.Cluster{ID: "c1", Token: testClusterToken, Self: "aaaaaaaaaaaa", Members: []store.ClusterMember{
			{ID: "aaaaaaaaaaaa", Name: "nas1", Host: "10.0.0.1", Cert: strings.Repeat("ab", 32)},
			{ID: "bbbbbbbbbbbb", Name: "nas2", Host: "10.0.0.5", Cert: strings.Repeat("cd", 32)},
		}}
		return nil
	})
	newTok := strings.Repeat("cd", 32)
	rec := peerReq(t, s, "/api/cluster/peer/token", "10.0.0.5:4321", `{"token":"`+newTok+`"}`)
	if rec.Code != 200 {
		t.Fatalf("set token: %d %s", rec.Code, rec.Body.String())
	}
	var got string
	s.store.Read(func(st *store.State) { got = st.Cluster.Token })
	if got != newTok {
		t.Fatalf("token = %q", got)
	}
	// Now the OLD token is refused.
	rec = peerReq(t, s, "/api/cluster/peer/info", "10.0.0.1:4321", "{}")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("old token still accepted: %d", rec.Code)
	}
	// Short token refused.
	req := httptest.NewRequest("POST", "/api/cluster/peer/token", strings.NewReader(`{"token":"short"}`))
	req.RemoteAddr = "10.0.0.5:4321"
	req.Header.Set("X-Strata-Cluster", newTok)
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("short token accepted: %d", rec2.Code)
	}
}

// ValidMember rejects injection attempts field by field.
func TestValidMember(t *testing.T) {
	ok := store.ClusterMember{ID: "aaaaaaaaaaaa", Name: "nas1", Host: "10.0.0.2", Cert: strings.Repeat("ab", 32)}
	if err := cluster.ValidMember(ok); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []store.ClusterMember{
		{ID: "xyz", Name: "n", Host: "10.0.0.2", Cert: strings.Repeat("ab", 32)},
		{ID: "aaaaaaaaaaaa", Name: "n\nnotify x", Host: "10.0.0.2", Cert: strings.Repeat("ab", 32)},
		{ID: "aaaaaaaaaaaa", Name: "n", Host: "10.0.0.2\n x", Cert: strings.Repeat("ab", 32)},
		{ID: "aaaaaaaaaaaa", Name: "n", Host: "10.0.0.2", Cert: "short"},
	} {
		if err := cluster.ValidMember(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	// The JSON round-trip of a member keeps working.
	b, _ := json.Marshal(ok)
	var back store.ClusterMember
	if err := json.Unmarshal(b, &back); err != nil || cluster.ValidMember(back) != nil {
		t.Fatalf("round trip: %v %+v", err, back)
	}
}
