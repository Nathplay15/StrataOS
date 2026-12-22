package docker

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Writing compose files from other descriptions of a container: a
// `docker run` command line, or an existing container (docker inspect).

// ComposeService is a compose service, in the order the fields are written.
type ComposeService struct {
	Image         string            `yaml:"image"`
	ContainerName string            `yaml:"container_name,omitempty"`
	Hostname      string            `yaml:"hostname,omitempty"`
	Restart       string            `yaml:"restart,omitempty"`
	Entrypoint    []string          `yaml:"entrypoint,omitempty,flow"`
	Command       []string          `yaml:"command,omitempty,flow"`
	User          string            `yaml:"user,omitempty"`
	WorkingDir    string            `yaml:"working_dir,omitempty"`
	Ports         []string          `yaml:"ports,omitempty"`
	Volumes       []string          `yaml:"volumes,omitempty"`
	Environment   map[string]string `yaml:"environment,omitempty"`
	EnvFile       []string          `yaml:"env_file,omitempty"`
	NetworkMode   string            `yaml:"network_mode,omitempty"`
	Networks      []string          `yaml:"networks,omitempty"`
	DNS           []string          `yaml:"dns,omitempty"`
	ExtraHosts    []string          `yaml:"extra_hosts,omitempty"`
	Devices       []string          `yaml:"devices,omitempty"`
	Privileged    bool              `yaml:"privileged,omitempty"`
	CapAdd        []string          `yaml:"cap_add,omitempty"`
	CapDrop       []string          `yaml:"cap_drop,omitempty"`
	SecurityOpt   []string          `yaml:"security_opt,omitempty"`
	Sysctls       map[string]string `yaml:"sysctls,omitempty"`
	Tmpfs         []string          `yaml:"tmpfs,omitempty"`
	ShmSize       string            `yaml:"shm_size,omitempty"`
	MemLimit      string            `yaml:"mem_limit,omitempty"`
	CPUs          string            `yaml:"cpus,omitempty"`
	StdinOpen     bool              `yaml:"stdin_open,omitempty"`
	TTY           bool              `yaml:"tty,omitempty"`
	Labels        map[string]string `yaml:"labels,omitempty"`
	Healthcheck   *ComposeHealth    `yaml:"healthcheck,omitempty"`
	Logging       *ComposeLogging   `yaml:"logging,omitempty"`
	Deploy        *ComposeDeploy    `yaml:"deploy,omitempty"`
}

// ComposeHealth is a compose healthcheck.
type ComposeHealth struct {
	Test     []string `yaml:"test,flow"`
	Interval string   `yaml:"interval,omitempty"`
	Timeout  string   `yaml:"timeout,omitempty"`
	Retries  int      `yaml:"retries,omitempty"`
}

// ComposeLogging is a compose logging section.
type ComposeLogging struct {
	Driver  string            `yaml:"driver,omitempty"`
	Options map[string]string `yaml:"options,omitempty"`
}

// ComposeDeploy holds the GPU reservation (--gpus).
type ComposeDeploy struct {
	Resources struct {
		Reservations struct {
			Devices []map[string]any `yaml:"devices"`
		} `yaml:"reservations"`
	} `yaml:"resources"`
}

type external struct {
	External bool `yaml:"external"`
}

type composeFile struct {
	Services map[string]*ComposeService `yaml:"services"`
	Networks map[string]external        `yaml:"networks,omitempty"`
	Volumes  map[string]external        `yaml:"volumes,omitempty"`
}

var serviceSanitize = regexp.MustCompile(`[^a-z0-9_-]+`)

// ServiceName makes a compose service name from a container name or image.
func ServiceName(name, image string) string {
	n := strings.ToLower(strings.TrimPrefix(name, "/"))
	if n == "" {
		n = image
		if i := strings.LastIndex(n, "/"); i >= 0 {
			n = n[i+1:]
		}
		n, _, _ = strings.Cut(n, ":")
		n, _, _ = strings.Cut(n, "@")
	}
	n = strings.Trim(serviceSanitize.ReplaceAllString(strings.ToLower(n), "-"), "-_")
	if n == "" {
		n = "app"
	}
	if len(n) > 60 {
		n = n[:60]
	}
	return n
}

// marshalCompose writes a compose file with one service.
func marshalCompose(name string, s *ComposeService, networks, volumes []string) (string, error) {
	f := composeFile{Services: map[string]*ComposeService{name: s}}
	for _, n := range networks {
		if f.Networks == nil {
			f.Networks = map[string]external{}
		}
		f.Networks[n] = external{true}
	}
	for _, v := range volumes {
		if f.Volumes == nil {
			f.Volumes = map[string]external{}
		}
		f.Volumes[v] = external{true}
	}
	b, err := yaml.Marshal(f)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// SplitCommand splits a shell command line into words (quotes, backslash
// escapes and line continuations), without running anything.
func SplitCommand(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	in, quote, esc := false, rune(0), false
	for _, r := range s {
		switch {
		case esc:
			esc = false
			if r != '\n' {
				cur.WriteRune(r)
				in = true
			}
		case r == '\\' && quote != '\'':
			esc = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("a quote is not closed")
	}
	if in {
		out = append(out, cur.String())
	}
	return out, nil
}

// runFlags: docker run options taking a value (long and short forms).
var runFlags = map[string]bool{
	"name": true, "p": true, "publish": true, "v": true, "volume": true, "mount": true, "e": true, "env": true,
	"env-file": true, "restart": true, "network": true, "net": true, "h": true, "hostname": true, "dns": true,
	"cap-add": true, "cap-drop": true, "device": true, "u": true, "user": true, "l": true, "label": true,
	"entrypoint": true, "w": true, "workdir": true, "m": true, "memory": true, "cpus": true, "shm-size": true,
	"log-driver": true, "log-opt": true, "health-cmd": true, "health-interval": true, "health-timeout": true,
	"health-retries": true, "gpus": true, "add-host": true, "security-opt": true, "sysctl": true, "tmpfs": true,
	"pull": true, "platform": true, "pid": true, "ipc": true, "runtime": true, "ulimit": true, "expose": true,
	"group-add": true, "stop-signal": true, "stop-timeout": true, "memory-swap": true, "cpu-shares": true,
	"cpuset-cpus": true, "label-file": true, "network-alias": true, "ip": true, "mac-address": true, "cgroupns": true,
}

// ConvertRun turns a `docker run` command into a compose file. warnings
// lists the options it could not carry over.
func ConvertRun(cmdline string) (yml string, warnings []string, err error) {
	words, err := SplitCommand(cmdline)
	if err != nil {
		return "", nil, err
	}
	// Skip "sudo", "docker", "run" / "container run".
	for len(words) > 0 && (words[0] == "sudo" || words[0] == "docker" || words[0] == "podman" || words[0] == "container") {
		words = words[1:]
	}
	if len(words) == 0 || (words[0] != "run" && words[0] != "create") {
		return "", nil, fmt.Errorf("give a docker run command")
	}
	words = words[1:]
	s := &ComposeService{Restart: ""}
	var networks, volumes []string
	name := ""
	i := 0
	for ; i < len(words); i++ {
		w := words[i]
		if !strings.HasPrefix(w, "-") || w == "-" {
			break
		}
		if w == "--" {
			i++
			break
		}
		var key, val string
		hasVal := false
		if strings.HasPrefix(w, "--") {
			key = w[2:]
			if k, v, ok := strings.Cut(key, "="); ok {
				key, val, hasVal = k, v, true
			}
		} else {
			// Short options: -d, -it, -p80:80, -e X=1…
			key = w[1:2]
			if len(w) > 2 {
				if runFlags[key] {
					val, hasVal = w[2:], true
				} else {
					// Grouped booleans (-it, -dit).
					for _, c := range w[1:] {
						switch c {
						case 'i':
							s.StdinOpen = true
						case 't':
							s.TTY = true
						case 'd':
						default:
							warnings = append(warnings, "-"+string(c))
						}
					}
					continue
				}
			}
		}
		if runFlags[key] && !hasVal {
			if i+1 >= len(words) {
				return "", nil, fmt.Errorf("option %s needs a value", w)
			}
			i++
			val = words[i]
		}
		switch key {
		case "d", "detach", "rm", "init":
		case "i", "interactive":
			s.StdinOpen = true
		case "t", "tty":
			s.TTY = true
		case "privileged":
			s.Privileged = true
		case "name":
			name = val
			s.ContainerName = val
		case "p", "publish":
			s.Ports = append(s.Ports, val)
		case "v", "volume":
			s.Volumes = append(s.Volumes, val)
			if src, _, ok := strings.Cut(val, ":"); ok && !strings.HasPrefix(src, "/") && !strings.HasPrefix(src, ".") && !strings.HasPrefix(src, "~") {
				volumes = append(volumes, src)
			}
		case "mount":
			if v, ok := mountToVolume(val); ok {
				s.Volumes = append(s.Volumes, v)
				if src, _, _ := strings.Cut(v, ":"); !strings.HasPrefix(src, "/") {
					volumes = append(volumes, src)
				}
			} else {
				warnings = append(warnings, "--mount "+val)
			}
		case "e", "env":
			if s.Environment == nil {
				s.Environment = map[string]string{}
			}
			k, v, _ := strings.Cut(val, "=")
			s.Environment[k] = v
		case "env-file":
			s.EnvFile = append(s.EnvFile, val)
		case "restart":
			s.Restart = val
		case "network", "net":
			switch {
			case val == "host" || val == "none" || strings.HasPrefix(val, "container:"):
				s.NetworkMode = val
			case val != "bridge" && val != "default":
				s.Networks = append(s.Networks, val)
				networks = append(networks, val)
			}
		case "h", "hostname":
			s.Hostname = val
		case "dns":
			s.DNS = append(s.DNS, val)
		case "cap-add":
			s.CapAdd = append(s.CapAdd, val)
		case "cap-drop":
			s.CapDrop = append(s.CapDrop, val)
		case "device":
			s.Devices = append(s.Devices, val)
		case "u", "user":
			s.User = val
		case "l", "label":
			if s.Labels == nil {
				s.Labels = map[string]string{}
			}
			k, v, _ := strings.Cut(val, "=")
			s.Labels[k] = v
		case "entrypoint":
			s.Entrypoint = []string{val}
		case "w", "workdir":
			s.WorkingDir = val
		case "m", "memory":
			s.MemLimit = val
		case "cpus":
			s.CPUs = val
		case "shm-size":
			s.ShmSize = val
		case "log-driver":
			if s.Logging == nil {
				s.Logging = &ComposeLogging{}
			}
			s.Logging.Driver = val
		case "log-opt":
			if s.Logging == nil {
				s.Logging = &ComposeLogging{}
			}
			if s.Logging.Options == nil {
				s.Logging.Options = map[string]string{}
			}
			k, v, _ := strings.Cut(val, "=")
			s.Logging.Options[k] = v
		case "health-cmd":
			if s.Healthcheck == nil {
				s.Healthcheck = &ComposeHealth{}
			}
			s.Healthcheck.Test = []string{"CMD-SHELL", val}
		case "health-interval":
			if s.Healthcheck == nil {
				s.Healthcheck = &ComposeHealth{}
			}
			s.Healthcheck.Interval = val
		case "health-timeout":
			if s.Healthcheck == nil {
				s.Healthcheck = &ComposeHealth{}
			}
			s.Healthcheck.Timeout = val
		case "health-retries":
			if s.Healthcheck == nil {
				s.Healthcheck = &ComposeHealth{}
			}
			s.Healthcheck.Retries, _ = strconv.Atoi(val)
		case "gpus":
			d := &ComposeDeploy{}
			dev := map[string]any{"driver": "nvidia", "capabilities": []string{"gpu"}}
			if val == "all" {
				dev["count"] = "all"
			} else if n, err := strconv.Atoi(val); err == nil {
				dev["count"] = n
			} else {
				dev["count"] = "all"
			}
			d.Resources.Reservations.Devices = []map[string]any{dev}
			s.Deploy = d
		case "add-host":
			s.ExtraHosts = append(s.ExtraHosts, val)
		case "security-opt":
			s.SecurityOpt = append(s.SecurityOpt, val)
		case "sysctl":
			if s.Sysctls == nil {
				s.Sysctls = map[string]string{}
			}
			k, v, _ := strings.Cut(val, "=")
			s.Sysctls[k] = v
		case "tmpfs":
			s.Tmpfs = append(s.Tmpfs, val)
		case "pull", "platform":
		default:
			if runFlags[key] {
				warnings = append(warnings, "--"+key+" "+val)
			} else {
				warnings = append(warnings, w)
			}
		}
	}
	if i >= len(words) {
		return "", nil, fmt.Errorf("the image is missing")
	}
	s.Image = words[i]
	if rest := words[i+1:]; len(rest) > 0 {
		s.Command = rest
	}
	if s.Restart == "" {
		s.Restart = "unless-stopped"
	}
	if s.Healthcheck != nil && len(s.Healthcheck.Test) == 0 {
		s.Healthcheck = nil
	}
	yml, err = marshalCompose(ServiceName(name, s.Image), s, uniq(networks), uniq(volumes))
	return yml, warnings, err
}

func uniq(v []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range v {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

// mountToVolume turns --mount type=bind,source=/a,target=/b,readonly into
// the short form /a:/b:ro (bind and volume mounts only).
func mountToVolume(v string) (string, bool) {
	opts := map[string]string{}
	for _, kv := range strings.Split(v, ",") {
		k, val, _ := strings.Cut(kv, "=")
		opts[strings.TrimSpace(k)] = strings.TrimSpace(val)
	}
	typ := opts["type"]
	if typ == "" {
		typ = "volume"
	}
	if typ != "bind" && typ != "volume" {
		return "", false
	}
	src := firstSet(opts["source"], opts["src"])
	dst := firstSet(opts["target"], opts["destination"], opts["dst"])
	if src == "" || dst == "" {
		return "", false
	}
	out := src + ":" + dst
	if _, ro := opts["readonly"]; ro || opts["ro"] == "true" || opts["ro"] == "1" {
		out += ":ro"
	}
	return out, true
}

func firstSet(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// ContainerCompose describes an existing container (docker inspect ctr,
// docker image inspect img of its image) as a compose file: what was set
// on the container and not inherited from its image. Its named volumes and
// networks are declared external, so the stack keeps using them.
func ContainerCompose(ctr, img map[string]any) (yml string, service string, warnings []string, err error) {
	s, networks, volumes, warnings := containerService(ctr, img)
	service = ServiceName(s.ContainerName, s.Image)
	yml, err = marshalCompose(service, s, networks, volumes)
	return yml, service, warnings, err
}

// containerService is the compose service of a container, with the named
// networks and volumes it uses.
func containerService(ctr, img map[string]any) (s *ComposeService, networks, volumes []string, warnings []string) {
	cfg, host := asMap(ctr["Config"]), asMap(ctr["HostConfig"])
	icfg := asMap(img["Config"])
	s = &ComposeService{}
	s.Image, _ = cfg["Image"].(string)
	name := strings.TrimPrefix(fmt.Sprint(ctr["Name"]), "/")
	s.ContainerName = name
	if h, _ := cfg["Hostname"].(string); h != "" {
		id, _ := ctr["Id"].(string)
		if len(id) < 12 || h != id[:12] {
			s.Hostname = h
		}
	}
	strs := func(v any) []string {
		var out []string
		for _, x := range asSlice(v) {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	if c := strs(cfg["Cmd"]); len(c) > 0 && !equalStrings(c, strs(icfg["Cmd"])) {
		s.Command = c
	}
	if e := strs(cfg["Entrypoint"]); len(e) > 0 && !equalStrings(e, strs(icfg["Entrypoint"])) {
		s.Entrypoint = e
	}
	if u, _ := cfg["User"].(string); u != "" && u != icfg["User"] {
		s.User = u
	}
	if w, _ := cfg["WorkingDir"].(string); w != "" && w != icfg["WorkingDir"] {
		s.WorkingDir = w
	}
	imgEnv := map[string]bool{}
	for _, e := range strs(icfg["Env"]) {
		imgEnv[e] = true
	}
	for _, e := range strs(cfg["Env"]) {
		if imgEnv[e] {
			continue
		}
		if s.Environment == nil {
			s.Environment = map[string]string{}
		}
		k, v, _ := strings.Cut(e, "=")
		s.Environment[k] = v
	}
	imgLabels := asMap(icfg["Labels"])
	for k, v := range asMap(cfg["Labels"]) {
		if strings.HasPrefix(k, "com.docker.compose.") || strings.HasPrefix(k, "org.opencontainers.image.") {
			continue
		}
		if iv, ok := imgLabels[k]; ok && iv == v {
			continue
		}
		if s.Labels == nil {
			s.Labels = map[string]string{}
		}
		s.Labels[k] = fmt.Sprint(v)
	}
	// Ports.
	pb := asMap(host["PortBindings"])
	keys := make([]string, 0, len(pb))
	for k := range pb {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		port, proto, _ := strings.Cut(k, "/")
		for _, b := range asSlice(pb[k]) {
			bm := asMap(b)
			hp, _ := bm["HostPort"].(string)
			hip, _ := bm["HostIp"].(string)
			p := port
			if hp != "" {
				p = hp + ":" + port
				if hip != "" && hip != "0.0.0.0" && hip != "::" {
					p = hip + ":" + p
				}
			}
			if proto != "" && proto != "tcp" {
				p += "/" + proto
			}
			s.Ports = append(s.Ports, p)
		}
	}
	// Mounts: binds as given, named volumes (external), anonymous ones lost.
	for _, m := range asSlice(ctr["Mounts"]) {
		mm := asMap(m)
		dst, _ := mm["Destination"].(string)
		ro := ""
		if rw, ok := mm["RW"].(bool); ok && !rw {
			ro = ":ro"
		}
		switch mm["Type"] {
		case "bind":
			src, _ := mm["Source"].(string)
			s.Volumes = append(s.Volumes, src+":"+dst+ro)
		case "volume":
			n, _ := mm["Name"].(string)
			if len(n) == 64 && isHex(n) {
				warnings = append(warnings, "anonymous volume "+dst)
				continue
			}
			s.Volumes = append(s.Volumes, n+":"+dst+ro)
			volumes = append(volumes, n)
		case "tmpfs":
			s.Tmpfs = append(s.Tmpfs, dst)
		}
	}
	// Restart policy.
	rp := asMap(host["RestartPolicy"])
	if n, _ := rp["Name"].(string); n != "" && n != "no" {
		s.Restart = n
		if n == "on-failure" {
			if c, ok := rp["MaximumRetryCount"].(float64); ok && c > 0 {
				s.Restart = fmt.Sprintf("on-failure:%d", int(c))
			}
		}
	}
	// Network.
	nm, _ := host["NetworkMode"].(string)
	switch {
	case nm == "host" || nm == "none" || strings.HasPrefix(nm, "container:"):
		s.NetworkMode = nm
	default:
		for n := range asMap(asMap(ctr["NetworkSettings"])["Networks"]) {
			if n != "bridge" && n != "default" {
				networks = append(networks, n)
			}
		}
		sort.Strings(networks)
		s.Networks = networks
	}
	s.DNS = strs(host["Dns"])
	s.ExtraHosts = strs(host["ExtraHosts"])
	s.CapAdd = strs(host["CapAdd"])
	s.CapDrop = strs(host["CapDrop"])
	s.SecurityOpt = strs(host["SecurityOpt"])
	if p, _ := host["Privileged"].(bool); p {
		s.Privileged = true
	}
	for _, d := range asSlice(host["Devices"]) {
		dm := asMap(d)
		ph, _ := dm["PathOnHost"].(string)
		pc, _ := dm["PathInContainer"].(string)
		if ph == pc {
			s.Devices = append(s.Devices, ph)
		} else {
			s.Devices = append(s.Devices, ph+":"+pc)
		}
	}
	for k, v := range asMap(host["Sysctls"]) {
		if s.Sysctls == nil {
			s.Sysctls = map[string]string{}
		}
		s.Sysctls[k] = fmt.Sprint(v)
	}
	if m, ok := host["Memory"].(float64); ok && m > 0 {
		s.MemLimit = fmt.Sprintf("%dm", int64(m)/(1024*1024))
	}
	if c, ok := host["NanoCpus"].(float64); ok && c > 0 {
		s.CPUs = strconv.FormatFloat(c/1e9, 'f', -1, 64)
	}
	if sh, ok := host["ShmSize"].(float64); ok && sh > 0 && int64(sh) != 64*1024*1024 {
		s.ShmSize = fmt.Sprintf("%dm", int64(sh)/(1024*1024))
	}
	if o, _ := cfg["OpenStdin"].(bool); o {
		s.StdinOpen = true
	}
	if t, _ := cfg["Tty"].(bool); t {
		s.TTY = true
	}
	if hc := asMap(cfg["Healthcheck"]); len(hc) > 0 {
		test := strs(hc["Test"])
		ihc := asMap(icfg["Healthcheck"])
		if len(test) > 0 && !equalStrings(test, strs(ihc["Test"])) {
			h := &ComposeHealth{Test: test}
			if v, ok := hc["Interval"].(float64); ok && v > 0 {
				h.Interval = durString(v)
			}
			if v, ok := hc["Timeout"].(float64); ok && v > 0 {
				h.Timeout = durString(v)
			}
			if v, ok := hc["Retries"].(float64); ok && v > 0 {
				h.Retries = int(v)
			}
			s.Healthcheck = h
		}
	}
	if lc := asMap(host["LogConfig"]); len(lc) > 0 {
		t, _ := lc["Type"].(string)
		opts := map[string]string{}
		for k, v := range asMap(lc["Config"]) {
			opts[k] = fmt.Sprint(v)
		}
		if (t != "" && t != "json-file") || len(opts) > 0 {
			s.Logging = &ComposeLogging{Driver: t, Options: opts}
			if len(opts) == 0 {
				s.Logging.Options = nil
			}
		}
	}
	return s, networks, uniq(volumes), warnings
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func isHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// durString writes nanoseconds as a compose duration (30s, 1m30s).
func durString(ns float64) string {
	s := int64(ns / 1e9)
	if s <= 0 {
		return fmt.Sprintf("%dms", int64(ns/1e6))
	}
	if s%60 == 0 {
		return fmt.Sprintf("%dm", s/60)
	}
	if s > 60 {
		return fmt.Sprintf("%dm%ds", s/60, s%60)
	}
	return fmt.Sprintf("%ds", s)
}
