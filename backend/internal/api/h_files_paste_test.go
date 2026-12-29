package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"strataos/internal/store"
)

// pastePlan: a free name is kept; a taken name gets " (2)" (keep both),
// is skipped, or is written under a free name to replace the old one after.
func TestPastePlan(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	rt, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	cases := []struct {
		name, mode, to string
		skip, replace  bool
	}{
		{"b.txt", "", "b.txt", false, false},
		{"b.txt", pasteSkip, "b.txt", false, false},
		{"b.txt", pasteReplace, "b.txt", false, false},
		{"a.txt", "", "a (2).txt", false, false},
		{"a.txt", pasteRename, "a (2).txt", false, false},
		{"a.txt", pasteSkip, "", true, false},
		{"a.txt", pasteReplace, "a (2).txt", false, true},
	}
	for _, c := range cases {
		to, skip, replace, err := pastePlan(rt, ".", c.name, c.mode)
		if err != nil || to != c.to || skip != c.skip || replace != c.replace {
			t.Errorf("pastePlan(%q, %q) = %q %v %v %v, want %q %v %v", c.name, c.mode, to, skip, replace, err, c.to, c.skip, c.replace)
		}
	}
	for _, m := range []string{"", pasteRename, pasteSkip, pasteReplace} {
		if !validPasteMode(m) {
			t.Errorf("mode %q refused", m)
		}
	}
	if validPasteMode("overwrite") {
		t.Error("unknown mode accepted")
	}
}

// A folder of 5,000 entries is listed (read, sorted) well within a second,
// folders first and by name without case.
func TestReadListingLargeFolder(t *testing.T) {
	dir := t.TempDir()
	const n = 5000
	for i := 0; i < n; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("File-%05d.txt", n-i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"zeta", "Alpha"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	rt, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	start := time.Now()
	out, err := readListing(rt, ".", dir, listOpts{markE2E: true})
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != n+2 {
		t.Fatalf("%d entries, want %d (hidden left out)", len(out), n+2)
	}
	if out[0].Name != "Alpha" || out[1].Name != "zeta" || out[2].Name != "File-00001.txt" || out[len(out)-1].Name != "File-05000.txt" {
		t.Errorf("order: %s %s %s … %s", out[0].Name, out[1].Name, out[2].Name, out[len(out)-1].Name)
	}
	if !sort.SliceIsSorted(out[2:], func(i, j int) bool { return out[2+i].Name < out[2+j].Name }) {
		t.Error("files not sorted")
	}
	// Generous bound (slow CI disks); measured around 10-20 ms on a laptop.
	if took > 3*time.Second {
		t.Errorf("listing 5,000 entries took %v", took)
	}
	t.Logf("5,000 entries listed in %v", took)
	all, _ := readListing(rt, ".", dir, listOpts{hidden: true, keep: func(name string) bool { return name != "zeta" }})
	if len(all) != n+2 {
		t.Errorf("hidden + keep: %d entries, want %d", len(all), n+2)
	}
}

func BenchmarkReadListing5000(b *testing.B) {
	dir := b.TempDir()
	for i := 0; i < 5000; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%05d", i)), nil, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	rt, err := os.OpenRoot(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer rt.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := readListing(rt, ".", dir, listOpts{}); err != nil {
			b.Fatal(err)
		}
	}
}

// POST /api/files/copy with conflict: skip leaves the existing file,
// replace puts the pasted one in its place (the old one in the recycle
// bin), an unknown choice is refused. Needs a writable /srv/strata.
func TestPasteConflict(t *testing.T) {
	base, err := os.MkdirTemp("/srv/strata", "paste-test-*")
	if err != nil {
		t.Skip("cannot create a volume folder in the test environment")
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	src, dst := filepath.Join(base, "src"), filepath.Join(base, "dst")
	for _, d := range []string{src, dst} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, v string) {
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	write(filepath.Join(src, "n.txt"), "new")
	write(filepath.Join(dst, "n.txt"), "old")
	s := newTestServer(t)
	s.fileMoreRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		st.Shares = append(st.Shares, &store.Share{Name: "PasteT", Path: base, RecycleBin: true, Permissions: map[string]string{"alice": "rw"}})
		return nil
	})
	alice := s.sessions.create("alice", "user", "127.0.0.1", time.Hour)
	paste := func(conflict string) (int, map[string]any) {
		body, _ := json.Marshal(map[string]any{"paths": []string{filepath.Join(src, "n.txt")}, "to": dst, "conflict": conflict})
		req := httptest.NewRequest("POST", "/api/files/copy", bytes.NewReader(body))
		req.AddCookie(&http.Cookie{Name: cookieName, Value: alice})
		req.Header.Set("X-Strata", "1")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	if code, _ := paste("overwrite"); code != http.StatusBadRequest {
		t.Errorf("unknown conflict: %d, want 400", code)
	}
	code, out := paste(pasteSkip)
	if code != 200 {
		t.Fatalf("skip: %d %v", code, out)
	}
	waitJobDone(t, s, out)
	if got := read(filepath.Join(dst, "n.txt")); got != "old" {
		t.Errorf("skip changed the file: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dst, "n (2).txt")); err == nil {
		t.Error("skip made a copy")
	}
	code, out = paste(pasteReplace)
	if code != 200 {
		t.Fatalf("replace: %d %v", code, out)
	}
	if j := waitJobDone(t, s, out); j.Error != "" {
		t.Fatalf("replace job: %s", j.Error)
	}
	if got := read(filepath.Join(dst, "n.txt")); got != "new" {
		t.Errorf("replace: %q, want new", got)
	}
	if got := read(filepath.Join(base, ".recycle", "alice", "dst", "n.txt")); got != "old" {
		t.Errorf("replaced file not in the recycle bin: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dst, "n (2).txt")); err == nil {
		t.Error("replace left the temporary name")
	}
	code, out = paste("")
	if code != 200 {
		t.Fatalf("default: %d %v", code, out)
	}
	waitJobDone(t, s, out)
	if _, err := os.Stat(filepath.Join(dst, "n (2).txt")); err != nil {
		t.Error("default no longer keeps both")
	}
}
