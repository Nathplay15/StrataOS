// Package cec talks HDMI-CEC with the TV the NAS is plugged into: the keys
// of the TV's own remote drive the HDMI menu, and the NAS can switch the TV
// on (Image View On + Active Source) or put it in standby.
//
// It uses the kernel CEC framework (/dev/cecN) through cec-ctl, from the
// Debian package v4l-utils. That framework is what both kinds of NAS have:
// the Raspberry Pi's HDMI ports (vc4 driver), USB adapters (Pulse-Eight,
// RainShadow: kernel drivers pulse8-cec, rainshadow-cec) and DisplayPort
// CEC tunnelling (drm_dp_aux_cec) all appear as /dev/cecN. libcec's
// cec-client would add a second stack (libcec, libp8-platform) that, on the
// Raspberry Pi with the KMS driver, goes through the same kernel device
// anyway.
//
// The adapter is set up as a playback device without the kernel's remote
// control passthrough: the keys are read from the CEC messages here and
// sent to the menu like the phone remote's, instead of reaching the kiosk
// browser as keyboard events with a keymap that differs between TVs.
package cec

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Tool is the command used (a variable so tests can use a fake one).
var Tool = "cec-ctl"

// DevGlob finds the CEC adapters (a variable for tests).
var DevGlob = "/dev/cec*"

// OSDName is the name the TV shows for the NAS input (14 characters at most).
const OSDName = "StrataOS"

// Installed reports whether cec-ctl is present.
func Installed() bool {
	_, err := exec.LookPath(Tool)
	return err == nil
}

// Devices lists the CEC adapters of the machine, sorted.
func Devices() []string {
	m, _ := filepath.Glob(DevGlob)
	sort.Strings(m)
	return m
}

// run executes the tool and returns its output (a variable for tests).
var run = func(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, Tool, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %v: %s", Tool, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// ConfigureArgs: the adapter as a playback device named StrataOS, keys left
// to this package (no passthrough to the kernel input layer).
func ConfigureArgs(dev string) []string {
	return []string{"-d", dev, "--playback", "--osd-name", OSDName, "--no-rc-passthrough"}
}

// Configure claims a logical address on the CEC bus of dev.
func Configure(ctx context.Context, dev string) error {
	_, err := run(ctx, ConfigureArgs(dev)...)
	return err
}

var physRe = regexp.MustCompile(`\b([0-9a-fA-F])\.([0-9a-fA-F])\.([0-9a-fA-F])\.([0-9a-fA-F])\b`)

// ParsePhysAddr reads the physical address printed by cec-ctl -x ("" when
// there is none or it is invalid: f.f.f.f, no TV on that port).
func ParsePhysAddr(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if m := physRe.FindString(l); m != "" {
			if strings.EqualFold(m, "f.f.f.f") {
				return ""
			}
			return strings.ToLower(m)
		}
	}
	return ""
}

// PhysAddr returns the physical address of the adapter ("" without a TV).
func PhysAddr(ctx context.Context, dev string) string {
	out, err := run(ctx, "-d", dev, "-s", "-x")
	if err != nil {
		return ""
	}
	return ParsePhysAddr(out)
}

// WakeArgs are the two messages that switch the TV on and to the NAS input.
func WakeArgs(dev, phys string) [][]string {
	return [][]string{
		{"-d", dev, "--to", "0", "--image-view-on"},
		{"-d", dev, "--to", "0", "--active-source", "phys-addr=" + phys},
	}
}

// Wake switches the TV on and to the NAS input.
func Wake(ctx context.Context, dev string) error {
	phys := PhysAddr(ctx, dev)
	if phys == "" {
		return errors.New("no TV answers on the HDMI-CEC bus")
	}
	for _, a := range WakeArgs(dev, phys) {
		if _, err := run(ctx, a...); err != nil {
			return err
		}
	}
	return nil
}

// StandbyArgs puts the TV in standby.
func StandbyArgs(dev string) []string { return []string{"-d", dev, "--to", "0", "--standby"} }

// Standby puts the TV in standby.
func Standby(ctx context.Context, dev string) error {
	_, err := run(ctx, StandbyArgs(dev)...)
	return err
}

// VolumeArgs press and release a volume key of the TV's remote (key:
// volumeup, volumedown or mute); "" when key is not one. The TV passes it
// to its sound bar or amplifier when one is in use (HDMI ARC).
func VolumeArgs(dev, key string) [][]string {
	cmd := map[string]string{"volumeup": "volume-up", "volumedown": "volume-down", "mute": "mute"}[key]
	if cmd == "" {
		return nil
	}
	return [][]string{
		{"-d", dev, "--to", "0", "--user-control-pressed", "ui-cmd=" + cmd},
		{"-d", dev, "--to", "0", "--user-control-released"},
	}
}

// Volume sends a volume key to the TV.
func Volume(ctx context.Context, dev, key string) error {
	args := VolumeArgs(dev, key)
	if args == nil {
		return errors.New("not a volume key")
	}
	for _, a := range args {
		if _, err := run(ctx, a...); err != nil {
			return err
		}
	}
	return nil
}

// keys maps the CEC user control codes (CEC 1.4/2.0, "UI command") to the
// keys of the TV menu (the ones the phone remote sends).
var keys = map[byte]string{
	0x00: "ok", // Select
	0x01: "up",
	0x02: "down",
	0x03: "left",
	0x04: "right",
	0x09: "home", // Root Menu
	0x0a: "home", // Setup Menu
	0x0b: "home", // Contents Menu
	0x0d: "back", // Exit (the Back key of most remotes)
	0x20: "0", 0x21: "1", 0x22: "2", 0x23: "3", 0x24: "4",
	0x25: "5", 0x26: "6", 0x27: "7", 0x28: "8", 0x29: "9",
	0x2b: "ok", // Enter
	0x44: "play",
	0x45: "stop",
	0x46: "pause",
	0x48: "rewind",
	0x49: "forward",
	0x4b: "next",      // Forward (skip)
	0x4c: "prev",      // Backward (skip)
	0x60: "play",      // Play Function
	0x61: "playpause", // Pause-Play Function
	0x64: "stop",      // Stop Function
	0x91: "back",      // Back (some remotes)
}

// Key returns the menu key of a CEC user control code ("" if none).
func Key(code byte) string { return keys[code] }

var uiCmdRe = regexp.MustCompile(`ui-cmd:.*\(0x([0-9a-fA-F]{1,2})\)`)

// LongPress is how long Back is held before it becomes Home: most TV
// remotes do not forward their Home key over HDMI-CEC, so holding Back
// always brings the TV menu back, even from inside an app.
const LongPress = 1500 * time.Millisecond

// now is the clock of Monitor (a variable for tests).
var now = time.Now

// Monitor reads the output of "cec-ctl --monitor" and calls key for each
// remote key pressed (USER_CONTROL_PRESSED, whose next line holds
// "ui-cmd: <name> (0x<code>)"). A key held down repeats (the TV resends
// the press until USER_CONTROL_RELEASED), except Back: held LongPress, it
// sends "home" once. Other messages are ignored.
func Monitor(r io.Reader, key func(string)) error {
	sc := bufio.NewScanner(r)
	pressed := false
	h := &held{}
	for sc.Scan() {
		l := sc.Text()
		if strings.Contains(l, "USER_CONTROL_RELEASED") {
			h.released = true
			pressed = false
			continue
		}
		if strings.Contains(l, "USER_CONTROL_PRESSED") {
			pressed = true
			// Some versions print the operand on the same line.
			if m := uiCmdRe.FindStringSubmatch(l); m != nil {
				h.press(m[1], key)
				pressed = false
			}
			continue
		}
		if !pressed {
			continue
		}
		if m := uiCmdRe.FindStringSubmatch(l); m != nil {
			h.press(m[1], key)
			pressed = false
			continue
		}
		// The operands are indented: a line that is not ends the message.
		if !strings.HasPrefix(l, "\t") && !strings.HasPrefix(l, " ") {
			pressed = false
		}
	}
	return sc.Err()
}

// held follows the key held down, for the long press of Back.
type held struct {
	code     byte
	since    time.Time
	released bool
	homeSent bool
	any      bool
}

func (h *held) press(hex string, key func(string)) {
	n, err := strconv.ParseUint(hex, 16, 8)
	if err != nil {
		return
	}
	code, t := byte(n), now()
	k := Key(code)
	repeat := h.any && code == h.code && !h.released
	if !repeat {
		h.code, h.since, h.released, h.homeSent, h.any = code, t, false, false, true
	}
	if k == "" {
		return
	}
	if repeat && k == "back" {
		if !h.homeSent && t.Sub(h.since) >= LongPress {
			h.homeSent = true
			key("home")
		}
		return
	}
	key(k)
}

// Listen runs "cec-ctl --monitor" on dev until ctx ends and calls key for
// each remote key (a variable so tests can feed it).
var Listen = func(ctx context.Context, dev string, key func(string)) error {
	cmd := exec.CommandContext(ctx, Tool, "-d", dev, "--monitor")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	merr := Monitor(out, key)
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return nil
	}
	return errors.Join(merr, werr)
}
