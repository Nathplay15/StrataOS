package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

func sitesToken(t *testing.T, m map[string]string) string {
	t.Helper()
	b, _ := json.Marshal(m)
	return base64.StdEncoding.EncodeToString(b)
}

// The Sites and mirroring routes are for administrators, refuse cleanly
// without a Ceph node, and check names and tokens before running anything.
func TestCephSitesRoutesValidate(t *testing.T) {
	s := newTestServer(t)
	s.cephSitesRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"}, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	admin := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: s.sessions.create("admin", "admin", "192.0.2.1", time.Hour)}}
	user := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: s.sessions.create("alice", "user", "192.0.2.1", time.Hour)}}
	const key = "AQBSdFRiAAAAABAAhYqOzKwRFT1CRGlWbTOKEQ=="
	other := "0b1e5c3a-7d4f-4c1e-9a2b-3c4d5e6f7a8b"
	rbdOwn := sitesToken(t, map[string]string{"fsid": testFSID, "client_id": "rbd-mirror-peer", "key": key, "mon_host": "192.0.2.1"})
	fsOther := sitesToken(t, map[string]string{"fsid": other, "filesystem": "cephfs", "user": "client.mirror-remote", "site_name": "west", "key": key, "mon_host": "192.0.2.1"})

	check := func(name, method, path string, who *jarClient, body string, code int, want string) {
		t.Helper()
		var b any
		if body != "" {
			b = json.RawMessage(body)
		}
		w := who.req(method, path, b)
		if w.Code != code || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s, want %d %q", name, w.Code, w.Body.String(), code, want)
		}
	}
	check("sites without Ceph", "GET", "/api/ceph/sites", admin, "", http.StatusBadRequest, "not a Ceph node")
	check("layout without Ceph", "POST", "/api/ceph/sites", admin, `{"sites":[]}`, http.StatusBadRequest, "not a Ceph node")
	check("EC pool without Ceph", "POST", "/api/ceph/sites/ec-pools", admin, `{"name":"ec","k":3,"m":3}`, http.StatusBadRequest, "not a Ceph node")
	check("mirror without Ceph", "POST", "/api/ceph/mirror/rbd/rbd", admin, `{"site":"east"}`, http.StatusBadRequest, "not a Ceph node")
	check("user refused", "GET", "/api/ceph/sites", user, "", http.StatusForbidden, "")
	check("user cannot fail over", "POST", "/api/ceph/mirror/rbd/rbd/promote", user, `{"force":true}`, http.StatusForbidden, "")
	check("links without cluster", "GET", "/api/ceph/sites/links", admin, "", http.StatusOK, `"links":[]`)

	_ = s.store.Update(func(st *store.State) error {
		st.Ceph.Local = &store.CephLocal{FSID: testFSID, Size: 3, MinSize: 2, PublicNet: "10.0.0.0/24"}
		return nil
	})
	check("bad site name", "POST", "/api/ceph/mirror/rbd/rbd", admin, `{"site":"East Side"}`, http.StatusBadRequest, "invalid site name")
	check("bad token", "POST", "/api/ceph/mirror/rbd/rbd", admin, `{"site":"east","token":"not-a-token-not-a-token-not-a-token-not-a-token"}`, http.StatusBadRequest, "invalid mirroring token")
	check("own token", "POST", "/api/ceph/mirror/rbd/rbd", admin, `{"site":"east","token":"`+rbdOwn+`"}`, http.StatusBadRequest, "comes from this cluster")
	check("unknown action", "POST", "/api/ceph/mirror/rbd/rbd/explode", admin, `{}`, http.StatusNotFound, "unknown action")
	check("interval of an unknown mirror", "PUT", "/api/ceph/mirror/rbd/rbd", admin, `{"every":30}`, http.StatusNotFound, "not mirrored")
	check("fs token: bad site", "POST", "/api/ceph/mirror/fs/cephfs/token", admin, `{"site":"-x"}`, http.StatusBadRequest, "invalid site name")
	check("fs token: bad filesystem", "POST", "/api/ceph/mirror/fs/.x/token", admin, `{"site":"east"}`, http.StatusBadRequest, "invalid pool name")
	check("fs: bad folder", "POST", "/api/ceph/mirror/fs/cephfs", admin, `{"token":"`+fsOther+`","paths":["/a/../../etc"]}`, http.StatusBadRequest, "invalid folder")
	check("fs: no folder", "POST", "/api/ceph/mirror/fs/cephfs", admin, `{"token":"`+fsOther+`","paths":[]}`, http.StatusBadRequest, "choose the folders")
	check("fs: bad token", "POST", "/api/ceph/mirror/fs/cephfs", admin, `{"token":"`+rbdOwn+`","paths":["/"]}`, http.StatusBadRequest, "invalid mirroring token")

	// The interval of a mirror set up here is bounded.
	_ = s.store.Update(func(st *store.State) error {
		st.Ceph.RBDMirrors = []store.CephRBDMirror{{Pool: "rbd", Every: 60}}
		return nil
	})
	check("interval bounded", "PUT", "/api/ceph/mirror/rbd/rbd", admin, `{"every":1}`, http.StatusOK, `"every":5`)
	if m := s.cephRBDMirrors(); len(m) != 1 || m[0].Every != 5 {
		t.Errorf("mirrors = %+v", m)
	}
}
