package api

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"strataos/internal/ftsearch"
	"strataos/internal/shares"
	"strataos/internal/spotlight"
	"strataos/internal/store"
)

func TestSpotlightPortMatchesSmbConf(t *testing.T) {
	if !strings.HasSuffix(spotlight.Addr, ":"+strconv.Itoa(shares.SpotlightPort)) {
		t.Fatalf("%s vs %d", spotlight.Addr, shares.SpotlightPort)
	}
}

func TestSpotlightSearch(t *testing.T) {
	ftsearch.Dir = t.TempDir()
	root := t.TempDir()
	share := filepath.Join(root, "docs")
	other := filepath.Join(root, "private")
	for p, text := range map[string]string{
		"docs/Invoice EDF.txt":         "electricity bill of march",
		"docs/sub/holiday plan.md":     "beach and sun",
		"docs/photo.jpg":               "",
		"docs/.hidden/secret.txt":      "electricity",
		"private/electricity bill.txt": "electricity",
	} {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text+" "), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(other, filepath.Join(share, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := ftsearch.Default.Scan(t.Context(), []string{share, other}, nil); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = []*store.Share{{Name: "docs", Path: share, SMB: true}, {Name: "private", Path: other, SMB: false}}
		return nil
	})
	q := func(scope, query string) []string {
		t.Helper()
		n, err := spotlight.Parse(query)
		if err != nil {
			t.Fatal(err)
		}
		clear(spotlightListings.m)
		paths, err := s.spotlightSearch(context.Background(), scope, n, 100)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, p := range paths {
			names = append(names, strings.TrimPrefix(p, root+"/"))
		}
		slices.Sort(names)
		return names
	}
	if got := q(share, "electricity"); !slices.Equal(got, []string{"docs/Invoice EDF.txt"}) {
		t.Fatalf("content: %v (hidden folders, symbolic links and other shares stay out)", got)
	}
	if got := q(share, "file.filename:*hol*"); !slices.Equal(got, []string{"docs/sub/holiday plan.md"}) {
		t.Fatalf("name: %v", got)
	}
	if got := q(share, `file.content_type:(image\/*)`); !slices.Equal(got, []string{"docs/photo.jpg"}) {
		t.Fatalf("type: %v", got)
	}
	if got := q(share, "file.filename:sub"); !slices.Equal(got, []string{"docs/sub"}) {
		t.Fatalf("folder: %v", got)
	}
	if got := q(filepath.Join(share, "sub"), "beach"); !slices.Equal(got, []string{"docs/sub/holiday plan.md"}) {
		t.Fatalf("subfolder scope: %v", got)
	}
	// Not an SMB share, a symbolic link, outside any share: nothing.
	for _, scope := range []string{other, filepath.Join(share, "link"), root, share + "/../private"} {
		if got := q(scope, "electricity"); len(got) != 0 {
			t.Fatalf("%s: %v", scope, got)
		}
	}
}
