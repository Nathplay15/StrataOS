package backup

import (
	"errors"
	"io/fs"
	"syscall"
)

// Attributes of a file whose content is in the cloud only (OneDrive files
// on demand, the cloud files API): reading it would download it.
const (
	attrOffline            = 0x00001000
	attrRecallOnOpen       = 0x00040000
	attrRecallOnDataAccess = 0x00400000
)

// cloudOnly: the file is a placeholder of a cloud service, its content is
// not on this computer.
func cloudOnly(fi fs.FileInfo) bool {
	a, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return ok && a.FileAttributes&(attrOffline|attrRecallOnOpen|attrRecallOnDataAccess) != 0
}

// inUse: another program keeps the file open without sharing it
// (ERROR_SHARING_VIOLATION, ERROR_LOCK_VIOLATION).
func inUse(err error) bool {
	var e syscall.Errno
	return errors.As(err, &e) && (e == 32 || e == 33)
}
