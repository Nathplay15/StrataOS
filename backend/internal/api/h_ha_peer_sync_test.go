package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"strataos/internal/store"
)

// haPeerServer builds a NAS paired in the given role, its peer at peerHost.
func haPeerServer(t *testing.T, role, peerHost string) *Server {
	t.Helper()
	s := newTestServer(t)
	s.haRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.HA = store.HA{Role: role, PeerHost: peerHost, Token: testClusterToken, AuthPass: "abcd1234", VIP: "10.0.0.50/24", Interface: "eth0"}
		return nil
	})
	return s
}

func haPeerReq(t *testing.T, s *Server, path, remote, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.RemoteAddr = remote
	r.Header.Set("X-Strata-HA", testClusterToken)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, r)
	return rec
}

const haSyncAttack = `{"accounts":{"users":[{"name":"eve","uid":1000,"gid":0}],"groups":[{"name":"sudo","gid":1000,"members":["eve"]}],"smb":""},` +
	`"users":[{"username":"eve","role":"admin"}],` +
	`"shares":[{"name":"Pwned","path":"/srv/strata/volume1/Pwned","smb":true,"permissions":{"eve":"rw"}}]}`

func assertNoSyncWrite(t *testing.T, s *Server) {
	t.Helper()
	s.store.Read(func(st *store.State) {
		if len(st.Users) != 0 || len(st.Shares) != 0 {
			t.Fatalf("refused sync still wrote users=%v shares=%v", st.Users, st.Shares)
		}
	})
}

// C1: peer/sync writes accounts and shares, so the shared token alone must
// not authorize it. A passive secondary cannot rewrite the primary, and on
// a secondary only the paired primary may replicate.
func TestHAPeerSyncSenderBinding(t *testing.T) {
	// On the primary (not holding the VIP: the secondary is active or this
	// NAS just came back), the passive secondary holding the token is
	// refused — this used to rewrite the primary's accounts and shares.
	s := haPeerServer(t, "primary", "10.0.0.2")
	if rec := haPeerReq(t, s, "/api/ha/peer/sync", "10.0.0.2:1", haSyncAttack); rec.Code != http.StatusForbidden {
		t.Fatalf("secondary syncing to primary: %d %s", rec.Code, rec.Body.String())
	}
	assertNoSyncWrite(t, s)

	// On a secondary, a token holder that is not the paired primary is
	// refused.
	s = haPeerServer(t, "secondary", "10.0.0.1")
	if rec := haPeerReq(t, s, "/api/ha/peer/sync", "10.0.0.9:1", haSyncAttack); rec.Code != http.StatusForbidden {
		t.Fatalf("unknown sender syncing to secondary: %d %s", rec.Code, rec.Body.String())
	}
	assertNoSyncWrite(t, s)

	// The paired primary replicates as before (pairing/first sync intact):
	// store users and shares land, and the out-of-range account in the
	// payload is refused by the import validation, not created.
	body := `{"accounts":{"users":[{"name":"eve","uid":1000,"gid":0}],"groups":[],"smb":""},` +
		`"users":[{"username":"alice","role":"user"}],` +
		`"shares":[{"name":"Docs","path":"/srv/strata/volume1/Docs","smb":true,"permissions":{"alice":"rw"}}]}`
	rec := haPeerReq(t, s, "/api/ha/peer/sync", "10.0.0.1:1", body)
	if rec.Code != 200 {
		t.Fatalf("primary syncing to secondary: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "eve") {
		t.Fatalf("gid 0 account not reported as refused: %s", rec.Body.String())
	}
	s.store.Read(func(st *store.State) {
		if len(st.Users) != 1 || st.Users[0].Username != "alice" {
			t.Fatalf("replicated users = %+v", st.Users)
		}
		if len(st.Shares) != 1 || st.Shares[0].Name != "Docs" {
			t.Fatalf("replicated shares = %+v", st.Shares)
		}
	})
}

// Maintenance mode is a write from the primary too: same binding.
func TestHAPeerMaintenancePrimaryOnly(t *testing.T) {
	s := haPeerServer(t, "secondary", "10.0.0.1")
	if rec := haPeerReq(t, s, "/api/ha/peer/maintenance", "10.0.0.9:1", `{}`); rec.Code != http.StatusForbidden {
		t.Fatalf("unknown sender maintenance: %d", rec.Code)
	}
	s.store.Read(func(st *store.State) {
		if st.HA.AutoReturn {
			t.Fatal("refused maintenance still set AutoReturn")
		}
	})
	if rec := haPeerReq(t, s, "/api/ha/peer/maintenance", "10.0.0.1:1", `{}`); rec.Code != 200 {
		t.Fatalf("primary maintenance: %d %s", rec.Code, rec.Body.String())
	}
	// And never on the primary itself, from its secondary.
	s = haPeerServer(t, "primary", "10.0.0.2")
	if rec := haPeerReq(t, s, "/api/ha/peer/maintenance", "10.0.0.2:1", `{}`); rec.Code != http.StatusForbidden {
		t.Fatalf("secondary maintenance to primary: %d", rec.Code)
	}
}
