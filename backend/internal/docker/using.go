package docker

import (
	"context"
	"strings"
)

// MountUser is a running container that binds a folder of a disk.
type MountUser struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Stack string `json:"stack,omitempty"` // its compose project (the app), if any
}

type psEntry struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	State  string            `json:"State"`
	Labels map[string]string `json:"Labels"`
	Mounts []struct {
		Source string `json:"Source"`
	} `json:"Mounts"`
}

// RunningUsing lists the running containers with a mount under one of
// roots (a disk being ejected, 0.24).
func (c *Client) RunningUsing(ctx context.Context, roots []string) ([]MountUser, error) {
	var list []psEntry
	if err := c.Call(ctx, "GET", "/containers/json", nil, nil, &list); err != nil {
		return nil, err
	}
	return usersOf(list, roots), nil
}

// Stop stops a container (10 s for it to end cleanly).
func (c *Client) Stop(ctx context.Context, id string) error {
	return c.Call(ctx, "POST", "/containers/"+id+"/stop", map[string][]string{"t": {"10"}}, nil, nil)
}

// Start starts a container again.
func (c *Client) Start(ctx context.Context, id string) error {
	return c.Call(ctx, "POST", "/containers/"+id+"/start", nil, nil, nil)
}

func usersOf(list []psEntry, roots []string) []MountUser {
	under := func(p string) bool {
		for _, r := range roots {
			r = strings.TrimSuffix(r, "/")
			if r != "" && (p == r || strings.HasPrefix(p, r+"/")) {
				return true
			}
		}
		return false
	}
	out := []MountUser{}
	for _, e := range list {
		if e.State != "" && e.State != "running" && e.State != "restarting" && e.State != "paused" {
			continue
		}
		for _, m := range e.Mounts {
			if under(m.Source) {
				name := e.ID
				if len(e.Names) > 0 {
					name = strings.TrimPrefix(e.Names[0], "/")
				}
				out = append(out, MountUser{ID: e.ID, Name: name, Stack: e.Labels["com.docker.compose.project"]})
				break
			}
		}
	}
	return out
}
