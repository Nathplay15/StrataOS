package api

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"strataos/internal/store"
)

// multipartUpload builds a multipart body with one file part named filename.
func multipartUpload(t *testing.T, filename, content string) (string, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreatePart(map[string][]string{
		"Content-Disposition": {`form-data; name="file"; filename="` + filename + `"`},
		"Content-Type":        {"application/octet-stream"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return mw.FormDataContentType(), &buf
}

func uploadReq(t *testing.T, s *Server, tok, path, filename, content string) *httptest.ResponseRecorder {
	t.Helper()
	ct, body := multipartUpload(t, filename, content)
	req := httptest.NewRequest("POST", "/api/files/upload?path="+path, body)
	req.Header.Set("Content-Type", ct)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
	req.Header.Set("X-Strata", "1")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

// The final path of an upload is re-authorized: a file name cannot push it
// into a nested read-only share, another user's recycle bin, or an E2E
// folder; ".." stays confined to the share by os.Root.
func TestUploadFinalPathReauthorized(t *testing.T) {
	root := "/srv/strata"
	doc := filepath.Join(root, "Documents")
	for _, d := range []string{doc, filepath.Join(doc, "RO"), filepath.Join(doc, ".recycle", "bob"), filepath.Join(doc, "E2E"), filepath.Join(root, "Other")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Skipf("no /srv writable: %v", err)
		}
	}
	// The E2E marker makes Documents/E2E an encrypted folder.
	if err := os.WriteFile(filepath.Join(doc, "E2E", e2eMarker), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t)
	s.fileRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users,
			&store.User{Username: "alice", Role: "user"},
			&store.User{Username: "bob", Role: "user"},
			&store.User{Username: "admin", Role: "admin"})
		st.Shares = append(st.Shares,
			&store.Share{Name: "Documents", Path: doc, Permissions: map[string]string{"alice": "rw", "bob": "rw"}},
			&store.Share{Name: "RO", Path: filepath.Join(doc, "RO"), Permissions: map[string]string{"alice": "ro"}},
			&store.Share{Name: "Other", Path: filepath.Join(root, "Other"), Permissions: map[string]string{"bob": "rw"}})
		return nil
	})
	alice := s.sessions.create("alice", "user", "127.0.0.1", time.Hour)
	up := func(name string) *httptest.ResponseRecorder {
		return uploadReq(t, s, alice, doc, name, "data")
	}
	// Normal upload works.
	if rec := up("ok.txt"); rec.Code != 200 {
		t.Fatalf("normal upload: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(doc, "ok.txt")); err != nil {
		t.Fatal("file not written")
	}
	// Nested read-only share: refused.
	if rec := up("../RO/secret.txt"); rec.Code != http.StatusForbidden {
		t.Fatalf("upload into ro sub-share: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(doc, "RO", "secret.txt")); err == nil {
		t.Fatal("file written into the read-only sub-share")
	}
	// Another user's recycle bin: refused.
	if rec := up(".recycle/bob/x.txt"); rec.Code != http.StatusForbidden {
		t.Fatalf("upload into bob's bin: %d %s", rec.Code, rec.Body.String())
	}
	// E2E folder: refused (ciphertext only).
	if rec := up("E2E/f.txt"); rec.Code != http.StatusForbidden {
		t.Fatalf("upload into E2E: %d %s", rec.Code, rec.Body.String())
	}
	// A share alice has no access to: refused at the base path already.
	if rec := uploadReq(t, s, alice, filepath.Join(root, "Other"), "x.txt", "d"); rec.Code != http.StatusForbidden {
		t.Fatalf("upload into Other as alice: %d", rec.Code)
	}
	// ".." cannot escape the share: the file lands inside it.
	if rec := up("../../escape.txt"); rec.Code != 200 {
		t.Fatalf("dotdot upload: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(doc, "escape.txt")); err != nil {
		t.Fatal("dotdot upload did not land inside the share")
	}
	if _, err := os.Stat("/srv/escape.txt"); err == nil {
		t.Fatal("file escaped the share!")
	}
}

// The keep=1 variant (automatic photo uploads) goes through the same check.
func TestUploadKeepFinalPathChecked(t *testing.T) {
	root := "/srv/strata"
	doc := filepath.Join(root, "Photos")
	if err := os.MkdirAll(filepath.Join(doc, "RO"), 0o755); err != nil {
		t.Skipf("no /srv writable: %v", err)
	}
	s := newTestServer(t)
	s.fileRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		st.Shares = append(st.Shares,
			&store.Share{Name: "Photos", Path: doc, Permissions: map[string]string{"alice": "rw"}},
			&store.Share{Name: "RO", Path: filepath.Join(doc, "RO"), Permissions: map[string]string{"alice": "ro"}})
		return nil
	})
	alice := s.sessions.create("alice", "user", "127.0.0.1", time.Hour)
	ct, body := multipartUpload(t, "../RO/p.jpg", "img")
	req := httptest.NewRequest("POST", "/api/files/upload?path="+doc+"&keep=1", body)
	req.Header.Set("Content-Type", ct)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: alice})
	req.Header.Set("X-Strata", "1")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("keep upload into ro sub-share: %d %s", rec.Code, rec.Body.String())
	}
}
