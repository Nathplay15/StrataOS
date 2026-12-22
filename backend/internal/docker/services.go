package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The services of a stack, one by one: status and health of their
// containers, published ports, and the deploy options.

// ServicePort is a published port of a service.
type ServicePort struct {
	Host      int    `json:"host"`
	Container int    `json:"container"`
	Protocol  string `json:"protocol"`
}

// ServiceContainer is a container of a service.
type ServiceContainer struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	State  string `json:"state"`            // running, exited…
	Status string `json:"status"`           // "Up 3 hours (healthy)"
	Health string `json:"health,omitempty"` // healthy | unhealthy | starting
}

// StackService is one service of a stack.
type StackService struct {
	Name       string             `json:"name"`
	Image      string             `json:"image"`
	Build      bool               `json:"build"` // built from a Dockerfile
	Profiles   []string           `json:"profiles"`
	Ports      []ServicePort      `json:"ports"`
	Containers []ServiceContainer `json:"containers"`
}

// StackServices is the answer of GET /api/docker/stacks/{name}/services.
type StackServices struct {
	Services []StackService `json:"services"`
	// Profiles are all the profiles the compose file declares, Active the
	// ones turned on.
	Profiles []string `json:"profiles"`
	Active   []string `json:"active"`
	Error    string   `json:"error,omitempty"` // compose could not read the file
}

// configJSON is the part of `compose config --format json` read here.
type configJSON struct {
	Services map[string]struct {
		Image    string          `json:"image"`
		Build    json.RawMessage `json:"build"`
		Profiles []string        `json:"profiles"`
		Ports    []struct {
			Target    int    `json:"target"`
			Published string `json:"published"`
			Protocol  string `json:"protocol"`
		} `json:"ports"`
	} `json:"services"`
}

// ParseServices reads the services of a `compose config --format json`.
func ParseServices(cfg string) ([]StackService, []string, error) {
	var c configJSON
	if err := json.Unmarshal([]byte(cfg), &c); err != nil {
		return nil, nil, err
	}
	out := []StackService{}
	profiles := map[string]bool{}
	for name, s := range c.Services {
		svc := StackService{Name: name, Image: s.Image, Build: len(s.Build) > 0 && string(s.Build) != "null", Profiles: append([]string{}, s.Profiles...), Ports: []ServicePort{}, Containers: []ServiceContainer{}}
		for _, p := range s.Profiles {
			profiles[p] = true
		}
		for _, p := range s.Ports {
			h, _ := strconv.Atoi(p.Published)
			proto := p.Protocol
			if proto == "" {
				proto = "tcp"
			}
			if h > 0 {
				svc.Ports = append(svc.Ports, ServicePort{Host: h, Container: p.Target, Protocol: proto})
			}
		}
		out = append(out, svc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	var pl []string
	for p := range profiles {
		pl = append(pl, p)
	}
	sort.Strings(pl)
	return out, pl, nil
}

// allProfilesConfig reads the configuration with every profile turned on
// (to list the services and profiles a stack has).
func allProfilesConfig(ctx context.Context, name string) (string, error) {
	cmd, pre, err := composeCmd()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(StacksDir, name)
	m := ReadMeta(name)
	m.Profiles = nil
	args := append(append([]string{}, pre...), composeArgs(name, filepath.Join(dir, "compose.yaml"), m)...)
	args = append(args, "--profile", "*", "config", "--format", "json")
	return runIn(ctx, dir, cmd, args...)
}

// Services lists the services of a stack and their containers.
func Services(ctx context.Context, c *Client, name string) (*StackServices, error) {
	if err := ValidStack(name); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(StacksDir, name, "compose.yaml")); err != nil {
		return nil, fmt.Errorf("stack %s not found", name)
	}
	res := &StackServices{Services: []StackService{}, Profiles: []string{}, Active: append([]string{}, ReadMeta(name).Profiles...)}
	if cfg, err := allProfilesConfig(ctx, name); err != nil {
		res.Error = err.Error()
	} else if svcs, prof, err := ParseServices(cfg); err == nil {
		res.Services = svcs
		res.Profiles = append(res.Profiles, prof...)
	}
	if !Available() {
		return res, nil
	}
	var list []struct {
		ID     string            `json:"Id"`
		Names  []string          `json:"Names"`
		State  string            `json:"State"`
		Status string            `json:"Status"`
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
		Ports  []struct {
			PrivatePort int    `json:"PrivatePort"`
			PublicPort  int    `json:"PublicPort"`
			Type        string `json:"Type"`
		} `json:"Ports"`
	}
	f, _ := json.Marshal(map[string][]string{"label": {"com.docker.compose.project=" + name}})
	if err := c.Call(ctx, "GET", "/containers/json", url.Values{"all": {"1"}, "filters": {string(f)}}, nil, &list); err != nil {
		return res, nil
	}
	idx := map[string]int{}
	for i, s := range res.Services {
		idx[s.Name] = i
	}
	for _, ct := range list {
		svc := ct.Labels["com.docker.compose.service"]
		i, ok := idx[svc]
		if !ok { // not in the file any more (orphan) or unreadable file
			res.Services = append(res.Services, StackService{Name: svc, Image: ct.Image, Profiles: []string{}, Ports: []ServicePort{}, Containers: []ServiceContainer{}})
			i = len(res.Services) - 1
			idx[svc] = i
		}
		sc := ServiceContainer{ID: ct.ID, State: ct.State, Status: ct.Status, Health: healthOf(ct.Status)}
		if len(ct.Names) > 0 {
			sc.Name = strings.TrimPrefix(ct.Names[0], "/")
		}
		s := &res.Services[i]
		s.Containers = append(s.Containers, sc)
		if len(s.Ports) == 0 {
			seen := map[string]bool{}
			for _, p := range ct.Ports {
				k := fmt.Sprint(p.PublicPort, p.Type)
				if p.PublicPort > 0 && !seen[k] {
					seen[k] = true
					s.Ports = append(s.Ports, ServicePort{Host: p.PublicPort, Container: p.PrivatePort, Protocol: p.Type})
				}
			}
		}
	}
	return res, nil
}

// healthOf reads the health from a container status ("Up 2 hours (healthy)").
func healthOf(status string) string {
	switch {
	case strings.Contains(status, "(healthy)"):
		return "healthy"
	case strings.Contains(status, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(status, "(health: starting)"):
		return "starting"
	}
	return ""
}

var serviceNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)

// ValidService checks a compose service name.
func ValidService(s string) error {
	if !serviceNameRe.MatchString(s) {
		return fmt.Errorf("invalid service name %q", s)
	}
	return nil
}

// ServiceAction starts, stops or restarts one service of a stack.
func ServiceAction(ctx context.Context, name, service, action string, out io.Writer) error {
	if err := ValidStack(name); err != nil {
		return err
	}
	if err := ValidService(service); err != nil {
		return err
	}
	switch action {
	case "start":
		_, err := compose(ctx, name, out, "up", "-d", "--no-deps", service)
		return err
	case "stop", "restart":
		_, err := compose(ctx, name, out, action, service)
		return err
	}
	return fmt.Errorf("unknown stack action %q", action)
}

// DeployOptions are the choices of a deployment.
type DeployOptions struct {
	Pull     bool `json:"pull"`     // pull the images first (even when present)
	Recreate bool `json:"recreate"` // recreate the containers even when unchanged
	Build    bool `json:"build"`    // build the images that have a Dockerfile
}

// DeployArgs are the arguments of `compose up` for options o.
func DeployArgs(o DeployOptions) []string {
	args := []string{"up", "-d", "--remove-orphans"}
	if o.Pull {
		args = append(args, "--pull", "always")
	}
	if o.Recreate {
		args = append(args, "--force-recreate")
	}
	if o.Build {
		args = append(args, "--build")
	}
	return args
}

// Deploy runs `compose up` with options.
func Deploy(ctx context.Context, name string, o DeployOptions, out io.Writer) error {
	if err := ValidStack(name); err != nil {
		return err
	}
	_, err := compose(ctx, name, out, DeployArgs(o)...)
	return err
}

// Down stops and removes the containers of a stack, and its named volumes
// when volumes is set (the compose file stays).
func Down(ctx context.Context, name string, volumes bool, out io.Writer) error {
	if err := ValidStack(name); err != nil {
		return err
	}
	args := []string{"down", "--remove-orphans"}
	if volumes {
		args = append(args, "-v")
	}
	_, err := compose(ctx, name, out, args...)
	return err
}
