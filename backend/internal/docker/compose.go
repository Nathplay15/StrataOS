package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"strataos/internal/sys"
)

// StacksDir holds one directory per compose stack.
var StacksDir = "/var/lib/strata/stacks"

var stackNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func ValidStack(n string) error {
	if !stackNameRe.MatchString(n) {
		return fmt.Errorf("invalid stack name %q (lowercase letters, digits, - and _)", n)
	}
	return nil
}

func composeCmd() (string, []string, error) {
	if _, err := sys.Run("docker", "compose", "version"); err == nil {
		return "docker", []string{"compose"}, nil
	}
	if sys.Has("docker-compose") {
		return "docker-compose", nil, nil
	}
	return "", nil, fmt.Errorf("docker compose is not installed")
}

func compose(ctx context.Context, name string, out io.Writer, args ...string) (string, error) {
	cmd, pre, err := composeCmd()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(StacksDir, name)
	full := append(append([]string{}, pre...), composeArgs(name, filepath.Join(dir, "compose.yaml"), ReadMeta(name))...)
	full = append(full, args...)
	return sys.RunOpts(ctx, sys.Opts{Dir: dir, Timeout: 30 * time.Minute, Output: out, Env: composeEnv()}, cmd, full...)
}

// composeArgs are the arguments naming the project of a stack: its name,
// project directory, compose file (file) with the StrataOS overrides, the
// .env of the stack when the project directory is elsewhere, and the
// profiles turned on.
func composeArgs(name, file string, m StackMeta) []string {
	dir := filepath.Join(StacksDir, name)
	pdir := projectDir(name, m)
	full := []string{"-p", name, "--project-directory", pdir, "-f", file}
	for _, o := range []string{OverrideFile, GPUOverrideFile, MediaOverrideFile} {
		if _, err := os.Stat(filepath.Join(dir, o)); err == nil {
			full = append(full, "-f", filepath.Join(dir, o))
		}
	}
	if pdir != dir {
		if _, err := os.Stat(filepath.Join(dir, ".env")); err == nil {
			full = append(full, "--env-file", filepath.Join(dir, ".env"))
		}
	}
	for _, p := range m.Profiles {
		full = append(full, "--profile", p)
	}
	return full
}

// OverrideFile is a compose file StrataOS adds on top of a stack's own
// (sign-in with the NAS, api/sso_apps.go): kept when the stack is edited.
const OverrideFile = "compose.strata.yaml"

// GPUOverrideFile gives a stack the graphics card (Hardware page).
const GPUOverrideFile = "compose.gpu.yaml"

// MediaOverrideFile gives a media server (Jellyfin, Plex) the shared
// folders chosen on its page (internal/mediasrv).
const MediaOverrideFile = "compose.media.yaml"

// WriteMediaOverride writes (content "" removes) the shared folders override.
func WriteMediaOverride(stack, content string) error {
	return writeOverride(stack, MediaOverrideFile, content)
}

// WriteOverride writes (content "" removes) the override file of a stack;
// it may hold secrets, so only root reads it.
func WriteOverride(stack, content string) error { return writeOverride(stack, OverrideFile, content) }

// WriteGPUOverride writes (content "" removes) the graphics card override.
func WriteGPUOverride(stack, content string) error {
	return writeOverride(stack, GPUOverrideFile, content)
}

func writeOverride(stack, name, content string) error {
	if err := ValidStack(stack); err != nil {
		return err
	}
	p := filepath.Join(StacksDir, stack, name)
	if content == "" {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(p, []byte(content), 0o600)
}

// StackApp is the catalog app of an installed stack ("" for others).
func StackApp(stack string) string {
	if ValidStack(stack) != nil {
		return ""
	}
	b, _ := os.ReadFile(filepath.Join(StacksDir, stack, ".strata-app"))
	return strings.TrimSpace(string(b))
}

type Stack struct {
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Services   int        `json:"services"`
	Running    int        `json:"running"`
	App        string     `json:"app,omitempty"`
	Custom     *CustomApp `json:"custom,omitempty"`
	ModifiedAt time.Time  `json:"modifiedAt"`
}

type StackDetail struct {
	Stack
	Compose    string           `json:"compose"`
	Env        string           `json:"env"`
	Dockerfile string           `json:"dockerfile"` // Dockerfile of the stack folder ("" when none)
	Containers []map[string]any `json:"containers"`
	// Advanced settings (StackMeta, without the webhook secret).
	Source     *StackSource     `json:"source,omitempty"`
	ProjectDir string           `json:"projectDir,omitempty"`
	Profiles   []string         `json:"profiles"`
	AutoUpdate *StackAutoUpdate `json:"autoUpdate,omitempty"`
	Webhook    bool             `json:"webhook"` // a deploy webhook is set
}

func ListStacks(ctx context.Context, c *Client) ([]Stack, error) {
	entries, err := os.ReadDir(StacksDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var containers []struct {
		State  string            `json:"State"`
		Labels map[string]string `json:"Labels"`
	}
	if Available() {
		_ = c.Call(ctx, "GET", "/containers/json", map[string][]string{"all": {"1"}}, nil, &containers)
	}
	stacks := []Stack{}
	for _, e := range entries {
		if !e.IsDir() || ValidStack(e.Name()) != nil {
			continue
		}
		info, _ := e.Info()
		s := Stack{Name: e.Name(), Status: "stopped"}
		if info != nil {
			s.ModifiedAt = info.ModTime()
		}
		if app, err := os.ReadFile(filepath.Join(StacksDir, e.Name(), ".strata-app")); err == nil {
			s.App = strings.TrimSpace(string(app))
		}
		s.Custom = ReadCustom(e.Name())
		for _, ct := range containers {
			if ct.Labels["com.docker.compose.project"] != s.Name {
				continue
			}
			s.Services++
			if ct.State == "running" {
				s.Running++
			}
		}
		switch {
		case s.Running > 0 && s.Running == s.Services:
			s.Status = "running"
		case s.Running > 0:
			s.Status = "partial"
		}
		stacks = append(stacks, s)
	}
	sort.Slice(stacks, func(i, j int) bool { return stacks[i].Name < stacks[j].Name })
	return stacks, nil
}

func GetStack(ctx context.Context, c *Client, name string) (*StackDetail, error) {
	if err := ValidStack(name); err != nil {
		return nil, err
	}
	dir := filepath.Join(StacksDir, name)
	yml, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	if err != nil {
		return nil, fmt.Errorf("stack %s not found", name)
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	df, _ := os.ReadFile(filepath.Join(dir, "Dockerfile"))
	d := &StackDetail{Compose: string(yml), Env: string(env), Dockerfile: string(df), Containers: []map[string]any{}, Profiles: []string{}}
	m := ReadMeta(name)
	if m.Source != nil {
		src := *m.Source
		d.Webhook = src.Webhook != ""
		src.Webhook = ""
		d.Source = &src
	}
	d.ProjectDir, d.AutoUpdate = m.ProjectDir, m.AutoUpdate
	d.Profiles = append(d.Profiles, m.Profiles...)
	stacks, _ := ListStacks(ctx, c)
	for _, s := range stacks {
		if s.Name == name {
			d.Stack = s
		}
	}
	d.Name = name
	if Available() {
		filters, _ := json.Marshal(map[string][]string{"label": {"com.docker.compose.project=" + name}})
		_ = c.Call(ctx, "GET", "/containers/json", map[string][]string{"all": {"1"}, "filters": {string(filters)}}, nil, &d.Containers)
	}
	return d, nil
}

// SaveStack writes compose.yaml and .env, validating the result with `compose config`.
func SaveStack(ctx context.Context, name, yml, env, app string) error {
	if err := ValidStack(name); err != nil {
		return err
	}
	if is := CheckSyntax(yml, env); is != nil {
		return is
	}
	dir := filepath.Join(StacksDir, name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	prevYml, _ := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	prevEnv, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(yml), 0o640); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil {
		return err
	}
	if app != "" {
		_ = os.WriteFile(filepath.Join(dir, ".strata-app"), []byte(app), 0o640)
	}
	if _, err := compose(ctx, name, nil, "config", "-q"); err != nil {
		if len(prevYml) > 0 {
			_ = os.WriteFile(filepath.Join(dir, "compose.yaml"), prevYml, 0o640)
			_ = os.WriteFile(filepath.Join(dir, ".env"), prevEnv, 0o600)
		} else {
			_ = os.RemoveAll(dir)
		}
		return fmt.Errorf("invalid compose file: %w", err)
	}
	if string(prevYml) != yml || string(prevEnv) != env {
		recordHistory(name, prevYml, prevEnv)
	}
	return nil
}

// StackAction runs up, down, restart, pull, stop or start on a stack.
func StackAction(ctx context.Context, name, action string, out io.Writer) error {
	if err := ValidStack(name); err != nil {
		return err
	}
	var args []string
	switch action {
	case "up":
		args = []string{"up", "-d", "--remove-orphans"}
	case "down":
		args = []string{"down", "--remove-orphans"}
	case "stop":
		args = []string{"stop"}
	case "start":
		args = []string{"start"}
	case "restart":
		args = []string{"restart"}
	case "pull":
		args = []string{"pull"}
	case "update":
		if err := composePulling(ctx, name, out, "pull"); err != nil {
			return err
		}
		args = []string{"up", "-d", "--remove-orphans"}
	default:
		return fmt.Errorf("unknown stack action %q", action)
	}
	if action == "up" || action == "pull" || action == "update" {
		return composePulling(ctx, name, out, args...)
	}
	_, err := runCompose(ctx, name, out, args...)
	return err
}

// runCompose runs compose for a stack (a seam for the tests).
var runCompose = compose

// pullWaits are the pauses before each new try of a compose command whose
// image download failed for a passing reason (four tries over about 1 min
// 40 s): a busy or rate-limited registry (Docker Hub's "toomanyrequests"),
// a timeout, a dropped connection.
var pullWaits = []time.Duration{10 * time.Second, 30 * time.Second, time.Minute}

// composePulling runs a compose command that downloads images (up, pull),
// trying again when the download failed for a passing reason. Nothing is
// created before the images are there, so a new try starts clean.
func composePulling(ctx context.Context, name string, out io.Writer, args ...string) error {
	for try := 0; ; try++ {
		_, err := runCompose(ctx, name, out, args...)
		if err == nil || !TransientPullError(err) || ctx.Err() != nil {
			return err
		}
		if try == len(pullWaits) {
			return fmt.Errorf("the image download failed %d times (the registry is busy or unreachable; try again later): %w", try+1, err)
		}
		if out != nil {
			fmt.Fprintf(out, "\nThe image download failed (%s); trying again in %s.\n", pullReason(err), pullWaits[try])
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(pullWaits[try]):
		}
	}
}

// TransientPullError tells whether a compose error is an image download
// that failed for a passing reason (worth trying again), not a mistake in
// the stack (unknown image, port in use, bad file).
func TransientPullError(err error) bool {
	if err == nil {
		return false
	}
	m := strings.ToLower(err.Error())
	pulling := false
	for _, w := range []string{"pull", "registry", "manifest", "blob", "layer", "image"} {
		if strings.Contains(m, w) {
			pulling = true
			break
		}
	}
	return pulling && pullReason(err) != ""
}

// pullReason is the passing reason of a failed download, in a few words
// ("" when the failure does not look passing).
func pullReason(err error) string {
	m := strings.ToLower(err.Error())
	for _, r := range []struct{ w, why string }{
		{"toomanyrequests", "too many downloads: the registry's rate limit"},
		{"rate limit", "too many downloads: the registry's rate limit"},
		{"429 too many", "too many downloads: the registry's rate limit"},
		{"timeout", "timed out"},
		{"timed out", "timed out"},
		{"deadline exceeded", "timed out"},
		{"connection reset", "connection lost"},
		{"connection refused", "connection refused"},
		{"broken pipe", "connection lost"},
		{"unexpected eof", "connection lost"},
		{"tls handshake", "secure connection failed"},
		{"temporary failure in name resolution", "name resolution failed"},
		{"i/o timeout", "timed out"},
		{"502 bad gateway", "the registry is unavailable"},
		{"503 service unavailable", "the registry is unavailable"},
		{"504 gateway", "the registry is unavailable"},
		{"500 internal server error", "the registry is unavailable"},
		{"service unavailable", "the registry is unavailable"},
	} {
		if strings.Contains(m, r.w) {
			return r.why
		}
	}
	return ""
}

// StackLogs returns the last lines of the logs of a stack, or of one of its
// services.
func StackLogs(ctx context.Context, name string, tail int, service string) (string, error) {
	if err := ValidStack(name); err != nil {
		return "", err
	}
	if tail <= 0 || tail > 5000 {
		tail = 300
	}
	args := []string{"logs", "--no-color", "--timestamps", "--tail", fmt.Sprint(tail)}
	if service != "" {
		if err := ValidService(service); err != nil {
			return "", err
		}
		args = append(args, service)
	}
	return compose(ctx, name, nil, args...)
}

// SaveDockerfile writes (content "" removes) the Dockerfile of a stack
// folder, built by a service with "build: .".
func SaveDockerfile(name, content string) error {
	if err := ValidStack(name); err != nil {
		return err
	}
	p := filepath.Join(StacksDir, name, "Dockerfile")
	if strings.TrimSpace(content) == "" {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if len(content) > 256*1024 {
		return fmt.Errorf("the Dockerfile is too large")
	}
	return os.WriteFile(p, []byte(content), 0o640)
}

// runIn runs a compose command in a stack folder.
func runIn(ctx context.Context, dir, cmd string, args ...string) (string, error) {
	return sys.RunOpts(ctx, sys.Opts{Dir: dir, Timeout: 2 * time.Minute, Env: composeEnv()}, cmd, args...)
}

func DeleteStack(ctx context.Context, name string, volumes bool) error {
	if err := ValidStack(name); err != nil {
		return err
	}
	args := []string{"down", "--remove-orphans"}
	if volumes {
		args = append(args, "-v")
	}
	if _, err := os.Stat(filepath.Join(StacksDir, name, "compose.yaml")); err == nil {
		if _, err := compose(ctx, name, nil, args...); err != nil {
			return err
		}
	}
	return os.RemoveAll(filepath.Join(StacksDir, name))
}

// EnvValue reads KEY from a stack's .env file ("" when absent).
func EnvValue(stack, key string) string {
	if ValidStack(stack) != nil {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(StacksDir, stack, ".env"))
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if ok && strings.TrimSpace(k) == key {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

// StackNames lists the stacks managed by StrataOS.
func StackNames() []string {
	entries, _ := os.ReadDir(StacksDir)
	var out []string
	for _, e := range entries {
		if e.IsDir() && ValidStack(e.Name()) == nil {
			out = append(out, e.Name())
		}
	}
	return out
}

// StackRunning reports whether a stack has running containers.
func StackRunning(ctx context.Context, name string) bool {
	out, err := compose(ctx, name, nil, "ps", "-q", "--status", "running")
	return err == nil && strings.TrimSpace(out) != ""
}

// StackImages returns the image IDs used by a stack's containers (to detect updates).
func StackImages(ctx context.Context, name string) string {
	out, _ := compose(ctx, name, nil, "ps", "-q")
	var ids []string
	for _, id := range strings.Fields(out) {
		img, err := sys.RunCtx(ctx, "docker", "inspect", "-f", "{{.Image}}", id)
		if err == nil {
			ids = append(ids, strings.TrimSpace(img))
		}
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// PruneDanglingImages removes the images left behind by updates.
func PruneDanglingImages(ctx context.Context) {
	_, _ = sys.RunCtx(ctx, "docker", "image", "prune", "-f")
}

// StackConfigJSON is the stack as compose itself reads it (interpolated and
// normalized), to check what it grants with the real parser.
func StackConfigJSON(ctx context.Context, name string) (string, error) {
	if err := ValidStack(name); err != nil {
		return "", err
	}
	return compose(ctx, name, nil, "config", "--format", "json")
}
