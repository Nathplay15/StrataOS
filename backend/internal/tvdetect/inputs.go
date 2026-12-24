// Package tvdetect finds what drives the TV menu (0.21): the input devices
// plugged into the NAS — infrared receivers and their remotes, USB and
// Bluetooth remotes, keyboards, gamepads — and reads the keys of the
// remotes itself, with one key map for all of them, so the menu understands
// keys that a browser never receives (OK, the digits of a remote…).
package tvdetect

import (
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// ProcDevices lists the input devices (a variable so tests use a fixture).
var ProcDevices = "/proc/bus/input/devices"

// SysRoot is where /sys/class/rc and /sys/devices are read from (tests).
var SysRoot = "/sys"

// DevRoot is where the event nodes are (tests).
var DevRoot = "/dev/input"

// Kinds of devices.
const (
	KindIR       = "ir"       // an infrared receiver (its remote talks to it)
	KindRemote   = "remote"   // a USB or Bluetooth remote
	KindKeyboard = "keyboard" // a keyboard (or the keyboard part of an air mouse)
	KindGamepad  = "gamepad"
	KindMouse    = "mouse"
	KindOther    = "other" // power button, lid, sound card jacks…
)

// Connections.
const (
	BusUSB       = "usb"
	BusBluetooth = "bluetooth"
	BusIR        = "ir"
	BusOther     = "other"
)

// Device is one input device.
type Device struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Bus   string `json:"bus"`
	Event string `json:"-"` // its event node, e.g. "event5"
	// Keymap: for an infrared receiver, the key map the kernel uses for
	// its remote (e.g. "rc-rc6-mce").
	Keymap string `json:"keymap,omitempty"`
	// Protocols the infrared receiver decodes ("rc-6", "nec"…).
	Protocols []string `json:"protocols,omitempty"`
	sysfs     string
	keys      map[int]bool
	rel       bool
	handlers  []string
	bus       uint64
}

// Some Linux key codes (linux/input-event-codes.h).
const (
	keyEsc        = 1
	keyBackspace  = 14
	keyQ          = 16
	keyP          = 25
	keyEnter      = 28
	keyA          = 30
	keyL          = 38
	keyZ          = 44
	keyM          = 50
	keyHome       = 102
	keyUp         = 103
	keyLeft       = 105
	keyRight      = 106
	keyDown       = 108
	keyMute       = 113
	keyVolumeDown = 114
	keyVolumeUp   = 115
	keyMenu       = 139
	keyBack       = 158
	keyHomepage   = 172
	keyPlayPause  = 164
	keyOK         = 0x160
	keySelect     = 0x161
	btnSouth      = 0x130 // BTN_A / BTN_GAMEPAD
	btnJoystick   = 0x120 // BTN_TRIGGER
)

// ParseDevices reads /proc/bus/input/devices. wordBits is the size of the
// kernel's long (64 on amd64 and arm64).
func ParseDevices(text string, wordBits int) []Device {
	var out []Device
	var d *Device
	flush := func() {
		if d != nil && d.Event != "" {
			d.classify()
			out = append(out, *d)
		}
		d = nil
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			flush()
			continue
		}
		if d == nil {
			d = &Device{keys: map[int]bool{}}
		}
		switch {
		case strings.HasPrefix(line, "I: "):
			for _, f := range strings.Fields(line[3:]) {
				if v, ok := strings.CutPrefix(f, "Bus="); ok {
					d.bus, _ = strconv.ParseUint(v, 16, 16)
				}
			}
		case strings.HasPrefix(line, "N: Name="):
			d.Name = strings.Trim(strings.TrimPrefix(line, "N: Name="), `"`)
		case strings.HasPrefix(line, "S: Sysfs="):
			d.sysfs = strings.TrimPrefix(line, "S: Sysfs=")
		case strings.HasPrefix(line, "H: Handlers="):
			d.handlers = strings.Fields(strings.TrimPrefix(line, "H: Handlers="))
			for _, h := range d.handlers {
				if strings.HasPrefix(h, "event") {
					d.Event = h
				}
			}
		case strings.HasPrefix(line, "B: KEY="):
			for _, k := range bitmap(strings.TrimPrefix(line, "B: KEY="), wordBits) {
				d.keys[k] = true
			}
		case strings.HasPrefix(line, "B: REL="):
			d.rel = len(bitmap(strings.TrimPrefix(line, "B: REL="), wordBits)) > 0
		}
	}
	flush()
	return out
}

// bitmap reads a kernel bitmap ("hex words, highest first") into bit numbers.
func bitmap(s string, wordBits int) []int {
	words := strings.Fields(s)
	var out []int
	for i := range words {
		w, err := strconv.ParseUint(words[len(words)-1-i], 16, 64)
		if err != nil {
			continue
		}
		for w != 0 {
			b := bits.TrailingZeros64(w)
			out = append(out, i*wordBits+b)
			w &^= 1 << b
		}
	}
	return out
}

func (d *Device) has(codes ...int) bool {
	for _, c := range codes {
		if d.keys[c] {
			return true
		}
	}
	return false
}

// letters: a whole row of letter keys (a keyboard, not a remote with a few).
func (d *Device) letters() bool {
	n := 0
	for _, r := range [][2]int{{keyQ, keyP}, {keyA, keyL}, {keyZ, keyM}} {
		for k := r[0]; k <= r[1]; k++ {
			if d.keys[k] {
				n++
			}
		}
	}
	return n >= 20
}

func (d *Device) classify() {
	switch d.bus {
	case 0x03:
		d.Bus = BusUSB
	case 0x05:
		d.Bus = BusBluetooth
	default:
		d.Bus = BusOther
	}
	name := strings.ToLower(d.Name)
	ir := strings.Contains(d.sysfs, "/rc/rc")
	switch {
	case strings.Contains(name, "cec") || strings.Contains(name, "hdmi"):
		// The HDMI-CEC adapter: its keys are read from the CEC messages
		// (package cec), and sound card HDMI jacks are no remotes.
		d.Kind = KindOther
	case slices.ContainsFunc(d.handlers, func(h string) bool { return strings.HasPrefix(h, "js") }) || d.has(btnSouth, btnJoystick):
		d.Kind = KindGamepad
	case ir:
		d.Kind, d.Bus = KindIR, BusIR
	case d.letters():
		d.Kind = KindKeyboard
	case d.rel:
		d.Kind = KindMouse
	case (d.Bus == BusUSB || d.Bus == BusBluetooth) && d.remoteKeys():
		d.Kind = KindRemote
	default:
		d.Kind = KindOther
	}
}

// remoteKeys: the keys of a remote — arrows with OK, or Back/Home, or the
// media keys of a remote's second node.
func (d *Device) remoteKeys() bool {
	arrows := d.has(keyUp) && d.has(keyDown) && d.has(keyLeft) && d.has(keyRight)
	if arrows && d.has(keyOK, keySelect, keyEnter) {
		return true
	}
	if d.has(keyBack, keyHomepage, keyOK, keySelect) {
		return true
	}
	n := 0
	for _, k := range []int{keyPlayPause, keyVolumeUp, keyVolumeDown, keyMute, keyMenu} {
		if d.keys[k] {
			n++
		}
	}
	return n >= 3
}

// Drives: the device drives the TV menu through this package (its keys are
// read and translated here; the browser does not see them).
func (d Device) Drives() bool { return d.Kind == KindIR || d.Kind == KindRemote }

// List reads the input devices of the machine, with the key map of the
// infrared receivers.
func List() []Device {
	b, err := os.ReadFile(ProcDevices)
	if err != nil {
		return nil
	}
	list := ParseDevices(string(b), strconv.IntSize)
	for i := range list {
		if list[i].Kind == KindIR {
			list[i].Keymap, list[i].Protocols = rcInfo(list[i].sysfs)
		}
	}
	return list
}

// rcInfo reads the key map and the enabled protocols of the receiver the
// input device belongs to (/sys/devices/…/rc/rcN/input…).
func rcInfo(sysfs string) (string, []string) {
	i := strings.Index(sysfs, "/rc/rc")
	if i < 0 {
		return "", nil
	}
	rest := sysfs[i+len("/rc/"):]
	if j := strings.IndexByte(rest, '/'); j >= 0 {
		rest = rest[:j]
	}
	dir := filepath.Join(SysRoot, filepath.FromSlash(sysfs[:i]), "rc", rest)
	keymap := ""
	if b, err := os.ReadFile(filepath.Join(dir, "uevent")); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "NAME="); ok {
				keymap = strings.TrimSpace(v)
			}
		}
	}
	var protos []string
	if b, err := os.ReadFile(filepath.Join(dir, "protocols")); err == nil {
		// "[rc-5] nec [rc-6] …": the enabled ones are in brackets.
		for _, f := range strings.Fields(string(b)) {
			if strings.HasPrefix(f, "[") && strings.HasSuffix(f, "]") {
				protos = append(protos, strings.Trim(f, "[]"))
			}
		}
	}
	return keymap, protos
}

// Summary is what the TV settings show.
type Summary struct {
	Remotes   []Device `json:"remotes"`
	Keyboards []Device `json:"keyboards"`
	Gamepads  []Device `json:"gamepads"`
}

// Summarize sorts the devices for the settings (mice and others left out).
func Summarize(list []Device) Summary {
	s := Summary{Remotes: []Device{}, Keyboards: []Device{}, Gamepads: []Device{}}
	seen := map[string]bool{}
	for _, d := range list {
		// A remote often shows as several nodes with one name: once.
		k := d.Kind + "\x00" + d.Name
		if seen[k] {
			continue
		}
		seen[k] = true
		switch d.Kind {
		case KindIR, KindRemote:
			s.Remotes = append(s.Remotes, d)
		case KindKeyboard:
			s.Keyboards = append(s.Keyboards, d)
		case KindGamepad:
			s.Gamepads = append(s.Gamepads, d)
		}
	}
	return s
}
