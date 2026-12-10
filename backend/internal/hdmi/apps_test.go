package hdmi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"strataos/internal/tvapps"
)

// The daemon's orders reach the runner's loop over the control socket.
func TestControlSocket(t *testing.T) {
	old := ControlSocket
	ControlSocket = filepath.Join(t.TempDir(), "ctl", "control.sock")
	t.Cleanup(func() { ControlSocket = old })
	if _, err := Send(Request{Op: "status"}); err != ErrNoRunner {
		t.Fatalf("no runner: %v", err)
	}
	orders := make(chan order)
	l, err := listen(orders)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if fi, _ := os.Stat(filepath.Dir(ControlSocket)); fi.Mode().Perm() != 0o700 {
		t.Errorf("socket folder mode %o", fi.Mode().Perm())
	}
	k := &kiosk{}
	go func() {
		for o := range orders {
			o.reply <- k.handle(o.req)
		}
	}()
	if r, err := Send(Request{Op: "status"}); err != nil || r.App != "" {
		t.Errorf("status %+v %v", r, err)
	}
	// No app: the key is the menu's.
	if r, err := Send(Request{Op: "key", Key: "up"}); err != nil || r.App != "" {
		t.Errorf("key %+v %v", r, err)
	}
	// A request no catalog entry could make is refused before anything runs.
	if _, err := Send(Request{Op: "launch", App: &tvapps.Launch{ID: "kodi", Kind: tvapps.KindNative, Command: "sh -c reboot"}}); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Errorf("bad launch: %v", err)
	}
	// No menu on the TV: nothing to start an app in.
	if _, err := Send(Request{Op: "launch", App: &tvapps.Launch{ID: "netflix", Kind: tvapps.KindWeb, URL: "https://www.netflix.com/browse"}}); err == nil || err.Error() != ErrNoRunner.Error() {
		t.Errorf("launch without the menu: %v", err)
	}
	if _, err := Send(Request{Op: "reboot"}); err == nil {
		t.Error("unknown order accepted")
	}
	// An app shown: Home brings the menu back (nothing running here).
	k.appInfo = &tvapps.Launch{ID: "netflix", Name: "Netflix", Kind: tvapps.KindWeb}
	if r, err := Send(Request{Op: "status"}); err != nil || r.App != "netflix" || r.Name != "Netflix" {
		t.Errorf("status with an app %+v %v", r, err)
	}
	if r, err := Send(Request{Op: "key", Key: "home"}); err != nil || r.App != "netflix" {
		t.Errorf("home %+v %v", r, err)
	}
}

func TestPrepareProfile(t *testing.T) {
	a := account{uid: uint32(os.Getuid()), gid: uint32(os.Getgid()), home: t.TempDir()}
	dir := tvapps.ProfileDir(a.home, "netflix")
	files := map[string]string{"WidevineCdm/latest-component-updated-widevine-cdm": `{"Path":"/x"}`}
	if err := prepareProfile(a, dir, files); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{filepath.Join(a.home, "apps"): 0o700, dir: 0o700, filepath.Join(dir, "WidevineCdm/latest-component-updated-widevine-cdm"): 0o600} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v", p, fi, err)
		}
	}
	if err := prepareProfile(a, dir, map[string]string{"../../escape": "x"}); err == nil {
		t.Error("file outside the profile written")
	}
}
