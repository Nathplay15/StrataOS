package api

import (
	"testing"

	"strataos/internal/store"
)

// A target stored before 0.18.4 with writable LUNs and no CHAP (disabled at
// boot since): removing a LUN or making one read-only reduces its exposure
// and is accepted (it stays disabled); making a LUN writable is not.
func TestISCSILegacyTargetReduceExposure(t *testing.T) {
	s := newTestServer(t)
	s.iscsiRoutes()
	addTestUsers(s)
	admin := albumClient(t, s, "admin", "admin")
	serial := "0123abcd-4567-89ef-0123-456789abcdef"
	l := func(n int, p string, ro bool) *store.ISCSILUN {
		return &store.ISCSILUN{LUN: n, Kind: "fileio", Path: p, Size: 1 << 30, Serial: serial[:35] + string(rune('a'+n)), ReadOnly: ro}
	}
	_ = s.store.Update(func(st *store.State) error {
		st.ISCSI.Targets = []*store.ISCSITarget{{ID: "t1", Name: "old", IQN: "iqn.2026-01.lan.nas:old", Port: 3260,
			Initiators: []string{"iqn.1993-08.org.debian:01:ab"},
			LUNs:       []*store.ISCSILUN{l(0, "/srv/strata/main/iscsi/a.img", false), l(1, "/srv/strata/main/iscsi/b.img", false), l(2, "/srv/strata/main/iscsi/c.img", true)}}}
		return nil
	})
	luns := func() (n int, ro []bool) {
		s.store.Read(func(st *store.State) {
			for _, x := range st.ISCSI.Targets[0].LUNs {
				n++
				ro = append(ro, x.ReadOnly)
			}
		})
		return
	}
	if w := admin.req("PUT", "/api/iscsi/targets/t1/luns/2", map[string]any{"readOnly": false}); w.Code != 400 {
		t.Fatalf("a writable LUN added to a target without CHAP: %d %s", w.Code, w.Body.String())
	}
	if w := admin.req("PUT", "/api/iscsi/targets/t1/luns/1", map[string]any{"readOnly": true}); w.Code != 200 {
		t.Fatalf("making a LUN read-only refused: %d %s", w.Code, w.Body.String())
	}
	if _, ro := luns(); !ro[1] {
		t.Fatal("read-only not stored")
	}
	if w := admin.req("DELETE", "/api/iscsi/targets/t1/luns/2", nil); w.Code != 200 {
		t.Fatalf("removing a LUN refused: %d %s", w.Code, w.Body.String())
	}
	if n, _ := luns(); n != 2 {
		t.Fatalf("%d LUNs left", n)
	}
}
