// Live GPU usage: utilization and VRAM of each render node, and the
// processes (hence the apps) using an NVIDIA card. Read from sysfs for
// i915/amdgpu-style drivers, from nvidia-smi for NVIDIA (variables for
// tests, like the rest of the package).
package gpu

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"strataos/internal/sys"
)

// CardUsage is the live state of one render node.
type CardUsage struct {
	Node      string `json:"node"` // /dev/dri/renderD128
	Util      int    `json:"util"` // percent; -1 when unknown
	VRAMUsed  int64  `json:"vramUsed,omitempty"`
	VRAMTotal int64  `json:"vramTotal,omitempty"`
	NVIDIA    bool   `json:"nvidia,omitempty"`
}

// NVIDIAProc is one process using the NVIDIA GPU (nvidia-smi compute apps).
type NVIDIAProc struct {
	PID    int   `json:"pid"`
	MemMiB int64 `json:"memMiB"`
}

// runSMI runs nvidia-smi (a variable for tests).
var runSMI = func(args ...string) (string, error) {
	return sys.Run("nvidia-smi", args...)
}

// nvidiaGPUQuery reads utilization and memory of every NVIDIA card.
func nvidiaGPUQuery() (util []int, memUsed, memTotal []int64, err error) {
	out, err := runSMI("--query-gpu=utilization.gpu,memory.used,memory.total", "--format=csv,noheader,nounits")
	if err != nil {
		return nil, nil, nil, err
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, ",")
		if len(f) != 3 {
			continue
		}
		u, _ := strconv.Atoi(strings.TrimSpace(f[0]))
		mu, _ := strconv.ParseInt(strings.TrimSpace(f[1]), 10, 64)
		t, _ := strconv.ParseInt(strings.TrimSpace(f[2]), 10, 64)
		util = append(util, u)
		memUsed = append(memUsed, mu*1024*1024)
		memTotal = append(memTotal, t*1024*1024)
	}
	return util, memUsed, memTotal, nil
}

// NVIDIAProcesses lists the processes using the NVIDIA GPU with their memory.
func NVIDIAProcesses() ([]NVIDIAProc, error) {
	out, err := runSMI("--query-compute-apps=pid,used_memory", "--format=csv,noheader,nounits")
	if err != nil {
		return nil, err
	}
	var out2 []NVIDIAProc
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, ",")
		if len(f) != 2 || strings.TrimSpace(f[0]) == "" {
			continue
		}
		pid, err1 := strconv.Atoi(strings.TrimSpace(f[0]))
		mem, err2 := strconv.ParseInt(strings.TrimSpace(f[1]), 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out2 = append(out2, NVIDIAProc{PID: pid, MemMiB: mem})
	}
	return out2, nil
}

// Usage reads the live utilization of every render node. For NVIDIA cards it
// comes from nvidia-smi; for the others (i915, amdgpu…) from sysfs
// gpu_busy_percent, and the VRAM from mem_info_vram_* when the driver
// exposes it.
func Usage() []CardUsage {
	gpus := Scan()
	nUtil, nMemU, nMemT, nErr := nvidiaGPUQuery()
	nIdx := 0
	out := make([]CardUsage, 0, len(gpus))
	for _, g := range gpus {
		u := CardUsage{Node: g.Node, Util: -1}
		if g.Vendor == VendorNVIDIA {
			u.NVIDIA = true
			if nErr == nil && nIdx < len(nUtil) {
				u.Util = nUtil[nIdx]
				u.VRAMUsed = nMemU[nIdx]
				u.VRAMTotal = nMemT[nIdx]
			}
			nIdx++
			out = append(out, u)
			continue
		}
		dev := filepath.Join(SysRoot, "sys/class/drm", filepath.Base(g.Node), "device")
		if b := readTrim(filepath.Join(dev, "gpu_busy_percent")); b != "" {
			if v, err := strconv.Atoi(b); err == nil {
				u.Util = v
			}
		}
		if b := readTrim(filepath.Join(dev, "mem_info_vram_used")); b != "" {
			u.VRAMUsed, _ = strconv.ParseInt(b, 10, 64)
		}
		if b := readTrim(filepath.Join(dev, "mem_info_vram_total")); b != "" {
			u.VRAMTotal, _ = strconv.ParseInt(b, 10, 64)
		}
		out = append(out, u)
	}
	return out
}

// ProcRoot is where cgroups are read ("/proc"; tests point it elsewhere).
var ProcRoot = "/proc"

// ContainerOfPID maps a host PID to its container id ("" if not in a
// container), reading the cgroup of the process.
func ContainerOfPID(pid int) string {
	b, err := os.ReadFile(fmt.Sprintf("%s/%d/cgroup", ProcRoot, pid))
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(b))
	// cgroup v2: "0::/docker/<id>" or ".../docker-<id>.scope"; v1: "...:/docker/<id>"
	if i := strings.LastIndex(line, "/docker/"); i >= 0 {
		id := strings.TrimSuffix(line[i+len("/docker/"):], ".scope")
		if len(id) >= 12 {
			return id
		}
	}
	if i := strings.Index(line, "docker-"); i >= 0 {
		id := strings.TrimSuffix(line[i+len("docker-"):], ".scope")
		if len(id) >= 12 {
			return id
		}
	}
	return ""
}
