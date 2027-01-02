package app

import (
	"context"
	"testing"
	"time"

	"strataos-sync/internal/config"
	"strataos-sync/internal/engine"
)

// Stopping returns although the engine, in its last round, tells an error and
// asks for its text: both once waited for the lock Stop holds.
func TestStopWhileEngineTellsAnError(t *testing.T) {
	a, err := New(&config.Store{Dir: t.TempDir()}, "test")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.engCancel, a.engDone = cancel, make(chan struct{})
	go func() { // as the engine: its last round ends after the cancellation
		defer close(a.engDone)
		<-ctx.Done()
		_ = a.T("err.e2e.nokey")
		a.onEvent(engine.Event{Kind: "error", Pair: "p1", Path: "a.txt", Msg: "no answer"})
	}()
	done := make(chan struct{})
	go func() { a.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Stop waits for an engine that waits for Stop")
	}
}
