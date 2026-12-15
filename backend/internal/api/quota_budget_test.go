package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

// quotaServer is a server with one blocking share quota of 10 bytes, 4 used,
// at /srv/strata/main/Docs (the path only has to look like a share's).
func quotaServer(t *testing.T) *Server {
	t.Helper()
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{
			Name: "Docs", Path: "/srv/strata/main/Docs",
			QuotaGB: 1e-8, QuotaBlock: true, Used: 4, // 10 bytes, 4 used
			Permissions: map[string]string{"alice": "rw"},
		})
		return nil
	})
	return s
}

func shareUsed(t *testing.T, s *Server, name string) int64 {
	t.Helper()
	var used int64
	s.store.Read(func(st *store.State) {
		if sh := st.Share(name); sh != nil {
			used = sh.Used
		}
	})
	return used
}

// The budget stops the flow at the room left, concurrent budgets share it,
// and finishing folds the kept bytes into the measured usage so the next
// operation does not start again from the last scan.
func TestQuotaBudgetCountsWhileFlowing(t *testing.T) {
	s := quotaServer(t)
	a := s.newQuotaBudget("alice", false, "/srv/strata/main/Docs/a.bin", 0)
	b := s.newQuotaBudget("alice", false, "/srv/strata/main/Docs/b.bin", 0)
	if a.remaining() != 6 {
		t.Fatalf("room = %d, want 6", a.remaining())
	}
	var sink bytes.Buffer
	if _, err := io.Copy(a.writer(&sink), strings.NewReader("1234")); err != nil {
		t.Fatal(err)
	}
	// b sees what a already wrote, before either finished.
	if b.remaining() != 2 {
		t.Fatalf("room during a = %d, want 2", b.remaining())
	}
	if _, err := io.Copy(b.writer(&sink), strings.NewReader("12345")); !errors.Is(err, errQuotaExceeded) {
		t.Fatalf("over quota: %v", err)
	}
	if b.written != 2 || sink.Len() != 6 {
		t.Fatalf("written a+b = %d, sink %d, want 6 kept of the flow", b.written, sink.Len())
	}
	a.finish(a.written)
	b.finish(0) // its partial file was removed by the caller
	if got := shareUsed(t, s, "Docs"); got != 8 {
		t.Fatalf("used after finish = %d, want 8 (4 measured + 4 kept)", got)
	}
	// Sequential: the next budget starts from the folded usage.
	c := s.newQuotaBudget("alice", false, "/srv/strata/main/Docs/c.bin", 0)
	if c.remaining() != 2 {
		t.Fatalf("room after finish = %d, want 2", c.remaining())
	}
	c.finish(0)
	// Administrators stay exempt, like quotaRoom.
	adm := s.newQuotaBudget("admin", true, "/srv/strata/main/Docs/d.bin", 0)
	if adm.remaining() != -1 {
		t.Fatalf("admin room = %d, want -1", adm.remaining())
	}
	adm.finish(0)
}

// Replacing a file only needs its growth to fit (credit), and a nested
// share still counts against the quota of the share holding it.
func TestQuotaBudgetCreditAndAncestor(t *testing.T) {
	s := quotaServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{
			Name: "Sub", Path: "/srv/strata/main/Docs/Sub",
			Permissions: map[string]string{"alice": "rw"},
		})
		return nil
	})
	b := s.newQuotaBudget("alice", false, "/srv/strata/main/Docs/Sub/a.bin", 10)
	if len(b.cons) != 1 || b.cons[0].share != "Docs" {
		t.Fatalf("constraints = %+v, want the parent share quota", b.cons)
	}
	var sink bytes.Buffer
	if _, err := io.Copy(b.writer(&sink), strings.NewReader(strings.Repeat("x", 15))); err != nil {
		t.Fatalf("15 bytes replacing 10, room 6: %v", err)
	}
	b.finish(b.written - 10)
	if got := shareUsed(t, s, "Docs"); got != 9 {
		t.Fatalf("used = %d, want 9", got)
	}
}

// A rename into the quota share must fit; inside it, it always may.
func TestRenameQuota(t *testing.T) {
	s := quotaServer(t)
	if _, _, err := s.renameQuota("alice", false, "/srv/strata/main/Other/big.bin", "/srv/strata/main/Docs/big.bin", 7); !errors.Is(err, errQuotaExceeded) {
		t.Fatalf("7 bytes into a room of 6: %v", err)
	}
	dst, src, err := s.renameQuota("alice", false, "/srv/strata/main/Other/ok.bin", "/srv/strata/main/Docs/ok.bin", 6)
	if err != nil || len(dst) != 1 || len(src) != 0 {
		t.Fatalf("6 bytes in: dst %v src %v err %v", dst, src, err)
	}
	dst, src, err = s.renameQuota("alice", false, "/srv/strata/main/Docs/a.bin", "/srv/strata/main/Docs/b.bin", 1<<30)
	if err != nil || len(dst) != 0 || len(src) != 0 {
		t.Fatalf("inside the share: dst %v src %v err %v", dst, src, err)
	}
}

// Web upload: over the quota the file is refused whole (507) and not kept;
// within it, the measured usage moves at once, so the next upload sees the
// room really left. Replacing a file only needs its growth.
func TestUploadQuota(t *testing.T) {
	dir := filepath.Join("/srv/strata", "quota-upload-test")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Skipf("no /srv writable: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s := newTestServer(t)
	s.fileRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		st.Shares = append(st.Shares, &store.Share{
			Name: "QuotaUp", Path: dir, QuotaGB: 1.1e-8, QuotaBlock: true, Used: 4, // 11 bytes
			Permissions: map[string]string{"alice": "rw"},
		})
		return nil
	})
	alice := s.sessions.create("alice", "user", "127.0.0.1", time.Hour)
	if rec := uploadReq(t, s, alice, dir, "big.bin", "12345678"); rec.Code != http.StatusInsufficientStorage {
		t.Fatalf("8 bytes into a room of 7: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "big.bin")); err == nil {
		t.Fatal("file kept over quota")
	}
	if got := shareUsed(t, s, "QuotaUp"); got != 4 {
		t.Fatalf("used after refusal = %d, want 4", got)
	}
	if rec := uploadReq(t, s, alice, dir, "a.bin", "123456"); rec.Code != 200 {
		t.Fatalf("6 bytes in: %d %s", rec.Code, rec.Body.String())
	}
	if got := shareUsed(t, s, "QuotaUp"); got != 10 {
		t.Fatalf("used after upload = %d, want 10", got)
	}
	if rec := uploadReq(t, s, alice, dir, "b.bin", "xy"); rec.Code != http.StatusInsufficientStorage {
		t.Fatalf("2 bytes into a room of 1: %d %s", rec.Code, rec.Body.String())
	}
	// Replacing a.bin (6 bytes) with 6 others fits; 8 do not (net +2 > room 1),
	// and the failed replacement removes the file (the old behaviour), which
	// frees its 6 bytes in the measured usage too.
	if rec := uploadReq(t, s, alice, dir, "a.bin", "abcdef"); rec.Code != 200 {
		t.Fatalf("same-size replacement: %d %s", rec.Code, rec.Body.String())
	}
	if rec := uploadReq(t, s, alice, dir, "a.bin", "abcdefgh"); rec.Code != http.StatusInsufficientStorage {
		t.Fatalf("growing replacement: %d %s", rec.Code, rec.Body.String())
	}
	if got := shareUsed(t, s, "QuotaUp"); got != 4 {
		t.Fatalf("used after failed replacement = %d, want 4", got)
	}
}

// Copy job: the destination quota stops the copy and the partial tree is
// removed; a copy that fits folds into the measured usage.
func TestCopyQuota(t *testing.T) {
	base := filepath.Join("/srv/strata", "quota-copy-test")
	src, dst := filepath.Join(base, "src"), filepath.Join(base, "dst")
	for _, d := range []string{src, dst} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Skipf("no /srv writable: %v", err)
		}
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	if err := os.WriteFile(filepath.Join(src, "big.bin"), []byte("12345678"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "ok.bin"), []byte("123456"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t)
	s.fileMoreRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		st.Shares = append(st.Shares,
			&store.Share{Name: "QuotaSrc", Path: src, Permissions: map[string]string{"alice": "rw"}},
			&store.Share{Name: "QuotaDst", Path: dst, QuotaGB: 1.1e-8, QuotaBlock: true, Used: 4, // 11 bytes
				Permissions: map[string]string{"alice": "rw"}})
		return nil
	})
	alice := s.sessions.create("alice", "user", "127.0.0.1", time.Hour)
	copyReq := func(name string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"paths": []string{filepath.Join(src, name)}, "to": dst})
		req := httptest.NewRequest("POST", "/api/files/copy", bytes.NewReader(body))
		req.AddCookie(&http.Cookie{Name: cookieName, Value: alice})
		req.Header.Set("X-Strata", "1")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("copy start: %d %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		waitJobDone(t, s, out)
	}
	copyReq("big.bin")
	if _, err := os.Stat(filepath.Join(dst, "big.bin")); err == nil {
		t.Fatal("copy kept over quota")
	}
	if got := shareUsed(t, s, "QuotaDst"); got != 4 {
		t.Fatalf("used after refused copy = %d, want 4", got)
	}
	copyReq("ok.bin")
	if _, err := os.Stat(filepath.Join(dst, "ok.bin")); err != nil {
		t.Fatal("copy within quota not written")
	}
	if got := shareUsed(t, s, "QuotaDst"); got != 10 {
		t.Fatalf("used after copy = %d, want 10", got)
	}
}
