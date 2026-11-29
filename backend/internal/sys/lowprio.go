package sys

import (
	"runtime"
	"syscall"
)

// InBackground runs fn at the lowest CPU priority and in the idle I/O class,
// in a dedicated goroutine pinned to its own OS thread, and waits for it.
// Priorities are per thread on Linux: the thread is thrown away when the
// goroutine ends (it stays locked), so they never leak to other work of the
// daemon. Commands started from fn inherit them. For scans and indexing that
// must never slow down file sharing.
func InBackground(fn func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		tid := syscall.Gettid()
		const ioprioWhoProcess, ioprioClassIdle = 1, 3
		_, _, _ = syscall.Syscall(syscall.SYS_IOPRIO_SET, ioprioWhoProcess, uintptr(tid), uintptr(ioprioClassIdle<<13))
		_ = syscall.Setpriority(syscall.PRIO_PROCESS, tid, 19)
		fn()
	}()
	<-done
}

// RunLow runs a command under nice -n19 ionice -c3, for helpers started by
// background work (metadata readers of an index).
func RunLow(name string, args ...string) (string, error) {
	return Run("nice", append([]string{"-n19", "ionice", "-c3", name}, args...)...)
}
