package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/webdav"

	"strataos/internal/filelock"
	"strataos/internal/store"
)

const davLockBody = `<?xml version="1.0" encoding="utf-8"?>
<D:lockinfo xmlns:D="DAV:"><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype><D:owner>office</D:owner></D:lockinfo>`

// WebDAV locks are locks of the NAS, and the NAS's locks refuse WebDAV writes.
func TestDavLocksAreNASLocks(t *testing.T) {
	alice, root := davTestFS(t, "alice", false,
		&store.Share{Name: "Docs", Path: "Docs", Permissions: map[string]string{"alice": "rw", "bob": "rw"}})
	s := alice.s
	bob := &davFS{s: s, user: "bob"}
	docs := filepath.Join(root, "Docs")
	for _, n := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(docs, n), []byte("x"), 0o660); err != nil {
			t.Fatal(err)
		}
	}
	serve := func(f *davFS, method, p, body string, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/dav/"+p, strings.NewReader(body))
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		h := &webdav.Handler{Prefix: "/dav", FileSystem: f, LockSystem: &davLocks{mem: s.fileLockH().dav, s: s, fs: f, method: method}}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	// Alice locks a.txt over WebDAV: a lock of the NAS, by her.
	rec := serve(alice, "LOCK", "Docs/a.txt", davLockBody, map[string]string{"Timeout": "Second-600"})
	token := strings.Trim(rec.Header().Get("Lock-Token"), "<>")
	if rec.Code != http.StatusOK || token == "" {
		t.Fatalf("LOCK: %d %s", rec.Code, rec.Body.String())
	}
	l, ok := s.fileLocks().Holder(filepath.Join(docs, "a.txt"))
	if !ok || l.Owner != "alice" || l.Source != filelock.SourceWebDAV {
		t.Fatalf("NAS lock: %+v %v", l, ok)
	}
	if d := time.Until(l.Expires); d > 11*time.Minute || d < 9*time.Minute {
		t.Errorf("timeout not followed: %v", d)
	}
	// Bob can neither write nor lock it.
	if rec := serve(bob, "PUT", "Docs/a.txt", "bob", nil); rec.Code != http.StatusLocked {
		t.Errorf("bob PUT: %d", rec.Code)
	}
	if rec := serve(bob, "LOCK", "Docs/a.txt", davLockBody, nil); rec.Code != http.StatusLocked {
		t.Errorf("bob LOCK: %d", rec.Code)
	}
	if rec := serve(bob, "DELETE", "Docs/a.txt", "", nil); rec.Code == http.StatusNoContent {
		t.Error("bob deleted alice's locked file")
	}
	// Alice writes with her token.
	if rec := serve(alice, "PUT", "Docs/a.txt", "alice", map[string]string{"If": "(<" + token + ">)"}); rec.Code >= 300 {
		t.Errorf("alice PUT with token: %d %s", rec.Code, rec.Body.String())
	}
	// A lock taken in the file manager refuses WebDAV writes of others.
	if _, err := s.fileLocks().Acquire(filelock.Request{Path: filepath.Join(docs, "b.txt"), Owner: "bob"}); err != nil {
		t.Fatal(err)
	}
	if rec := serve(alice, "PUT", "Docs/b.txt", "alice", nil); rec.Code != http.StatusLocked {
		t.Errorf("alice PUT on bob's lock: %d", rec.Code)
	}
	if rec := serve(alice, "MOVE", "Docs/b.txt", "", map[string]string{"Destination": "/dav/Docs/c.txt"}); rec.Code < 400 {
		t.Errorf("alice moved bob's locked file: %d", rec.Code)
	}
	if rec := serve(bob, "PUT", "Docs/b.txt", "bob", nil); rec.Code >= 300 {
		t.Errorf("bob writes his own locked file: %d", rec.Code)
	}
	// UNLOCK frees both.
	if rec := serve(alice, "UNLOCK", "Docs/a.txt", "", map[string]string{"Lock-Token": "<" + token + ">"}); rec.Code != http.StatusNoContent {
		t.Fatalf("UNLOCK: %d", rec.Code)
	}
	if _, ok := s.fileLocks().Holder(filepath.Join(docs, "a.txt")); ok {
		t.Error("NAS lock left after UNLOCK")
	}
	if rec := serve(bob, "PUT", "Docs/a.txt", "bob", nil); rec.Code >= 300 {
		t.Errorf("bob PUT after unlock: %d", rec.Code)
	}
	// An administrator breaking a WebDAV lock frees the WebDAV side too.
	rec = serve(alice, "LOCK", "Docs/a.txt", davLockBody, nil)
	token = strings.Trim(rec.Header().Get("Lock-Token"), "<>")
	if rec.Code != http.StatusOK {
		t.Fatalf("LOCK again: %d", rec.Code)
	}
	if l, ok := s.fileLocks().Holder(filepath.Join(docs, "a.txt")); !ok || time.Until(l.Expires) > filelock.MaxDAVDuration+time.Minute {
		t.Errorf("infinite timeout not capped: %+v", l)
	}
	brk, err := s.fileLocks().Release(filepath.Join(docs, "a.txt"), "admin", true)
	if err != nil || brk.Token != token {
		t.Fatalf("break: %+v %v", brk, err)
	}
	s.fileLockH().davUnlock(brk.Token)
	if rec := serve(bob, "PUT", "Docs/a.txt", "bob", nil); rec.Code >= 300 {
		t.Errorf("bob PUT after the break: %d", rec.Code)
	}
}

// WebDAV locks outlive a restart of the NAS (0.22): the client goes on
// writing with its token, the others are still refused, UNLOCK works.
func TestDavLocksSurviveRestart(t *testing.T) {
	alice, root := davTestFS(t, "alice", false,
		&store.Share{Name: "Docs", Path: "Docs", Permissions: map[string]string{"alice": "rw", "bob": "rw"}})
	s := alice.s
	bob := &davFS{s: s, user: "bob"}
	docs := filepath.Join(root, "Docs")
	if err := os.WriteFile(filepath.Join(docs, "a.odt"), []byte("x"), 0o660); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fileLockStores.Delete(s.dataDir) })
	serve := func(f *davFS, method, p, body string, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/dav/"+p, strings.NewReader(body))
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		h := &webdav.Handler{Prefix: "/dav", FileSystem: f, LockSystem: &davLocks{mem: s.fileLockH().dav, s: s, fs: f, method: method}}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := serve(alice, "LOCK", "Docs/a.odt", davLockBody, map[string]string{"Timeout": "Second-3600"})
	token := strings.Trim(rec.Header().Get("Lock-Token"), "<>")
	if rec.Code != http.StatusOK || !strings.HasPrefix(token, "urn:uuid:") {
		t.Fatalf("LOCK: %d %q", rec.Code, token)
	}
	before, _ := s.fileLocks().Holder(filepath.Join(docs, "a.odt"))
	// The daemon restarts: everything in memory is gone.
	fileLockStores.Delete(s.dataDir)
	l, ok := s.fileLocks().Holder(filepath.Join(docs, "a.odt"))
	if !ok || l.Owner != "alice" || l.Source != filelock.SourceWebDAV || !l.Expires.Equal(before.Expires) {
		t.Fatalf("lock after restart: %+v %v", l, ok)
	}
	if rec := serve(bob, "PUT", "Docs/a.odt", "bob", nil); rec.Code != http.StatusLocked {
		t.Errorf("bob PUT after restart: %d", rec.Code)
	}
	if rec := serve(alice, "PUT", "Docs/a.odt", "alice", map[string]string{"If": "(<" + token + ">)"}); rec.Code >= 300 {
		t.Errorf("alice PUT with her token after restart: %d %s", rec.Code, rec.Body.String())
	}
	// A refresh (LOCK without a body) keeps it, saved again.
	if rec := serve(alice, "LOCK", "Docs/a.odt", "", map[string]string{"If": "(<" + token + ">)", "Timeout": "Second-7200"}); rec.Code != http.StatusOK {
		t.Errorf("refresh after restart: %d %s", rec.Code, rec.Body.String())
	}
	fileLockStores.Delete(s.dataDir)
	if l, ok := s.fileLocks().ByToken(token); !ok || time.Until(l.Expires) < 100*time.Minute {
		t.Errorf("refresh not saved: %+v %v", l, ok)
	}
	if rec := serve(alice, "UNLOCK", "Docs/a.odt", "", map[string]string{"Lock-Token": "<" + token + ">"}); rec.Code != http.StatusNoContent {
		t.Fatalf("UNLOCK after restart: %d", rec.Code)
	}
	fileLockStores.Delete(s.dataDir)
	if _, ok := s.fileLocks().Holder(filepath.Join(docs, "a.odt")); ok {
		t.Error("lock back after UNLOCK and a restart")
	}
	if rec := serve(bob, "PUT", "Docs/a.odt", "bob", nil); rec.Code >= 300 {
		t.Errorf("bob PUT after unlock: %d", rec.Code)
	}
}

// The file manager: locks through the API, refusals for the others,
// listing fields, labels. Needs a folder under /srv/strata.
func TestFileLockAPI(t *testing.T) {
	s := newTestServer(t)
	s.fileRoutes()
	s.fileMoreRoutes()
	s.fileLockRoutes()
	vol, err := os.MkdirTemp("/srv/strata", "filelock-test-*")
	if err != nil {
		t.Skip("cannot create a volume folder in the test environment")
	}
	t.Cleanup(func() { os.RemoveAll(vol) })
	docs := filepath.Join(vol, "Docs")
	_ = os.MkdirAll(filepath.Join(docs, "Plans"), 0o777)
	_ = os.WriteFile(filepath.Join(docs, "budget.ods"), []byte("x"), 0o666)
	_ = os.WriteFile(filepath.Join(docs, "Plans", "house.pdf"), []byte("x"), 0o666)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", FullName: "Alice", Role: "user"}, &store.User{Username: "bob", Role: "user"}, &store.User{Username: "carol", Role: "user"}, &store.User{Username: "admin", Role: "admin"})
		st.Shares = append(st.Shares, &store.Share{Name: "Docs", Path: docs, Permissions: map[string]string{"alice": "rw", "bob": "rw", "carol": "ro"}})
		return nil
	})
	old := smbStatusJSON
	smbStatusJSON = func() ([]byte, error) {
		return []byte(`{"sessions":{"1":{"server_id":{"pid":"9"},"username":"bob","remote_machine":"192.0.2.5"}},"open_files":{"x":{"service_path":"` + docs + `","filename":"budget.ods","opens":{"9/1":{"server_id":{"pid":"9"},"access_mask":{"WRITE_DATA":true}}}}}}`), nil
	}
	t.Cleanup(func() { smbStatusJSON = old })
	call := func(user, role, method, p string, body any) (int, map[string]any) {
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		tok := s.sessions.create(user, role, "127.0.0.1", time.Hour)
		req := httptest.NewRequest(method, p, bytes.NewReader(b))
		req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		req.Header.Set("X-Strata", "1")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	file := filepath.Join(docs, "budget.ods")
	if code, _ := call("carol", "user", "POST", "/api/files/lock", map[string]any{"path": file}); code != http.StatusForbidden {
		t.Errorf("read-only carol locked: %d", code)
	}
	code, out := call("alice", "user", "POST", "/api/files/lock", map[string]any{"path": file, "hours": 2})
	if code != 200 {
		t.Fatalf("lock: %d %v", code, out)
	}
	if open, _ := out["open"].([]any); len(open) != 1 {
		t.Errorf("bob's open copy not reported: %v", out)
	}
	if code, out := call("bob", "user", "POST", "/api/files/rename", map[string]any{"from": file, "to": file + ".bak"}); code != http.StatusLocked || !strings.Contains(out["error"].(string), "alice") {
		t.Errorf("bob renamed: %d %v", code, out)
	}
	if code, _ := call("bob", "user", "POST", "/api/files/trash", map[string]any{"paths": []string{file}}); code != http.StatusLocked {
		t.Errorf("bob trashed: %d", code)
	}
	if code, _ := call("admin", "admin", "POST", "/api/files/trash", map[string]any{"paths": []string{docs + "/x", docs}}); code == 200 {
		t.Error("the share holding a locked file was deleted")
	}
	if code, _ := call("bob", "user", "POST", "/api/files/unlock", map[string]any{"path": file, "force": true}); code != http.StatusForbidden {
		t.Errorf("bob broke the lock: %d", code)
	}
	code, out = call("bob", "user", "GET", "/api/files?path="+docs, nil)
	if code != 200 {
		t.Fatalf("list: %d", code)
	}
	var seen bool
	for _, e := range out["entries"].([]any) {
		m := e.(map[string]any)
		if m["name"] == "budget.ods" {
			lk, _ := m["lock"].(map[string]any)
			seen = lk != nil && lk["name"] == "Alice" && lk["mine"] == false
		}
	}
	if !seen {
		t.Errorf("listing without the lock: %v", out["entries"])
	}
	// The owner renames it: the lock follows.
	if code, out := call("alice", "user", "POST", "/api/files/rename", map[string]any{"from": file, "to": filepath.Join(docs, "budget-2026.ods")}); code != 200 {
		t.Fatalf("alice rename: %d %v", code, out)
	}
	file = filepath.Join(docs, "budget-2026.ods")
	if _, ok := s.fileLocks().Holder(file); !ok {
		t.Fatal("lock lost on rename")
	}
	if code, _ := call("admin", "admin", "POST", "/api/files/unlock", map[string]any{"path": file, "force": true}); code != 200 {
		t.Errorf("admin break: %d", code)
	}
	if code, _ := call("bob", "user", "POST", "/api/files/rename", map[string]any{"from": file, "to": file + ".bak"}); code != 200 {
		t.Errorf("bob rename after the break: %d", code)
	}

	// Labels.
	if code, _ := call("carol", "user", "POST", "/api/files/labels", map[string]any{"path": docs, "name": "Urgent", "color": "red"}); code != http.StatusForbidden {
		t.Errorf("read-only carol created a label: %d", code)
	}
	code, out = call("alice", "user", "POST", "/api/files/labels", map[string]any{"path": docs, "name": "Urgent", "color": "red"})
	if code != 200 {
		t.Fatalf("label: %d %v", code, out)
	}
	id := out["id"].(string)
	if code, out := call("bob", "user", "POST", "/api/files/labels/set", map[string]any{"paths": []string{filepath.Join(docs, "Plans", "house.pdf"), filepath.Join(docs, "Plans")}, "label": id, "on": true}); code != 200 {
		t.Fatalf("set: %d %v", code, out)
	}
	code, out = call("carol", "user", "GET", "/api/files/labels/find?label="+id+"&path="+docs, nil)
	if ents, _ := out["entries"].([]any); code != 200 || len(ents) != 2 {
		t.Errorf("find: %d %v", code, out)
	}
	code, out = call("carol", "user", "GET", "/api/files?path="+filepath.Join(docs, "Plans"), nil)
	if code != 200 || len(out["labels"].([]any)) != 1 {
		t.Errorf("listing labels: %v", out)
	}
}

// The global search finds files by the name of their label, only among
// what the caller may open.
func TestFilesByLabel(t *testing.T) {
	s := newTestServer(t)
	s.fileLockRoutes()
	t.Cleanup(func() { fileLockStores.Delete(s.dataDir) })
	root := t.TempDir()
	docs, team := filepath.Join(root, "Docs"), filepath.Join(root, "Team")
	for _, f := range []string{filepath.Join(docs, "plan.odt"), filepath.Join(team, "Prices", "list.ods"), filepath.Join(team, ".hidden", "x.txt"), filepath.Join(team, "gone.txt")} {
		_ = os.MkdirAll(filepath.Dir(f), 0o777)
		_ = os.WriteFile(f, []byte("x"), 0o666)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"}, &store.User{Username: "bob", Role: "user"})
		st.Shares = append(st.Shares,
			&store.Share{Name: "Docs", Path: docs, Permissions: map[string]string{"alice": "rw"}},
			&store.Share{Name: "Team", Path: team, Permissions: map[string]string{"alice": "rw", "bob": "ro"}})
		return nil
	})
	lb := s.fileLabels()
	a, _ := lb.Create(docs, "To check", "red")
	b, _ := lb.Create(team, "To check", "blue")
	c, _ := lb.Create(team, "Done", "green")
	_ = lb.Set(docs, a.ID, []string{"plan.odt"}, true)
	_ = lb.Set(team, b.ID, []string{"Prices", "Prices/list.ods", ".hidden/x.txt", "gone.txt"}, true)
	_ = lb.Set(team, c.ID, []string{"Prices/list.ods"}, true)
	_ = os.Remove(filepath.Join(team, "gone.txt"))
	search := func(user, q string) (int, []string) {
		tok := s.sessions.create(user, "user", "127.0.0.1", time.Hour)
		req := httptest.NewRequest("GET", "/api/files/labeled?q="+q, nil)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		var out struct {
			Hits []labelledHit `json:"hits"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		var got []string
		for _, h := range out.Hits {
			got = append(got, strings.TrimPrefix(h.Path, root)+":"+h.Label.Color)
		}
		return rec.Code, got
	}
	if code, got := search("alice", "chéck"); code != 200 || strings.Join(got, ",") != "/Docs/plan.odt:red,/Team/Prices:blue,/Team/Prices/list.ods:blue" {
		t.Errorf("alice: %d %v", code, got)
	}
	if code, got := search("bob", "CHECK"); code != 200 || strings.Join(got, ",") != "/Team/Prices:blue,/Team/Prices/list.ods:blue" {
		t.Errorf("bob sees another share's files: %d %v", code, got)
	}
	if _, got := search("bob", "done"); strings.Join(got, ",") != "/Team/Prices/list.ods:green" {
		t.Errorf("done: %v", got)
	}
	if _, got := search("bob", "to+chec+zz"); len(got) != 0 {
		t.Errorf("every word must match: %v", got)
	}
	if code, _ := search("bob", "a"); code != http.StatusBadRequest {
		t.Errorf("one letter: %d", code)
	}
}

// A lock taken through the desktop app's device token says so.
func TestLockSourceDesktop(t *testing.T) {
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user", MobileDevices: []store.MobileDevice{{ID: "pc", Kind: "desktop"}, {ID: "phone"}}})
		return nil
	})
	for dev, want := range map[string]string{"": filelock.SourceWeb, "pc": filelock.SourceDesktop, "phone": filelock.SourceWeb} {
		r := httptest.NewRequest("POST", "/api/files/lock", nil)
		if dev != "" {
			r = r.WithContext(context.WithValue(r.Context(), deviceCtxKey{}, &deviceRef{user: "alice", id: dev}))
		}
		if got := s.lockSource(r); got != want {
			t.Errorf("device %q: %s, want %s", dev, got, want)
		}
	}
}
