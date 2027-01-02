package engine

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

// winWatcher behaves like fsnotify's Windows watcher: one reader goroutine
// delivers the events (blocking until one is read, or until Close) and only
// between two deliveries serves Add and Remove, whose callers wait for it.
type winWatcher struct {
	ev      chan fsnotify.Event
	er      chan error
	queue   chan fsnotify.Event
	req     chan chan error
	closing chan chan struct{}
	closed  chan struct{}
	once    sync.Once

	mu     sync.Mutex
	onAdd  func() // run once, by the first Add, before it reaches the reader
	onAddW chan struct{}
}

func newWinWatcher() *winWatcher {
	w := &winWatcher{
		ev: make(chan fsnotify.Event), er: make(chan error), queue: make(chan fsnotify.Event),
		req: make(chan chan error), closing: make(chan chan struct{}), closed: make(chan struct{}),
	}
	go w.reader()
	return w
}

func (w *winWatcher) reader() {
	finish := func(c chan struct{}) { close(w.ev); close(w.er); close(w.closed); close(c) }
	for {
		select {
		case e := <-w.queue:
			select { // sendEvent: until someone reads it, or Close
			case w.ev <- e:
			case c := <-w.closing:
				finish(c)
				return
			}
		case reply := <-w.req:
			reply <- nil
		case c := <-w.closing:
			finish(c)
			return
		}
	}
}

func (w *winWatcher) call() error {
	reply := make(chan error, 1)
	select {
	case w.req <- reply:
		return <-reply
	case <-w.closed:
		return fsnotify.ErrClosed
	}
}

func (w *winWatcher) Add(string) error {
	w.mu.Lock()
	f := w.onAdd
	w.onAdd = nil
	w.mu.Unlock()
	if f != nil {
		f()
	}
	return w.call()
}

func (w *winWatcher) Remove(string) error { return w.call() }

func (w *winWatcher) Close() error {
	w.once.Do(func() {
		c := make(chan struct{})
		w.closing <- c
		<-c
	})
	return nil
}

func (w *winWatcher) events() <-chan fsnotify.Event { return w.ev }
func (w *winWatcher) errs() <-chan error            { return w.er }

// Stopping while a round adds a folder watch, with a local change arriving
// meanwhile, returns. With Windows' watcher the watch goroutine once left at
// the cancellation: the reader then waited forever to deliver that change,
// the round's Add waited for the reader, and stop and the long poll for the
// round's lock (the desktop-v0.18.1 Windows test run hung 10 minutes in
// pairRun.poll).
func TestStopWhileAddingWatchWindowsWatcher(t *testing.T) {
	for attempt := range 5 {
		h := newHarness(t)
		h.write("Sub dir/a.txt", "x", t0)
		w := newWinWatcher()
		old := newWatcher
		newWatcher = func() (fsWatcher, error) { return w, nil }
		t.Cleanup(func() { newWatcher = old })

		ctx, cancel := context.WithCancel(context.Background())
		// The round's first Add: the engine is stopped (the watch goroutine
		// sees the cancellation), then a local change comes in.
		w.onAdd = func() {
			cancel()
			time.Sleep(50 * time.Millisecond)
			w.queue <- fsnotify.Event{Name: filepath.Join(h.local, "Sub dir", "b.txt"), Op: fsnotify.Create}
		}
		done := make(chan struct{})
		go func() { h.eng.Run(ctx); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			go func() { // unblock the reader so the test's cleanup can end
				for range w.ev {
				}
			}()
			t.Fatalf("Run did not return: stop deadlocked with the watcher (attempt %d)", attempt)
		}
		newWatcher = old
	}
}
