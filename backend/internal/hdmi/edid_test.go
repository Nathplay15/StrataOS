package hdmi

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeEDID builds an EDID: maker code, size in cm, model name and, when
// cec is not empty, a CEA extension with the HDMI vendor block.
func fakeEDID(code string, hcm, vcm byte, name string, cec []byte) []byte {
	b := make([]byte, 128)
	copy(b, []byte{0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0})
	id := uint16(code[0]-'@')<<10 | uint16(code[1]-'@')<<5 | uint16(code[2]-'@')
	b[8], b[9] = byte(id>>8), byte(id)
	b[21], b[22] = hcm, vcm
	d := b[72:90]
	d[3] = 0xfc
	txt := []byte(name + "\n")
	for len(txt) < 13 {
		txt = append(txt, ' ')
	}
	copy(d[5:], txt[:13])
	if cec == nil {
		return b
	}
	b[126] = 1
	ext := make([]byte, 128)
	ext[0], ext[1] = 0x02, 0x03
	// A video block (tag 2, 2 bytes) then the HDMI vendor block (tag 3).
	blocks := []byte{2<<5 | 2, 16, 4, 3<<5 | 5, 0x03, 0x0c, 0x00, cec[0], cec[1]}
	copy(ext[4:], blocks)
	ext[2] = byte(4 + len(blocks))
	return append(b, ext...)
}

func TestParseEDID(t *testing.T) {
	// A 55-inch Samsung TV (121×68 cm) at CEC address 1.0.0.0.
	si, err := ParseEDID(fakeEDID("SAM", 121, 68, "SAMSUNG", []byte{0x10, 0x00}))
	if err != nil || si.Maker != "Samsung" || si.Name != "SAMSUNG" || si.Inches != 55 || !si.HDMI || !si.TV || si.CECAddress != "1.0.0.0" {
		t.Fatalf("Samsung TV: %+v %v", si, err)
	}
	// A 24-inch monitor with HDMI: not a TV.
	si, _ = ParseEDID(fakeEDID("DEL", 53, 30, "DELL P2419H", []byte{0x20, 0x00}))
	if si.Maker != "Dell" || si.Inches != 24 || !si.HDMI || si.TV || si.CECAddress != "2.0.0.0" {
		t.Fatalf("Dell monitor: %+v", si)
	}
	// A small screen named "TV" is a TV.
	si, _ = ParseEDID(fakeEDID("ZZZ", 40, 23, "Kitchen TV", []byte{0xff, 0xff}))
	if si.Maker != "ZZZ" || !si.TV || si.CECAddress != "" {
		t.Fatalf("kitchen TV: %+v", si)
	}
	// DisplayPort monitor without the HDMI block.
	si, _ = ParseEDID(fakeEDID("BNQ", 60, 34, "BenQ GW2780", nil))
	if si.HDMI || si.TV || si.Maker != "BenQ" {
		t.Fatalf("BenQ: %+v", si)
	}
	if _, err := ParseEDID([]byte("not an edid")); err == nil {
		t.Error("garbage accepted")
	}
	// A truncated extension is ignored, not a crash.
	b := fakeEDID("SAM", 121, 68, "SAMSUNG", []byte{0x10, 0})
	if _, err := ParseEDID(b[:150]); err != nil {
		t.Error(err)
	}
	bad := fakeEDID("SAM", 121, 68, "SAMSUNG", []byte{0x10, 0})
	bad[128+4] = 3<<5 | 31 // a block longer than the extension
	if _, err := ParseEDID(bad); err != nil {
		t.Error(err)
	}
}

func TestPickMode(t *testing.T) {
	uhd := []string{"3840x2160", "1920x1080i", "1920x1080", "1280x720"}
	cases := []struct {
		modes   []string
		setting string
		want    string
	}{
		{uhd, "", "1920x1080"},
		{uhd, ResolutionNative, "3840x2160"},
		{uhd, "1280x720", "1280x720"},
		{uhd, "2560x1440", "1920x1080"}, // not offered: automatic
		{[]string{"1920x1080i", "1920x1080", "1280x720"}, "", "1920x1080"},
		{[]string{"1366x768", "1280x720"}, "", "1366x768"},
		{[]string{"3840x2160", "2560x1440"}, "", "3840x2160"}, // no 1080p: the preferred one
		{[]string{"1920x1080i"}, "", "1920x1080i"},
		{nil, "", ""},
	}
	for _, c := range cases {
		if got := PickMode(c.modes, c.setting); got != c.want {
			t.Errorf("PickMode(%v, %q) = %q, want %q", c.modes, c.setting, got, c.want)
		}
	}
}

func TestResolutionSetting(t *testing.T) {
	for s, ok := range map[string]bool{"": true, "native": true, "1920x1080": true, "1280x720": true, "1920x1080i": false, "big": false, "10x10": false, "1920x1080\n": false, "01920x1080": false} {
		if ValidResolution(s) != ok {
			t.Errorf("ValidResolution(%q) != %v", s, ok)
		}
	}
	dir := t.TempDir()
	if ReadResolution(dir) != "" {
		t.Error("no file: automatic")
	}
	if err := WriteResolution(dir, "1280x720"); err != nil || ReadResolution(dir) != "1280x720" {
		t.Fatal(err)
	}
	if err := WriteResolution(dir, "nope"); err == nil {
		t.Error("invalid setting written")
	}
	if err := WriteResolution(dir, ""); err != nil || ReadResolution(dir) != "" {
		t.Fatal(err)
	}
	os.WriteFile(ModeFile(dir), []byte("../etc\n"), 0o644)
	if ReadResolution(dir) != "" {
		t.Error("garbage read as a setting")
	}
}

func TestScreenAndModes(t *testing.T) {
	root := t.TempDir()
	old := DRMRoot
	DRMRoot = root
	t.Cleanup(func() { DRMRoot = old })
	d := filepath.Join(root, "card1-HDMI-A-1")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "modes"), []byte("3840x2160\n3840x2160\n1920x1080\n"), 0o644)
	os.WriteFile(filepath.Join(d, "edid"), fakeEDID("GSM", 0, 0, "LG TV SSCR2", []byte{0x10, 0}), 0o644)
	if m := Modes("card1-HDMI-A-1"); len(m) != 2 || m[0] != "3840x2160" {
		t.Errorf("modes: %v", m)
	}
	si, ok := Screen("card1-HDMI-A-1")
	if !ok || si.Maker != "LG" || !si.TV || si.Inches != 0 {
		t.Errorf("screen: %+v %v", si, ok)
	}
	if _, ok := Screen("../card1-HDMI-A-1"); ok {
		t.Error("path in a connector name")
	}
	if Modes("../x") != nil {
		t.Error("path in a connector name")
	}
}
