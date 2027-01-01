package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// A link reaches what is under its own folder and nothing else, whatever
// the rights of its owner: a relative symlink planted inside a shared folder
// (over SFTP, by sync) must not lead a visitor to the rest of the storage,
// as it would when the target is rooted at the whole storage (an
// administrator's target).
func TestConfineTargetToLink(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(tmp, "shared")
	private := filepath.Join(tmp, "private")
	for _, d := range []string{shared, private} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(shared, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(private, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../private", filepath.Join(shared, "esc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../private/secret.txt", filepath.Join(shared, "esc.txt")); err != nil {
		t.Fatal(err)
	}
	wide := func(p string) target {
		return target{root: tmp, rel: relTo(tmp, p), abs: p, acc: access{read: true, write: true}}
	}
	get := func(tg target) int {
		w := httptest.NewRecorder()
		(&Server{}).serveTarget(w, httptest.NewRequest(http.MethodGet, "/x", nil), tg, nil, nil)
		return w.Code
	}
	for _, p := range []string{filepath.Join(shared, "esc", "secret.txt"), filepath.Join(shared, "esc.txt")} {
		tg, err := confineTarget(wide(p), shared)
		if err != nil {
			t.Fatal(err)
		}
		if code := get(tg); code == http.StatusOK {
			t.Errorf("%s: a symlink led out of the link's folder", p)
		}
	}
	tg, err := confineTarget(wide(filepath.Join(shared, "ok.txt")), shared)
	if err != nil || get(tg) != http.StatusOK {
		t.Errorf("file of the link refused: %v", err)
	}
	// Outside the link's folder, or a link folder replaced by a symlink.
	if _, err := confineTarget(wide(filepath.Join(private, "secret.txt")), shared); err == nil {
		t.Error("target outside the link's folder accepted")
	}
	if err := os.Symlink(private, filepath.Join(tmp, "moved")); err != nil {
		t.Fatal(err)
	}
	if _, err := confineTarget(wide(filepath.Join(tmp, "moved", "secret.txt")), filepath.Join(tmp, "moved")); err == nil {
		t.Error("link folder replaced by a symlink accepted")
	}
}
