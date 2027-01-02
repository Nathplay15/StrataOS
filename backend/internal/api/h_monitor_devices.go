package api

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/system"
)

// The Task Manager per device: GET /api/system/stats/devices lists the
// network ports, the drives and the volumes with their speed now;
// ?net=<port>, ?disk=<name> or ?volume=<name> adds the history of one.

type netPortStat struct {
	Name string   `json:"name"`
	Up   bool     `json:"up"`
	Mbps int      `json:"mbps,omitempty"` // link speed, 0 when unknown
	IPs  []string `json:"ips"`
	Rx   float64  `json:"rx"` // bytes/s now
	Tx   float64  `json:"tx"`
	// Received and sent since the NAS started, in bytes.
	RxTotal uint64 `json:"rxTotal"`
	TxTotal uint64 `json:"txTotal"`
}

type blockStat struct {
	Name  string  `json:"name"`
	Read  float64 `json:"read"`
	Write float64 `json:"write"`
}

func netPorts(now map[string]system.IO, totals map[string][2]uint64) []netPortStat {
	out := []netPortStat{}
	for name, tot := range totals {
		p := netPortStat{Name: name, IPs: []string{}, Rx: now[name][0], Tx: now[name][1], RxTotal: tot[0], TxTotal: tot[1]}
		if i, err := net.InterfaceByName(name); err == nil {
			p.Up = i.Flags&net.FlagRunning != 0
			addrs, _ := i.Addrs()
			for _, a := range addrs {
				if n, ok := a.(*net.IPNet); ok && !n.IP.IsLinkLocalUnicast() {
					p.IPs = append(p.IPs, n.IP.String())
				}
			}
		}
		if b, err := os.ReadFile(filepath.Join("/sys/class/net", name, "speed")); err == nil && p.Up {
			if v, _ := strconv.Atoi(strings.TrimSpace(string(b))); v > 0 {
				p.Mbps = v
			}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// volumeBlocks gives the block devices of each mounted volume by name. ZFS
// pools are left out: their drives are measured, not the pool.
func (s *Server) volumeBlocks() (names []string, blocks map[string][]string) {
	var vols []store.Volume
	s.store.Read(func(st *store.State) {
		for _, v := range st.Volumes {
			vols = append(vols, *v)
		}
	})
	blocks = map[string][]string{}
	for _, v := range vols {
		if !storage.IsMountpoint(v.MountPoint) {
			continue
		}
		devices := storage.DevicesByUUID(v.UUID)
		if len(devices) == 0 {
			devices = v.Devices
		}
		if b := system.BlockNames(devices); len(b) > 0 {
			names = append(names, v.Name)
			blocks[v.Name] = b
		}
	}
	return names, blocks
}

func (s *Server) monitorDeviceRoutes() {
	s.admin("GET /api/system/stats/devices", func(r *http.Request) (any, error) {
		s.monitor.Touch()
		disks, volumes := []blockStat{}, []blockStat{}
		for _, d := range s.monitor.Disks() {
			now, _ := s.monitor.DiskNow([]string{d})
			disks = append(disks, blockStat{d, now[0], now[1]})
		}
		names, blocks := s.volumeBlocks()
		for _, v := range names {
			if now, ok := s.monitor.DiskNow(blocks[v]); ok {
				volumes = append(volumes, blockStat{v, now[0], now[1]})
			}
		}
		history := []system.IOPoint{}
		q := r.URL.Query()
		switch {
		case q.Get("net") != "":
			history = s.monitor.DeviceHistory(true, []string{q.Get("net")})
		case q.Get("disk") != "":
			history = s.monitor.DeviceHistory(false, []string{q.Get("disk")})
		case q.Get("volume") != "":
			history = s.monitor.DeviceHistory(false, blocks[q.Get("volume")])
		}
		return map[string]any{"ports": netPorts(s.monitor.NetNow(), s.monitor.NetTotals()), "disks": disks, "volumes": volumes, "history": history}, nil
	})
}
