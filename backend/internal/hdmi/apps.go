package hdmi

// The apps of the TV home screen (0.17): the daemon asks the runner, on a
// root-only control socket, to start an app in place of the menu, to send
// the remote's keys into it, and to come back to the menu (Home).
//
// Web apps run as the kiosk account in a browser profile of their own (one
// per service, kept across restarts: sign-ins stay). Keys reach them with
// xdotool, run as the kiosk account on its own private Xorg with the
// cookie it already holds: the XTEST extension of that display, no uinput
// device, no new group, nothing more than the browser already has. Kodi is
// started the same way, with its own keyboard map; Android (Waydroid,
// experimental) replaces Xorg by a Wayland compositor while it runs, and
// gets its keys through "waydroid shell input keyevent", as root.
//
// Apps from Flathub (0.19.1) run as the kiosk account too, on the same
// Xorg, with "flatpak run" in a D-Bus session and with a sound server of
// their own (PulseAudio), all in the app's process group so Home ends
// everything; their runtime folder is KioskRuntimeDir.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"strataos/internal/sys"
	"strataos/internal/tvapps"
	"strataos/internal/waydroid"
)

// ControlSocket is where the runner listens (its folder is root-only).
var ControlSocket = "/run/strata-hdmi/control.sock"

// Request is one order of the daemon.
type Request struct {
	Op  string         `json:"op"` // launch | key | home | status | display
	App *tvapps.Launch `json:"app,omitempty"`
	Key string         `json:"key,omitempty"`
}

// Reply says which app is on the TV ("" = the menu).
type Reply struct {
	App   string `json:"app"`
	Name  string `json:"name,omitempty"`
	Error string `json:"error,omitempty"`
}

// ErrNoRunner: the HDMI runner does not run (no TV, or the menu is off).
var ErrNoRunner = errors.New("the TV menu is not running")

// Send gives an order to the runner.
func Send(req Request) (Reply, error) {
	c, err := net.DialTimeout("unix", ControlSocket, 2*time.Second)
	if err != nil {
		return Reply{}, ErrNoRunner
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return Reply{}, err
	}
	var r Reply
	if err := json.NewDecoder(bufio.NewReader(c)).Decode(&r); err != nil {
		return Reply{}, ErrNoRunner
	}
	if r.Error != "" {
		return r, errors.New(r.Error)
	}
	return r, nil
}

// order is a request waiting for the runner's loop.
type order struct {
	req   Request
	reply chan Reply
}

// listen accepts the daemon's orders and hands them to the loop.
func listen(orders chan<- order) (net.Listener, error) {
	dir := filepath.Dir(ControlSocket)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Remove(ControlSocket)
	l, err := net.Listen("unix", ControlSocket)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(ControlSocket, 0o600)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				var req Request
				if err := json.NewDecoder(io1(c)).Decode(&req); err != nil {
					return
				}
				o := order{req: req, reply: make(chan Reply, 1)}
				orders <- o
				_ = json.NewEncoder(c).Encode(<-o.reply)
			}(c)
		}
	}()
	return l, nil
}

// io1 limits what one order may be.
func io1(c net.Conn) *bufio.Reader { return bufio.NewReaderSize(&limited{c, 64 << 10}, 4096) }

type limited struct {
	c net.Conn
	n int
}

func (l *limited) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errors.New("order too long")
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	n, err := l.c.Read(p)
	l.n -= n
	return n, err
}

// account is the kiosk account's ids and home.
type account struct {
	uid, gid uint32
	home     string
}

func kioskAccount() (account, error) {
	u, err := user.Lookup(KioskUser)
	if err != nil {
		return account{}, fmt.Errorf("no kiosk account %s", KioskUser)
	}
	uid, gid, err := sys.AccountIDs(u)
	if err != nil {
		return account{}, err
	}
	home := u.HomeDir
	if home == "" || home == "/" || home == "/nonexistent" {
		home = "/var/lib/" + KioskUser
	}
	return account{uid: uid, gid: gid, home: home}, nil
}

// asKiosk prepares a command run as the kiosk account on the TV's display.
func (k *kiosk) asKiosk(a account, args []string, extra ...string) *exec.Cmd {
	c := exec.Command(args[0], args[1:]...)
	c.Env = append([]string{"HOME=" + a.home, "USER=" + KioskUser, "DISPLAY=" + k.display, "XAUTHORITY=" + filepath.Join(a.home, ".Xauthority"),
		"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=" + os.Getenv("LANG")}, extra...)
	c.Dir = a.home
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: a.uid, Gid: a.gid, Groups: kioskGroups()}, Setsid: true}
	return c
}

// handle runs one order in the runner's loop.
func (k *kiosk) handle(req Request) Reply {
	cur := func() Reply {
		if k.appInfo == nil {
			return Reply{}
		}
		return Reply{App: k.appInfo.ID, Name: k.appInfo.Name}
	}
	switch req.Op {
	case "status":
		return cur()
	case "launch":
		if req.App == nil {
			return Reply{Error: "no app"}
		}
		if err := req.App.Check(); err != nil {
			return Reply{Error: err.Error()}
		}
		if err := k.launch(*req.App); err != nil {
			slog.Warn("hdmi: app not started", "app", req.App.ID, "err", err)
			r := cur()
			r.Error = err.Error()
			return r
		}
		return cur()
	case "home":
		r := cur()
		k.home()
		return r
	case "display":
		// The resolution setting changed (0.21): the menu starts again
		// in the new mode at the next turn of the loop.
		if k.xorg != nil && !k.android {
			if d, ok := Connected(); ok && PickMode(Modes(d.Connector), ReadResolution(k.dataDir)) != k.mode {
				k.home()
				k.stop()
			}
		}
		return cur()
	case "key":
		r := cur()
		if k.appInfo == nil {
			return r // the menu takes it
		}
		if req.Key == "home" {
			k.home()
			return r
		}
		k.sendKey(req.Key)
		return r
	}
	return Reply{Error: "unknown order"}
}

// launch starts an app in place of the menu (the menu stays behind it,
// so Home brings it back at once).
func (k *kiosk) launch(l tvapps.Launch) error {
	if l.Kind == tvapps.KindAndroid {
		return k.startAndroid(l)
	}
	if k.browser == nil || k.display == "" {
		return ErrNoRunner
	}
	a, err := kioskAccount()
	if err != nil {
		return err
	}
	var cmd tvapps.Command
	switch l.Kind {
	case tvapps.KindWeb, tvapps.KindServer:
		b := Browser()
		if b == "" {
			return errors.New("no kiosk browser installed (chromium or firefox)")
		}
		cmd = tvapps.BrowserCommand(b, a.home, l)
	case tvapps.KindNative:
		p, err := exec.LookPath(l.Command)
		if err != nil {
			return fmt.Errorf("%s is not installed", l.Name)
		}
		cmd = tvapps.NativeCommand(l)
		cmd.Args[0] = p
	case tvapps.KindFlatpak:
		if _, err := exec.LookPath("flatpak"); err != nil {
			return errors.New("Flatpak is not installed (TV settings, Apps from Flathub)")
		}
		_, dbusErr := exec.LookPath("dbus-run-session")
		_, pulseErr := exec.LookPath("pulseaudio")
		cmd = tvapps.FlatpakCommand(l, dbusErr == nil, pulseErr == nil)
	default:
		return errors.New("invalid app kind")
	}
	k.stopApp()
	var extra []string
	if l.Kind == tvapps.KindFlatpak {
		// Flatpak needs a runtime folder of the account (its sandbox, the
		// sound server's socket); its data stays in ~/.var/app.
		xdg, err := kioskRuntimeDir(a)
		if err != nil {
			return err
		}
		extra = append(extra, "XDG_RUNTIME_DIR="+xdg)
	} else if err := prepareProfile(a, tvapps.ProfileDir(a.home, l.ID), cmd.Files); err != nil {
		return err
	}
	c := k.asKiosk(a, cmd.Args, extra...)
	if err := c.Start(); err != nil {
		return err
	}
	slog.Info("hdmi: app on the TV", "app", l.ID)
	info := l
	k.app, k.appInfo, k.appEnd = c, &info, make(chan struct{}, 1)
	go func(c *exec.Cmd, ch chan struct{}) { _ = c.Wait(); ch <- struct{}{} }(c, k.appEnd)
	return nil
}

// prepareProfile makes the private profile folder of an app and writes its
// files (owned by the kiosk account, never through a link).
func prepareProfile(a account, dir string, files map[string]string) error {
	apps := filepath.Dir(dir)
	for _, d := range []string{apps, dir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
		if fi, err := os.Lstat(d); err != nil || !fi.IsDir() {
			return fmt.Errorf("%s is not a folder", d)
		}
		if err := os.Lchown(d, int(a.uid), int(a.gid)); err != nil {
			return err
		}
	}
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if !strings.HasPrefix(p, dir+"/") {
			return errors.New("invalid profile file")
		}
		if sub := filepath.Dir(p); sub != dir {
			if err := os.MkdirAll(sub, 0o700); err != nil {
				return err
			}
			if fi, err := os.Lstat(sub); err != nil || !fi.IsDir() {
				return fmt.Errorf("%s is not a folder", sub)
			}
			_ = os.Lchown(sub, int(a.uid), int(a.gid))
		}
		if err := writePrivate(p, []byte(content), int(a.uid), int(a.gid)); err != nil {
			return err
		}
	}
	return nil
}

// KioskRuntimeDir is the runtime folder (XDG_RUNTIME_DIR) of the kiosk
// account for the Flathub apps: in /run, which only root can write, so
// nobody can put a link there first.
var KioskRuntimeDir = "/run/strata-kiosk-xdg"

func kioskRuntimeDir(a account) (string, error) {
	d := KioskRuntimeDir
	if err := os.Mkdir(d, 0o700); err != nil && !os.IsExist(err) {
		return "", err
	}
	fi, err := os.Lstat(d)
	if err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", d)
	}
	if err := os.Lchown(d, int(a.uid), int(a.gid)); err != nil {
		return "", err
	}
	if err := os.Chmod(d, 0o700); err != nil {
		return "", err
	}
	return d, nil
}

// stopApp ends the app shown (its whole process group).
func (k *kiosk) stopApp() {
	if k.app == nil {
		return
	}
	stopGroup(k.app, k.appEnd)
	k.app, k.appInfo, k.appEnd = nil, nil, nil
}

func stopGroup(c *exec.Cmd, end chan struct{}) {
	_ = syscall.Kill(-c.Process.Pid, syscall.SIGTERM)
	select {
	case <-end:
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		<-end
	}
}

// home brings the TV menu back.
func (k *kiosk) home() {
	if k.android {
		k.stopAndroid()
		return
	}
	k.stopApp()
}

// sendKey types a remote key into the app shown.
func (k *kiosk) sendKey(key string) {
	l := k.appInfo
	sym := tvapps.KeyFor(l, key)
	if sym == "" {
		return
	}
	if l.Kind == tvapps.KindAndroid {
		go runQuiet(nil, waydroid.KeyArgs(sym))
		return
	}
	if _, err := exec.LookPath("xdotool"); err != nil {
		if !k.warnedXdotool {
			slog.Warn("hdmi: xdotool is not installed: the remote cannot drive apps (install the TV remote and accessories component)")
			k.warnedXdotool = true
		}
		return
	}
	a, err := kioskAccount()
	if err != nil {
		return
	}
	c := k.asKiosk(a, []string{"xdotool", "key", "--clearmodifiers", sym})
	go func() { _ = c.Run() }()
}

// runQuiet runs a command with a timeout (as root, or as the account of
// cmd's credentials when c is given).
func runQuiet(c *exec.Cmd, args []string) error {
	if c == nil {
		c = exec.Command(args[0], args[1:]...)
		c.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
	}
	done := make(chan error, 1)
	if err := c.Start(); err != nil {
		return err
	}
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(60 * time.Second):
		_ = c.Process.Kill()
		return errors.New("timed out")
	}
}

// ---- Android (Waydroid, experimental) ----

// startAndroid stops the menu and Xorg, and runs Android full screen on
// the TV in a Wayland compositor, as the kiosk account.
func (k *kiosk) startAndroid(l tvapps.Launch) error {
	if _, err := exec.LookPath("waydroid"); err != nil {
		return errors.New("Android apps are not installed")
	}
	if !waydroid.Ready(waydroid.Checks(waydroid.System())) {
		return errors.New("Android apps are not ready on this NAS (see TV settings)")
	}
	if k.android {
		if l.Package != "" {
			go k.androidLaunch(l.Package)
		}
		return nil
	}
	a, err := kioskAccount()
	if err != nil {
		return err
	}
	k.stopApp()
	k.stop() // the menu and its Xorg: Android takes the screen
	k.android = true
	info := l
	k.appInfo = &info
	steps := waydroid.StartSteps()
	if err := runQuiet(nil, steps[0].Args); err != nil {
		k.stopAndroid()
		return fmt.Errorf("Waydroid's container did not start: %v", err)
	}
	seat := exec.Command(steps[1].Args[0], steps[1].Args[1:]...)
	seat.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := seat.Start(); err != nil {
		k.stopAndroid()
		return fmt.Errorf("seatd did not start: %v", err)
	}
	k.seatd, k.seatdEnd = seat, make(chan struct{}, 1)
	go func(c *exec.Cmd, ch chan struct{}) { _ = c.Wait(); ch <- struct{}{} }(seat, k.seatdEnd)
	time.Sleep(500 * time.Millisecond)
	xdg := "/run/strata-hdmi/xdg-kiosk"
	if err := os.MkdirAll(xdg, 0o700); err == nil {
		_ = os.Lchown(xdg, int(a.uid), int(a.gid))
	}
	cage := k.asKiosk(a, steps[2].Args, "XDG_RUNTIME_DIR="+xdg, "LIBSEAT_BACKEND=seatd")
	if err := cage.Start(); err != nil {
		k.stopAndroid()
		return fmt.Errorf("the Wayland compositor did not start: %v", err)
	}
	k.app, k.appEnd = cage, make(chan struct{}, 1)
	go func(c *exec.Cmd, ch chan struct{}) { _ = c.Wait(); ch <- struct{}{} }(cage, k.appEnd)
	slog.Info("hdmi: Android on the TV", "app", l.ID)
	go k.androidSession(a, xdg, l.Package)
	return nil
}

// androidSession waits for the Android session, installs the APKs waiting
// for it, saves the list of apps and opens the app asked for.
func (k *kiosk) androidSession(a account, xdg, pkg string) {
	env := []string{"XDG_RUNTIME_DIR=" + xdg, "WAYLAND_DISPLAY=wayland-0"}
	run := func(args []string) (string, error) {
		c := k.asKiosk(a, args, env...)
		var out strings.Builder
		c.Stdout = &out
		err := runQuiet(c, nil)
		return out.String(), err
	}
	ok := false
	for i := 0; i < 60; i++ {
		if out, _ := run([]string{"waydroid", "status"}); strings.Contains(out, "RUNNING") {
			ok = true
			break
		}
		time.Sleep(2 * time.Second)
	}
	if !ok {
		slog.Warn("hdmi: the Android session did not start")
		return
	}
	if ents, err := os.ReadDir(waydroid.QueueDir()); err == nil {
		for _, e := range ents {
			p := filepath.Join(waydroid.QueueDir(), e.Name())
			if !strings.HasSuffix(e.Name(), ".apk") || !e.Type().IsRegular() {
				continue
			}
			// The kiosk account reads the APK from a copy it owns.
			tmp := filepath.Join(xdg, "install.apk")
			if b, err := os.ReadFile(p); err == nil && writePrivate(tmp, b, int(a.uid), int(a.gid)) == nil {
				if _, err := run(waydroid.InstallArgs(tmp)); err != nil {
					slog.Warn("hdmi: APK not installed", "apk", e.Name(), "err", err)
				} else {
					slog.Info("hdmi: APK installed in Android", "apk", e.Name())
				}
				_ = os.Remove(tmp)
			}
			_ = os.Remove(p)
		}
	}
	// F-Droid updates its apps by itself (once; the user may change it).
	if _, err := os.Stat(waydroid.FDroidMarker()); err != nil {
		if runQuiet(nil, waydroid.FDroidAutoUpdateArgs()) == nil {
			_ = os.WriteFile(waydroid.FDroidMarker(), nil, 0o644)
			slog.Info("hdmi: F-Droid's automatic updates turned on")
		}
	}
	if out, err := run([]string{"waydroid", "app", "list"}); err == nil {
		_ = os.MkdirAll(waydroid.DataDir, 0o755)
		_ = os.WriteFile(waydroid.AppsFile(), []byte(out), 0o644)
	}
	if pkg != "" {
		_, _ = run(waydroid.LaunchArgs(pkg))
	}
}

func (k *kiosk) androidLaunch(pkg string) {
	a, err := kioskAccount()
	if err != nil {
		return
	}
	c := k.asKiosk(a, waydroid.LaunchArgs(pkg), "XDG_RUNTIME_DIR=/run/strata-hdmi/xdg-kiosk", "WAYLAND_DISPLAY=wayland-0")
	_ = runQuiet(c, nil)
}

// stopAndroid stops Android completely (nothing of it stays in memory);
// the loop then brings Xorg and the menu back.
func (k *kiosk) stopAndroid() {
	if a, err := kioskAccount(); err == nil {
		for _, st := range waydroid.StopSteps() {
			if st.Kiosk {
				_ = runQuiet(k.asKiosk(a, st.Args, "XDG_RUNTIME_DIR=/run/strata-hdmi/xdg-kiosk"), nil)
			}
		}
	}
	if k.app != nil {
		stopGroup(k.app, k.appEnd)
	}
	if k.seatd != nil {
		stopGroup(k.seatd, k.seatdEnd)
	}
	for _, st := range waydroid.StopSteps() {
		if !st.Kiosk {
			_ = runQuiet(nil, st.Args)
		}
	}
	k.app, k.appInfo, k.appEnd, k.seatd, k.seatdEnd, k.android = nil, nil, nil, nil, nil, false
	slog.Info("hdmi: Android stopped, back to the TV menu")
}
