package docker

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Editing a container: its settings as the creation form shows them (to
// edit it, recreating it with the same settings, or to duplicate it).

// SpecFromInspect reads the settings of a container (docker inspect ctr,
// docker image inspect img of its image) as a creation request: what was
// set on the container, not what it inherits from its image.
func SpecFromInspect(ctr, img map[string]any) CreateReq {
	s, _, _, _ := containerService(ctr, img)
	cfg, host := asMap(ctr["Config"]), asMap(ctr["HostConfig"])
	r := CreateReq{
		Name:       strings.TrimPrefix(fmt.Sprint(ctr["Name"]), "/"),
		Image:      s.Image,
		Ports:      []PortMap{},
		Volumes:    []VolumeMap{},
		Env:        map[string]string{},
		Labels:     map[string]string{},
		Command:    s.Command,
		Privileged: s.Privileged,
		CapAdd:     nonNilStrings(s.CapAdd),
		CapDrop:    nonNilStrings(s.CapDrop),
		DNS:        nonNilStrings(s.DNS),
		User:       s.User,
		Hostname:   s.Hostname,
		Devices:    nonNilStrings(s.Devices),
	}
	if r.Command == nil {
		r.Command = []string{}
	}
	for k, v := range s.Environment {
		if k == "TZ" {
			r.Timezone = v
			continue
		}
		r.Env[k] = v
	}
	for k, v := range s.Labels {
		if k != "io.strataos.managed" {
			r.Labels[k] = v
		}
	}
	rp := asMap(host["RestartPolicy"])
	r.Restart, _ = rp["Name"].(string)
	if r.Restart == "" {
		r.Restart = "no"
	}
	if nm, _ := host["NetworkMode"].(string); nm != "default" && nm != "bridge" {
		r.Network = nm
	}
	if m, ok := host["Memory"].(float64); ok && m > 0 {
		r.MemoryMB = int64(m) / (1024 * 1024)
	}
	if c, ok := host["NanoCpus"].(float64); ok && c > 0 {
		r.CPUs = c / 1e9
	}
	for k, list := range asMap(host["PortBindings"]) {
		port, proto, _ := strings.Cut(k, "/")
		cp, _ := strconv.Atoi(port)
		for _, b := range asSlice(list) {
			bm := asMap(b)
			hp, _ := strconv.Atoi(fmt.Sprint(bm["HostPort"]))
			hip, _ := bm["HostIp"].(string)
			r.Ports = append(r.Ports, PortMap{Host: hp, Container: cp, Protocol: proto, HostIP: hip})
		}
	}
	sort.Slice(r.Ports, func(i, j int) bool { return r.Ports[i].Container < r.Ports[j].Container })
	for _, m := range asSlice(ctr["Mounts"]) {
		mm := asMap(m)
		dst, _ := mm["Destination"].(string)
		ro := false
		if rw, ok := mm["RW"].(bool); ok && !rw {
			ro = true
		}
		switch mm["Type"] {
		case "bind":
			src, _ := mm["Source"].(string)
			r.Volumes = append(r.Volumes, VolumeMap{Source: src, Target: dst, ReadOnly: ro})
		case "volume":
			n, _ := mm["Name"].(string)
			r.Volumes = append(r.Volumes, VolumeMap{Source: n, Target: dst, ReadOnly: ro})
		}
	}
	if lc := asMap(host["LogConfig"]); lc["Type"] == "json-file" {
		c := asMap(lc["Config"])
		r.LogMaxSize, _ = c["max-size"].(string)
		if n, err := strconv.Atoi(fmt.Sprint(c["max-file"])); err == nil {
			r.LogMaxFiles = n
		}
	}
	if hc := s.Healthcheck; hc != nil && len(hc.Test) > 0 {
		h := &HealthCheck{Retries: hc.Retries}
		switch hc.Test[0] {
		case "CMD-SHELL":
			h.Test = strings.Join(hc.Test[1:], " ")
		case "CMD":
			h.Test = strings.Join(hc.Test[1:], " ")
		case "NONE":
		default:
			h.Test = strings.Join(hc.Test, " ")
		}
		ihc := asMap(cfg["Healthcheck"])
		if v, ok := ihc["Interval"].(float64); ok {
			h.Interval = int(v / 1e9)
		}
		if v, ok := ihc["Timeout"].(float64); ok {
			h.Timeout = int(v / 1e9)
		}
		if h.Test != "" {
			r.Healthcheck = h
		}
	}
	return r
}

func nonNilStrings(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// EditBody is the create body recreating container ctr (from RecreateSpec)
// with the settings of r. The networks to connect after creation are
// dropped when r changes the network.
func EditBody(base, extra map[string]any, r CreateReq) (map[string]any, map[string]any, error) {
	if err := r.Check(); err != nil {
		return nil, nil, err
	}
	oldMode, _ := asMap(base["HostConfig"])["NetworkMode"].(string)
	r.apply(base)
	labels := asMap(base["Labels"])
	if labels == nil {
		labels = map[string]any{}
	}
	for k := range labels {
		if _, keep := r.Labels[k]; !keep && k != "io.strataos.managed" {
			delete(labels, k)
		}
	}
	for k, v := range r.Labels {
		labels[k] = v
	}
	base["Labels"] = labels
	newMode, _ := asMap(base["HostConfig"])["NetworkMode"].(string)
	if newMode != oldMode && !(oldMode == "default" && newMode == "bridge") {
		delete(base, "NetworkingConfig")
		extra = map[string]any{}
	}
	return base, extra, nil
}

// Device is a device of the NAS that can be given to a container.
type Device struct {
	Path string `json:"path"`
	// Kind: gpu | gpu-render | nvidia | serial | usb | video | sound
	Kind string `json:"kind"`
}

// DevRoot is /dev (a variable for tests).
var DevRoot = "/dev"

// Devices lists the devices worth giving to a container: the graphics card
// (/dev/dri, for hardware video transcoding), USB serial adapters (Zigbee,
// Z-Wave sticks), USB buses, video capture and sound devices.
func Devices() []Device {
	out := []Device{}
	for _, d := range []struct{ glob, kind string }{
		{"dri", "gpu"}, {"dri/renderD*", "gpu-render"}, {"nvidia0", "nvidia"},
		{"serial/by-id/*", "serial"}, {"ttyUSB*", "serial"}, {"ttyACM*", "serial"},
		{"bus/usb", "usb"}, {"video*", "video"}, {"snd", "sound"},
	} {
		m, _ := filepath.Glob(filepath.Join(DevRoot, d.glob))
		sort.Strings(m)
		for _, p := range m {
			st, err := os.Stat(p)
			if err == nil && (st.Mode()&os.ModeDevice != 0 || st.IsDir()) {
				out = append(out, Device{Path: "/dev/" + strings.TrimPrefix(p, DevRoot+"/"), Kind: d.kind})
			}
		}
	}
	return out
}
