package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Private registries (Docker Hub account, GitHub Container Registry, any
// other): their logins are kept in the NAS state like the other secrets and
// given to Docker when it pulls: the X-Registry-Auth header of the engine
// API, and DOCKER_CONFIG/config.json (root only) for the compose commands.

// RegistryLogin is a saved registry login.
type RegistryLogin struct {
	Server   string // docker.io, ghcr.io, registry.example.com:5000
	Username string
	Password string
}

var (
	loginsMu sync.RWMutex
	logins   []RegistryLogin
)

var registryHostRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,252})(:[0-9]{1,5})?$`)

// RegistryHost normalizes a registry address: no scheme or path, and the
// Docker Hub names as docker.io.
func RegistryHost(s string) (string, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	s, _, _ = strings.Cut(s, "/")
	switch s {
	case "", "docker.io", "index.docker.io", "registry-1.docker.io", "hub.docker.com", "registry.hub.docker.com":
		return "docker.io", nil
	}
	if !registryHostRe.MatchString(s) {
		return "", fmt.Errorf("invalid registry address %q", s)
	}
	return s, nil
}

// configKey is the key of a registry in config.json (the Docker CLI uses
// the v1 index address for Docker Hub).
func configKey(host string) string {
	if host == "docker.io" {
		return "https://index.docker.io/v1/"
	}
	return host
}

// SetLogins replaces the registry logins and writes the compose config.
func SetLogins(l []RegistryLogin) error {
	loginsMu.Lock()
	logins = append([]RegistryLogin(nil), l...)
	loginsMu.Unlock()
	p := filepath.Join(DockerConfigDir, "config.json")
	if len(l) == 0 {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	auths := map[string]any{}
	for _, x := range l {
		h, err := RegistryHost(x.Server)
		if err != nil {
			continue
		}
		auths[configKey(h)] = map[string]string{"auth": base64.StdEncoding.EncodeToString([]byte(x.Username + ":" + x.Password))}
	}
	b, _ := json.MarshalIndent(map[string]any{"auths": auths}, "", " ")
	if err := os.MkdirAll(DockerConfigDir, 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// credentials returns the login saved for a registry host.
func credentials(registry string) (string, string, bool) {
	h, err := RegistryHost(registry)
	if err != nil {
		return "", "", false
	}
	loginsMu.RLock()
	defer loginsMu.RUnlock()
	for _, l := range logins {
		if lh, err := RegistryHost(l.Server); err == nil && lh == h {
			return l.Username, l.Password, true
		}
	}
	return "", "", false
}

// authValue is the X-Registry-Auth value of a login.
func authValue(user, pass, host string) string {
	b, _ := json.Marshal(map[string]string{"username": user, "password": pass, "serveraddress": configKey(host)})
	return base64.URLEncoding.EncodeToString(b)
}

// AuthHeader is the X-Registry-Auth value for pulling image ("" without a
// saved login for its registry).
func AuthHeader(image string) string {
	ref, err := ParseRef(image)
	if err != nil {
		return ""
	}
	user, pass, ok := credentials(ref.Registry)
	if !ok {
		return ""
	}
	return authValue(user, pass, ref.Registry)
}

// Login checks a registry login with Docker Engine.
func (c *Client) Login(ctx context.Context, l RegistryLogin) error {
	h, err := RegistryHost(l.Server)
	if err != nil {
		return err
	}
	body := map[string]string{"username": l.Username, "password": l.Password, "serveraddress": configKey(h)}
	return c.Call(ctx, "POST", "/auth", nil, body, nil)
}
