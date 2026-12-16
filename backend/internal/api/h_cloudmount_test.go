package api

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"strataos/internal/cloudmount"
	"strataos/internal/store"
)

func stubCloudmount(t *testing.T) {
	t.Helper()
	oldHas, oldOb, oldCtl, oldFu, oldMnt, oldWrite, oldApply, oldStop :=
		cloudmount.HasRclone, cloudmount.Obscure, cloudmount.Systemctl, cloudmount.Fusermount, cloudmount.IsMounted, cloudmount.WriteAll, cloudmount.ApplyOne, cloudmount.Stop
	cloudmount.HasRclone = func() bool { return true }
	cloudmount.Obscure = func(s string) (string, error) { return "obsc", nil }
	cloudmount.Systemctl = func(args ...string) (string, error) { return "active", nil }
	cloudmount.Fusermount = func(dir string) error { return nil }
	cloudmount.IsMounted = func(dir string) bool { return true }
	cloudmount.WriteAll = func(mounts []store.CloudMount) error { return nil }
	cloudmount.ApplyOne = func(m *store.CloudMount, start bool) error { return nil }
	cloudmount.Stop = func(name string) error { return nil }
	t.Cleanup(func() {
		cloudmount.HasRclone, cloudmount.Obscure, cloudmount.Systemctl, cloudmount.Fusermount, cloudmount.IsMounted, cloudmount.WriteAll, cloudmount.ApplyOne, cloudmount.Stop =
			oldHas, oldOb, oldCtl, oldFu, oldMnt, oldWrite, oldApply, oldStop
	})
}

func TestCloudmountRoutes(t *testing.T) {
	s := newTestServer(t)
	s.systemRoutes()
	addTestUsers(s)
	stubCloudmount(t)
	admin := albumClient(t, s, "admin", "admin")

	// Empty list is an array, never null (the 0.15.1 crash class).
	w := admin.req("GET", "/api/system/cloudmounts", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"mounts":[]`) {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}

	// Add an S3 mount.
	body := map[string]any{"name": "backup", "type": "s3", "endpoint": "https://s3.example.com", "path": "bucket/dir", "accessKey": "AK", "secretKey": "SUPERSECRET", "autoStart": true}
	w = admin.req("POST", "/api/system/cloudmounts", body)
	if w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	// The secret is masked in the answer.
	if strings.Contains(w.Body.String(), "SUPERSECRET") {
		t.Fatal("secret leaked in the API answer")
	}
	if !strings.Contains(w.Body.String(), `"secretKey":"********"`) {
		t.Fatalf("not masked: %s", w.Body.String())
	}

	// Bad name refused.
	w = admin.req("POST", "/api/system/cloudmounts", map[string]any{"name": "../evil", "type": "s3", "endpoint": "https://s3.example.com", "path": "b", "accessKey": "a", "secretKey": "s"})
	if w.Code != 400 {
		t.Fatalf("bad name accepted: %d %s", w.Code, w.Body.String())
	}
	// Public http endpoint refused.
	w = admin.req("POST", "/api/system/cloudmounts", map[string]any{"name": "x", "type": "s3", "endpoint": "http://s3.example.com", "path": "b", "accessKey": "a", "secretKey": "s"})
	if w.Code != 400 {
		t.Fatalf("public http accepted: %d %s", w.Code, w.Body.String())
	}
	// Duplicate name refused.
	w = admin.req("POST", "/api/system/cloudmounts", body)
	if w.Code != 400 {
		t.Fatalf("duplicate accepted: %d %s", w.Code, w.Body.String())
	}

	// Update keeping the masked secret: the stored secret must stay.
	w = admin.req("PUT", "/api/system/cloudmounts/backup", map[string]any{"type": "s3", "endpoint": "https://s3.example.com", "path": "bucket/other", "accessKey": "AK", "secretKey": "********", "readOnly": true})
	if w.Code != 200 {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	var got store.CloudMount
	s.store.Read(func(st *store.State) { got = st.CloudMounts[0] })
	if got.SecretKey != "SUPERSECRET" {
		t.Errorf("masked secret not kept: %+v", got)
	}
	if !got.ReadOnly || got.Path != "bucket/other" {
		t.Errorf("update not applied: %+v", got)
	}

	// A share on the mountpoint blocks the delete.
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{Name: "bk", Path: "/srv/strata/backup"})
		return nil
	})
	w = admin.req("DELETE", "/api/system/cloudmounts/backup", nil)
	if w.Code != 409 {
		t.Fatalf("delete with share accepted: %d %s", w.Code, w.Body.String())
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = nil
		return nil
	})
	w = admin.req("DELETE", "/api/system/cloudmounts/backup", nil)
	if w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	var n int
	s.store.Read(func(st *store.State) { n = len(st.CloudMounts) })
	if n != 0 {
		t.Errorf("mount not removed: %d", n)
	}
	// Unknown name: 404.
	w = admin.req("PUT", "/api/system/cloudmounts/nope", map[string]any{"type": "s3"})
	if w.Code != 404 {
		t.Fatalf("unknown: %d %s", w.Code, w.Body.String())
	}
	// start/stop on unknown: 404.
	w = admin.req("POST", "/api/system/cloudmounts/nope/start", nil)
	if w.Code != 404 {
		t.Fatalf("start unknown: %d %s", w.Code, w.Body.String())
	}
}

func TestCloudmountStatus(t *testing.T) {
	stubCloudmount(t)
	a, m := cloudmount.Status("whatever")
	if !a || !m {
		t.Errorf("status: %v %v", a, m)
	}
}

// Two requests adding the same name at once: exactly one is stored (the
// check and the append happen in one store update). A mount that cannot be
// configured or started is not left stored. A line break cannot be slipped
// into the rclone configuration.
func TestCloudmountAddRaceAndRollback(t *testing.T) {
	s := newTestServer(t)
	s.systemRoutes()
	addTestUsers(s)
	stubCloudmount(t)
	admin := albumClient(t, s, "admin", "admin")
	body := map[string]any{"name": "dup", "type": "webdav", "url": "https://dav.example.com", "user": "u", "pass": "p"}
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = admin.req("POST", "/api/system/cloudmounts", body).Code
		}()
	}
	wg.Wait()
	ok := 0
	for _, c := range codes {
		if c == 200 {
			ok++
		}
	}
	n := 0
	s.store.Read(func(st *store.State) {
		for _, m := range st.CloudMounts {
			if m.Name == "dup" {
				n++
			}
		}
	})
	if ok != 1 || n != 1 {
		t.Fatalf("%d accepted, %d stored (codes %v)", ok, n, codes)
	}

	cloudmount.ApplyOne = func(m *store.CloudMount, start bool) error { return errors.New("rclone failed") }
	if w := admin.req("POST", "/api/system/cloudmounts", map[string]any{"name": "broken", "type": "webdav", "url": "https://dav.example.com", "user": "u", "pass": "p"}); w.Code == 200 {
		t.Fatal("failed start reported as success")
	}
	s.store.Read(func(st *store.State) {
		for _, m := range st.CloudMounts {
			if m.Name == "broken" {
				t.Error("a mount that failed to start was left stored")
			}
		}
	})
	if w := admin.req("POST", "/api/system/cloudmounts", map[string]any{"name": "inj", "type": "webdav", "url": "https://dav.example.com", "user": "u\n[evil]\ntype = local", "pass": "p"}); w.Code != 400 {
		t.Fatalf("line break in the user accepted: %d %s", w.Code, w.Body.String())
	}
}
