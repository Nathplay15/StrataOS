package tiering

// The protection of the placeholders: a fanotify group of class "content"
// with a permission mark (FAN_OPEN_PERM, FAN_OPEN_EXEC_PERM) on each
// placeholder inode only. The kernel holds every open of a marked file until
// the daemon answers: the content is written back into the file through the
// event's descriptor (which does not raise events itself), then the open is
// allowed. A recall that fails answers "denied": the program gets
// "permission denied" (EPERM), never a file full of zeros.
//
// Leases (F_SETLEASE F_WRLCK) prove, when a placeholder is made, that no
// other program has the file open.

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Fanotify is the real Guard.
type Fanotify struct {
	fd       int
	inflight sync.WaitGroup
	stopped  chan struct{}
}

// OpenFanotify starts the group, or takes over the one inherited from the
// previous daemon (fd >= 0, a reload).
func OpenFanotify(inherited int) (*Fanotify, error) {
	if inherited >= 0 {
		unix.CloseOnExec(inherited)
		return &Fanotify{fd: inherited, stopped: make(chan struct{})}, nil
	}
	fd, err := unix.FanotifyInit(unix.FAN_CLASS_CONTENT|unix.FAN_CLOEXEC|unix.FAN_NONBLOCK|unix.FAN_UNLIMITED_QUEUE|unix.FAN_UNLIMITED_MARKS,
		uint(os.O_RDWR|unix.O_LARGEFILE|unix.O_CLOEXEC))
	if err != nil {
		return nil, err
	}
	return &Fanotify{fd: fd, stopped: make(chan struct{})}, nil
}

// FD is the group's descriptor (kept across a reload).
func (g *Fanotify) FD() int { return g.fd }

const permMask = unix.FAN_OPEN_PERM | unix.FAN_OPEN_EXEC_PERM

// Lease takes the exclusive lease (fails when another descriptor is open).
func (g *Fanotify) Lease(f *os.File) error {
	_, err := unix.FcntlInt(f.Fd(), unix.F_SETLEASE, unix.F_WRLCK)
	return err
}

// LeaseIntact tells whether nobody started opening the file since Lease.
func (g *Fanotify) LeaseIntact(f *os.File) bool {
	v, err := unix.FcntlInt(f.Fd(), unix.F_GETLEASE, 0)
	return err == nil && v == unix.F_WRLCK
}

// Unlease releases the lease.
func (g *Fanotify) Unlease(f *os.File) {
	_, _ = unix.FcntlInt(f.Fd(), unix.F_SETLEASE, unix.F_UNLCK)
}

// Watch marks a placeholder.
func (g *Fanotify) Watch(path string) error {
	flags := uint(unix.FAN_MARK_ADD)
	if !strings.HasPrefix(path, "/proc/self/fd/") {
		flags |= unix.FAN_MARK_DONT_FOLLOW
	}
	return unix.FanotifyMark(g.fd, flags, permMask, unix.AT_FDCWD, path)
}

// Unwatch removes the mark of a file.
func (g *Fanotify) Unwatch(path string) {
	flags := uint(unix.FAN_MARK_REMOVE)
	if !strings.HasPrefix(path, "/proc/self/fd/") {
		flags |= unix.FAN_MARK_DONT_FOLLOW
	}
	_ = unix.FanotifyMark(g.fd, flags, permMask, unix.AT_FDCWD, path)
}

func (g *Fanotify) respond(fd int32, allow bool) {
	r := unix.FanotifyResponse{Fd: fd, Response: unix.FAN_DENY}
	if allow {
		r.Response = unix.FAN_ALLOW
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(&r)), unsafe.Sizeof(r))
	for {
		_, err := unix.Write(g.fd, b)
		if err != unix.EINTR {
			if err != nil {
				slog.Error("tiering: answer to an open", "err", err)
			}
			return
		}
	}
}

// Run reads the events until ctx ends; each open is answered by handle
// (true = allowed), in its own goroutine. When ctx ends, the events being
// handled are finished; the opens still queued are answered by drain.
func (g *Fanotify) Run(ctx context.Context, handle func(f *os.File, pid int) bool) {
	defer close(g.stopped)
	buf := make([]byte, 64<<10)
	for ctx.Err() == nil {
		fds := []unix.PollFd{{Fd: int32(g.fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, 500)
		if err != nil && err != unix.EINTR {
			slog.Error("tiering: poll", "err", err)
			time.Sleep(time.Second)
			continue
		}
		if n <= 0 {
			continue
		}
		g.readEvents(buf, func(ev *unix.FanotifyEventMetadata) {
			g.inflight.Add(1)
			go func() {
				defer g.inflight.Done()
				f := os.NewFile(uintptr(ev.Fd), "")
				allow := true
				func() {
					defer func() {
						if r := recover(); r != nil {
							slog.Error("tiering: open handler", "panic", r)
							allow = false
						}
					}()
					allow = handle(f, int(ev.Pid))
				}()
				g.respond(ev.Fd, allow)
				f.Close()
			}()
		})
	}
	g.inflight.Wait()
}

func (g *Fanotify) readEvents(buf []byte, each func(ev *unix.FanotifyEventMetadata)) int {
	n, err := unix.Read(g.fd, buf)
	if err != nil || n <= 0 {
		return 0
	}
	count := 0
	for off := 0; off+int(unsafe.Sizeof(unix.FanotifyEventMetadata{})) <= n; {
		ev := *(*unix.FanotifyEventMetadata)(unsafe.Pointer(&buf[off]))
		if ev.Event_len == 0 {
			break
		}
		off += int(ev.Event_len)
		if ev.Vers != unix.FANOTIFY_METADATA_VERSION || ev.Fd < 0 {
			continue // queue overflow (cannot happen: unlimited queue)
		}
		if ev.Mask&permMask == 0 {
			unix.Close(int(ev.Fd))
			continue
		}
		count++
		e := ev
		each(&e)
	}
	return count
}

// Drain answers the opens still queued when the daemon stops: a
// placeholder's open is refused (the program gets "permission denied"),
// any other is allowed. Without this the kernel would allow them all when
// the group closes, and a placeholder would read as zeros.
func (g *Fanotify) Drain() {
	<-g.stopped
	buf := make([]byte, 64<<10)
	for g.readEvents(buf, func(ev *unix.FanotifyEventMetadata) {
		f := os.NewFile(uintptr(ev.Fd), "")
		m, _ := fmeta(f)
		g.respond(ev.Fd, m == nil)
		f.Close()
	}) > 0 {
	}
}

// Wait waits for Run to end.
func (g *Fanotify) Wait() { <-g.stopped }

// Close closes the group.
func (g *Fanotify) Close() error { return unix.Close(g.fd) }

// commOf is the name of a process (its "comm").
func commOf(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// BulkReaders are programs that read whole folders (backups, copies to the
// cloud, antivirus): a placeholder opened by one of them is refused
// ("permission denied") rather than brought back, so a backup never
// downloads the whole cloud tier, nor stores a placeholder as the file.
// StrataOS's own backups leave the placeholders out beforehand.
var BulkReaders = map[string]bool{
	"restic": true, "rsync": true, "rclone": true, "borg": true, "kopia": true, "duplicity": true,
	"clamd": true, "clamscan": true,
}

var errNotRoot = errors.New("cloud tiering needs the system administrator rights (fanotify)")
