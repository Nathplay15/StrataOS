package docker

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDataRootOf(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", DefaultDataRoot},
		{"not json", DefaultDataRoot},
		{`{"log-driver":"json-file"}`, DefaultDataRoot},
		{`{"data-root":"/srv/strata/ssd/.strata-docker/"}`, "/srv/strata/ssd/.strata-docker"},
		{`{"graph":"/mnt/docker"}`, "/mnt/docker"},
		{`{"data-root":"relative"}`, DefaultDataRoot},
	} {
		if got := DataRootOf([]byte(c.in)); got != c.want {
			t.Errorf("DataRootOf(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestWithDataRoot(t *testing.T) {
	// The other keys are kept; storage-driver is set when missing.
	b, err := WithDataRoot([]byte(`{"log-driver":"local","graph":"/old"}`), "/srv/strata/ssd/.strata-docker", "overlay2")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"log-driver": "local", "data-root": "/srv/strata/ssd/.strata-docker", "storage-driver": "overlay2"}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("got %v, want %v", m, want)
	}
	// A driver set by hand is not changed.
	b, _ = WithDataRoot([]byte(`{"storage-driver":"vfs"}`), "/x", "overlay2")
	if !strings.Contains(string(b), `"vfs"`) {
		t.Errorf("driver changed: %s", b)
	}
	// Back to the default with nothing else: no file.
	b, err = WithDataRoot([]byte(`{"data-root":"/x"}`), DefaultDataRoot, "")
	if err != nil || b != nil {
		t.Errorf("default root: %q %v, want no file", b, err)
	}
	if _, err := WithDataRoot([]byte(`{broken`), "/x", ""); err == nil {
		t.Error("broken daemon.json accepted")
	}
}

func TestContainerdImages(t *testing.T) {
	if !ContainerdImages([]byte(`{"features":{"containerd-snapshotter":true}}`)) {
		t.Error("snapshotter not seen")
	}
	if ContainerdImages([]byte(`{"features":{"containerd-snapshotter":false}}`)) || ContainerdImages(nil) {
		t.Error("snapshotter seen when off")
	}
}

func TestRootDriver(t *testing.T) {
	d := t.TempDir()
	if RootDriver(d) != "" {
		t.Error("empty folder has a driver")
	}
	_ = os.MkdirAll(filepath.Join(d, "image", "overlay2"), 0o700)
	if got := RootDriver(d); got != "overlay2" {
		t.Errorf("driver %q", got)
	}
	for _, c := range []struct {
		d  string
		ok bool
	}{{"", true}, {"overlay2", true}, {"vfs", true}, {"btrfs", false}, {"zfs", false}, {"overlayfs", false}} {
		if MovableDriver(c.d) != c.ok {
			t.Errorf("MovableDriver(%q) != %v", c.d, c.ok)
		}
	}
}

func TestMoveRoom(t *testing.T) {
	if err := MoveRoom(10<<30, 20<<30); err != nil {
		t.Errorf("room refused: %v", err)
	}
	err := MoveRoom(10<<30, 5<<30)
	var re *RoomError
	if !errors.As(err, &re) || re.Need != RoomNeeded(10<<30) || re.Free != 5<<30 {
		t.Fatalf("got %v", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "needs 12.0 GB") || !strings.Contains(msg, "has 5.0 GB free") {
		t.Errorf("message %q", msg)
	}
	if MoveEstimate(0) != 2*time.Minute {
		t.Errorf("estimate of nothing: %v", MoveEstimate(0))
	}
	if MoveEstimate(80<<30) < 15*time.Minute {
		t.Errorf("estimate of 80 GB too short: %v", MoveEstimate(80<<30))
	}
}

func TestAppFolderOf(t *testing.T) {
	vols := map[string]bool{"/srv/strata/data": true, "/srv/strata/ssd": true}
	isVol := func(p string) bool { return vols[p] }
	for _, c := range []struct{ in, want string }{
		{"/srv/strata/data/apps/nextcloud/data", "/srv/strata/data/apps/nextcloud"},
		{"/srv/strata/data/apps/nextcloud", "/srv/strata/data/apps/nextcloud"},
		{"/srv/strata/data/apps", ""},
		{"/srv/strata/data/media/movies", ""},
		{"/srv/strata/data/Photos", ""},
		{"/srv/strata/apps/jellyfin/config", "/srv/strata/apps/jellyfin"},
		{"/srv/strata/other/apps/x", ""}, // not a volume
		{"/srv/strata/data/apps/.hidden", ""},
		{"/srv/strata/data/apps/../../etc", ""},
		{"/etc/apps/x", ""},
	} {
		if got := AppFolderOf(c.in, isVol); got != c.want {
			t.Errorf("AppFolderOf(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestPlanAppFolders(t *testing.T) {
	isVol := func(p string) bool { return p == "/srv/strata/data" || p == "/srv/strata/ssd" }
	envs := map[string]string{
		"nextcloud": "# comment\nDATA=\"/srv/strata/data/apps/nextcloud/data\"\nDB='/srv/strata/data/apps/nextcloud/db'\nMEDIA=\"/srv/strata/data/Photos\"\nPORT=\"8080\"\n",
		"jellyfin":  "CONFIG=/srv/strata/data/apps/jellyfin/config\nMOVIES=\"/srv/strata/data/media/movies\"\n",
		"already":   "DATA=\"/srv/strata/ssd/apps/already\"\n",
		"shared":    "DATA=\"/srv/strata/data/apps/nextcloud/extra\"\n",
	}
	got := PlanAppFolders(envs, "/srv/strata/ssd", isVol)
	want := []AppFolder{
		{From: "/srv/strata/data/apps/jellyfin", To: "/srv/strata/ssd/apps/jellyfin", Stacks: []string{"jellyfin"}},
		{From: "/srv/strata/data/apps/nextcloud", To: "/srv/strata/ssd/apps/nextcloud", Stacks: []string{"nextcloud", "shared"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestRewritePaths(t *testing.T) {
	moves := map[string]string{
		"/srv/strata/data/apps/nextcloud": "/srv/strata/ssd/apps/nextcloud",
		"/srv/strata/data/apps/db":        "/srv/strata/ssd/apps/db",
	}
	in := strings.Join([]string{
		`DATA="/srv/strata/data/apps/nextcloud/data"`,
		`OTHER="/srv/strata/data/apps/nextcloud2/data"`,
		`ROOT=/srv/strata/data/apps/nextcloud`,
		`      - /srv/strata/data/apps/nextcloud:/var/www/html`,
		`      - "/srv/strata/data/apps/db:/var/lib/mysql:rw"`,
		`X=/mnt/srv/strata/data/apps/db`,
		`Y=/srv/strata/data/apps/db.bak`,
		`Z=/srv/strata/data/apps/db`,
	}, "\n")
	want := strings.Join([]string{
		`DATA="/srv/strata/ssd/apps/nextcloud/data"`,
		`OTHER="/srv/strata/data/apps/nextcloud2/data"`,
		`ROOT=/srv/strata/ssd/apps/nextcloud`,
		`      - /srv/strata/ssd/apps/nextcloud:/var/www/html`,
		`      - "/srv/strata/ssd/apps/db:/var/lib/mysql:rw"`,
		`X=/mnt/srv/strata/data/apps/db`,
		`Y=/srv/strata/data/apps/db.bak`,
		`Z=/srv/strata/ssd/apps/db`,
	}, "\n")
	if got := RewritePaths(in, moves); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := RewritePaths(in, nil); got != in {
		t.Error("no move changed the text")
	}
}

func TestOldNames(t *testing.T) {
	if got := OldAppName("/srv/strata/data/apps/nextcloud"); got != "/srv/strata/data/.strata-apps.old/nextcloud" {
		t.Errorf("OldAppName = %q", got)
	}
	if got := OldAppName("/srv/strata/apps/nextcloud"); got != "/srv/strata/.strata-apps.old/nextcloud" {
		t.Errorf("OldAppName (system disk) = %q", got)
	}
	if got := OldRootName("/var/lib/docker/"); got != "/var/lib/docker.strata-old" {
		t.Errorf("OldRootName = %q", got)
	}
	d := t.TempDir()
	p := filepath.Join(d, "x")
	if FreeName(p, time.Now()) != p {
		t.Error("free name changed")
	}
	_ = os.Mkdir(p, 0o700)
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	if got := FreeName(p, now); got != p+"-20261225-100000" {
		t.Errorf("FreeName = %q", got)
	}
}

func TestOldCopyOK(t *testing.T) {
	for _, c := range []struct {
		p  string
		ok bool
	}{
		{"/var/lib/docker.strata-old", true},
		{"/var/lib/docker.strata-old-20261225-100000", true},
		{"/srv/strata/data/.strata-docker.strata-old", true},
		{"/srv/strata/data/.strata-apps.old/nextcloud", true},
		{"/srv/strata/data/.strata-apps.old/nextcloud-20261225-100000", true},
		{"/srv/strata/data/.strata-apps.old", false},
		{"/srv/strata/data/Photos.strata-old", false},
		{"/var/lib/docker", false},
		{"/srv/strata/data/apps/nextcloud", false},
		{"/etc/.strata-apps.old/x", false},
		{"/srv/strata/data/.strata-docker.strata-oldx", false},
		{"relative/docker.strata-old", false},
		{"/", false},
	} {
		if got := OldCopyOK(c.p); got != c.ok {
			t.Errorf("OldCopyOK(%q) = %v, want %v", c.p, got, c.ok)
		}
	}
}

func TestDaemonConfigWrite(t *testing.T) {
	old := DaemonConfig
	DaemonConfig = filepath.Join(t.TempDir(), "docker", "daemon.json")
	defer func() { DaemonConfig = old }()
	if b, ok, err := ReadDaemonConfig(); b != nil || ok || err != nil {
		t.Fatalf("no file: %q %v %v", b, ok, err)
	}
	if DataRoot() != DefaultDataRoot {
		t.Error("default root")
	}
	b, _ := WithDataRoot(nil, "/srv/strata/ssd/.strata-docker", "overlay2")
	if err := WriteDaemonConfig(b); err != nil {
		t.Fatal(err)
	}
	if DataRoot() != "/srv/strata/ssd/.strata-docker" {
		t.Errorf("root after write: %s", DataRoot())
	}
	if err := WriteDaemonConfig(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(DaemonConfig); !os.IsNotExist(err) {
		t.Error("file left")
	}
}

func TestCopyVerified(t *testing.T) {
	if _, err := os.Stat("/usr/bin/rsync"); err != nil {
		t.Skip("no rsync")
	}
	d := t.TempDir()
	from := filepath.Join(d, "from")
	_ = os.MkdirAll(filepath.Join(from, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(from, "sub", "a.txt"), []byte("hello"), 0o644)
	_ = os.Link(filepath.Join(from, "sub", "a.txt"), filepath.Join(from, "b.txt"))
	to := filepath.Join(d, "vol", "apps", "x")
	logf := func(string, ...any) {}
	if err := CopyVerified(t.Context(), from, to, logf); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(to, "sub", "a.txt")); string(b) != "hello" {
		t.Errorf("copied %q", b)
	}
	a, _ := os.Stat(filepath.Join(to, "sub", "a.txt"))
	b, _ := os.Stat(filepath.Join(to, "b.txt"))
	if !os.SameFile(a, b) {
		t.Error("hard link not kept")
	}
	// An existing target is refused and left alone.
	if err := CopyVerified(t.Context(), from, to, logf); err == nil {
		t.Error("copy over an existing folder")
	}
	if _, err := os.Stat(filepath.Join(to, "b.txt")); err != nil {
		t.Error("existing target touched")
	}
	// A missing source fails and leaves nothing behind.
	bad := filepath.Join(d, "bad")
	if err := CopyVerified(t.Context(), filepath.Join(d, "none"), bad, logf); err == nil {
		t.Error("copy of a missing folder")
	}
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Error("failed copy left its folder")
	}
}

func TestDataDropIn(t *testing.T) {
	old := DataDropIn
	DataDropIn = filepath.Join(t.TempDir(), "docker.service.d", "strata-data.conf")
	defer func() { DataDropIn = old }()
	txt := DataDropInText("/srv/strata/my vol")
	for _, want := range []string{"RequiresMountsFor=/srv/strata/my\\x20vol\n", "After=zfs-mount.service", "ExecStartPre=/usr/bin/mountpoint -q /srv/strata/my\\x20vol"} {
		if !strings.Contains(txt, want) {
			t.Errorf("drop-in lacks %q:\n%s", want, txt)
		}
	}
	if ReadDataDropIn() != nil {
		t.Error("drop-in before writing")
	}
	if err := WriteDataDropIn([]byte(txt)); err != nil {
		t.Fatal(err)
	}
	if string(ReadDataDropIn()) != txt {
		t.Error("drop-in not written")
	}
	if err := WriteDataDropIn(nil); err != nil || ReadDataDropIn() != nil {
		t.Errorf("drop-in not removed: %v", err)
	}
}

// Back to the system disk (0.25): the apps' folders on data volumes go to
// /srv/strata/apps, those already there stay; the room message names the
// system disk.
func TestPlanAppFoldersSystem(t *testing.T) {
	isVol := func(p string) bool { return p == "/srv/strata/data" || p == "/srv/strata/ssd" }
	envs := map[string]string{
		"nextcloud": "DATA=\"/srv/strata/ssd/apps/nextcloud/data\"\n",
		"jellyfin":  "CONFIG=/srv/strata/apps/jellyfin/config\n",
	}
	got := PlanAppFolders(envs, "", isVol)
	want := []AppFolder{{From: "/srv/strata/ssd/apps/nextcloud", To: "/srv/strata/apps/nextcloud", Stacks: []string{"nextcloud"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	// Between two data volumes, as before.
	got = PlanAppFolders(envs, "/srv/strata/data", isVol)
	want = []AppFolder{
		{From: "/srv/strata/apps/jellyfin", To: "/srv/strata/data/apps/jellyfin", Stacks: []string{"jellyfin"}},
		{From: "/srv/strata/ssd/apps/nextcloud", To: "/srv/strata/data/apps/nextcloud", Stacks: []string{"nextcloud"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	err := MoveRoomSystem(10<<30, 5<<30)
	var re *RoomError
	if !errors.As(err, &re) || !re.System || !strings.Contains(err.Error(), "the system disk has 5.0 GB free") {
		t.Errorf("system room: %v", err)
	}
	if MoveRoomSystem(1<<30, 10<<30) != nil {
		t.Error("room on the system disk refused")
	}
}

func TestEmptyOrMissing(t *testing.T) {
	d := t.TempDir()
	if !EmptyOrMissing(filepath.Join(d, "none")) || !EmptyOrMissing(d) {
		t.Error("missing or empty folder refused")
	}
	_ = os.WriteFile(filepath.Join(d, "f"), []byte("x"), 0o600)
	if EmptyOrMissing(d) || EmptyOrMissing(filepath.Join(d, "f")) {
		t.Error("folder with a file, or a file, accepted")
	}
}
