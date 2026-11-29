package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func FuzzSafeName(f *testing.F) {
	for _, s := range []string{"a.txt", "dir/b.txt", "./c", "win\\f.txt", "../evil", "a/../../evil", "/etc/passwd",
		"..\\evil", "C:\\x", "a/..", "a/b/../c", "nul\x00", "....//x", "a//b", "./../x", "x/./.././y"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		c, ok := SafeName(name)
		if !ok {
			if c != "" {
				t.Fatalf("refused %q but returned %q", name, c)
			}
			return
		}
		if c == "" || c == "." || strings.HasPrefix(c, "/") || strings.ContainsRune(c, 0) || strings.Contains(c, "\\") {
			t.Fatalf("SafeName(%q) = %q", name, c)
		}
		if len(c) >= 2 && c[1] == ':' {
			t.Fatalf("SafeName(%q) = %q keeps a drive letter", name, c)
		}
		for _, p := range strings.Split(c, "/") {
			if p == ".." || p == "." || p == "" {
				t.Fatalf("SafeName(%q) = %q has a %q component", name, c, p)
			}
		}
		if !filepath.IsLocal(c) {
			t.Fatalf("SafeName(%q) = %q is not local", name, c)
		}
		if c2, ok2 := SafeName(c); !ok2 || c2 != c {
			t.Fatalf("SafeName not idempotent: %q -> %q -> %q %v", name, c, c2, ok2)
		}
	})
}

func fuzzZip(files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, b := range files {
		w, _ := zw.Create(n)
		w.Write([]byte(b))
	}
	zw.Close()
	return buf.Bytes()
}

func fuzzTarGz(files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for n, b := range files {
		tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg})
		tw.Write([]byte(b))
	}
	tw.WriteHeader(&tar.Header{Name: "link", Linkname: "../../etc", Typeflag: tar.TypeSymlink})
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// FuzzExtract feeds arbitrary zip, tar and tar.gz bytes to List and Extract:
// neither may panic, and nothing may be written outside the base folder.
func FuzzExtract(f *testing.F) {
	evil := map[string]string{"ok.txt": "hello", "../evil": "x", "a/../../evil2": "y", "/abs": "z", "d\\..\\..\\w": "w", "dir/f": "f"}
	f.Add(uint8(0), fuzzZip(evil), false)
	f.Add(uint8(1), fuzzTarGz(evil), true)
	f.Add(uint8(2), []byte("not an archive"), false)
	f.Fuzz(func(t *testing.T, kind uint8, data []byte, pick bool) {
		name := []string{"in.zip", "in.tar.gz", "in.tar", "in.txt.gz"}[int(kind)%4]
		dir := t.TempDir()
		src := filepath.Join(dir, name)
		if err := os.WriteFile(src, data, 0o644); err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(dir, "dst")
		os.MkdirAll(filepath.Join(dst, "out"), 0o755)
		fh, err := os.Open(src)
		if err != nil {
			t.Fatal(err)
		}
		defer fh.Close()
		ctx := context.Background()
		l, err := List(ctx, fh, name)
		var only map[string]bool
		if err == nil && pick && len(l.Entries) > 0 {
			only = map[string]bool{l.Entries[0].Name: true}
		}
		root, err := os.OpenRoot(dst)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		created := func(rel string, _ bool) {
			if c, ok := SafeName(rel); !ok || c != rel || !strings.HasPrefix(rel, "out/") {
				t.Errorf("created %q outside the base folder", rel)
			}
		}
		Extract(ctx, fh, name, root, "out", only, Limits{MaxFiles: 50, MaxBytes: 1 << 20}, created)
		filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
			if err != nil || p == dst {
				return nil
			}
			rel, _ := filepath.Rel(dst, p)
			if rel != "out" && !strings.HasPrefix(rel, "out"+string(filepath.Separator)) {
				t.Errorf("%q written outside the base folder", rel)
			}
			if d.Type()&fs.ModeSymlink != 0 {
				t.Errorf("symlink %q created", rel)
			}
			return nil
		})
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Name() != name && e.Name() != "dst" {
				t.Errorf("%q written next to the destination", path.Join(dir, e.Name()))
			}
		}
	})
}
