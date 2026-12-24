package backup

import (
	"io/fs"
	"syscall"
)

// sfDataless: the file's content is in iCloud only (File Provider).
const sfDataless = 0x40000000

// cloudOnly: an iCloud Drive file evicted from this Mac: reading it would
// download it.
func cloudOnly(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Flags&sfDataless != 0
}

func inUse(error) bool { return false }
