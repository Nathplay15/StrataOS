package tvdetect

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// keymap is the one key map of the remotes: Linux key codes to the keys of
// the TV menu (the names the phone remote and HDMI-CEC use). Power, the
// colour keys and the channel keys are not used: the power key of a remote
// never switches the NAS off.
var keymap = map[uint16]string{
	keyUp: "up", keyDown: "down", keyLeft: "left", keyRight: "right",
	keyEnter: "ok", 96 /* KP_ENTER */ : "ok", keyOK: "ok", keySelect: "ok",
	keyEsc: "back", keyBackspace: "back", keyBack: "back", 174 /* EXIT */ : "back",
	keyHomepage: "home", keyHome: "home", keyMenu: "home", 226 /* MEDIA, the green key of a Media Center remote */ : "home",
	keyPlayPause: "playpause", 207 /* PLAY */ : "play", 200 /* PLAYCD */ : "play", 119 /* PAUSE */ : "pause", 201 /* PAUSECD */ : "pause",
	128 /* STOP */ : "stop", 166 /* STOPCD */ : "stop", 163 /* NEXTSONG */ : "next", 165 /* PREVIOUSSONG */ : "prev",
	407 /* NEXT */ : "next", 412 /* PREVIOUS */ : "prev", 168 /* REWIND */ : "rewind", 208 /* FASTFORWARD */ : "forward",
	keyVolumeUp: "volumeup", keyVolumeDown: "volumedown", keyMute: "mute",
}

func init() {
	// The digits: the number row, the keypad and a remote's own digits.
	for i := 0; i <= 9; i++ {
		d := strconv.Itoa(i)
		row := uint16(1 + i) // KEY_1 = 2 … KEY_9 = 10
		if i == 0 {
			row = 11
		}
		keymap[row] = d
		keymap[0x200+uint16(i)] = d // KEY_NUMERIC_0…9
	}
	for code, d := range map[uint16]string{82: "0", 79: "1", 80: "2", 81: "3", 75: "4", 76: "5", 77: "6", 71: "7", 72: "8", 73: "9"} {
		keymap[code] = d
	}
}

// KeyName is the menu key of a Linux key code ("" when not used).
func KeyName(code uint16) string { return keymap[code] }

// repeats: the keys that repeat while held (moving in the menu, volume).
var repeats = map[string]bool{"up": true, "down": true, "left": true, "right": true, "volumeup": true, "volumedown": true, "rewind": true, "forward": true}

const evKey = 1

// eventSize is the size of struct input_event: a timeval of two longs, a
// type, a code and a value.
var eventSize = 2*strconv.IntSize/8 + 8

// ReadKeys reads the events of a device and calls key with the menu key of
// each press (and of the repeats of the keys that move). It returns when r
// fails or ctx ends.
func ReadKeys(ctx context.Context, r io.Reader, key func(string)) error {
	buf := make([]byte, eventSize*32)
	pending := []byte{}
	for ctx.Err() == nil {
		n, err := r.Read(buf)
		pending = append(pending, buf[:n]...)
		for len(pending) >= eventSize {
			ev := pending[:eventSize]
			pending = pending[eventSize:]
			off := eventSize - 8
			typ := binary.NativeEndian.Uint16(ev[off:])
			code := binary.NativeEndian.Uint16(ev[off+2:])
			val := int32(binary.NativeEndian.Uint32(ev[off+4:]))
			if typ != evKey || val == 0 {
				continue
			}
			k := KeyName(code)
			if k == "" || (val == 2 && !repeats[k]) {
				continue
			}
			key(k)
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

// eviocgrab is EVIOCGRAB: _IOW('E', 0x90, int).
const eviocgrab = 0x40044590

// errNode: an event node name that is not one.
var errNode = errors.New("invalid event node")

// Watch opens a remote's event node, takes it for itself (the browser and
// the system no longer see its keys: no key arrives twice, and its power
// key does not reach the system) and sends its keys until ctx ends or the
// device goes away.
func Watch(ctx context.Context, event string, key func(string)) error {
	if !strings.HasPrefix(event, "event") || strings.ContainsAny(event, "/\\.") {
		return errNode
	}
	f, err := os.OpenFile(filepath.Join(DevRoot, event), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if raw, err := f.SyscallConn(); err == nil {
		_ = raw.Control(func(fd uintptr) {
			_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, fd, eviocgrab, 1)
		})
	}
	go func() { <-ctx.Done(); f.Close() }()
	return ReadKeys(ctx, f, key)
}
