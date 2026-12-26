package api

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// nextTrapEvent waits for the next trap event, or fails.
func nextTrapEvent(t *testing.T, events <-chan trapEvent) trapEvent {
	t.Helper()
	select {
	case ev := <-events:
		return ev
	case <-time.After(3 * time.Second):
		t.Fatal("no trap event")
	}
	return trapEvent{}
}

// noAcceptedTrapEvent checks that nothing counting as a trap touch comes in.
func noAcceptedTrapEvent(t *testing.T, tw *trapWatch, events <-chan trapEvent, d time.Duration) {
	t.Helper()
	end := time.After(d)
	for {
		select {
		case ev := <-events:
			if sh, ok := tw.share(ev); ok {
				t.Fatalf("stale event taken as a trap touch on %s: %+v", sh, ev)
			}
		case <-end:
			return
		}
	}
}

// A share frozen by a trap is released while the watcher armed before the
// freeze still runs (the loop had not re-armed yet, or the stopped reader
// was still in its poll): putting the touched trap aside gives that watcher
// an event under the trap's name, and the trap is watched again under the
// same name. It must not count as a new touch (it froze the share again and
// blocked the last SMB user of the share).
func TestTrapReleaseLateEventIgnored(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, trapNames[0])
	b := filepath.Join(dir, trapNames[1])
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte(trapContent), 0o664); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{a: "Photos", b: "Photos"}
	events := make(chan trapEvent, 64)
	var tw trapWatch
	tw.arm(want, events)
	defer tw.stop()

	// The attack: the trap is overwritten, the share freezes.
	if err := os.WriteFile(a, []byte("encrypted"), 0o664); err != nil {
		t.Fatal(err)
	}
	ev := nextTrapEvent(t, events)
	if sh, ok := tw.share(ev); !ok || sh != "Photos" || ev.path != a {
		t.Fatalf("trap touch not seen: %+v %q %v", ev, sh, ok)
	}

	// The watcher of before the freeze, still reading its descriptor (as a
	// stopped reader does until its next poll).
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		t.Fatal(err)
	}
	wd, err := syscall.InotifyAddWatch(fd, a, syscall.IN_MODIFY|syscall.IN_CLOSE_WRITE|syscall.IN_MOVE_SELF|syscall.IN_DELETE_SELF)
	if err != nil {
		t.Fatal(err)
	}
	late := &atomic.Bool{}
	defer late.Store(true)
	go readTrapEvents(fd, map[int]string{wd: a}, tw.gen, late, events)
	tw.stop()
	tw.watched = map[string]string{}
	for len(events) > 0 { // what the loop drains
		<-events
	}

	// The release: the touched trap is put aside, a new one is placed and
	// the share's traps are watched again.
	if err := os.Rename(a, a+".modifie-test"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a, []byte(trapContent), 0o664); err != nil {
		t.Fatal(err)
	}
	tw.arm(want, events)

	// The old watcher reports the rename aside under the trap's name...
	ev = nextTrapEvent(t, events)
	if ev.path != a {
		t.Fatalf("expected the late event of the old watcher on %s, got %+v", a, ev)
	}
	// ...which is not a touch of the new trap.
	if sh, ok := tw.share(ev); ok {
		t.Fatalf("late event of the previous watcher freezes %s again", sh)
	}
	noAcceptedTrapEvent(t, &tw, events, 700*time.Millisecond)

	// Detection stays armed after the release: touching the new trap counts.
	f, err := os.OpenFile(a, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("encrypted again")
	f.Close()
	for {
		ev = nextTrapEvent(t, events)
		if sh, ok := tw.share(ev); ok {
			if sh != "Photos" || ev.path != a {
				t.Fatalf("wrong trap reported: %+v %s", ev, sh)
			}
			break
		}
	}
	// The untouched trap is still watched too.
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	for {
		ev = nextTrapEvent(t, events)
		if _, ok := tw.share(ev); ok && ev.path == b {
			break
		}
	}
}

// A stopped watcher passes on nothing more, even for events already queued.
func TestTrapStoppedWatcherSilent(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, trapNames[0])
	if err := os.WriteFile(a, []byte(trapContent), 0o664); err != nil {
		t.Fatal(err)
	}
	events := make(chan trapEvent, 64)
	var tw trapWatch
	tw.arm(map[string]string{a: "Photos"}, events)
	tw.stop()
	if err := os.Rename(a, a+".aside"); err != nil {
		t.Fatal(err)
	}
	noAcceptedTrapEvent(t, &tw, events, 700*time.Millisecond)
	if len(events) != 0 {
		t.Errorf("stopped watcher still sends events: %d", len(events))
	}
}

// After a release, the SMB operations made before it (the attack that froze
// the share, or the account's ordinary work) no longer name the account
// behind a trap touched later; operations made after the release still do.
func TestWhoTouchedAfterRelease(t *testing.T) {
	recentSMB.Lock()
	saved, savedRel := recentSMB.ops, recentSMB.released
	recentSMB.ops, recentSMB.released = nil, nil
	recentSMB.Unlock()
	defer func() {
		recentSMB.Lock()
		recentSMB.ops, recentSMB.released = saved, savedRel
		recentSMB.Unlock()
	}()
	file := "no-such-trap-" + t.Name()
	rememberSMB("alice", "192.0.2.10", "Photos")
	rememberSMB("carol", "192.0.2.12", "Documents")
	if u, ip := whoTouched("Photos", file); u != "alice" || ip != "192.0.2.10" {
		t.Fatalf("before release: %q %q", u, ip)
	}
	shareReleased("Photos")
	if u, _ := whoTouched("Photos", file); u != "" {
		t.Fatalf("operation from before the release blamed: %q", u)
	}
	if u, _ := whoTouched("Documents", file); u != "carol" {
		t.Fatalf("other share affected by the release: %q", u)
	}
	time.Sleep(2 * time.Millisecond)
	rememberSMB("bob", "192.0.2.11", "Photos")
	if u, ip := whoTouched("Photos", file); u != "bob" || ip != "192.0.2.11" {
		t.Fatalf("after release: %q %q", u, ip)
	}
}

// Trap files are written while other goroutines start programs (setfacl,
// the Samba reload, exportfs when a share is released or the protection
// turned on). A child forked while the new trap is open inherits its
// descriptor until its exec: the last close, and so IN_CLOSE_WRITE, came
// after the trap was being watched, and the share froze with nobody having
// touched it. Placing a trap must never look like a touch of it.
func TestTrapWriteNotSeenThroughFork(t *testing.T) {
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = exec.Command("true").Run()
			}
		}()
	}
	// One inotify descriptor, as the trap loop's watcher: each trap is
	// watched right after it is written.
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	dir := t.TempDir()
	for i := range 500 {
		p := filepath.Join(dir, fmt.Sprintf("trap%03d", i))
		if err := writeTrap(p); err != nil {
			t.Fatal(err)
		}
		if _, err := syscall.InotifyAddWatch(fd, p, syscall.IN_MODIFY|syscall.IN_CLOSE_WRITE|syscall.IN_MOVE_SELF|syscall.IN_DELETE_SELF); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
	time.Sleep(200 * time.Millisecond)
	buf := make([]byte, 64*1024)
	if n, _ := syscall.Read(fd, buf); n > 0 {
		ev := (*syscall.InotifyEvent)(unsafe.Pointer(&buf[0]))
		t.Fatalf("trap seen as changed after it was placed (mask %#x): a forked child closed it after it was watched", ev.Mask)
	}
}
