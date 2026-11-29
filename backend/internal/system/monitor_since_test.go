package system

import "testing"

func TestHistorySince(t *testing.T) {
	m := &Monitor{max: 180}
	for i := int64(1); i <= 5; i++ {
		m.history = append(m.history, Sample{Time: i * 1000})
	}
	if h, _ := m.HistorySince(0); len(h) != 5 {
		t.Fatalf("all: %d", len(h))
	}
	if h, _ := m.HistorySince(3000); len(h) != 2 || h[0].Time != 4000 {
		t.Fatalf("since 3000: %v", h)
	}
	if h, _ := m.HistorySince(9000); len(h) != 0 {
		t.Fatalf("since newest: %v", h)
	}
	if h, _ := m.HistorySince(2500); len(h) != 3 {
		t.Fatalf("between: %v", h)
	}
}

func TestMonitorIdleAndTouch(t *testing.T) {
	m := &Monitor{max: 180, wake: make(chan struct{}, 1), idle: true}
	m.Touch()
	if h, _ := m.History(); len(h) != 1 {
		t.Fatalf("touch from idle: %d samples", len(h))
	}
	m.wakeMu.Lock()
	idle := m.idle
	m.wakeMu.Unlock()
	if idle {
		t.Fatal("still idle")
	}
	select {
	case <-m.wake:
	default:
		t.Fatal("loop not woken")
	}
	m.Touch() // active: no extra sample
	if h, _ := m.History(); len(h) != 1 {
		t.Fatalf("touch while active: %d samples", len(h))
	}
}
