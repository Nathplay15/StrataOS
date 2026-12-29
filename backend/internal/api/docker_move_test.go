package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/docker"
	"strataos/internal/jobs"
	"strataos/internal/store"
)

func dockerMoveServer(t *testing.T) (*Server, *jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.dockerMoveRoutes()
	hash, _ := hashPassword("Admin-Pass-1")
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin", PasswordHash: hash})
		return nil
	})
	c := &jarClient{t: t, s: s, host: testHost,
		jar: map[string]string{cookieName: s.sessions.create("admin", "admin", "192.0.2.9", time.Hour)}}
	return s, c
}

func waitJob(t *testing.T, s *Server, id string) jobs.Snapshot {
	t.Helper()
	for i := 0; i < 200; i++ {
		if j, ok := s.jobs.Get(id); ok && j.Status != jobs.Running {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job still running")
	return jobs.Snapshot{}
}

// Deleting the old copy asks for the password again, deletes only the
// folders a move leaves, and forgets the others.
func TestDockerOldCopyDelete(t *testing.T) {
	s, admin := dockerMoveServer(t)
	w := admin.req("DELETE", "/api/docker/data/old-copy", nil)
	if !strings.Contains(w.Body.String(), "incorrect password") {
		t.Errorf("without password: %d %s", w.Code, w.Body.String())
	}
	w = admin.req("DELETE", "/api/docker/data/old-copy", map[string]any{"password": "wrong"})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "incorrect password") {
		t.Errorf("wrong password: %d %s", w.Code, w.Body.String())
	}
	w = admin.req("DELETE", "/api/docker/data/old-copy", map[string]any{"password": "Admin-Pass-1"})
	if w.Code != http.StatusNotFound {
		t.Errorf("no old copy: %d %s", w.Code, w.Body.String())
	}

	// A folder that is not a copy left by a move is never deleted (a
	// changed state cannot make the page delete anything else).
	keep := filepath.Join(t.TempDir(), "docker.strata-old")
	_ = os.MkdirAll(filepath.Join(keep, "x"), 0o700)
	_ = s.store.Update(func(st *store.State) error {
		st.DockerData.OldCopy = []string{keep}
		return nil
	})
	w = admin.req("DELETE", "/api/docker/data/old-copy", map[string]any{"password": "Admin-Pass-1"})
	if w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	var snap jobs.Snapshot
	if err := json.Unmarshal(w.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, snap.ID); j.Status != jobs.Success {
		t.Errorf("job %s: %s", j.Status, j.Error)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("a folder outside the old copies was deleted")
	}
	s.store.Read(func(st *store.State) {
		if len(st.DockerData.OldCopy) != 0 {
			t.Errorf("old copy still listed: %v", st.DockerData.OldCopy)
		}
	})
}

// Nothing changes Docker during a move: the other Docker routes, the move
// itself again, and waking Docker are refused.
func TestDockerMovingRefuses(t *testing.T) {
	s, admin := dockerMoveServer(t)
	called := false
	s.admin("POST /api/docker/stacks/{name}/test-up", func(r *http.Request) (any, error) { called = true; return nil, nil })
	dockerMoving.Store(true)
	defer dockerMoving.Store(false)
	w := admin.req("POST", "/api/docker/stacks/x/test-up", nil)
	if w.Code != http.StatusConflict || called {
		t.Errorf("docker route during a move: %d %s (called %v)", w.Code, w.Body.String(), called)
	}
	w = admin.req("POST", "/api/docker/data/move", map[string]any{"volume": "/srv/strata/x"})
	if w.Code != http.StatusConflict {
		t.Errorf("second move: %d %s", w.Code, w.Body.String())
	}
	w = admin.req("POST", "/api/docker/data/check", map[string]any{"volume": "/srv/strata/x"})
	if w.Code != http.StatusConflict {
		t.Errorf("check during a move: %d %s", w.Code, w.Body.String())
	}
	if err := s.requireDocker(); err == nil {
		t.Error("requireDocker during a move")
	}
	if err := s.dockerWake(context.Background()); err == nil {
		t.Error("woken during a move")
	}
	// The move's own routes do not wake Docker.
	if needsDocker("POST /api/docker/data/move") || !needsDocker("POST /api/docker/stacks/{name}/up") {
		t.Error("needsDocker")
	}
}

func TestDockerMoveCheckRefuses(t *testing.T) {
	_, admin := dockerMoveServer(t)
	old := dockerIsInstalled
	defer func() { dockerIsInstalled = old }()
	dockerIsInstalled = func() bool { return false }
	w := admin.req("POST", "/api/docker/data/check", map[string]any{"volume": "/srv/strata/x"})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "not installed") {
		t.Errorf("no docker: %d %s", w.Code, w.Body.String())
	}
	dockerIsInstalled = func() bool { return true }
	for _, v := range []string{"", "/etc", "/srv/strata/not-a-volume", "/srv/strata/../etc"} {
		w = admin.req("POST", "/api/docker/data/check", map[string]any{"volume": v})
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "data volume") {
			t.Errorf("volume %q: %d %s", v, w.Code, w.Body.String())
		}
	}
	// The move is refused the same way, and leaves nothing set.
	w = admin.req("POST", "/api/docker/data/move", map[string]any{"volume": "/etc"})
	if w.Code != http.StatusBadRequest {
		t.Errorf("move to /etc: %d %s", w.Code, w.Body.String())
	}
	if dockerMoving.Load() {
		t.Error("refused move left the moving flag")
	}
	if !dockerUpdating.TryLock() {
		t.Error("refused move kept the update lock")
	} else {
		dockerUpdating.Unlock()
	}
}

func TestDockerBusy(t *testing.T) {
	s := newTestServer(t)
	if why := s.dockerBusy([]string{"/var/lib/docker"}); why != "" {
		t.Errorf("idle NAS busy: %s", why)
	}
	release := make(chan struct{})
	j := s.jobs.Start("stack", "Stack web: up", "admin", func(ctx context.Context, j *jobs.Job) error { <-release; return nil })
	if why := s.dockerBusy(nil); !strings.Contains(why, "Stack web: up") {
		t.Errorf("stack job running: %q", why)
	}
	close(release)
	waitJob(t, s, j.ID)

	// A backup of a folder that moves.
	_ = s.store.Update(func(st *store.State) error {
		st.Backups = append(st.Backups, &store.BackupTask{ID: "b1", Name: "Apps", Sources: []string{"/srv/strata/data/apps"}})
		return nil
	})
	release = make(chan struct{})
	trackJob("backup-b1", s.jobs.Start("backup", "Backup: Apps", "admin", func(ctx context.Context, j *jobs.Job) error { <-release; return nil }))
	if why := s.dockerBusy([]string{"/srv/strata/data/apps/nextcloud"}); !strings.Contains(why, "Apps") {
		t.Errorf("backup running: %q", why)
	}
	if why := s.dockerBusy([]string{"/srv/strata/other/apps/x"}); why != "" {
		t.Errorf("backup of other folders: %q", why)
	}
	close(release)
}

func TestOverlaps(t *testing.T) {
	for _, c := range []struct {
		a, b []string
		want bool
	}{
		{[]string{"/srv/strata/data"}, []string{"/srv/strata/data/apps/x"}, true},
		{[]string{"/srv/strata/data/apps/x/db"}, []string{"/srv/strata/data/apps/x"}, true},
		{[]string{"/srv/strata/data/apps/x"}, []string{"/srv/strata/data/apps/x"}, true},
		{[]string{"/srv/strata/data/apps/xy"}, []string{"/srv/strata/data/apps/x"}, false},
		{[]string{"/srv/strata/ssd"}, []string{"/srv/strata/data"}, false},
		{nil, []string{"/x"}, false},
	} {
		if got := overlaps(c.a, c.b); got != c.want {
			t.Errorf("overlaps(%v, %v) = %v", c.a, c.b, got)
		}
	}
}

// The import sets the volume of new apps, and Docker's folder only when
// Docker is not installed yet.
func TestImportDockerData(t *testing.T) {
	s := newTestServer(t)
	oldCfg, oldInst, oldVol, oldDrop := docker.DaemonConfig, dockerIsInstalled, pathOnVolumeFn, docker.DataDropIn
	t.Cleanup(func() {
		docker.DaemonConfig, dockerIsInstalled, pathOnVolumeFn, docker.DataDropIn = oldCfg, oldInst, oldVol, oldDrop
	})
	docker.DaemonConfig = filepath.Join(t.TempDir(), "daemon.json")
	docker.DataDropIn = filepath.Join(t.TempDir(), "strata-data.conf")
	pathOnVolumeFn = func(_ *Server, p string) bool { return p == "/srv/strata/ssd" }
	logf := func(string, ...any) {}

	if err := s.importDockerData("/srv/strata/gone", logf); err == nil {
		t.Error("missing volume imported")
	}
	dockerIsInstalled = func() bool { return true }
	if err := s.importDockerData("/srv/strata/ssd", logf); err != nil {
		t.Fatal(err)
	}
	s.store.Read(func(st *store.State) {
		if st.DockerData.Volume != "/srv/strata/ssd" {
			t.Errorf("volume %q", st.DockerData.Volume)
		}
	})
	if _, err := os.Stat(docker.DaemonConfig); !os.IsNotExist(err) {
		t.Error("daemon.json written with Docker installed")
	}
	dockerIsInstalled = func() bool { return false }
	if err := s.importDockerData("/srv/strata/ssd", logf); err != nil {
		t.Fatal(err)
	}
	if got := docker.DataRoot(); got != "/srv/strata/ssd/.strata-docker" {
		t.Errorf("data-root %q", got)
	}
	if !strings.Contains(string(docker.ReadDataDropIn()), "RequiresMountsFor=/srv/strata/ssd") {
		t.Error("docker.service not tied to the volume")
	}
}

// A move cut short (StrataOS stopped) is put back at the next start: the
// copies go, the originals and daemon.json come back.
func TestDockerMoveUndo(t *testing.T) {
	s := newTestServer(t)
	d := t.TempDir()
	oldCfg, oldStacks, oldDrop, oldSock, oldCtl := docker.DaemonConfig, docker.StacksDir, docker.DataDropIn, docker.Socket, dockerSystemctl
	t.Cleanup(func() {
		docker.DaemonConfig, docker.StacksDir, docker.DataDropIn, docker.Socket, dockerSystemctl = oldCfg, oldStacks, oldDrop, oldSock, oldCtl
	})
	// Never the host's Docker: no daemon answers, systemctl is recorded.
	docker.Socket = filepath.Join(d, "no-docker.sock")
	var ctl []string
	dockerSystemctl = func(args ...string) error { ctl = append(ctl, strings.Join(args, " ")); return nil }
	docker.DaemonConfig = filepath.Join(d, "daemon.json")
	docker.DataDropIn = filepath.Join(d, "strata-data.conf")
	_ = os.WriteFile(docker.DataDropIn, []byte(docker.DataDropInText(filepath.Join(d, "b"))), 0o644)
	docker.StacksDir = filepath.Join(d, "stacks")

	from := filepath.Join(d, "a", "apps", "web")
	to := filepath.Join(d, "b", "apps", "web")
	root, newRoot := filepath.Join(d, "docker"), filepath.Join(d, "b", ".strata-docker")
	envBefore := `DATA="` + from + `/data"` + "\n"
	// The state after the switch: copies in place, originals set aside,
	// daemon.json and the stack's .env pointing at the new place.
	for _, p := range []string{to, newRoot, filepath.Join(docker.StacksDir, "web")} {
		_ = os.MkdirAll(p, 0o700)
	}
	oldApp := filepath.Join(d, "a", docker.OldAppsFolder, "web")
	_ = os.MkdirAll(filepath.Join(oldApp, "data"), 0o700)
	_ = os.WriteFile(filepath.Join(oldApp, "data", "f"), []byte("x"), 0o600)
	oldRoot := root + docker.OldSuffix
	_ = os.MkdirAll(oldRoot, 0o700)
	_ = os.WriteFile(filepath.Join(docker.StacksDir, "web", ".env"), []byte(`DATA="`+to+`/data"`+"\n"), 0o600)
	_ = os.WriteFile(docker.DaemonConfig, []byte(`{"data-root":"`+newRoot+`"}`), 0o644)

	p := &dockerMovePlan{
		Volume: filepath.Join(d, "b"), From: root, To: newRoot,
		Apps:          []docker.AppFolder{{From: from, To: to, Stacks: []string{"web"}}},
		Phase:         "switched",
		DaemonOld:     []byte(`{"log-driver":"local"}`),
		DaemonExisted: true,
		StackFiles:    map[string]map[string]string{"web": {".env": envBefore}},
		OldRoot:       oldRoot,
		OldApps:       map[string]string{from: oldApp},
	}
	s.writeDockerJournal(p)
	s.dockerMoveUndo(p, nil)
	// Docker was not running and was not running before the move: it is
	// neither stopped nor started.
	if len(ctl) != 0 {
		t.Errorf("systemctl calls: %q", ctl)
	}

	if b, _ := os.ReadFile(filepath.Join(from, "data", "f")); string(b) != "x" {
		t.Error("app folder not put back")
	}
	if _, err := os.Stat(root); err != nil {
		t.Error("Docker folder not put back")
	}
	for _, gone := range []string{to, newRoot, oldApp, oldRoot, s.dockerMoveJournal()} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s left", gone)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(docker.StacksDir, "web", ".env")); string(b) != envBefore {
		t.Errorf(".env: %s", b)
	}
	if b, _ := os.ReadFile(docker.DaemonConfig); string(b) != `{"log-driver":"local"}` {
		t.Errorf("daemon.json: %s", b)
	}
	if docker.ReadDataDropIn() != nil {
		t.Error("drop-in of the new volume left")
	}
}

// dockerSystemTest points the system side of a move back to the system
// disk at a temporary folder: Docker's folder now on a "volume", its
// place on the "system disk", no stack.
func dockerSystemTest(t *testing.T) (d, from string) {
	t.Helper()
	d = t.TempDir()
	oldCfg, oldStacks, oldDrop, oldSock := docker.DaemonConfig, docker.StacksDir, docker.DataDropIn, docker.Socket
	oldRoot, oldApps, oldInst, oldDU, oldFree := dockerSystemRoot, dockerAppsDefault, dockerIsInstalled, dockerDiskUsage, dockerFreeSpace
	t.Cleanup(func() {
		docker.DaemonConfig, docker.StacksDir, docker.DataDropIn, docker.Socket = oldCfg, oldStacks, oldDrop, oldSock
		dockerSystemRoot, dockerAppsDefault, dockerIsInstalled, dockerDiskUsage, dockerFreeSpace = oldRoot, oldApps, oldInst, oldDU, oldFree
	})
	docker.DaemonConfig = filepath.Join(d, "daemon.json")
	docker.DataDropIn = filepath.Join(d, "strata-data.conf")
	docker.StacksDir = filepath.Join(d, "stacks")
	docker.Socket = filepath.Join(d, "no-docker.sock") // no Docker answers
	dockerSystemRoot = filepath.Join(d, "var", "lib", "docker")
	dockerAppsDefault = func(*Server) string { return "" }
	dockerIsInstalled = func() bool { return true }
	from = filepath.Join(d, "fast", docker.DataFolder)
	_ = os.MkdirAll(filepath.Join(from, "image", "overlay2"), 0o700)
	_ = os.MkdirAll(filepath.Join(d, "var", "lib"), 0o755)
	_ = os.WriteFile(docker.DaemonConfig, []byte(`{"data-root":"`+from+`","storage-driver":"overlay2"}`), 0o644)
	return d, from
}

// A move back to the system disk checks the room there (with its own
// message), accepts an empty folder in Docker's place and refuses a full
// one, and is refused when Docker is already there.
func TestDockerMoveSystemPlan(t *testing.T) {
	_, admin := dockerMoveServer(t)
	_, from := dockerSystemTest(t)
	dockerDiskUsage = func(string) (int64, error) { return 5 << 30, nil }
	var asked string
	dockerFreeSpace = func(p string) int64 { asked = p; return 3 << 30 }
	w := admin.req("POST", "/api/docker/data/check", map[string]any{"volume": docker.SystemTarget})
	if w.Code != http.StatusInsufficientStorage || !strings.Contains(w.Body.String(), "system disk") {
		t.Fatalf("small system disk: %d %s", w.Code, w.Body.String())
	}
	if asked != filepath.Dir(dockerSystemRoot) {
		t.Errorf("free space asked for %q, want the folder holding Docker's place", asked)
	}
	dockerFreeSpace = func(string) int64 { return 50 << 30 }
	_ = os.MkdirAll(dockerSystemRoot, 0o711) // empty: fine
	w = admin.req("POST", "/api/docker/data/check", map[string]any{"volume": docker.SystemTarget})
	if w.Code != http.StatusOK {
		t.Fatalf("check: %d %s", w.Code, w.Body.String())
	}
	var p dockerMovePlan
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	if !p.System || p.Volume != "" || p.From != from || p.To != dockerSystemRoot || p.Driver != "overlay2" || p.Size != 5<<30 || p.Free != 50<<30 || p.Need != docker.RoomNeeded(5<<30) {
		t.Errorf("plan %+v", p)
	}
	_ = os.WriteFile(filepath.Join(dockerSystemRoot, "x"), []byte("x"), 0o600)
	w = admin.req("POST", "/api/docker/data/check", map[string]any{"volume": docker.SystemTarget})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "system disk already has a Docker folder") {
		t.Errorf("full folder: %d %s", w.Code, w.Body.String())
	}
	_ = os.WriteFile(docker.DaemonConfig, []byte(`{"data-root":"`+dockerSystemRoot+`"}`), 0o644)
	w = admin.req("POST", "/api/docker/data/check", map[string]any{"volume": docker.SystemTarget})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "already on the system disk") {
		t.Errorf("already there: %d %s", w.Code, w.Body.String())
	}
	// The page knows where Docker's folder goes and the room there.
	w = admin.req("GET", "/api/docker/data", nil)
	var d struct {
		SystemRoot string `json:"systemRoot"`
		SystemFree int64  `json:"systemFree"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &d)
	if d.SystemRoot != dockerSystemRoot || d.SystemFree != 50<<30 {
		t.Errorf("data %s", w.Body.String())
	}
}

// The switch back to the system disk names Docker's folder there, sets the
// old one aside and removes the drop-in: Docker waits for no volume.
func TestDockerMoveSwitchSystem(t *testing.T) {
	s := newTestServer(t)
	_, from := dockerSystemTest(t)
	_ = os.WriteFile(docker.DataDropIn, []byte(docker.DataDropInText(filepath.Dir(from))), 0o644)
	_ = os.MkdirAll(docker.MovingName(dockerSystemRoot), 0o711)
	daemonOld, _, _ := docker.ReadDaemonConfig()
	p := &dockerMovePlan{System: true, From: from, To: dockerSystemRoot, Driver: "overlay2", DaemonOld: daemonOld, DaemonExisted: true, DropInOld: docker.ReadDataDropIn(),
		OldRoot: docker.OldRootName(from), OldApps: map[string]string{}}
	if err := s.dockerMoveSwitch(p); err != nil {
		t.Fatal(err)
	}
	if docker.ReadDataDropIn() != nil {
		t.Error("drop-in left: Docker would wait for the volume")
	}
	if docker.DataRoot() != dockerSystemRoot {
		t.Errorf("data-root %s", docker.DataRoot())
	}
	for _, want := range []string{dockerSystemRoot, docker.OldRootName(from)} {
		if _, err := os.Stat(want); err != nil {
			t.Errorf("%s missing", want)
		}
	}
	if !docker.OldCopyOK(docker.OldRootName("/srv/strata/fast/" + docker.DataFolder)) {
		t.Error("the old folder on the volume could not be deleted from the page")
	}
	// Undone: the drop-in of the volume comes back.
	p.Phase = "switched"
	s.dockerMoveUndo(p, nil)
	if b := docker.ReadDataDropIn(); !strings.Contains(string(b), "RequiresMountsFor="+filepath.Dir(from)) {
		t.Errorf("drop-in after undo: %q", b)
	}
	if docker.DataRoot() != from {
		t.Errorf("data-root after undo %s", docker.DataRoot())
	}
	if _, err := os.Stat(filepath.Join(from, "image", "overlay2")); err != nil {
		t.Error("Docker's folder not put back")
	}
}
