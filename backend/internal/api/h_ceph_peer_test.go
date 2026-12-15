package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"strataos/internal/ceph"
	"strataos/internal/store"
)

const testFSID = "3f1c2b4a-0d6e-4a1b-9c7d-2e5f6a7b8c9d"

// cephPeerServer is nas1, a Ceph node; nas2 is another Ceph node, nas3 is
// a cluster member that is not a Ceph node.
func cephPeerServer(t *testing.T, withLocal bool) *Server {
	t.Helper()
	s := newTestServer(t)
	s.cephPeerRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Cluster = store.Cluster{ID: "c1", Name: "lab", Token: testClusterToken, Self: "aaaaaaaaaaaa", PublicNet: "10.0.0.0/24", Members: []store.ClusterMember{
			{ID: "aaaaaaaaaaaa", Name: "nas1", Host: "10.0.0.1", Addr: "10.0.0.1", Cert: strings.Repeat("aa", 32), Roles: []string{"mgr", "mon"}},
			{ID: "bbbbbbbbbbbb", Name: "nas2", Host: "10.0.0.2", Addr: "10.0.0.2", Cert: strings.Repeat("bb", 32), Roles: []string{"mgr", "mon"}},
			{ID: "cccccccccccc", Name: "nas3", Host: "10.0.0.3", Addr: "10.0.0.3", Cert: strings.Repeat("cc", 32)},
		}}
		if withLocal {
			st.Ceph.Local = &store.CephLocal{FSID: testFSID, Size: 3, MinSize: 2, PublicNet: "10.0.0.0/24",
				Mons: []store.CephMon{{Name: "nas1", Addr: "10.0.0.1"}, {Name: "nas2", Addr: "10.0.0.2"}}}
		}
		return nil
	})
	return s
}

func cephLocalKept(t *testing.T, s *Server) {
	t.Helper()
	if l := s.cephLocal(); l == nil || l.FSID != testFSID {
		t.Fatalf("local Ceph state lost: %+v", l)
	}
}

// C2: the shared token alone never authorizes a Ceph operation. The sender
// must be a known member, and for the operations that only run once the
// cluster exists (erase, remove, purge…) a Ceph node.
func TestCephPeerSenderBinding(t *testing.T) {
	s := cephPeerServer(t, true)
	confirm := `{"confirmFsid":"` + testFSID + `"}`
	for _, tc := range []struct{ name, remote, op, body string }{
		{"unknown sender purge", "10.0.0.9:1", "purge", confirm},
		{"self purge", "10.0.0.1:1", "purge", confirm},
		{"non-node member purge", "10.0.0.3:1", "purge", confirm},
		{"non-node member zap", "10.0.0.3:1", "osd-zap", `{"id":0,"confirmFsid":"` + testFSID + `"}`},
		{"non-node member daemon-remove", "10.0.0.3:1", "daemon-remove", `{"kind":"mgr","confirmFsid":"` + testFSID + `"}`},
		{"unknown sender base", "10.0.0.9:1", "base", `{}`},
		{"non-node member base overwrite", "10.0.0.3:1", "base", `{}`},
		{"unknown sender osd", "10.0.0.9:1", "osd", `{"device":"/dev/sdb","erase":true,"confirmFsid":"` + testFSID + `"}`},
	} {
		rec := peerReq(t, s, "/api/cluster/peer/ceph/"+tc.op, tc.remote, tc.body)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s, want 403", tc.name, rec.Code, rec.Body.String())
		}
		cephLocalKept(t, s)
	}
}

// Destructive operations require the FSID confirmation of this very
// cluster, from a Ceph node or not.
func TestCephPeerConfirmFSID(t *testing.T) {
	s := cephPeerServer(t, true)
	for _, tc := range []struct{ name, op, body string }{
		{"purge without confirmation", "purge", `{}`},
		{"purge wrong confirmation", "purge", `{"confirmFsid":"3f1c2b4a-0d6e-4a1b-9c7d-2e5f6a7b8c9e"}`},
		{"zap without confirmation", "osd-zap", `{"id":0}`},
		{"daemon-remove without confirmation", "daemon-remove", `{"kind":"mgr"}`},
		{"osd-stop without confirmation", "osd-stop", `{"id":0}`},
		{"conf without confirmation", "conf", `{"local":{"fsid":"` + testFSID + `"}}`},
		{"mgr without confirmation", "mgr", `{}`},
		{"mon without confirmation", "mon", `{"addr":"10.0.0.1"}`},
	} {
		rec := peerReq(t, s, "/api/cluster/peer/ceph/"+tc.op, "10.0.0.2:1", tc.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "confirmation does not match") {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
		}
		cephLocalKept(t, s)
	}
	// With the confirmation, a bad daemon kind is still refused before
	// anything runs.
	rec := peerReq(t, s, "/api/cluster/peer/ceph/daemon-remove", "10.0.0.2:1", `{"kind":"evil","confirmFsid":"`+testFSID+`"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid data") {
		t.Fatalf("daemon-remove evil kind: %d %s", rec.Code, rec.Body.String())
	}
}

// A purge that cannot run (here: ceph-volume is absent, so the disks
// cannot even be listed) reports the error and keeps the local state
// instead of claiming success.
func TestCephPurgeFailureKeepsState(t *testing.T) {
	if ceph.Installed() {
		t.Skip("Ceph is installed here: purge would really run")
	}
	s := cephPeerServer(t, true)
	rec := peerReq(t, s, "/api/cluster/peer/ceph/purge", "10.0.0.2:1", `{"confirmFsid":"`+testFSID+`"}`)
	if rec.Code == http.StatusOK {
		t.Fatalf("purge claimed success: %s", rec.Body.String())
	}
	cephLocalKept(t, s)
}

// base validates the local description, the conf and the keyrings before
// writing: an injected conf or an extra keyring entity is refused, an
// overwrite without confirmation is refused, and a legitimate bootstrap
// payload from a known member passes validation (it then stops at the
// missing Ceph component in this test environment).
func TestCephPeerBaseValidation(t *testing.T) {
	local := store.CephLocal{FSID: testFSID, Size: 3, MinSize: 2, PublicNet: "10.0.0.0/24",
		Mons: []store.CephMon{{Name: "nas1", Addr: "10.0.0.1"}, {Name: "nas2", Addr: "10.0.0.2"}}}
	admin := ceph.Keyring(ceph.Entity{Name: "client.admin", Key: ceph.NewKey(), Caps: ceph.CapsAdmin})
	boot := ceph.Keyring(ceph.Entity{Name: "client.bootstrap-osd", Key: ceph.NewKey(), Caps: ceph.CapsBootstrapOSD})
	payload := func(mut func(map[string]any)) string {
		m := map[string]any{"conf": cephConfOf(local), "admin": admin, "bootstrap": boot, "local": local}
		if mut != nil {
			mut(m)
		}
		b, _ := json.Marshal(m)
		return string(b)
	}

	// Bootstrap on a NAS with no Ceph cluster yet: a known member without
	// any Ceph role may orchestrate it.
	s := cephPeerServer(t, false)
	rec := peerReq(t, s, "/api/cluster/peer/ceph/base", "10.0.0.3:1", payload(nil))
	if ceph.Installed() {
		t.Skip("Ceph is installed here: base would really write")
	}
	if !strings.Contains(rec.Body.String(), "install the Ceph component") {
		t.Fatalf("legitimate bootstrap base refused: %d %s", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct {
		name string
		body string
	}{
		{"conf injection", payload(func(m map[string]any) { m["conf"] = cephConfOf(local) + "[global]\nkeyring = /tmp/evil\n" })},
		{"conf of another fsid", payload(func(m map[string]any) {
			other := local
			other.FSID = "3f1c2b4a-0d6e-4a1b-9c7d-2e5f6a7b8c9e"
			m["conf"] = cephConfOf(other)
		})},
		{"extra admin entity", payload(func(m map[string]any) {
			m["admin"] = admin + ceph.Keyring(ceph.Entity{Name: "client.evil", Key: ceph.NewKey(), Caps: ceph.CapsAdmin})
		})},
		{"bootstrap with admin caps", payload(func(m map[string]any) {
			m["bootstrap"] = ceph.Keyring(ceph.Entity{Name: "client.bootstrap-osd", Key: ceph.NewKey(), Caps: ceph.CapsAdmin})
		})},
		{"mon not a member", payload(func(m map[string]any) {
			bad := local
			bad.Mons = []store.CephMon{{Name: "evil", Addr: "10.0.0.9"}}
			m["local"], m["conf"] = bad, cephConfOf(bad)
		})},
		{"mon addr injection", payload(func(m map[string]any) {
			bad := local
			bad.Mons = []store.CephMon{{Name: "nas1", Addr: "10.0.0.1\nkeyring = /tmp/evil"}}
			m["local"], m["conf"] = bad, cephConfOf(bad)
		})},
		{"network of another cluster", payload(func(m map[string]any) {
			bad := local
			bad.PublicNet = "192.168.0.0/24"
			m["local"], m["conf"] = bad, cephConfOf(bad)
		})},
		{"confirmation of another cluster", payload(func(m map[string]any) {
			m["confirmFsid"] = "3f1c2b4a-0d6e-4a1b-9c7d-2e5f6a7b8c9e"
		})},
	} {
		rec := peerReq(t, s, "/api/cluster/peer/ceph/base", "10.0.0.3:1", tc.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid data") && !strings.Contains(rec.Body.String(), "confirmation does not match") {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
		}
		if s.cephLocal() != nil {
			t.Errorf("%s: local state written", tc.name)
		}
	}

	// Overwriting an existing cluster: a Ceph node still needs the
	// confirmation of that cluster.
	s = cephPeerServer(t, true)
	rec = peerReq(t, s, "/api/cluster/peer/ceph/base", "10.0.0.2:1", payload(nil))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "confirmation does not match") {
		t.Fatalf("base overwrite without confirmation: %d %s", rec.Code, rec.Body.String())
	}
	cephLocalKept(t, s)
}

// cephNode injects the confirmation of the orchestrated cluster, so the
// internal callers (destroy, node removal, OSD removal…) confirm without
// each building it by hand.
func TestCephNodeInjectsConfirm(t *testing.T) {
	s := cephPeerServer(t, true)
	self := store.ClusterMember{ID: "aaaaaaaaaaaa", Name: "nas1"}
	// daemon-remove with a bad kind: reaching the kind check proves the
	// injected confirmation was accepted first.
	err := s.cephNode(context.Background(), self, "daemon-remove", map[string]string{"kind": "evil"}, nil, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "invalid data") {
		t.Fatalf("cephNode daemon-remove: %v", err)
	}
}
