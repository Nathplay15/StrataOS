package console

import (
	"os"
	"os/exec"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The logo and the QR code are drawn with half blocks (▀ ▄ █). The kernel's
// own font has them, but the Latin fonts console-setup loads for French,
// Spanish, German… (Lat15) do not: they showed as diamonds. The screen then
// loads a console-setup font that has both the accents and the blocks, and
// falls back to lines and full blocks when it cannot.

// blockFont: Terminus 8×16 of console-setup's "Vietnamese" set, which
// covers Latin-1, œ, € and the block elements.
const blockFont = "/usr/share/consolefonts/Vietnamese-Terminus16.psf.gz"

const gioUnimap = 0x4B66 // GIO_UNIMAP, linux/kd.h

type unipair struct{ unicode, fontpos uint16 }

type unimapdesc struct {
	count   uint16
	entries *unipair
}

// fontHas tells which of the characters the console font of fd draws; ok
// is false when fd is not a Linux console (a serial line: the terminal at
// the other end draws whatever it can).
func fontHas(fd int, chars ...rune) (has bool, ok bool) {
	n := 1024
	for range 4 {
		buf := make([]unipair, n)
		d := unimapdesc{count: uint16(n), entries: &buf[0]}
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), gioUnimap, uintptr(unsafe.Pointer(&d)))
		runtime.KeepAlive(buf)
		if errno == unix.ENOMEM && int(d.count) > n {
			n = int(d.count)
			continue
		}
		if errno != 0 {
			return false, false
		}
		seen := map[rune]bool{}
		for _, p := range buf[:d.count] {
			seen[rune(p.unicode)] = true
		}
		for _, c := range chars {
			if !seen[c] {
				return false, true
			}
		}
		return true, true
	}
	return false, false
}

// halfBlocks makes sure the console of fd draws the half blocks, loading
// blockFont when needed; false when it still cannot.
func halfBlocks(fd int) bool {
	has, ok := fontHas(fd, '▀', '▄', '█')
	if !ok || has {
		return true
	}
	if _, err := os.Stat(blockFont); err == nil {
		if setfont, err := exec.LookPath("setfont"); err == nil {
			cmd := exec.Command(setfont, blockFont)
			cmd.Stdin = os.Stdin // the console to change: tty1
			if cmd.Run() == nil {
				has, _ = fontHas(fd, '▀', '▄', '█')
			}
		}
	}
	return has
}
