package stt

import (
	"context"
	"sync"
	"syscall"
)

// Pauser holds the transcription processes of a context so a background
// transcription can be paused (SIGSTOP of their process group) while the
// NAS is busy or runs on battery, and resumed where it stopped (SIGCONT),
// instead of starting a long film again.
type Pauser struct {
	mu     sync.Mutex
	groups map[int]bool
	paused bool
}

type pauserKey struct{}

// WithPauser returns a context whose transcription processes p can pause.
func WithPauser(ctx context.Context, p *Pauser) context.Context {
	return context.WithValue(ctx, pauserKey{}, p)
}

func pauserOf(ctx context.Context) *Pauser {
	p, _ := ctx.Value(pauserKey{}).(*Pauser)
	return p
}

// signal is replaced in tests.
var signal = func(pgid int, sig syscall.Signal) { _ = syscall.Kill(-pgid, sig) }

// add records a process group leader started under the pauser (stopped
// at once while paused).
func (p *Pauser) add(pgid int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.groups == nil {
		p.groups = map[int]bool{}
	}
	p.groups[pgid] = true
	if p.paused {
		signal(pgid, syscall.SIGSTOP)
	}
}

func (p *Pauser) remove(pgid int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.groups, pgid)
}

// Pause stops the processes (and those started later) until Resume.
func (p *Pauser) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.paused {
		return
	}
	p.paused = true
	for g := range p.groups {
		signal(g, syscall.SIGSTOP)
	}
}

// Resume lets the processes run again.
func (p *Pauser) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.paused {
		return
	}
	p.paused = false
	for g := range p.groups {
		signal(g, syscall.SIGCONT)
	}
}

// Paused reports whether the processes are stopped.
func (p *Pauser) Paused() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.paused
}
