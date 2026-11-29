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
