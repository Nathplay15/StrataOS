// Package bluetooth pairs remotes, gamepads and keyboards with the NAS, so
// they drive the HDMI menu on the TV.
//
// It goes through bluetoothctl (BlueZ's own client, in the bluez package)
// rather than the org.bluez D-Bus API: pairing a keyboard needs an agent that
// shows the PIN to type, and bluetoothctl brings one ("agent
// KeyboardDisplay") that prints it, so no D-Bus library nor agent object is
// added to the daemon. Its output is read line by line, colors removed.
//
// Paired input devices are plain input devices (/dev/input/event*): the
// kiosk's X server takes the keyboards and remotes, and the kiosk browser
// reads gamepads with the Gamepad API (the kiosk account is in the input
// group), so nothing else is needed for them to reach the menu.
package bluetooth

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Tool is the command used (a variable so tests can use a fake one).
var Tool = "bluetoothctl"

// SysRoot lists the adapters the kernel knows (a variable for tests).
var SysRoot = "/sys/class/bluetooth"

// Installed reports whether BlueZ's client is present.
func Installed() bool {
	_, err := exec.LookPath(Tool)
	return err == nil
}

// HasAdapter reports whether the machine has a Bluetooth adapter (hciN).
func HasAdapter() bool {
	ents, err := os.ReadDir(SysRoot)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "hci") && !strings.Contains(e.Name(), ":") {
			return true
		}
	}
	return false
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]|\x01|\x02|\r`)

// clean removes the colors and prompts bluetoothctl adds to its lines.
func clean(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	// Interactive prompts: "[bluetooth]# ", "[Keyboard K380]# ".
	for {
		t := strings.TrimLeft(s, " ")
		if !strings.HasPrefix(t, "[") {
			return t
		}
		i := strings.Index(t, "]# ")
		j := strings.Index(t, "]> ")
		if i < 0 || (j >= 0 && j < i) {
			i = j
		}
		if i < 0 || strings.HasPrefix(t, "[agent]") || strings.HasPrefix(t, "[CHG]") || strings.HasPrefix(t, "[NEW]") || strings.HasPrefix(t, "[DEL]") {
			return t
		}
		s = t[i+3:]
	}
}

var runCmd = func(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, Tool, args...).CombinedOutput()
	return clean(string(out)), err
}

var macRe = regexp.MustCompile(`^([0-9A-F]{2}:){5}[0-9A-F]{2}$`)

// ValidMAC reports whether s is a device address as bluetoothctl prints it.
func ValidMAC(s string) bool { return macRe.MatchString(s) }

// Device is a Bluetooth device seen or paired by the NAS.
type Device struct {
	MAC       string `json:"mac"`
	Name      string `json:"name"`
	Type      string `json:"type"` // remote | gamepad | keyboard | mouse | audio | phone | other
	Paired    bool   `json:"paired"`
	Trusted   bool   `json:"trusted"`
	Connected bool   `json:"connected"`
}

// ParseDevices reads "Device <MAC> <name>" lines.
func ParseDevices(out string) []Device {
	var list []Device
	seen := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(clean(l))
		if len(f) < 2 || f[0] != "Device" || !ValidMAC(f[1]) || seen[f[1]] {
			continue
		}
		seen[f[1]] = true
		name := strings.Join(f[2:], " ")
		list = append(list, Device{MAC: f[1], Name: name})
	}
	return list
}

// ParseInfo fills d from the answer of "bluetoothctl info <MAC>".
func ParseInfo(d *Device, out string) {
	icon, appearance := "", ""
	for _, l := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(clean(l)), ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "Alias":
			if v != "" {
				d.Name = v
			}
		case "Name":
			if d.Name == "" || d.Name == strings.ReplaceAll(d.MAC, ":", "-") {
				d.Name = v
			}
		case "Icon":
			icon = v
		case "Appearance":
			appearance = strings.Fields(v + " ")[0]
		case "Paired":
			d.Paired = v == "yes"
		case "Trusted":
			d.Trusted = v == "yes"
		case "Connected":
			d.Connected = v == "yes"
		}
	}
	d.Type = deviceType(icon, appearance, d.Name)
}

// deviceType: the kind of device, from BlueZ's icon name, the GAP
// appearance (Bluetooth Low Energy) or, last, its name.
func deviceType(icon, appearance, name string) string {
	switch strings.ToLower(appearance) {
	case "0x0180", "0x0181":
		return "remote"
	case "0x03c1":
		return "keyboard"
	case "0x03c2":
		return "mouse"
	case "0x03c3", "0x03c4":
		return "gamepad"
	}
	switch {
	case icon == "input-gaming":
		return "gamepad"
	case icon == "input-keyboard":
		if strings.Contains(strings.ToLower(name), "remote") {
			return "remote"
		}
		return "keyboard"
	case icon == "input-mouse" || icon == "input-tablet":
		return "mouse"
	case strings.HasPrefix(icon, "audio-"):
		return "audio"
	case icon == "phone":
		return "phone"
	}
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "remote"):
		return "remote"
	case strings.Contains(n, "controller") || strings.Contains(n, "gamepad") || strings.Contains(n, "joy-con") || strings.Contains(n, "dualsense") || strings.Contains(n, "dualshock"):
		return "gamepad"
	case strings.Contains(n, "keyboard"):
		return "keyboard"
	}
	return "other"
}

// List returns the devices known to the adapter (paired ones and those
// found by the last scan), with their state. Paired devices come first.
func List(ctx context.Context) ([]Device, error) {
	out, err := runCmd(ctx, "devices")
	if err != nil {
		return nil, fmt.Errorf("bluetoothctl devices: %v", err)
	}
	list := ParseDevices(out)
	for i := range list {
		if info, err := runCmd(ctx, "info", list[i].MAC); err == nil {
			ParseInfo(&list[i], info)
		}
	}
	sort.SliceStable(list, func(a, b int) bool {
		if list[a].Paired != list[b].Paired {
			return list[a].Paired
		}
		return strings.ToLower(list[a].Name) < strings.ToLower(list[b].Name)
	})
	return list, nil
}

// Scan powers the adapter on and looks for devices during d.
func Scan(ctx context.Context, d time.Duration) error {
	if _, err := runCmd(ctx, "power", "on"); err != nil {
		return fmt.Errorf("the Bluetooth adapter cannot be switched on: %v", err)
	}
	secs := fmt.Sprint(int(d.Seconds()))
	_, err := runCmd(ctx, "--timeout", secs, "scan", "on")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// The scan ends with its timeout: bluetoothctl's exit status says nothing.
	_ = err
	return nil
}

// Remove forgets a device (unpaired and disconnected).
func Remove(ctx context.Context, mac string) error {
	if !ValidMAC(mac) {
		return errors.New("invalid device address")
	}
	out, err := runCmd(ctx, "remove", mac)
	if err != nil || strings.Contains(out, "not available") || strings.Contains(out, "Failed") {
		return fmt.Errorf("the device could not be removed: %s", strings.TrimSpace(out))
	}
	return nil
}

// PairState is the progress of a pairing.
type PairState struct {
	MAC   string `json:"mac"`
	State string `json:"state"` // pairing | pin | connected | failed
	// PIN: the code to type on the keyboard, then Enter (or to check on a
	// device with a screen).
	PIN   string `json:"pin,omitempty"`
	Error string `json:"error,omitempty"`
}

var (
	passkeyRe = regexp.MustCompile(`(?i)\[agent\].*(?:passkey|pin code)[^0-9]*([0-9]{4,6})`)
	confirmRe = regexp.MustCompile(`(?i)\[agent\].*confirm passkey`)
	pinAskRe  = regexp.MustCompile(`(?i)\[agent\].*enter pin code`)
	failRe    = regexp.MustCompile(`(?i)failed to (pair|connect)|not available|authentication (failed|rejected|canceled)`)
)

// newPIN is the code offered to legacy keyboards that ask for one (a
// variable so tests are reproducible).
var newPIN = func() string { return fmt.Sprintf("%06d", time.Now().UnixNano()%1000000) }

// Pair pairs, trusts and connects a device through an interactive
// bluetoothctl with a KeyboardDisplay agent: a PIN to type is reported to
// update, a passkey to confirm is accepted (the device shows it too). It
// returns once the device is connected, or the error.
func Pair(ctx context.Context, mac string, update func(PairState)) error {
	if !ValidMAC(mac) {
		return errors.New("invalid device address")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, Tool)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return err
	}
	var mu sync.Mutex
	send := func(line string) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = io.WriteString(in, line+"\n")
	}
	done := make(chan error, 1)
	go func() {
		done <- pairDialog(pr, mac, send, update)
		_, _ = io.Copy(io.Discard, pr) // the rest of the session
	}()
	send("agent KeyboardDisplay")
	send("default-agent")
	send("pair " + mac)
	var res error
	select {
	case res = <-done:
	case <-ctx.Done():
		res = errors.New("the device did not answer in time: put it in pairing mode and try again")
	}
	send("quit")
	_ = in.Close()
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); _ = pw.Close(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		<-ended
	}
	return res
}

// pairDialog follows the output of the pairing session and answers the
// agent: it trusts and connects the device once paired.
func pairDialog(r io.Reader, mac string, send func(string), update func(PairState)) error {
	update(PairState{MAC: mac, State: "pairing"})
	sc := bufio.NewScanner(r)
	paired := false
	for sc.Scan() {
		l := clean(sc.Text())
		switch {
		case pinAskRe.MatchString(l):
			// A legacy keyboard: the NAS chooses the PIN, typed on it.
			pin := newPIN()
			update(PairState{MAC: mac, State: "pin", PIN: pin})
			send(pin)
		case confirmRe.MatchString(l):
			if m := passkeyRe.FindStringSubmatch(l); m != nil {
				update(PairState{MAC: mac, State: "pin", PIN: m[1]})
			}
			send("yes")
		case passkeyRe.MatchString(l):
			update(PairState{MAC: mac, State: "pin", PIN: passkeyRe.FindStringSubmatch(l)[1]})
		case strings.Contains(l, "Pairing successful") || (!paired && strings.Contains(l, "AlreadyExists")):
			paired = true
			send("trust " + mac)
			send("connect " + mac)
		case paired && strings.Contains(l, "Connection successful"):
			update(PairState{MAC: mac, State: "connected"})
			return nil
		case failRe.MatchString(l):
			msg := strings.TrimSpace(l)
			update(PairState{MAC: mac, State: "failed", Error: msg})
			return errors.New(msg)
		}
	}
	return errors.New("bluetoothctl stopped before the device was connected")
}

// Adapters lists the adapter names (hci0…), for the status.
func Adapters() []string {
	var out []string
	ents, _ := os.ReadDir(SysRoot)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "hci") && !strings.Contains(e.Name(), ":") {
			out = append(out, filepath.Base(e.Name()))
		}
	}
	return out
}
