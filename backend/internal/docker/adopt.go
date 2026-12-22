package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Compose projects started elsewhere (docker compose on the command line,
// Portainer…) can be adopted as StrataOS stacks: the stack takes the same
// project name, so compose keeps managing the same containers. When the
// compose file is readable on the NAS it is copied (with its .env, and the
// project folder kept for relative paths); otherwise (Portainer keeps it in
// its own volume) a compose file is written from the containers, reusing
// their volumes and networks.

// ForeignProject is a compose project StrataOS does not manage.
type ForeignProject struct {
	Name       string   `json:"name"`
	Services   []string `json:"services"`
	Containers int      `json:"containers"`
	Running    int      `json:"running"`
	WorkingDir string   `json:"workingDir,omitempty"`
	Files      []string `json:"files"`
	Readable   bool     `json:"readable"` // the compose files are on the NAS
	Valid      bool     `json:"valid"`    // the name can be a stack name
}

type labeledContainer struct {
	ID     string            `json:"Id"`
	State  string            `json:"State"`
	Labels map[string]string `json:"Labels"`
}

func projectContainers(ctx context.Context, c *Client) ([]labeledContainer, error) {
	var list []labeledContainer
	f, _ := json.Marshal(map[string][]string{"label": {"com.docker.compose.project"}})
	err := c.Call(ctx, "GET", "/containers/json", url.Values{"all": {"1"}, "filters": {string(f)}}, nil, &list)
	return list, err
}

// ForeignProjects lists the compose projects of other tools.
func ForeignProjects(ctx context.Context, c *Client) ([]ForeignProject, error) {
	out := []ForeignProject{}
	if !Available() {
		return out, nil
	}
	list, err := projectContainers(ctx, c)
	if err != nil {
		return nil, err
	}
	ours := map[string]bool{}
	for _, n := range StackNames() {
		ours[n] = true
	}
	byName := map[string]*ForeignProject{}
	for _, ct := range list {
		p := ct.Labels["com.docker.compose.project"]
		if p == "" || ours[p] {
			continue
		}
		fp := byName[p]
		if fp == nil {
			fp = &ForeignProject{Name: p, Services: []string{}, Files: []string{}, Valid: ValidStack(p) == nil}
			fp.WorkingDir = ct.Labels["com.docker.compose.project.working_dir"]
			for _, f := range strings.Split(ct.Labels["com.docker.compose.project.config_files"], ",") {
				if f = strings.TrimSpace(f); f != "" {
					fp.Files = append(fp.Files, f)
				}
			}
			fp.Readable = len(fp.Files) > 0
			for _, f := range fp.Files {
				if st, err := os.Stat(f); err != nil || !st.Mode().IsRegular() || !filepath.IsAbs(f) {
					fp.Readable = false
				}
			}
			byName[p] = fp
		}
		fp.Containers++
		if ct.State == "running" {
			fp.Running++
		}
		if s := ct.Labels["com.docker.compose.service"]; s != "" && !contains(fp.Services, s) {
			fp.Services = append(fp.Services, s)
		}
	}
	for _, fp := range byName {
		sort.Strings(fp.Services)
		out = append(out, *fp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// Adopt makes a foreign compose project a StrataOS stack of the same name.
// It returns what could not be carried over.
func Adopt(ctx context.Context, c *Client, project string) ([]string, error) {
	if err := ValidStack(project); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(StacksDir, project)); err == nil {
		return nil, fmt.Errorf("a stack with this name already exists")
	}
	all, err := ForeignProjects(ctx, c)
	if err != nil {
		return nil, err
	}
	var fp *ForeignProject
	for i := range all {
		if all[i].Name == project {
			fp = &all[i]
		}
	}
	if fp == nil {
		return nil, fmt.Errorf("no compose project named %s", project)
	}
	var warnings []string
	yml, env, pdir := "", "", ""
	if fp.Readable && len(fp.Files) == 1 {
		b, err := os.ReadFile(fp.Files[0])
		if err != nil {
			return nil, err
		}
		if len(b) > MaxComposeSize {
			return nil, fmt.Errorf("the file is too large (1 MiB at most)")
		}
		yml = string(b)
		if fp.WorkingDir != "" && filepath.IsAbs(fp.WorkingDir) {
			pdir = filepath.Clean(fp.WorkingDir)
			if e, err := os.ReadFile(filepath.Join(pdir, ".env")); err == nil {
				env = string(e)
			}
		}
	} else {
		yml, warnings, err = projectCompose(ctx, c, project)
		if err != nil {
			return nil, err
		}
	}
	dir := filepath.Join(StacksDir, project)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	if pdir != "" {
		if err := UpdateMeta(project, func(m *StackMeta) error { m.ProjectDir = pdir; return nil }); err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
	}
	if err := SaveStack(ctx, project, yml, env, ""); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return warnings, nil
}

// projectCompose writes a compose file for the containers of a project.
func projectCompose(ctx context.Context, c *Client, project string) (string, []string, error) {
	list, err := projectContainers(ctx, c)
	if err != nil {
		return "", nil, err
	}
	f := composeFile{Services: map[string]*ComposeService{}}
	var warnings []string
	for _, ct := range list {
		if ct.Labels["com.docker.compose.project"] != project {
			continue
		}
		svc := ct.Labels["com.docker.compose.service"]
		if svc == "" || f.Services[svc] != nil {
			continue // one container per service (replicas share it)
		}
		var ctr, img map[string]any
		if err := c.Call(ctx, "GET", "/containers/"+url.PathEscape(ct.ID)+"/json", nil, nil, &ctr); err != nil {
			return "", nil, err
		}
		if id, _ := ctr["Image"].(string); id != "" {
			_ = c.Call(ctx, "GET", "/images/"+url.PathEscape(id)+"/json", nil, nil, &img)
		}
		s, networks, volumes, w := containerService(ctr, img)
		warnings = append(warnings, w...)
		// Names compose gives by itself are left to it.
		if s.ContainerName == project+"-"+svc+"-1" || s.ContainerName == project+"_"+svc+"_1" {
			s.ContainerName = ""
		}
		var nets []string
		for _, n := range networks {
			if n == project+"_default" {
				nets = append(nets, "default")
				continue
			}
			nets = append(nets, n)
			if f.Networks == nil {
				f.Networks = map[string]external{}
			}
			f.Networks[n] = external{true}
		}
		s.Networks = nets
		if len(nets) == 1 && nets[0] == "default" {
			s.Networks = nil
		}
		for _, v := range volumes {
			if f.Volumes == nil {
				f.Volumes = map[string]external{}
			}
			f.Volumes[v] = external{true}
		}
		f.Services[svc] = s
	}
	if len(f.Services) == 0 {
		return "", nil, fmt.Errorf("no compose project named %s", project)
	}
	b, err := yaml.Marshal(f)
	if err != nil {
		return "", nil, err
	}
	return string(b), warnings, nil
}
