package tvdetect

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A machine with a keyboard, its media keys node, a power button, an MCE
// infrared receiver, a Bluetooth remote, a gamepad, a mouse and a CEC
// adapter (64-bit bitmaps).
const devices = `I: Bus=0011 Vendor=0001 Product=0001 Version=ab83
N: Name="AT Translated Set 2 keyboard"
P: Phys=isa0060/serio0/input0
S: Sysfs=/devices/platform/i8042/serio0/input/input0
H: Handlers=sysrq kbd leds event0
B: EV=120013
B: KEY=402000002 3803078f800d001 feffffdfffefffff fffffffffffffffe

I: Bus=0003 Vendor=046d Product=c52b Version=0111
N: Name="Logitech USB Receiver Consumer Control"
S: Sysfs=/devices/pci0000:00/usb1/1-1/input/input7
H: Handlers=kbd event7
B: EV=1f
B: KEY=300ff 0 0 483ffff17aff32d bfd4444600000000 1 130ff38b17d000 677bfad9415fed 9ed68000004400 10000002

I: Bus=0019 Vendor=0000 Product=0001 Version=0000
N: Name="Power Button"
S: Sysfs=/devices/LNXSYSTM:00/LNXPWRBN:00/input/input1
H: Handlers=kbd event1
B: EV=3
B: KEY=10000000000000 0

I: Bus=0003 Vendor=0471 Product=0815 Version=0000
N: Name="Media Center Ed. eHome Infrared Remote Transceiver (0471:0815)"
S: Sysfs=/devices/pci0000:00/usb1/1-2/1-2:1.0/rc/rc0/input9
H: Handlers=kbd event9
B: EV=100013
B: KEY=fff 0 0 0 0 0 0 0

I: Bus=0005 Vendor=1d5a Product=c081 Version=0100
N: Name="BT Remote"
S: Sysfs=/devices/virtual/misc/uhid/0005:1D5A:C081.0003/input/input12
H: Handlers=kbd event12
B: EV=13
B: KEY=100000000 0 0 100040000000 168000000000 0

I: Bus=0005 Vendor=054c Product=09cc Version=8100
N: Name="Wireless Controller"
S: Sysfs=/devices/virtual/misc/uhid/0005:054C:09CC.0004/input/input13
H: Handlers=event13 js0
B: EV=1b
B: KEY=7fdb000000000000 0 0 0 0

I: Bus=0003 Vendor=046d Product=c077 Version=0111
N: Name="Logitech USB Optical Mouse"
S: Sysfs=/devices/pci0000:00/usb1/1-3/input/input14
H: Handlers=mouse0 event14
B: EV=17
B: KEY=70000 0 0 0 0
B: REL=903

I: Bus=0003 Vendor=2548 Product=1002 Version=0001
N: Name="Pulse-Eight CEC Adapter"
S: Sysfs=/devices/pci0000:00/usb1/1-4/rc/rc1/input15
H: Handlers=kbd event15
B: EV=13
B: KEY=1 0 0 0 0 0

I: Bus=0003 Vendor=0000 Product=0000 Version=0000
N: Name="No event node"
H: Handlers=kbd
`

func TestParseDevices(t *testing.T) {
	list := ParseDevices(devices, 64)
	kinds := map[string]string{}
	for _, d := range list {
		kinds[d.Name] = d.Kind + "/" + d.Bus + "/" + d.Event
	}
	want := map[string]string{
		"AT Translated Set 2 keyboard":                                   "keyboard/other/event0",
		"Logitech USB Receiver Consumer Control":                         "remote/usb/event7",
		"Power Button":                                                   "other/other/event1",
		"Media Center Ed. eHome Infrared Remote Transceiver (0471:0815)": "ir/ir/event9",
		"Wireless Controller":                                            "gamepad/bluetooth/event13",
		"Logitech USB Optical Mouse":                                     "mouse/usb/event14",
		"Pulse-Eight CEC Adapter":                                        "other/usb/event15",
	}
	for n, k := range want {
		if kinds[n] != k {
			t.Errorf("%s: %q, want %q", n, kinds[n], k)
		}
	}
	// The Bluetooth remote: Back (158) and Home page (172) on word 2, OK
	// (0x160) on word 5.
	if kinds["BT Remote"] != "remote/bluetooth/event12" {
		t.Errorf("BT Remote: %q", kinds["BT Remote"])
	}
	if _, ok := kinds["No event node"]; ok {
		t.Error("a device without an event node is listed")
	}
	s := Summarize(append(list, list...))
	if len(s.Remotes) != 3 || len(s.Keyboards) != 1 || len(s.Gamepads) != 1 {
		t.Errorf("summary: %+v", s)
	}
	for _, d := range list {
		if d.Drives() != (d.Kind == KindIR || d.Kind == KindRemote) {
			t.Error("Drives")
		}
	}
}

func TestBitmap(t *testing.T) {
	if got := bitmap("1 3", 64); !slices.Equal(got, []int{0, 1, 64}) {
		t.Errorf("64-bit: %v", got)
	}
	if got := bitmap("1 80000000", 32); !slices.Equal(got, []int{31, 32}) {
		t.Errorf("32-bit: %v", got)
	}
	if got := bitmap("zz 1", 64); !slices.Equal(got, []int{0}) {
		t.Errorf("garbage: %v", got)
	}
}

func TestListWithKeymap(t *testing.T) {
	dir := t.TempDir()
	old, oldSys := ProcDevices, SysRoot
	ProcDevices, SysRoot = filepath.Join(dir, "proc-devices"), dir
	t.Cleanup(func() { ProcDevices, SysRoot = old, oldSys })
	os.WriteFile(ProcDevices, []byte(devices), 0o644)
	rc := filepath.Join(dir, "devices/pci0000:00/usb1/1-2/1-2:1.0/rc/rc0")
	os.MkdirAll(rc, 0o755)
	os.WriteFile(filepath.Join(rc, "uevent"), []byte("NAME=rc-rc6-mce\nDRV_NAME=mceusb\n"), 0o644)
	os.WriteFile(filepath.Join(rc, "protocols"), []byte("rc-5 nec [rc-6] [lirc]\n"), 0o644)
	var ir *Device
	for _, d := range List() {
		if d.Kind == KindIR {
			ir = &d
		}
	}
	if ir == nil || ir.Keymap != "rc-rc6-mce" || !slices.Equal(ir.Protocols, []string{"rc-6", "lirc"}) {
		t.Fatalf("IR receiver: %+v", ir)
	}
}

func event(typ, code uint16, val int32) []byte {
	b := make([]byte, eventSize)
	off := eventSize - 8
	binary.NativeEndian.PutUint16(b[off:], typ)
	binary.NativeEndian.PutUint16(b[off+2:], code)
	binary.NativeEndian.PutUint32(b[off+4:], uint32(val))
	return b
}

func TestReadKeys(t *testing.T) {
	var in bytes.Buffer
	for _, e := range [][]byte{
		event(evKey, keyOK, 1), event(evKey, keyOK, 0), event(0, 0, 0), // OK, released, sync
		event(evKey, keyDown, 1), event(evKey, keyDown, 2), event(evKey, keyDown, 2), // held: repeats
		event(evKey, keyOK, 2),       // OK does not repeat
		event(evKey, 116, 1),         // power: never
		event(evKey, 0x205, 1),       // KEY_NUMERIC_5
		event(evKey, 2, 1),           // KEY_1
		event(evKey, keyBack, 1),     // Back
		event(evKey, 226, 1),         // the green key of a Media Center remote
		event(4, 4, 0x0f0422),        // MSC_SCAN: not a key
		event(evKey, keyMute, 1)[:5], // cut in the middle: ignored
	} {
		in.Write(e)
	}
	var got []string
	err := ReadKeys(context.Background(), &in, func(k string) { got = append(got, k) })
	if err == nil {
		t.Error("end of the input: an error is expected")
	}
	want := []string{"ok", "down", "down", "down", "5", "1", "back", "home"}
	if !slices.Equal(got, want) {
		t.Errorf("keys %v, want %v", got, want)
	}
	for code, k := range map[uint16]string{keyPlayPause: "playpause", 82: "0", 0x200: "0", keyVolumeUp: "volumeup", 116: "", 0x18e: ""} {
		if KeyName(code) != k {
			t.Errorf("KeyName(%d) = %q, want %q", code, KeyName(code), k)
		}
	}
}

func TestWatchRefusesPaths(t *testing.T) {
	for _, n := range []string{"../event1", "mouse0", "event1/..", ".event"} {
		if err := Watch(context.Background(), n, func(string) {}); err != errNode {
			t.Errorf("%q: %v", n, err)
		}
	}
	old := DevRoot
	DevRoot = t.TempDir()
	t.Cleanup(func() { DevRoot = old })
	if err := Watch(context.Background(), "event3", func(string) {}); err == nil {
		t.Error("missing node: no error")
	}
}
