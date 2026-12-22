package docker

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// StackMeta holds the advanced settings of a compose stack, next to it
// (.strata-stack.json, root only: it can hold a webhook secret). Deleting the
// stack removes them.
type StackMeta struct {
	// Source: where the compose file comes from (an import), and how it is
	// kept up to date.
	Source *StackSource `json:"source,omitempty"`
	// ProjectDir is the compose project directory when it is not the stack
	// folder: a folder of the Git clone (relative to the stack folder), or
	// the folder of a project adopted from the command line (absolute).
	ProjectDir string `json:"projectDir,omitempty"`
	// Profiles are the compose profiles turned on for every command.
	Profiles []string `json:"profiles,omitempty"`
	// AutoUpdate: check (and install) image updates on a schedule.
	AutoUpdate *StackAutoUpdate `json:"autoUpdate,omitempty"`
}

// StackSource is the origin of an imported stack.
type StackSource struct {
	Type   string `json:"type"` // file | url | git
	URL    string `json:"url,omitempty"`
	Branch string `json:"branch,omitempty"`
	Path   string `json:"path,omitempty"` // compose file inside the repository
	// AutoPull is a cron schedule fetching the source again ("" = off); a
	// change is deployed.
	AutoPull string `json:"autoPull,omitempty"`
	// Webhook is the secret of the deploy webhook ("" = off).
	Webhook string    `json:"webhook,omitempty"`
	Commit  string    `json:"commit,omitempty"` // Git commit of the current compose file
	Pulled  time.Time `json:"pulled,omitzero"`
	Error   string    `json:"error,omitempty"` // last automatic pull error
}

// StackAutoUpdate is the automatic image update of a stack.
type StackAutoUpdate struct {
	Cron string `json:"cron"`
	// NotifyOnly only sends a notification when an update is available.
	NotifyOnly bool      `json:"notifyOnly,omitempty"`
	Last       time.Time `json:"last,omitzero"`
	Result     string    `json:"result,omitempty"`
}

const metaFile = ".strata-stack.json"

var metaMu sync.Mutex

// ReadMeta returns the settings of a stack (empty when none).
func ReadMeta(stack string) StackMeta {
	var m StackMeta
	if ValidStack(stack) != nil {
		return m
	}
	b, err := os.ReadFile(filepath.Join(StacksDir, stack, metaFile))
	if err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// UpdateMeta changes the settings of a stack under a lock.
func UpdateMeta(stack string, f func(m *StackMeta) error) error {
	if err := ValidStack(stack); err != nil {
		return err
	}
	metaMu.Lock()
	defer metaMu.Unlock()
	dir := filepath.Join(StacksDir, stack)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("stack %s not found", stack)
	}
	m := ReadMeta(stack)
	if err := f(&m); err != nil {
		return err
	}
	if m.Source == nil && m.ProjectDir == "" && len(m.Profiles) == 0 && m.AutoUpdate == nil {
		if err := os.Remove(filepath.Join(dir, metaFile)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, _ := json.MarshalIndent(m, "", " ")
	tmp := filepath.Join(dir, metaFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, metaFile))
}

var profileRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)

// ValidProfiles checks compose profile names.
func ValidProfiles(p []string) error {
	seen := map[string]bool{}
	for _, x := range p {
		if !profileRe.MatchString(x) {
			return fmt.Errorf("invalid profile name %q", x)
		}
		if seen[x] {
			return fmt.Errorf("%s is listed twice", x)
		}
		seen[x] = true
	}
	return nil
}

// projectDir is the compose project directory of a stack.
func projectDir(stack string, m StackMeta) string {
	dir := filepath.Join(StacksDir, stack)
	switch {
	case m.ProjectDir == "":
		return dir
	case filepath.IsAbs(m.ProjectDir):
		return filepath.Clean(m.ProjectDir)
	}
	p := filepath.Join(dir, m.ProjectDir)
	if !strings.HasPrefix(p, dir+"/") {
		return dir
	}
	return p
}

// DockerConfigDir holds the registry logins the compose commands use
// (config.json, written from the saved private registries).
var DockerConfigDir = "/var/lib/strata/docker-config"

// composeEnv is the environment of the compose commands.
func composeEnv() []string {
	if _, err := os.Stat(filepath.Join(DockerConfigDir, "config.json")); err == nil {
		return []string{"DOCKER_CONFIG=" + DockerConfigDir}
	}
	return nil
}
