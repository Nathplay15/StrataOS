package cloudsync

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"strataos/internal/store"
	"strataos/internal/tlstrust"
)

func TestValidate(t *testing.T) {
	ok := store.CloudSync{Name: "x", Provider: "s3", Params: map[string]string{"provider": "AWS", "access_key_id": "AK", "junk": "1"}, Secrets: map[string]string{"secret_access_key": "S"}, LocalPath: "/srv/strata/main/Photos/", RemotePath: "/bucket/photos/", Direction: "upload"}
	if err := Validate(&ok); err != nil {
		t.Fatal(err)
	}
	if ok.LocalPath != "/srv/strata/main/Photos" || ok.RemotePath != "bucket/photos" || ok.Params["junk"] != "" {
		t.Errorf("not normalised: %+v", ok)
	}
	bad := []func(c *store.CloudSync){
		func(c *store.CloudSync) { c.LocalPath = "/etc" },
		func(c *store.CloudSync) { c.LocalPath = "/srv/strata/../etc" },
		func(c *store.CloudSync) { c.RemotePath = "bucket/../../x" },
		func(c *store.CloudSync) { c.RemotePath = "" },
		func(c *store.CloudSync) { c.Direction = "both" },
		func(c *store.CloudSync) { c.Provider = "ftp" },
		func(c *store.CloudSync) { c.Secrets = map[string]string{} },
		func(c *store.CloudSync) { c.Params["access_key_id"] = "a\nb" },
		func(c *store.CloudSync) { c.Params["provider"] = "Evil" },
		func(c *store.CloudSync) { c.Excludes = []string{"--delete"} },
		func(c *store.CloudSync) { c.BWLimit = "1; rm" },
	}
	for i, f := range bad {
		c := ok
		c.Params = map[string]string{"provider": "AWS", "access_key_id": "AK"}
		c.Secrets = map[string]string{"secret_access_key": "S"}
		f(&c)
		if err := Validate(&c); err == nil {
			t.Errorf("case %d accepted: %+v", i, c)
		}
	}
	drive := store.CloudSync{Name: "d", Provider: "drive", Secrets: map[string]string{"token": "abc"}, LocalPath: "/srv/strata/a", Direction: "bisync"}
	if err := Validate(&drive); err == nil || !strings.Contains(err.Error(), "rclone authorize") {
		t.Errorf("bad token accepted: %v", err)
	}
	drive.Secrets["token"] = `{"access_token":"x","refresh_token":"y"}`
	if err := Validate(&drive); err != nil {
		t.Error(err)
	}
	sftp := store.CloudSync{Name: "s", Provider: "sftp", Params: map[string]string{"host": "-oProxyCommand=x", "user": "u"}, LocalPath: "/srv/strata/a", Direction: "upload"}
	if err := Validate(&sftp); err == nil {
		t.Error("option injection in host accepted")
	}
}

func TestRcloneTLSArgs(t *testing.T) {
	tlstrust.Dir = t.TempDir()
	dav := store.CloudSync{Name: "x", Provider: "webdav", Params: map[string]string{"url": "https://nas2.lan/dav", "vendor": "other"}, LocalPath: "/srv/strata/main/a", Direction: "upload",
		TLSTrust: store.TLSTrust{TLSInsecure: true}}
	if err := Validate(&dav); err != nil {
		t.Fatal(err)
	}
	if got := rcArgs(&dav, "/c.conf", "lsf", "strata:"); !slices.Equal(got, []string{"--config", "/c.conf", "--no-check-certificate", "lsf", "strata:"}) {
		t.Fatalf("insecure: %v", got)
	}
	if got := commonArgs("/c.conf", &dav); got[2] != "--no-check-certificate" {
		t.Fatalf("sync args: %v", got)
	}
	dav.TLSTrust = store.TLSTrust{TLSCert: "not a certificate"}
	if err := Validate(&dav); err == nil {
		t.Fatal("invalid certificate accepted")
	}
	// Public clouds never get certificate options, whatever the browser sends.
	drive := store.CloudSync{Name: "x", Provider: "s3", Params: map[string]string{"provider": "AWS", "access_key_id": "AK"}, Secrets: map[string]string{"secret_access_key": "S"}, LocalPath: "/srv/strata/main/a", RemotePath: "b", Direction: "upload",
		TLSTrust: store.TLSTrust{TLSInsecure: true}}
	if err := Validate(&drive); err != nil || drive.TLSTrust.Set() {
		t.Fatalf("public S3: %v %+v", err, drive.TLSTrust)
	}
	if got := rcArgs(&drive, "/c.conf", "lsf"); len(got) != 3 {
		t.Fatalf("public S3 args: %v", got)
	}
	// A plain HTTP endpoint has no certificate.
	drive.Params["endpoint"] = "http://minio.lan:9000"
	drive.TLSInsecure = true
	if err := Validate(&drive); err != nil || drive.TLSTrust.Set() {
		t.Fatalf("http endpoint: %v", err)
	}
}

func TestEncrypted(t *testing.T) {
	fakeRclone(t)
	Dir = t.TempDir()
	ctx := context.Background()
	c := store.CloudSync{Name: "x", Provider: "b2", Params: map[string]string{"account": "KEY"}, Secrets: map[string]string{"key": "APPKEY"}, LocalPath: "/srv/strata/main/Photos", RemotePath: "bucket/photos", Direction: "upload"}
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
	if c.Secrets["crypt_pass"] != "" || c.Secrets["crypt_salt"] != "" {
		t.Error("encryption keys set without encryption")
	}
	// Too short or missing passphrase refused.
	bad := c
	bad.Encrypted = true
	if err := Validate(&bad); err == nil || !strings.Contains(err.Error(), "at least 8") {
		t.Errorf("missing passphrase accepted: %v", err)
	}
	bad.Secrets["crypt_pass"] = "short"
	if err := Validate(&bad); err == nil {
		t.Error("short passphrase accepted")
	}
	// A real passphrase generates a salt and a config with the crypt view on top.
	c.Encrypted = true
	c.Secrets["crypt_pass"] = "correct horse battery"
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
	if c.Secrets["crypt_salt"] == "" {
		t.Error("salt not generated")
	}
	salt := c.Secrets["crypt_salt"]
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
	if c.Secrets["crypt_salt"] != salt {
		t.Error("salt regenerated on every validate")
	}
	conf, err := writeConfig(ctx, &c)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	txt := string(raw)
	if !strings.Contains(txt, "[strata-cloud]\ntype = b2\n") || !strings.Contains(txt, "type = crypt") {
		t.Errorf("wrong sections:\n%s", txt)
	}
	if !strings.Contains(txt, "remote = strata-cloud:bucket/photos") {
		t.Errorf("crypt remote wrong:\n%s", txt)
	}
	if strings.Contains(txt, "correct horse battery") || strings.Contains(txt, salt) {
		t.Error("plaintext secret in the config file")
	}
	if strings.Contains(txt, "[strata]\n") == false || strings.Count(txt, "type = ") != 2 {
		t.Errorf("expected exactly two remotes:\n%s", txt)
	}
	// Turning encryption off forgets the keys.
	c.Encrypted = false
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
	if c.Secrets["crypt_pass"] != "" || c.Secrets["crypt_salt"] != "" {
		t.Error("keys kept after turning encryption off")
	}
	conf, err = writeConfig(ctx, &c)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(conf)
	if strings.Contains(string(raw), "crypt") {
		t.Errorf("crypt section kept:\n%s", raw)
	}
}

// fakeRcloneArgs puts an rclone in PATH that records its arguments in
// $RCLOG and answers obscure/lsf minimally.
func fakeRcloneArgs(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "args.log")
	script := `#!/bin/sh
echo "$@" >> "` + log + `"
case " $@ " in *" obscure "*)
  while IFS= read -r line; do printf '%s' "$line" | tr 'a-zA-Z0-9' 'nopqrstuvwxyzabcdefghijklmNOPQRSTUVWXYZABCDEFGHIJKLM5678901234'; echo; done
  exit 0 ;;
esac
case " $@ " in *" lsf "*)
  if [ "$RC_LSF_FAIL" = "1" ]; then echo "listing failed" >&2; exit 1; fi
  if [ "$RC_LSF_EMPTY" = "1" ]; then exit 0; fi
  echo "remote-file.txt"; exit 0 ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "rclone"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

// A mirror (sync) run carries --max-delete and refuses an empty source side
// (unmounted volume) instead of emptying the other side.
func TestMirrorGuards(t *testing.T) {
	log := fakeRcloneArgs(t)
	oldDir := Dir
	Dir = t.TempDir()
	t.Cleanup(func() { Dir = oldDir })

	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := store.CloudSync{ID: "t1", Name: "T", Provider: "s3", LocalPath: local, RemotePath: "bucket/x",
		Direction: "upload", Params: map[string]string{"region": "eu"}, Secrets: map[string]string{"secret_access_key": "SK"}}
	p := Progress{Set: func(float64) {}, Log: func(string, ...any) {}}
	ctx := context.Background()

	// One-way copy: no --max-delete.
	if _, err := Run(ctx, base, p); err != nil {
		t.Fatalf("copy run: %v", err)
	}
	b, _ := os.ReadFile(log)
	if strings.Contains(string(b), "--max-delete") {
		t.Fatalf("copy run carries --max-delete:\n%s", b)
	}
	// Mirror: --max-delete present.
	os.Remove(log)
	m := base
	m.Mirror = true
	if _, err := Run(ctx, m, p); err != nil {
		t.Fatalf("mirror run: %v", err)
	}
	b, _ = os.ReadFile(log)
	if !strings.Contains(string(b), "--max-delete 1000") {
		t.Fatalf("mirror run lacks --max-delete:\n%s", b)
	}
	// Mirror with an empty local folder (unmounted volume): refused before
	// rclone runs.
	os.Remove(log)
	empty := t.TempDir()
	e := base
	e.Mirror = true
	e.LocalPath = empty
	_, err := Run(ctx, e, p)
	if err == nil || !strings.Contains(err.Error(), "refusing to empty") {
		t.Fatalf("empty-source mirror not refused: %v", err)
	}
	if b, _ := os.ReadFile(log); strings.Contains(string(b), "sync ") || strings.Contains(string(b), "bisync") {
		t.Fatalf("sync ran despite the empty source:\n%s", b)
	}
	// listEffectiveEmpty: local side, excludes applied.
	if empty, err := listEffectiveEmpty(ctx, &e, "", e.LocalPath); err != nil || !empty {
		t.Errorf("empty local dir: empty=%v err=%v", empty, err)
	}
	if empty, err := listEffectiveEmpty(ctx, &base, "", base.LocalPath); err != nil || empty {
		t.Errorf("non-empty local dir: empty=%v err=%v", empty, err)
	}
	excl := base
	excl.Mirror = true
	excl.Excludes = []string{"*.txt"}
	if err := mirrorGuard(ctx, &excl, ""); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("fully-excluded source not refused: %v", err)
	}
	// Bisync with an empty cloud side (once initialised) is refused, and a
	// failed remote listing refuses too instead of syncing blind.
	bi := base
	bi.Direction, bi.Synced = "bisync", true
	t.Setenv("RC_LSF_EMPTY", "1")
	if err := mirrorGuard(ctx, &bi, ""); err == nil || !strings.Contains(err.Error(), "cloud side") {
		t.Errorf("empty bisync remote not refused: %v", err)
	}
	t.Setenv("RC_LSF_EMPTY", "")
	t.Setenv("RC_LSF_FAIL", "1")
	dl := base
	dl.Direction, dl.Mirror = "download", true
	if err := mirrorGuard(ctx, &dl, ""); err == nil || !strings.Contains(err.Error(), "cannot list") {
		t.Errorf("failed remote listing not refused: %v", err)
	}
}

// The administrator override raises --max-delete for one run only, within
// bounds; nonsense values are refused before rclone runs.
func TestMaxDeleteOverride(t *testing.T) {
	log := fakeRcloneArgs(t)
	oldDir := Dir
	Dir = t.TempDir()
	t.Cleanup(func() { Dir = oldDir })
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := store.CloudSync{ID: "t2", Name: "T", Provider: "s3", LocalPath: local, RemotePath: "bucket/x",
		Direction: "upload", Mirror: true, Params: map[string]string{"region": "eu"}, Secrets: map[string]string{"secret_access_key": "SK"}}
	p := Progress{Set: func(float64) {}, Log: func(string, ...any) {}}
	ctx := context.Background()
	if _, err := RunWithOptions(ctx, m, p, RunOptions{MaxDelete: 50000}); err != nil {
		t.Fatalf("override run: %v", err)
	}
	b, _ := os.ReadFile(log)
	if !strings.Contains(string(b), "--max-delete 50000") {
		t.Fatalf("override not passed to rclone:\n%s", b)
	}
	for _, bad := range []int{-1, 10, MaxDeleteOverrideCap + 1} {
		if _, err := RunWithOptions(ctx, m, p, RunOptions{MaxDelete: bad}); err == nil {
			t.Errorf("MaxDelete %d accepted", bad)
		}
	}
}

// Bisync --max-delete is a percentage, not the mirror file count:
// passing 1000 was no cap at all (and recent rclone refuses it). The
// administrator override raises the percentage to 100 for one run. A
// local volume that is not mounted refuses the run outright.
func TestBisyncMaxDeletePercent(t *testing.T) {
	log := fakeRcloneArgs(t)
	oldDir, oldMount := Dir, isMountpoint
	Dir = t.TempDir()
	t.Cleanup(func() { Dir, isMountpoint = oldDir, oldMount })
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	bi := store.CloudSync{ID: "b1", Name: "B", Provider: "s3", LocalPath: local, RemotePath: "bucket/x",
		Direction: "bisync", Synced: true, Params: map[string]string{"region": "eu"}, Secrets: map[string]string{"secret_access_key": "SK"}}
	p := Progress{Set: func(float64) {}, Log: func(string, ...any) {}}
	ctx := context.Background()
	if _, err := Run(ctx, bi, p); err != nil {
		t.Fatalf("bisync run: %v", err)
	}
	b, _ := os.ReadFile(log)
	if !strings.Contains(string(b), "--max-delete 25") || strings.Contains(string(b), "--max-delete 1000") {
		t.Fatalf("bisync run lacks the percentage deletion bound:\n%s", b)
	}
	os.Remove(log)
	if _, err := RunWithOptions(ctx, bi, p, RunOptions{MaxDelete: 100000}); err != nil {
		t.Fatalf("bisync override run: %v", err)
	}
	b, _ = os.ReadFile(log)
	if !strings.Contains(string(b), "--max-delete 100") {
		t.Fatalf("bisync override not a percentage:\n%s", b)
	}
	// Unmounted local volume: refused before rclone runs.
	isMountpoint = func(string) bool { return false }
	unmounted := bi
	unmounted.LocalPath = "/srv/strata/main/Shared"
	os.Remove(log)
	if _, err := Run(ctx, unmounted, p); err == nil || !strings.Contains(err.Error(), "not mounted") {
		t.Fatalf("unmounted local volume accepted: %v", err)
	}
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Fatalf("rclone ran despite the unmounted volume:\n%s", b)
	}
}

// Exclude patterns must match at the depths rclone excludes: a nested
// @eaDir (**/@eaDir/**) and **/*.tmp at the top and deep. Under-matching
// read a fully excluded source as non-empty.
func TestMatchExcludeDepths(t *testing.T) {
	for _, tc := range []struct {
		pat, rel string
		want     bool
	}{
		{"**/@eaDir/**", "photos/@eaDir/thumb.jpg", true},
		{"**/@eaDir/**", "@eaDir/thumb.jpg", true},
		{"**/*.tmp", "scratch.tmp", true},
		{"**/*.tmp", "a/b/c/scratch.tmp", true},
		{"**/*.tmp", "a/b/keep.txt", false},
		{".recycle/**", ".recycle/old.jpg", true},
		{".recycle/**", "photos/.recycle/old.jpg", false},
		{"*.tmp", "a/b/scratch.tmp", true},
	} {
		if got := matchExclude(tc.pat, tc.rel); got != tc.want {
			t.Errorf("matchExclude(%q, %q) = %v, want %v", tc.pat, tc.rel, got, tc.want)
		}
	}
	local := t.TempDir()
	if err := os.MkdirAll(filepath.Join(local, "photos", "@eaDir"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(local, "photos", "@eaDir", "thumb.jpg"), []byte("x"), 0o644)
	task := &store.CloudSync{LocalPath: local}
	if empty, err := localEffectiveEmpty(task); err != nil || !empty {
		t.Fatalf("nested @eaDir only: empty=%v err=%v", empty, err)
	}
	task.Excludes = []string{"**/*.tmp"}
	_ = os.MkdirAll(filepath.Join(local, "a", "b"), 0o755)
	_ = os.WriteFile(filepath.Join(local, "a", "b", "scratch.tmp"), []byte("x"), 0o644)
	if empty, err := localEffectiveEmpty(task); err != nil || !empty {
		t.Fatalf("deep **/*.tmp only: empty=%v err=%v", empty, err)
	}
	// The rclone line itself excludes @eaDir at any depth.
	args := commonArgs("/tmp/c.conf", task)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "**/@eaDir/**") {
		t.Fatalf("rclone args lack the nested @eaDir exclude: %s", joined)
	}
}
