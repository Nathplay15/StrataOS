package cec

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakeRun records the commands and answers the physical address query.
func fakeRun(t *testing.T, phys string) *[][]string {
	t.Helper()
	var calls [][]string
	old := run
	run = func(_ context.Context, args ...string) (string, error) {
		calls = append(calls, args)
		if len(args) >= 4 && args[2] == "-s" && args[3] == "-x" {
			return phys + "\n", nil
		}
		return "", nil
	}
	t.Cleanup(func() { run = old })
	return &calls
}

func TestKeyMapping(t *testing.T) {
	for code, want := range map[byte]string{
		0x00: "ok", 0x01: "up", 0x02: "down", 0x03: "left", 0x04: "right", 0x0d: "back",
		0x20: "0", 0x29: "9", 0x44: "play", 0x46: "pause", 0x45: "stop", 0x61: "playpause",
		0x4b: "next", 0x4c: "prev", 0x09: "home",
		0x40: "", // Power: not for the menu
		0x6b: "", // Power Toggle
	} {
		if got := Key(code); got != want {
			t.Errorf("0x%02x: %q, want %q", code, got, want)
		}
	}
}

func TestMonitor(t *testing.T) {
	out := strings.Join([]string{
		"Monitor All mode is not supported, falling back to regular monitoring",
		"",
		"Received from TV to Playback Device 1 (0 to 4): USER_CONTROL_PRESSED (0x44):",
		"\tui-cmd: up (0x01)",
		"Received from TV to Playback Device 1 (0 to 4): USER_CONTROL_RELEASED (0x45)",
		"Received from TV to Playback Device 1 (0 to 4): USER_CONTROL_PRESSED (0x44):",
		"\tui-cmd: select (0x00)",
		"Received from TV to Playback Device 1 (0 to 4): USER_CONTROL_PRESSED (0x44):",
		"\tui-cmd: exit (0x0d)",
		"Received from TV to all (0 to 15): STANDBY (0x36)",
		"Received from TV to Playback Device 1 (0 to 4): USER_CONTROL_PRESSED (0x44):",
		"\tui-cmd: power (0x40)", // not a menu key
		"Received from TV to Playback Device 1 (0 to 4): USER_CONTROL_PRESSED (0x44): ui-cmd: pause-play-function (0x61)",
		"Received from TV to Playback Device 1 (0 to 4): USER_CONTROL_PRESSED (0x44):",
		"Received from TV to Playback Device 1 (0 to 4): GIVE_OSD_NAME (0x46)",
		"\tui-cmd: down (0x02)", // belongs to no key press any more
	}, "\n")
	var got []string
	if err := Monitor(strings.NewReader(out), func(k string) { got = append(got, k) }); err != nil {
		t.Fatal(err)
	}
	if want := []string{"up", "ok", "back", "playpause"}; !reflect.DeepEqual(got, want) {
		t.Errorf("keys %v, want %v", got, want)
	}
}

func TestParsePhysAddr(t *testing.T) {
	for in, want := range map[string]string{
		"1.0.0.0\n":                        "1.0.0.0",
		"\tPhysical Address     : 2.1.0.0": "2.1.0.0",
		"f.f.f.f\n":                        "", // no TV
		"":                                 "",
		"Driver Info:\n\tDriver Name : vc4_hdmi\n\tPhysical Address : 3.0.0.0\n": "3.0.0.0",
	} {
		if got := ParsePhysAddr(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestCommands(t *testing.T) {
	calls := fakeRun(t, "1.0.0.0")
	ctx := context.Background()
	if err := Configure(ctx, "/dev/cec0"); err != nil {
		t.Fatal(err)
	}
	if err := Wake(ctx, "/dev/cec0"); err != nil {
		t.Fatal(err)
	}
	if err := Standby(ctx, "/dev/cec0"); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"-d", "/dev/cec0", "--playback", "--osd-name", "StrataOS", "--no-rc-passthrough"},
		{"-d", "/dev/cec0", "-s", "-x"},
		{"-d", "/dev/cec0", "--to", "0", "--image-view-on"},
		{"-d", "/dev/cec0", "--to", "0", "--active-source", "phys-addr=1.0.0.0"},
		{"-d", "/dev/cec0", "--to", "0", "--standby"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Errorf("commands:\n%v\nwant\n%v", *calls, want)
	}
}

func TestWakeWithoutTV(t *testing.T) {
	calls := fakeRun(t, "f.f.f.f")
	if err := Wake(context.Background(), "/dev/cec1"); err == nil {
		t.Fatal("wake without a TV should fail")
	}
	for _, c := range *calls {
		if strings.Contains(strings.Join(c, " "), "image-view-on") {
			t.Errorf("message sent without a TV: %v", c)
		}
	}
}

func TestDevices(t *testing.T) {
	dir := t.TempDir()
	old := DevGlob
	DevGlob = filepath.Join(dir, "cec*")
	t.Cleanup(func() { DevGlob = old })
	if d := Devices(); len(d) != 0 {
		t.Errorf("no adapter: %v", d)
	}
	for _, n := range []string{"cec1", "cec0"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o600)
	}
	if d := Devices(); len(d) != 2 || filepath.Base(d[0]) != "cec0" {
		t.Errorf("devices: %v", d)
	}
}

// Back held down: the TV resends the press; after LongPress it becomes
// Home once (most remotes do not forward their Home key). Arrows held
// down repeat; a release starts a new press.
func TestMonitorLongPress(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	ticks := []time.Duration{0, 500 * time.Millisecond, 1000 * time.Millisecond, 1600 * time.Millisecond, 2100 * time.Millisecond, // back held
		2200 * time.Millisecond, 2300 * time.Millisecond, // up, up (held)
		3000 * time.Millisecond, 3200 * time.Millisecond} // back, released, back
	i := 0
	old := now
	now = func() time.Time { d := ticks[i]; i++; return t0.Add(d) }
	t.Cleanup(func() { now = old })
	press := func(cmd string) string {
		return "Received from TV to Playback Device 1 (0 to 4): USER_CONTROL_PRESSED (0x44):\n\tui-cmd: " + cmd
	}
	rel := "Received from TV to Playback Device 1 (0 to 4): USER_CONTROL_RELEASED (0x45)"
	out := strings.Join([]string{
		press("exit (0x0d)"), press("exit (0x0d)"), press("exit (0x0d)"), press("exit (0x0d)"), press("exit (0x0d)"), rel,
		press("up (0x01)"), press("up (0x01)"), rel,
		press("exit (0x0d)"), rel, press("exit (0x0d)"), rel,
	}, "\n")
	var got []string
	if err := Monitor(strings.NewReader(out), func(k string) { got = append(got, k) }); err != nil {
		t.Fatal(err)
	}
	if want := []string{"back", "home", "up", "up", "back", "back"}; !reflect.DeepEqual(got, want) {
		t.Errorf("keys %v, want %v", got, want)
	}
}

func TestVolume(t *testing.T) {
	calls := fakeRun(t, "1.0.0.0")
	if err := Volume(context.Background(), "/dev/cec0", "volumeup"); err != nil {
		t.Fatal(err)
	}
	if err := Volume(context.Background(), "/dev/cec0", "mute"); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"-d", "/dev/cec0", "--to", "0", "--user-control-pressed", "ui-cmd=volume-up"},
		{"-d", "/dev/cec0", "--to", "0", "--user-control-released"},
		{"-d", "/dev/cec0", "--to", "0", "--user-control-pressed", "ui-cmd=mute"},
		{"-d", "/dev/cec0", "--to", "0", "--user-control-released"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Errorf("commands:\n%v\nwant\n%v", *calls, want)
	}
	if err := Volume(context.Background(), "/dev/cec0", "up"); err == nil || len(*calls) != 4 {
		t.Errorf("not a volume key: %v, %d commands", err, len(*calls))
	}
}
