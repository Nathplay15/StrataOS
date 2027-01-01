package api

import (
	"testing"

	"strataos/internal/storage"
)

// A volume's own low-space warning replaces the one of the NAS; without one,
// nothing changes.
func TestVolumeOwnLimit(t *testing.T) {
	vol := func(used int64, own int) volumeSummary {
		return volumeSummary{Name: "main", Health: "healthy", FullPct: own, Usage: storage.Usage{Total: 100, Used: used}}
	}
	for _, c := range []struct {
		used int64
		own  int
		want int
	}{{91, 0, 1}, {89, 0, 0}, {91, 95, 0}, {96, 95, 1}, {75, 70, 1}, {65, 70, 0}} {
		if a := storageAlerts(nil, nil, []volumeSummary{vol(c.used, c.own)}, false, 90); len(a) != c.want {
			t.Errorf("%d%% used, own limit %d: %d alerts, want %d", c.used, c.own, len(a), c.want)
		}
	}
	sp := func(v ...fleetVol) fleetSpace { return fleetSpaceOf(v) }
	a, b := fleetVol{Name: "a", Total: 100, Used: 93, FullPct: 95}, fleetVol{Name: "b", Total: 100, Used: 75, FullPct: 70}
	if n, _ := overLimit(sp(a), 90); n != "" {
		t.Errorf("below its own limit: %q", n)
	}
	if n, p := overLimit(sp(a, b), 90); n != "b" || p != 75 {
		t.Errorf("above its own limit: %q %v", n, p)
	}
	if n, _ := overLimit(sp(fleetVol{Name: "c", Total: 100, Used: 90}), 90); n != "c" {
		t.Errorf("the limit of the NAS: %q", n)
	}
}
