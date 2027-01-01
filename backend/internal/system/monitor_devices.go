package system

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Per-device figures of the Task Manager: each network port and each drive,
// kept beside the totals (Sample) for the same six minutes. A volume is the
// sum of the block devices its file system is on.

// IO is a pair of speeds in bytes/s: received and sent, or read and written.
type IO [2]float64

// devSample is the traffic of every device over one interval.
type devSample struct {
	t    int64
	net  map[string]IO
	disk map[string]IO
}

// IOPoint is one point of the history of a device.
type IOPoint struct {
	T int64   `json:"t"`
	A float64 `json:"a"` // received / read
	B float64 `json:"b"` // sent / written
}

// netCounters reads the byte counters (received, sent) of the network ports
// in /proc/net/dev; keep tells which interfaces count.
func netCounters(data string, keep func(string) bool) map[string][2]uint64 {
	out := map[string][2]uint64{}
	for _, l := range strings.Split(data, "\n") {
		name, rest, ok := strings.Cut(l, ":")
		name = strings.TrimSpace(name)
		if !ok || !keep(name) {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		out[name] = [2]uint64{r, t}
	}
	return out
}

// diskCounters reads the bytes read and written of every block device of
// /proc/diskstats (drives, partitions, RAID arrays, logical volumes).
func diskCounters(data string) map[string][2]uint64 {
	out := map[string][2]uint64{}
	for _, l := range strings.Split(data, "\n") {
		f := strings.Fields(l)
		if len(f) < 10 || strings.HasPrefix(f[2], "loop") || strings.HasPrefix(f[2], "ram") {
			continue
		}
		r, _ := strconv.ParseUint(f[5], 10, 64)
		w, _ := strconv.ParseUint(f[9], 10, 64)
		out[f[2]] = [2]uint64{r * 512, w * 512}
	}
	return out
}

// wholeDisk: a physical drive, not a partition nor an array.
func wholeDisk(name string) bool {
	_, err := os.Stat(filepath.Join("/sys/block", name, "device"))
	return err == nil
}

// speeds turns two readings dt seconds apart into bytes/s. A device that
// just appeared, or whose counters started again, has no speed yet.
func speeds(prev, cur map[string][2]uint64, dt float64) map[string]IO {
	out := make(map[string]IO, len(cur))
	for k, c := range cur {
		p, ok := prev[k]
		if !ok || c[0] < p[0] || c[1] < p[1] || dt <= 0 {
			continue
		}
		out[k] = IO{float64(c[0]-p[0]) / dt, float64(c[1]-p[1]) / dt}
	}
	return out
}

func sumIO(m map[string]IO, names []string) IO {
	var s IO
	for _, n := range names {
		s[0] += m[n][0]
		s[1] += m[n][1]
	}
	return s
}

// NetNow returns the current speed of each network port.
func (m *Monitor) NetNow() map[string]IO {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.devices) == 0 {
		return map[string]IO{}
	}
	return m.devices[len(m.devices)-1].net // never written again once kept
}

// NetTotals returns the bytes received and sent by each network port since
// the NAS started.
func (m *Monitor) NetTotals() map[string][2]uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.prevNets
}

// DiskNow returns the current speed of a set of block devices, added up;
// ok is false when none of them is measured.
func (m *Monitor) DiskNow(names []string) (now IO, ok bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ok = slices.ContainsFunc(names, func(n string) bool { _, has := m.prevDisks[n]; return has })
	if len(m.devices) > 0 {
		now = sumIO(m.devices[len(m.devices)-1].disk, names)
	}
	return now, ok
}

// DeviceHistory returns the history of a network port (net) or of a set of
// block devices, added up.
func (m *Monitor) DeviceHistory(net bool, names []string) []IOPoint {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]IOPoint, 0, len(m.devices))
	for _, d := range m.devices {
		src := d.disk
		if net {
			src = d.net
		}
		s := sumIO(src, names)
		out = append(out, IOPoint{d.t, s[0], s[1]})
	}
	return out
}

// Disks lists the physical drives measured.
func (m *Monitor) Disks() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []string{}
	for n := range m.prevDisks {
		if wholeDisk(n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// BlockNames gives the kernel names ("sda1", "md0", "dm-3") of the devices a
// volume is on; a Btrfs volume on several drives gives them all.
func BlockNames(devices []string) []string {
	return blockNames(devices, "/sys/fs/btrfs")
}

func blockNames(devices []string, btrfsRoot string) []string {
	var out []string
	for _, d := range devices {
		p, err := filepath.EvalSymlinks(d)
		if err != nil {
			continue
		}
		if n := filepath.Base(p); !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	lists, _ := filepath.Glob(filepath.Join(btrfsRoot, "*", "devices"))
	for _, l := range lists {
		es, _ := os.ReadDir(l)
		names := make([]string, len(es))
		for i, e := range es {
			names[i] = e.Name()
		}
		if slices.ContainsFunc(names, func(n string) bool { return slices.Contains(out, n) }) {
			for _, n := range names {
				if !slices.Contains(out, n) {
					out = append(out, n)
				}
			}
		}
	}
	return out
}
