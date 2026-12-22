package health

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"strataos/internal/storage"
)

// Recorded smartctl -j -a outputs (testdata/smart): the prediction reads
// them through the same parser as the live readings.

type reading struct {
	file string
	ago  time.Duration // age of the reading
}

func fixture(t *testing.T, name string) *storage.SmartInfo {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "smart", name))
	if err != nil {
		t.Fatal(err)
	}
	info, err := storage.ParseSmartJSON("/dev/sda", b)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// facts builds the history of a disk from readings, oldest first.
func facts(t *testing.T, kind string, now time.Time, rs ...reading) DiskFacts {
	t.Helper()
	var f DiskFacts
	f.Kind = kind
	for _, r := range rs {
		info := fixture(t, r.file)
		f.Points = append(f.Points, Point{T: now.Add(-r.ago).Unix(), SmartSample: info.Sample()})
		f.Passed = info.Passed
	}
	return f
}

const d = 24 * time.Hour

func TestPredictFixtures(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		f      DiskFacts
		level  string
		reason string
		args   []string
		field  string
	}{
		{"healthy disk, a month of readings", facts(t, "hdd", now, reading{"hdd-healthy.json", 30 * d}, reading{"hdd-healthy.json", 15 * d}, reading{"hdd-healthy.json", 0}),
			VerdictOK, "No sign of wear", nil, ""},
		{"healthy disk, first reading", facts(t, "hdd", now, reading{"hdd-healthy.json", 0}),
			VerdictOK, "No sign of wear", nil, ""},
		{"a few reallocated sectors for months: watch, not replace", facts(t, "hdd", now, reading{"hdd-realloc-stable.json", 200 * d}, reading{"hdd-realloc-stable.json", 20 * d}, reading{"hdd-realloc-stable.json", 0}),
			VerdictWatch, "{0} damaged sectors, not increasing", []string{"8"}, "sectors"},
		{"first damaged sectors appear once: watch", facts(t, "hdd", now, reading{"hdd-degrading-d00.json", 12 * d}, reading{"hdd-degrading-d10.json", 2 * d}, reading{"hdd-degrading-d10.json", 0}),
			VerdictWatch, "{0} new damaged sectors in the last 30 days", []string{"10"}, "sectors"},
		{"damaged sectors appear again and again: replace within weeks", facts(t, "hdd", now, reading{"hdd-degrading-d00.json", 27 * d}, reading{"hdd-degrading-d10.json", 17 * d}, reading{"hdd-degrading-d20.json", 7 * d}),
			VerdictSoon, "Damaged sectors keep appearing: at this pace their number doubles in about {0} days", []string{"20"}, "sectors"},
		{"a burst of damaged sectors within a week: replace now", facts(t, "hdd", now, reading{"hdd-degrading-d00.json", 27 * d}, reading{"hdd-degrading-d10.json", 17 * d}, reading{"hdd-degrading-d20.json", 7 * d}, reading{"hdd-degrading-d27.json", 0}),
			VerdictNow, "{0} new damaged sectors in the last 7 days", []string{"216"}, "sectors"},
		{"many unreadable sectors: replace now", facts(t, "hdd", now, reading{"hdd-pending-many.json", 0}),
			VerdictNow, "{0} sectors can no longer be read", []string{"120"}, "sectors"},
		{"SMART check failed", facts(t, "hdd", now, reading{"hdd-failing.json", 0}),
			VerdictNow, "The disk fails its own health check (SMART)", nil, ""},
		{"cable errors growing: watch the cable, not the disk", facts(t, "hdd", now, reading{"hdd-healthy.json", 5 * d}, reading{"hdd-crc.json", 0}),
			VerdictWatch, "Cable errors are increasing: check the cable of this disk (the disk itself is fine)", nil, "crc"},
		{"old cable errors that stopped: fine", facts(t, "hdd", now, reading{"hdd-crc.json", 60 * d}, reading{"hdd-crc.json", 0}),
			VerdictOK, "No sign of wear", nil, ""},
		{"disk running hot", facts(t, "hdd", now, reading{"hdd-hot.json", 2 * time.Hour}, reading{"hdd-hot.json", time.Hour}, reading{"hdd-hot.json", 0}),
			VerdictWatch, "The disk runs hot ({0} °C): check the fans and the air flow", []string{"58"}, "tp"},
		{"one hot reading among cool ones: fine", facts(t, "hdd", now, reading{"hdd-healthy.json", 2 * time.Hour}, reading{"hdd-healthy.json", time.Hour}, reading{"hdd-hot.json", 0}),
			VerdictOK, "No sign of wear", nil, ""},
		{"old hard disk", facts(t, "hdd", now, reading{"hdd-old.json", 0}),
			VerdictWatch, "The disk has been running for about {0} years: older disks fail more often", []string{"6"}, "poh"},
		{"SATA SSD at 91 % wear", facts(t, "ssd", now, reading{"ssd-sata-worn.json", 0}),
			VerdictSoon, "The SSD has used a large part of its rated endurance ({0}%)", []string{"91"}, "us"},
		{"NVMe healthy", facts(t, "nvme", now, reading{"nvme-healthy.json", 10 * d}, reading{"nvme-healthy.json", 0}),
			VerdictOK, "No sign of wear", nil, ""},
		{"NVMe worn out", facts(t, "nvme", now, reading{"nvme-worn.json", 0}),
			VerdictNow, "The SSD has used up its rated endurance", nil, "us"},
		{"NVMe media errors, not increasing", facts(t, "nvme", now, reading{"nvme-media-errors.json", 20 * d}, reading{"nvme-media-errors.json", 0}),
			VerdictWatch, "{0} media errors, not increasing", []string{"6"}, "me"},
		{"NVMe media errors appearing", facts(t, "nvme", now, reading{"nvme-healthy.json", 20 * d}, reading{"nvme-media-errors.json", 0}),
			VerdictWatch, "{0} new media errors in the last 30 days", []string{"6"}, "me"},
		{"no SMART data", DiskFacts{Kind: "hdd"}, VerdictUnknown, "This disk gives no health data", nil, ""},
	}
	for _, c := range cases {
		v := Predict(c.f, now)
		if v.Level != c.level || v.Reason != c.reason || v.Field != c.field || len(v.Args) != len(c.args) {
			t.Errorf("%s: got %+v, want %s %q %v %s", c.name, v, c.level, c.reason, c.args, c.field)
			continue
		}
		for i := range c.args {
			if v.Args[i] != c.args[i] {
				t.Errorf("%s: args %v, want %v", c.name, v.Args, c.args)
			}
		}
	}
}

func TestPredictCounterReset(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	// The disk was replaced by another with the same serial reported (or
	// its counters were reset): a fall is not a rise.
	f := facts(t, "hdd", now, reading{"hdd-degrading-d27.json", 20 * d}, reading{"hdd-healthy.json", 10 * d}, reading{"hdd-healthy.json", 0})
	if v := Predict(f, now); v.Level != VerdictOK {
		t.Errorf("counters back to zero: %+v", v)
	}
}

func TestVerdictText(t *testing.T) {
	v := Verdict{Reason: "{0} sectors can no longer be read", Args: []string{"120"}}
	if v.Text() != "120 sectors can no longer be read" {
		t.Error(v.Text())
	}
	if VerdictRank(VerdictNow) <= VerdictRank(VerdictSoon) || VerdictRank(VerdictSoon) <= VerdictRank(VerdictWatch) || VerdictRank(VerdictOK) != 0 {
		t.Error("rank order")
	}
}

func TestPredictFastDoubling(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	// 6 new reallocated sectors a day for 20 days, a few at a time (no
	// burst of 50 in a week): 120 sectors doubling in about 20 days.
	var f DiskFacts
	for i := 20; i >= 0; i-- {
		re := int64(6 * (20 - i))
		f.Points = append(f.Points, Point{T: now.Add(-time.Duration(i) * d).Unix(), SmartSample: storage.SmartSample{Reallocated: &re}})
	}
	v := Predict(f, now)
	if v.Level != VerdictSoon || v.Args[0] != "20" {
		t.Errorf("steady growth: %+v", v)
	}
	// Twice as fast with the same count: doubling in 10 days, replace now.
	for i := range f.Points {
		re := *f.Points[i].Reallocated
		f.Points[i].T = now.Add(-time.Duration(len(f.Points)-1-i) * d / 2).Unix()
		f.Points[i].Reallocated = &re
	}
	if v := Predict(f, now); v.Level != VerdictNow || v.Reason != "Damaged sectors keep appearing: at this pace their number doubles in about {0} days" {
		t.Errorf("fast growth: %+v", v)
	}
}
