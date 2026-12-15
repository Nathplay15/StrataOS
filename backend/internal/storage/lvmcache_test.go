package storage

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRemoveVGSucceedsAfterRetries(t *testing.T) {
	// Post-unmount race: lvremove and vgremove report the filesystem in
	// use twice, then the device is released.
	calls := map[string]int{}
	run := func(name string, args ...string) (string, error) {
		calls[name]++
		if calls[name] <= 2 {
			return "", errors.New(name + ": Logical volume vol_cached/data contains a filesystem in use")
		}
		return "", nil
	}
	var slept time.Duration
	sleep := func(d time.Duration) { slept += d }
	if err := removeVG(run, sleep, "vol_cached"); err != nil {
		t.Fatalf("removeVG: %v", err)
	}
	if calls["lvremove"] != 3 || calls["vgremove"] != 3 {
		t.Errorf("calls: %v", calls)
	}
	if slept <= 0 || slept > 30*time.Second {
		t.Errorf("total backoff %v, want within (0, 30s]", slept)
	}
}

func TestRemoveVGPersistentFailureIsReported(t *testing.T) {
	calls := map[string]int{}
	run := func(name string, args ...string) (string, error) {
		calls[name]++
		return "", errors.New(name + ": contains a filesystem in use")
	}
	var slept time.Duration
	err := removeVG(run, func(d time.Duration) { slept += d }, "vol_cached")
	if err == nil {
		t.Fatal("persistent failure must be reported")
	}
	// Both errors surface: lvremove is no longer silently ignored.
	if !strings.Contains(err.Error(), "lvremove") || !strings.Contains(err.Error(), "vgremove") {
		t.Errorf("error should mention lvremove and vgremove: %v", err)
	}
	if calls["lvremove"] != calls["vgremove"] || calls["lvremove"] < 2 {
		t.Errorf("calls: %v", calls)
	}
	if slept > 30*time.Second {
		t.Errorf("retries must stay bounded, slept %v", slept)
	}
}

func TestRemoveVGEmptyGroupStillRemoved(t *testing.T) {
	// A group with no logical volume left makes lvremove fail; vgremove
	// succeeding is what counts.
	run := func(name string, args ...string) (string, error) {
		if name == "lvremove" {
			return "", errors.New("lvremove: No logical volumes found")
		}
		return "", nil
	}
	if err := removeVG(run, func(time.Duration) { t.Error("no retry expected") }, "vol_empty"); err != nil {
		t.Fatalf("removeVG: %v", err)
	}
}

func TestRemoveVGDeactivatesBeforeRemoval(t *testing.T) {
	// Cached volume (e2e regression): the dm-cache LV stays active after unmount and udev
	// re-probes it, so the group must be deactivated and udev settled
	// before lvremove, on every attempt.
	var order []string
	run := func(name string, args ...string) (string, error) {
		order = append(order, name)
		if name == "lvremove" && len(order) < 9 {
			return "", errors.New("lvremove: contains a filesystem in use")
		}
		if name == "vgremove" && len(order) < 9 {
			return "", errors.New("vgremove: contains a filesystem in use")
		}
		return "", nil
	}
	if err := removeVG(run, func(time.Duration) {}, "vol_cached"); err != nil {
		t.Fatalf("removeVG: %v", err)
	}
	want := []string{"lvconvert", "lvchange", "udevadm", "lvremove", "vgremove", "lvchange", "udevadm", "lvremove", "vgremove"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Errorf("order %v, want %v", order, want)
	}
}
