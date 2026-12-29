package api

import (
	"os/user"
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

func TestPowerSteps(t *testing.T) {
	for _, c := range []struct {
		state string
		on    bool
		want  []string
		err   bool
	}{
		{"running", true, nil, false},
		{"running", false, []string{"stop"}, false},
		{"restarting", false, []string{"stop"}, false},
		{"paused", true, []string{"unpause"}, false},
		{"paused", false, []string{"unpause", "stop"}, false},
		{"exited", true, []string{"start"}, false},
		{"created", true, []string{"start"}, false},
		{"exited", false, nil, false},
		{"dead", true, nil, true},
		{"removing", false, nil, true},
		{"", true, nil, true},
	} {
		got, err := powerSteps(c.state, c.on)
		if (err != nil) != c.err || !slices.Equal(got, c.want) {
			t.Errorf("%s on=%v: %v %v, want %v (error %v)", c.state, c.on, got, err, c.want, c.err)
		}
	}
}

func TestProjectFolderPath(t *testing.T) {
	ok := map[string]string{
		"":                          "",
		"  ":                        "",
		"/srv/strata/data/apps/web": "/srv/strata/data/apps/web",
		"/srv/strata/data/apps//x/": "/srv/strata/data/apps/x",
		"/srv/strata/vol1/a b":      "/srv/strata/vol1/a b",
	}
	for in, want := range ok {
		got, err := projectFolderPath(in)
		if err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"apps/web", "/etc/x", "/srv/strata", "/srv/strata/data", "/srv/strata/",
		"/srv/strata/data/../../etc", "/srv/strata/data/x/..", "/srv/stratax/data/x",
		"/srv/strata/data/$HOME", "/srv/strata/data/a\"b", "/srv/strata/data/a\nb", "/srv/strata/data/a`b`",
	} {
		if got, err := projectFolderPath(in); err == nil {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}

func TestEnvWithDataDir(t *testing.T) {
	for _, c := range [][3]string{
		{"", "", ""},
		{"A=1", "", "A=1"},
		{"", "/srv/strata/d/x", "DATA_DIR=/srv/strata/d/x\n"},
		{"A=1", "/srv/strata/d/x", "A=1\nDATA_DIR=/srv/strata/d/x\n"},
		{"A=1\n", "/srv/strata/d/x", "A=1\nDATA_DIR=/srv/strata/d/x\n"},
		{"DATA_DIR=/srv/strata/d/own\n", "/srv/strata/d/x", "DATA_DIR=/srv/strata/d/own\n"},
		{"export DATA_DIR = /y", "/srv/strata/d/x", "export DATA_DIR = /y"},
		{"# DATA_DIR=/y", "/srv/strata/d/x", "# DATA_DIR=/y\nDATA_DIR=/srv/strata/d/x\n"},
		{"OLD_DATA_DIR=/y", "/srv/strata/d/x", "OLD_DATA_DIR=/y\nDATA_DIR=/srv/strata/d/x\n"},
	} {
		if got := envWithDataDir(c[0], c[1]); got != c[2] {
			t.Errorf("%q + %q: %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestAccountIDs(t *testing.T) {
	if got := accountIDs("strata-test-nobody-here"); got["found"] != false {
		t.Errorf("unknown account: %v", got)
	}
	u, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	got := accountIDs(u.Username)
	if got["found"] != true || got["uid"] == nil || got["gid"] == nil {
		t.Errorf("current account: %v", got)
	}
}

// The new routes are for administrators only; Locate refuses a device that
// is not one of the NAS's drives before touching anything.
func TestApps0260Routes(t *testing.T) {
	s := newTestServer(t)
	s.storageRoutes()
	s.dockerRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"}, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	client := func(name, role string) *jarClient {
		return &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: s.sessions.create(name, role, "192.0.2.9", time.Hour)}}
	}
	alice, admin := client("alice", "user"), client("admin", "admin")
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/storage/disks/locate"},
		{"POST", "/api/docker/containers/x/power"},
		{"GET", "/api/docker/ids"},
	} {
		if w := alice.req(c.method, c.path, map[string]any{"device": "/dev/sda", "on": true}); w.Code != 403 && w.Code != 404 {
			t.Errorf("%s %s as a user: %d", c.method, c.path, w.Code)
		}
	}
	w := admin.req("POST", "/api/storage/disks/locate", map[string]any{"device": "/dev/strata-test-none", "on": true})
	if w.Code != 404 || !strings.Contains(w.Body.String(), "disk not found") {
		t.Errorf("locate an unknown device: %d %s", w.Code, w.Body.String())
	}
	w = admin.req("GET", "/api/docker/ids", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"user":"admin"`) {
		t.Errorf("ids: %d %s", w.Code, w.Body.String())
	}
}
