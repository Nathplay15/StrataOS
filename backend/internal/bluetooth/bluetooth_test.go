package bluetooth

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTool installs a fake bluetoothctl: the listing commands answer from
// fixtures, the interactive session plays a pairing according to the address
// (colors and prompts included, as the real one prints them).
func fakeTool(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := `#!/bin/sh
echo "$*" >> ` + log + `
E=$(printf '\033')
case "$1" in
devices)
  printf '%s[0;94mDevice%s[0m 11:22:33:44:55:66 Logitech K380\n' "$E" "$E"
  echo "Device AA:BB:CC:DD:EE:01 Xbox Wireless Controller"
  echo "Device AA:BB:CC:DD:EE:02 AA-BB-CC-DD-EE-02"
  echo "Device AA:BB:CC:DD:EE:03 Fire TV Remote"
  exit 0;;
info)
  case "$2" in
  11:22:33:44:55:66) printf 'Device 11:22:33:44:55:66 (public)\n\tName: Logitech K380\n\tAlias: Logitech K380\n\tClass: 0x00002540\n\tIcon: input-keyboard\n\tPaired: yes\n\tTrusted: yes\n\tConnected: yes\n';;
  AA:BB:CC:DD:EE:01) printf 'Device AA:BB:CC:DD:EE:01 (public)\n\tName: Xbox Wireless Controller\n\tAlias: Xbox Wireless Controller\n\tAppearance: 0x03c4 (964)\n\tIcon: input-gaming\n\tPaired: no\n\tTrusted: no\n\tConnected: no\n';;
  AA:BB:CC:DD:EE:03) printf 'Device AA:BB:CC:DD:EE:03 (public)\n\tName: Fire TV Remote\n\tAppearance: 0x0180 (384)\n\tPaired: no\n';;
  *) printf 'Device %s (random)\n\tAlias: AA-BB-CC-DD-EE-02\n\tPaired: no\n' "$2";;
  esac
  exit 0;;
power) echo "Changing power on succeeded"; exit 0;;
--timeout) echo "Discovery started"; exit 0;;
remove)
  [ "$2" = "11:22:33:44:55:66" ] && { echo "Device has been removed"; exit 0; }
  echo "Device $2 not available"; exit 1;;
esac
# Interactive session.
while read -r line; do
  echo "$line" >> ` + log + `
  case "$line" in
  "agent KeyboardDisplay") echo "Agent registered";;
  default-agent) echo "Default agent request successful";;
  "pair 11:22:33:44:55:66")
    printf '%s[1;39m[K380]%s[0m# Attempting to pair with 11:22:33:44:55:66\n' "$E" "$E"
    echo "[agent] Passkey: 042613"
    echo "[CHG] Device 11:22:33:44:55:66 Paired: yes"
    echo "Pairing successful";;
  "pair AA:BB:CC:DD:EE:01")
    echo "Attempting to pair with AA:BB:CC:DD:EE:01"
    echo "Failed to pair: org.bluez.Error.AuthenticationFailed";;
  "pair AA:BB:CC:DD:EE:02")
    echo "Attempting to pair with AA:BB:CC:DD:EE:02"
    printf '[agent] Enter PIN code: \n'
    read -r pin; echo "pin $pin" >> ` + log + `
    echo "Pairing successful";;
  trust*) echo "Changing ${line#trust } trust succeeded";;
  connect*) echo "Attempting to connect to ${line#connect }"; echo "Connection successful";;
  quit) exit 0;;
  esac
done
`
	p := filepath.Join(dir, "bluetoothctl")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := Tool
	Tool = p
	t.Cleanup(func() { Tool = old })
	return log
}

func TestHasAdapter(t *testing.T) {
	dir := t.TempDir()
	old := SysRoot
	SysRoot = dir
	t.Cleanup(func() { SysRoot = old })
	if HasAdapter() {
		t.Error("no adapter: found one")
	}
	os.Mkdir(filepath.Join(dir, "hci0:256"), 0o755) // a connection, not an adapter
	if HasAdapter() {
		t.Error("connection entry taken for an adapter")
	}
	os.Mkdir(filepath.Join(dir, "hci0"), 0o755)
	if !HasAdapter() || !reflect.DeepEqual(Adapters(), []string{"hci0"}) {
		t.Errorf("adapter not found: %v", Adapters())
	}
	SysRoot = filepath.Join(dir, "missing")
	if HasAdapter() {
		t.Error("no sysfs: found an adapter")
	}
}

func TestList(t *testing.T) {
	fakeTool(t)
	list, err := List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Device{}
	for _, d := range list {
		got[d.MAC] = d
	}
	if list[0].MAC != "11:22:33:44:55:66" {
		t.Errorf("paired device not first: %+v", list[0])
	}
	if d := got["11:22:33:44:55:66"]; d.Name != "Logitech K380" || d.Type != "keyboard" || !d.Paired || !d.Trusted || !d.Connected {
		t.Errorf("keyboard: %+v", d)
	}
	if d := got["AA:BB:CC:DD:EE:01"]; d.Type != "gamepad" || d.Paired {
		t.Errorf("gamepad: %+v", d)
	}
	if d := got["AA:BB:CC:DD:EE:03"]; d.Type != "remote" {
		t.Errorf("remote: %+v", d)
	}
	if d := got["AA:BB:CC:DD:EE:02"]; d.Type != "other" {
		t.Errorf("unknown device: %+v", d)
	}
}

func TestDeviceType(t *testing.T) {
	for _, c := range []struct{ icon, app, name, want string }{
		{"input-keyboard", "", "Logitech K380", "keyboard"},
		{"input-keyboard", "", "Bluetooth Remote", "remote"},
		{"", "0x0180", "", "remote"},
		{"input-gaming", "", "", "gamepad"},
		{"", "", "DualSense Wireless Controller", "gamepad"},
		{"audio-headset", "", "", "audio"},
		{"input-mouse", "", "", "mouse"},
		{"", "", "Unknown", "other"},
	} {
		if got := deviceType(c.icon, c.app, c.name); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

func TestScanAndRemove(t *testing.T) {
	log := fakeTool(t)
	if err := Scan(context.Background(), 8*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := Remove(context.Background(), "11:22:33:44:55:66"); err != nil {
		t.Fatal(err)
	}
	if err := Remove(context.Background(), "AA:BB:CC:DD:EE:09"); err == nil {
		t.Error("removing an unknown device should fail")
	}
	if err := Remove(context.Background(), "11:22:33:44:55:66; reboot"); err == nil {
		t.Error("invalid address accepted")
	}
	b, _ := os.ReadFile(log)
	for _, want := range []string{"power on", "--timeout 8 scan on", "remove 11:22:33:44:55:66"} {
		if !strings.Contains(string(b), want+"\n") {
			t.Errorf("missing call %q in\n%s", want, b)
		}
	}
}

func pairWith(t *testing.T, mac string) ([]PairState, error) {
	var mu sync.Mutex
	var states []PairState
	err := Pair(context.Background(), mac, func(s PairState) { mu.Lock(); states = append(states, s); mu.Unlock() })
	mu.Lock()
	defer mu.Unlock()
	return states, err
}

func TestPairKeyboardShowsPasskey(t *testing.T) {
	log := fakeTool(t)
	states, err := pairWith(t, "11:22:33:44:55:66")
	if err != nil {
		t.Fatal(err)
	}
	want := []PairState{
		{MAC: "11:22:33:44:55:66", State: "pairing"},
		{MAC: "11:22:33:44:55:66", State: "pin", PIN: "042613"},
		{MAC: "11:22:33:44:55:66", State: "connected"},
	}
	if !reflect.DeepEqual(states, want) {
		t.Errorf("states %+v", states)
	}
	b, _ := os.ReadFile(log)
	for _, w := range []string{"agent KeyboardDisplay", "default-agent", "pair 11:22:33:44:55:66", "trust 11:22:33:44:55:66", "connect 11:22:33:44:55:66"} {
		if !strings.Contains(string(b), w+"\n") {
			t.Errorf("missing %q in\n%s", w, b)
		}
	}
}

func TestPairLegacyPIN(t *testing.T) {
	log := fakeTool(t)
	old := newPIN
	newPIN = func() string { return "135790" }
	t.Cleanup(func() { newPIN = old })
	states, err := pairWith(t, "AA:BB:CC:DD:EE:02")
	if err != nil {
		t.Fatal(err)
	}
	if len(states) < 2 || states[1].PIN != "135790" || states[len(states)-1].State != "connected" {
		t.Errorf("states %+v", states)
	}
	b, _ := os.ReadFile(log)
	if !strings.Contains(string(b), "pin 135790\n") {
		t.Errorf("PIN not given to the agent:\n%s", b)
	}
}

func TestPairFailure(t *testing.T) {
	fakeTool(t)
	states, err := pairWith(t, "AA:BB:CC:DD:EE:01")
	if err == nil || !strings.Contains(err.Error(), "AuthenticationFailed") {
		t.Fatalf("error %v", err)
	}
	if last := states[len(states)-1]; last.State != "failed" {
		t.Errorf("last state %+v", last)
	}
	if _, err := pairWith(t, "not-a-mac"); err == nil {
		t.Error("invalid address accepted")
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[0;94m[bluetooth]\x1b[0m# Pairing successful": "Pairing successful",
		"[Logitech K380]# [agent] Passkey: 123456":         "[agent] Passkey: 123456",
		"[CHG] Device 11:22:33:44:55:66 Paired: yes":       "[CHG] Device 11:22:33:44:55:66 Paired: yes",
		"Device 11:22:33:44:55:66 K380\r":                  "Device 11:22:33:44:55:66 K380",
	} {
		if got := clean(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
