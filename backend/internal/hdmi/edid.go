package hdmi

// What the NAS learns about the screen plugged into it (0.21): its name and
// maker from the EDID the screen sends, whether it is a TV, whether it
// speaks HDMI-CEC, and which resolution the TV menu uses on it.

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ScreenInfo is what the EDID of a screen says.
type ScreenInfo struct {
	Maker  string `json:"maker"`  // e.g. "Samsung" (the PNP code when unknown)
	Name   string `json:"name"`   // the model name the screen gives, e.g. "SAMSUNG"
	Inches int    `json:"inches"` // diagonal, 0 when unknown (projectors)
	HDMI   bool   `json:"hdmi"`   // an HDMI sink (HDMI vendor block)
	TV     bool   `json:"tv"`     // most likely a TV rather than a computer monitor
	// CECAddress is the HDMI-CEC physical address the screen gave the NAS
	// ("1.0.0.0"; "" when the screen has no HDMI block).
	CECAddress string `json:"cecAddress,omitempty"`
}

// pnpMakers names the most common screen makers by their PNP code.
var pnpMakers = map[string]string{
	"SAM": "Samsung", "GSM": "LG", "SNY": "Sony", "PHL": "Philips", "MEI": "Panasonic", "VIZ": "Vizio",
	"SHP": "Sharp", "TSB": "Toshiba", "HEC": "Hisense", "XMI": "Xiaomi", "DEL": "Dell", "HWP": "HP", "ACR": "Acer",
	"AUS": "ASUS", "BNQ": "BenQ", "LEN": "Lenovo", "AOC": "AOC", "VSC": "ViewSonic", "NEC": "NEC", "ENC": "EIZO",
	"IVM": "iiyama", "APP": "Apple",
}

var errEDID = errors.New("invalid EDID")

// ParseEDID reads an EDID (the 128-byte base block and its extensions).
func ParseEDID(b []byte) (ScreenInfo, error) {
	var si ScreenInfo
	if len(b) < 128 || !slices.Equal(b[:8], []byte{0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0}) {
		return si, errEDID
	}
	id := uint16(b[8])<<8 | uint16(b[9])
	code := string([]byte{byte('@' + (id>>10)&0x1f), byte('@' + (id>>5)&0x1f), byte('@' + id&0x1f)})
	si.Maker = code
	if m, ok := pnpMakers[code]; ok {
		si.Maker = m
	}
	if h, v := float64(b[21]), float64(b[22]); h > 0 && v > 0 {
		si.Inches = int(math.Round(math.Hypot(h, v) / 2.54))
	}
	for off := 54; off+18 <= 126; off += 18 {
		d := b[off : off+18]
		if d[0] == 0 && d[1] == 0 && d[3] == 0xfc {
			si.Name = cleanText(d[5:18])
		}
	}
	for ext := 1; ext <= int(b[126]) && (ext+1)*128 <= len(b); ext++ {
		blk := b[ext*128 : (ext+1)*128]
		if blk[0] != 0x02 {
			continue // not a CEA-861 extension
		}
		end := int(blk[2])
		if end < 4 || end > 127 {
			end = 127
		}
		for i := 4; i < end; {
			tag, n := blk[i]>>5, int(blk[i]&0x1f)
			if i+1+n > end {
				break
			}
			body := blk[i+1 : i+1+n]
			// Vendor block with the HDMI Licensing OUI 00-0C-03 (little endian).
			if tag == 3 && n >= 5 && body[0] == 0x03 && body[1] == 0x0c && body[2] == 0x00 {
				si.HDMI = true
				a, c := body[3], body[4]
				if a != 0xff || c != 0xff {
					si.CECAddress = fmt.Sprintf("%d.%d.%d.%d", a>>4, a&0xf, c>>4, c&0xf)
				}
			}
			i += 1 + n
		}
	}
	name := strings.ToLower(si.Name)
	si.TV = si.HDMI && (si.Inches >= 30 || si.Inches == 0 || strings.Contains(name, "tv"))
	return si, nil
}

// cleanText is the text of a descriptor: up to the line feed, printable.
func cleanText(b []byte) string {
	if i := slices.Index(b, 0x0a); i >= 0 {
		b = b[:i]
	}
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return -1
		}
		return r
	}, string(b))
	return strings.TrimSpace(s)
}

// Screen reads the EDID of a connector (false when it gives none).
func Screen(connector string) (ScreenInfo, bool) {
	if connector == "" || strings.ContainsAny(connector, "/\\") {
		return ScreenInfo{}, false
	}
	b, err := os.ReadFile(filepath.Join(DRMRoot, connector, "edid"))
	if err != nil {
		return ScreenInfo{}, false
	}
	si, err := ParseEDID(b)
	return si, err == nil
}

// Modes lists the modes of a connector, the screen's preferred one first,
// without duplicates.
func Modes(connector string) []string {
	if connector == "" || strings.ContainsAny(connector, "/\\") {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(DRMRoot, connector, "modes"))
	if err != nil {
		return nil
	}
	var out []string
	for _, m := range strings.Fields(string(b)) {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// Resolution settings: "" (automatic), ResolutionNative or a mode "WxH".
const ResolutionNative = "native"

// ValidResolution checks a resolution setting.
func ValidResolution(s string) bool {
	if s == "" || s == ResolutionNative {
		return true
	}
	var w, h int
	if n, err := fmt.Sscanf(s, "%dx%d", &w, &h); err != nil || n != 2 || fmt.Sprintf("%dx%d", w, h) != s {
		return false
	}
	return w >= 640 && w <= 7680 && h >= 480 && h <= 4320
}

// PickMode chooses the mode of the TV menu among the screen's modes. The
// menu is laid out for 1920×1080: automatically, a bigger screen (a 4K TV)
// is driven in 1920×1080 when it offers it — the TV scales it up itself,
// text keeps its size and a small NAS stays smooth. "native" keeps the
// screen's preferred mode; a mode the screen does not offer falls back to
// the automatic choice. Interlaced modes ("1920x1080i") are never chosen
// automatically.
func PickMode(modes []string, setting string) string {
	var prog []string
	for _, m := range modes {
		if !strings.HasSuffix(m, "i") {
			prog = append(prog, m)
		}
	}
	if len(prog) == 0 {
		if len(modes) > 0 {
			return modes[0]
		}
		return ""
	}
	if setting != "" && setting != ResolutionNative && slices.Contains(prog, setting) {
		return setting
	}
	if setting == ResolutionNative {
		return prog[0]
	}
	var w, h int
	if _, err := fmt.Sscanf(prog[0], "%dx%d", &w, &h); err == nil && (w > 1920 || h > 1080) && slices.Contains(prog, "1920x1080") {
		return "1920x1080"
	}
	return prog[0]
}

// ModeFile holds the resolution setting for the runner (written by the
// daemon, read when the menu starts on a screen).
func ModeFile(dataDir string) string { return filepath.Join(dataDir, "hdmi.mode") }

// WriteResolution saves the resolution setting for the runner.
func WriteResolution(dataDir, setting string) error {
	if !ValidResolution(setting) {
		return fmt.Errorf("invalid resolution %q", setting)
	}
	if setting == "" {
		if err := os.Remove(ModeFile(dataDir)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(ModeFile(dataDir), []byte(setting+"\n"), 0o644)
}

// ReadResolution is the resolution setting ("" = automatic).
func ReadResolution(dataDir string) string {
	b, err := os.ReadFile(ModeFile(dataDir))
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(b))
	if !ValidResolution(s) {
		return ""
	}
	return s
}
