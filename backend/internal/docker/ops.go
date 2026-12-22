package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type PortMap struct {
	Host      int    `json:"host"`
	Container int    `json:"container"`
	Protocol  string `json:"protocol"` // tcp | udp
	HostIP    string `json:"hostIp"`
}

type VolumeMap struct {
	Source   string `json:"source"` // host path or named volume
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
}

type CreateReq struct {
	Name       string            `json:"name"`
	Image      string            `json:"image"`
	Ports      []PortMap         `json:"ports"`
	Volumes    []VolumeMap       `json:"volumes"`
	Env        map[string]string `json:"env"`
	Restart    string            `json:"restart"` // no | always | unless-stopped | on-failure
	Network    string            `json:"network"`
	Command    []string          `json:"command"`
	Privileged bool              `json:"privileged"`
	MemoryMB   int64             `json:"memoryMb"`
	CPUs       float64           `json:"cpus"`
	Labels     map[string]string `json:"labels"`
	Devices    []string          `json:"devices"`
	Start      bool              `json:"start"`
	// More settings (advanced mode).
	CapAdd      []string     `json:"capAdd"`
	CapDrop     []string     `json:"capDrop"`
	User        string       `json:"user"` // uid[:gid] or name the processes run as
	Hostname    string       `json:"hostname"`
	DNS         []string     `json:"dns"`
	Timezone    string       `json:"timezone"`    // TZ of the container ("" = image default)
	LogMaxSize  string       `json:"logMaxSize"`  // log rotation: size of a file (10m)
	LogMaxFiles int          `json:"logMaxFiles"` // and files kept
	Healthcheck *HealthCheck `json:"healthcheck,omitempty"`
}

// HealthCheck is a container health check (a shell command).
type HealthCheck struct {
	Test     string `json:"test"`
	Interval int    `json:"interval"` // seconds
	Timeout  int    `json:"timeout"`  // seconds
	Retries  int    `json:"retries"`
}

var (
	containerNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	capRe           = regexp.MustCompile(`^(CAP_)?[A-Z_]{2,40}$|^ALL$`)
	userRe          = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,31}(:[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,31})?$`)
	hostnameRe      = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,62})(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,62}))*$`)
	logSizeRe       = regexp.MustCompile(`^[1-9][0-9]{0,5}[kmg]$`)
	tzRe            = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+\-]*(/[A-Za-z0-9_+\-]+){0,2}$`)
	devicePathRe    = regexp.MustCompile(`^/dev/[a-zA-Z0-9_./-]+(:/dev/[a-zA-Z0-9_./-]+)?(:[rwm]{1,3})?$`)
)

// Check validates the settings of a request.
func (r *CreateReq) Check() error {
	if r.Image == "" {
		return fmt.Errorf("image is required")
	}
	if r.Name != "" && !containerNameRe.MatchString(r.Name) {
		return fmt.Errorf("invalid container name")
	}
	for _, c := range append(append([]string{}, r.CapAdd...), r.CapDrop...) {
		if !capRe.MatchString(c) {
			return fmt.Errorf("invalid capability %q", c)
		}
	}
	if r.User != "" && !userRe.MatchString(r.User) {
		return fmt.Errorf("invalid user %q (name or uid, optionally :group)", r.User)
	}
	if r.Hostname != "" && (len(r.Hostname) > 253 || !hostnameRe.MatchString(r.Hostname)) {
		return fmt.Errorf("invalid host name %q", r.Hostname)
	}
	for _, d := range r.DNS {
		if net.ParseIP(d) == nil {
			return fmt.Errorf("invalid DNS server %q (an IP address)", d)
		}
	}
	if r.Timezone != "" && (!tzRe.MatchString(r.Timezone) || strings.Contains(r.Timezone, "..")) {
		return fmt.Errorf("invalid time zone %q", r.Timezone)
	}
	if r.LogMaxSize != "" && !logSizeRe.MatchString(r.LogMaxSize) {
		return fmt.Errorf("invalid log size %q (e.g. 10m)", r.LogMaxSize)
	}
	if r.LogMaxFiles < 0 || r.LogMaxFiles > 100 {
		return fmt.Errorf("the number of log files must be between 1 and 100")
	}
	for _, d := range r.Devices {
		if !devicePathRe.MatchString(d) || strings.Contains(d, "..") {
			return fmt.Errorf("invalid device %q (a path under /dev)", d)
		}
	}
	if h := r.Healthcheck; h != nil && strings.TrimSpace(h.Test) != "" {
		if h.Interval < 0 || h.Timeout < 0 || h.Retries < 0 || h.Interval > 86400 || h.Timeout > 3600 || h.Retries > 100 {
			return fmt.Errorf("invalid health check timings")
		}
	}
	for _, p := range r.Ports {
		if p.Container <= 0 || p.Container > 65535 || p.Host < 0 || p.Host > 65535 {
			return fmt.Errorf("invalid port mapping")
		}
	}
	return nil
}

// Body is the /containers/create body of a request.
func (r CreateReq) Body() (map[string]any, error) {
	if err := r.Check(); err != nil {
		return nil, err
	}
	body := map[string]any{"Image": r.Image, "HostConfig": map[string]any{}}
	r.apply(body)
	labels := map[string]string{"io.strataos.managed": "true"}
	for k, v := range r.Labels {
		labels[k] = v
	}
	body["Labels"] = labels
	return body, nil
}

// apply writes the settings of the request into a create body (one built
// from an existing container when editing it: what the form does not show
// is kept).
func (r CreateReq) apply(body map[string]any) {
	exposed := map[string]any{}
	if old, ok := body["ExposedPorts"].(map[string]any); ok {
		for k, v := range old {
			exposed[k] = v
		}
	}
	bindings := map[string]any{}
	for _, p := range r.Ports {
		proto := p.Protocol
		if proto == "" {
			proto = "tcp"
		}
		key := fmt.Sprintf("%d/%s", p.Container, proto)
		exposed[key] = map[string]any{}
		if p.Host > 0 {
			l, _ := bindings[key].([]any)
			bindings[key] = append(l, map[string]any{"HostIp": p.HostIP, "HostPort": strconv.Itoa(p.Host)})
		}
	}
	binds := []any{}
	for _, v := range r.Volumes {
		if v.Source == "" || v.Target == "" {
			continue
		}
		b := v.Source + ":" + v.Target
		if v.ReadOnly {
			b += ":ro"
		}
		binds = append(binds, b)
	}
	env := []any{}
	keys := make([]string, 0, len(r.Env))
	for k := range r.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k == "TZ" && r.Timezone != "" {
			continue
		}
		env = append(env, k+"="+r.Env[k])
	}
	if r.Timezone != "" {
		env = append(env, "TZ="+r.Timezone)
	}
	restart := r.Restart
	if restart == "" {
		restart = "unless-stopped"
	}
	devices := []any{}
	for _, d := range r.Devices {
		parts := strings.Split(d, ":")
		host, ctr, perm := parts[0], parts[0], "rwm"
		if len(parts) > 1 && strings.HasPrefix(parts[1], "/") {
			ctr = parts[1]
			parts = parts[1:]
		}
		if len(parts) > 1 {
			perm = parts[1]
		}
		devices = append(devices, map[string]any{"PathOnHost": host, "PathInContainer": ctr, "CgroupPermissions": perm})
	}
	strs := func(l []string) []any {
		out := []any{}
		for _, s := range l {
			out = append(out, s)
		}
		return out
	}
	host, _ := body["HostConfig"].(map[string]any)
	if host == nil {
		host = map[string]any{}
	}
	host["PortBindings"] = bindings
	host["Binds"] = binds
	delete(host, "Mounts") // every mount is in Binds
	host["RestartPolicy"] = map[string]any{"Name": restart}
	host["Privileged"] = r.Privileged
	host["Devices"] = devices
	host["CapAdd"] = strs(r.CapAdd)
	host["CapDrop"] = strs(r.CapDrop)
	host["Dns"] = strs(r.DNS)
	if r.Network != "" {
		host["NetworkMode"] = r.Network
	} else {
		host["NetworkMode"] = "bridge"
	}
	host["Memory"] = r.MemoryMB * 1024 * 1024
	host["NanoCpus"] = int64(r.CPUs * 1e9)
	if r.LogMaxSize != "" || r.LogMaxFiles > 0 {
		cfg := map[string]any{}
		if r.LogMaxSize != "" {
			cfg["max-size"] = r.LogMaxSize
		}
		if r.LogMaxFiles > 0 {
			cfg["max-file"] = strconv.Itoa(r.LogMaxFiles)
		}
		host["LogConfig"] = map[string]any{"Type": "json-file", "Config": cfg}
	} else if lc, ok := host["LogConfig"].(map[string]any); ok && lc["Type"] == "json-file" {
		delete(host, "LogConfig")
	}
	body["HostConfig"] = host
	body["Image"] = r.Image
	body["Env"] = env
	body["ExposedPorts"] = exposed
	if len(r.Command) > 0 {
		body["Cmd"] = strs(r.Command)
	} else {
		delete(body, "Cmd")
	}
	if r.User != "" {
		body["User"] = r.User
	} else {
		delete(body, "User")
	}
	if r.Hostname != "" {
		body["Hostname"] = r.Hostname
	} else {
		delete(body, "Hostname")
	}
	if h := r.Healthcheck; h != nil && strings.TrimSpace(h.Test) != "" {
		hc := map[string]any{"Test": []any{"CMD-SHELL", strings.TrimSpace(h.Test)}}
		if h.Interval > 0 {
			hc["Interval"] = int64(h.Interval) * 1e9
		}
		if h.Timeout > 0 {
			hc["Timeout"] = int64(h.Timeout) * 1e9
		}
		if h.Retries > 0 {
			hc["Retries"] = h.Retries
		}
		body["Healthcheck"] = hc
	} else {
		delete(body, "Healthcheck")
	}
}

// Create builds and creates a container from a simplified request.
func (c *Client) Create(ctx context.Context, r CreateReq) (string, error) {
	body, err := r.Body()
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if r.Name != "" {
		q.Set("name", r.Name)
	}
	var res struct {
		ID string `json:"Id"`
	}
	err = c.Call(ctx, "POST", "/containers/create", q, body, &res)
	if apiErr, ok := err.(*APIError); ok && apiErr.Status == 404 {
		// Image missing locally: pull then retry.
		if err := c.Pull(ctx, r.Image, func(string, float64) {}); err != nil {
			return "", err
		}
		err = c.Call(ctx, "POST", "/containers/create", q, body, &res)
	}
	if err != nil {
		return "", err
	}
	if r.Start {
		if err := c.Call(ctx, "POST", "/containers/"+res.ID+"/start", nil, nil, nil); err != nil {
			return res.ID, err
		}
	}
	return res.ID, nil
}

// Pull pulls an image, reporting progress lines and an overall percentage.
func (c *Client) Pull(ctx context.Context, image string, progress func(line string, pct float64)) error {
	name, tag := image, "latest"
	if i := strings.LastIndex(image, ":"); i > 0 && !strings.Contains(image[i:], "/") {
		name, tag = image[:i], image[i+1:]
	}
	if i := strings.Index(name, "@"); i > 0 {
		tag = ""
	}
	q := url.Values{"fromImage": {name}}
	if tag != "" {
		q.Set("tag", tag)
	}
	var hdr []string
	if a := AuthHeader(image); a != "" {
		hdr = []string{"X-Registry-Auth", a}
	}
	body, err := c.Stream(ctx, "POST", "/images/create", q, nil, hdr...)
	if err != nil {
		return err
	}
	defer body.Close()
	dec := json.NewDecoder(body)
	layers := map[string][2]float64{}
	for {
		var m struct {
			Status         string `json:"status"`
			ID             string `json:"id"`
			Error          string `json:"error"`
			ProgressDetail struct {
				Current float64 `json:"current"`
				Total   float64 `json:"total"`
			} `json:"progressDetail"`
		}
		if err := dec.Decode(&m); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if m.Error != "" {
			return fmt.Errorf("%s", m.Error)
		}
		if m.ProgressDetail.Total > 0 && m.Status == "Downloading" {
			layers[m.ID] = [2]float64{m.ProgressDetail.Current, m.ProgressDetail.Total}
		}
		if m.Status == "Download complete" || m.Status == "Pull complete" || m.Status == "Already exists" {
			if l, ok := layers[m.ID]; ok {
				layers[m.ID] = [2]float64{l[1], l[1]}
			}
		}
		var cur, tot float64
		for _, l := range layers {
			cur += l[0]
			tot += l[1]
		}
		pct := -1.0
		if tot > 0 {
			pct = cur / tot * 100
		}
		line := m.Status
		if m.ID != "" {
			line = m.ID + ": " + m.Status
		}
		if m.Status != "Downloading" && m.Status != "Extracting" && m.Status != "Waiting" {
			progress(line, pct)
		} else {
			progress("", pct)
		}
	}
}

type Stats struct {
	CPUPercent float64 `json:"cpuPercent"`
	MemUsage   int64   `json:"memUsage"`
	MemLimit   int64   `json:"memLimit"`
	NetRx      int64   `json:"netRx"`
	NetTx      int64   `json:"netTx"`
	BlockRead  int64   `json:"blockRead"`
	BlockWrite int64   `json:"blockWrite"`
	PIDs       int64   `json:"pids"`
}

type rawStats struct {
	CPUStats    cpuStats `json:"cpu_stats"`
	PreCPUStats cpuStats `json:"precpu_stats"`
	MemoryStats struct {
		Usage int64            `json:"usage"`
		Limit int64            `json:"limit"`
		Stats map[string]int64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RxBytes int64 `json:"rx_bytes"`
		TxBytes int64 `json:"tx_bytes"`
	} `json:"networks"`
	BlkioStats struct {
		IOServiceBytesRecursive []struct {
			Op    string `json:"op"`
			Value int64  `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
	PidsStats struct {
		Current int64 `json:"current"`
	} `json:"pids_stats"`
}

type cpuStats struct {
	CPUUsage struct {
		TotalUsage float64 `json:"total_usage"`
	} `json:"cpu_usage"`
	SystemUsage float64 `json:"system_cpu_usage"`
	OnlineCPUs  float64 `json:"online_cpus"`
}

func (c *Client) Stats(ctx context.Context, id string) (*Stats, error) {
	var r rawStats
	if err := c.Call(ctx, "GET", "/containers/"+url.PathEscape(id)+"/stats", url.Values{"stream": {"false"}}, nil, &r); err != nil {
		return nil, err
	}
	s := &Stats{MemLimit: r.MemoryStats.Limit, PIDs: r.PidsStats.Current}
	mem := r.MemoryStats.Usage
	if v, ok := r.MemoryStats.Stats["inactive_file"]; ok && v < mem {
		mem -= v
	}
	s.MemUsage = mem
	cpuDelta := r.CPUStats.CPUUsage.TotalUsage - r.PreCPUStats.CPUUsage.TotalUsage
	sysDelta := r.CPUStats.SystemUsage - r.PreCPUStats.SystemUsage
	if sysDelta > 0 && cpuDelta > 0 {
		n := r.CPUStats.OnlineCPUs
		if n == 0 {
			n = 1
		}
		s.CPUPercent = cpuDelta / sysDelta * n * 100
	}
	for _, n := range r.Networks {
		s.NetRx += n.RxBytes
		s.NetTx += n.TxBytes
	}
	for _, b := range r.BlkioStats.IOServiceBytesRecursive {
		switch strings.ToLower(b.Op) {
		case "read":
			s.BlockRead += b.Value
		case "write":
			s.BlockWrite += b.Value
		}
	}
	return s, nil
}

// Exec creates an interactive exec instance and returns its ID.
func (c *Client) Exec(ctx context.Context, id string, cmd []string) (string, error) {
	body := map[string]any{"AttachStdin": true, "AttachStdout": true, "AttachStderr": true, "Tty": true, "Cmd": cmd, "Env": []string{"TERM=xterm-256color"}}
	var res struct {
		ID string `json:"Id"`
	}
	if err := c.Call(ctx, "POST", "/containers/"+url.PathEscape(id)+"/exec", nil, body, &res); err != nil {
		return "", err
	}
	return res.ID, nil
}

func (c *Client) ExecResize(ctx context.Context, execID string, cols, rows int) error {
	q := url.Values{"h": {strconv.Itoa(rows)}, "w": {strconv.Itoa(cols)}}
	return c.Call(ctx, "POST", "/exec/"+url.PathEscape(execID)+"/resize", q, nil, nil)
}
