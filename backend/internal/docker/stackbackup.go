package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"strataos/internal/sys"
)

// Backing up, restoring and cloning a whole stack: its folder (compose file,
// .env, Dockerfile, Git clone), the content of its named volumes and of the
// folders it mounts from the NAS. A backup is a folder <stack>/ holding
// manifest.json, stack.tar (the stack folder), volumes/<n>.tar and
// binds/<n>.tar; the Backup module sends it with the other folders.
// Folders that are shared folders (or inside one) are not copied: they are
// the user's files (media libraries…), backed up as shares.

// StackManifest describes a stack backup.
type StackManifest struct {
	Stack   string        `json:"stack"`
	Created time.Time     `json:"created"`
	Volumes []BackupEntry `json:"volumes"`
	Binds   []BackupEntry `json:"binds"`
	Skipped []string      `json:"skipped"` // mounted folders left out (shared folders, system paths)
}

// BackupEntry is a volume or folder of a stack backup.
type BackupEntry struct {
	Name string `json:"name"` // volume name or host path
	File string `json:"file"` // archive, relative to the backup folder
}

// systemPaths are host folders never copied with a stack.
var systemPaths = []string{"/proc", "/sys", "/dev", "/run", "/var/run", "/etc", "/usr", "/lib", "/lib64", "/bin", "/sbin", "/boot", "/var/lib/docker", "/root", "/tmp"}

func under(p, root string) bool {
	return p == root || strings.HasPrefix(p, strings.TrimSuffix(root, "/")+"/")
}

// stackMounts returns the named volumes and the absolute bind folders of a
// stack's containers.
func stackMounts(ctx context.Context, c *Client, name string) (volumes, binds []string, err error) {
	var list []struct {
		ID string `json:"Id"`
	}
	f, _ := json.Marshal(map[string][]string{"label": {"com.docker.compose.project=" + name}})
	if err := c.Call(ctx, "GET", "/containers/json", url.Values{"all": {"1"}, "filters": {string(f)}}, nil, &list); err != nil {
		return nil, nil, err
	}
	seenV, seenB := map[string]bool{}, map[string]bool{}
	for _, ct := range list {
		var ins struct {
			Mounts []struct {
				Type   string `json:"Type"`
				Name   string `json:"Name"`
				Source string `json:"Source"`
			} `json:"Mounts"`
		}
		if err := c.Call(ctx, "GET", "/containers/"+url.PathEscape(ct.ID)+"/json", nil, nil, &ins); err != nil {
			return nil, nil, err
		}
		for _, m := range ins.Mounts {
			switch m.Type {
			case "volume":
				if m.Name != "" && !(len(m.Name) == 64 && isHex(m.Name)) && !seenV[m.Name] {
					seenV[m.Name] = true
					volumes = append(volumes, m.Name)
				}
			case "bind":
				if m.Source != "" && !seenB[m.Source] {
					seenB[m.Source] = true
					binds = append(binds, filepath.Clean(m.Source))
				}
			}
		}
	}
	sort.Strings(volumes)
	sort.Strings(binds)
	return volumes, binds, nil
}

// copiedBinds splits the bind folders of a stack into those copied with
// it and those left out (files, system paths, shared folders, the stack
// folder itself which is copied whole).
func copiedBinds(name string, binds, shares []string) (keep, skipped []string) {
	dir := filepath.Join(StacksDir, name)
	for _, b := range binds {
		if under(b, dir) {
			continue
		}
		st, err := os.Stat(b)
		bad := err != nil || !st.IsDir() || b == "/" || b == "/srv/strata"
		for _, s := range systemPaths {
			bad = bad || under(b, s)
		}
		for _, s := range shares {
			bad = bad || under(b, s) || under(s, b)
		}
		if bad {
			skipped = append(skipped, b)
		} else {
			keep = append(keep, b)
		}
	}
	return keep, skipped
}

func volumePath(ctx context.Context, c *Client, v string) (string, error) {
	var ins struct {
		Mountpoint string `json:"Mountpoint"`
	}
	if err := c.Call(ctx, "GET", "/volumes/"+url.PathEscape(v), nil, nil, &ins); err != nil {
		return "", err
	}
	if ins.Mountpoint == "" {
		return "", fmt.Errorf("volume %s has no folder", v)
	}
	return ins.Mountpoint, nil
}

func tarDir(ctx context.Context, src, file string) error {
	_, err := sys.RunOpts(ctx, sys.Opts{Timeout: 12 * time.Hour}, "tar", "--numeric-owner", "--xattrs", "-cpf", file, "-C", src, ".")
	return err
}

func untarDir(ctx context.Context, file, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	_, err := sys.RunOpts(ctx, sys.Opts{Timeout: 12 * time.Hour}, "tar", "--numeric-owner", "--xattrs", "-xpf", file, "-C", dst)
	return err
}

// ExportStack writes the backup of a stack into dest/<name>. The running
// stack is stopped while its data is copied (stop), then started again.
// shares are the shared folders (left out).
func ExportStack(ctx context.Context, c *Client, name, dest string, shares []string, stop bool, logf func(string, ...any)) (*StackManifest, error) {
	if err := ValidStack(name); err != nil {
		return nil, err
	}
	dir := filepath.Join(StacksDir, name)
	if _, err := os.Stat(filepath.Join(dir, "compose.yaml")); err != nil {
		return nil, fmt.Errorf("stack %s not found", name)
	}
	out := filepath.Join(dest, name)
	part := out + ".partial"
	_ = os.RemoveAll(part)
	if err := os.MkdirAll(filepath.Join(part, "volumes"), 0o700); err != nil {
		return nil, err
	}
	_ = os.MkdirAll(filepath.Join(part, "binds"), 0o700)
	m := &StackManifest{Stack: name, Created: time.Now().UTC(), Volumes: []BackupEntry{}, Binds: []BackupEntry{}, Skipped: []string{}}
	var volumes, binds []string
	if Available() {
		var err error
		if volumes, binds, err = stackMounts(ctx, c, name); err != nil {
			return nil, err
		}
	}
	keep, skipped := copiedBinds(name, binds, shares)
	m.Skipped = append(m.Skipped, skipped...)
	running := Available() && StackRunning(ctx, name)
	if running && stop && (len(volumes) > 0 || len(keep) > 0) {
		logf("Stopping stack %s while its data is copied", name)
		if _, err := compose(ctx, name, nil, "stop"); err != nil {
			return nil, err
		}
		defer func() {
			if _, err := compose(context.Background(), name, nil, "start"); err != nil {
				logf("Stack %s: %v", name, err)
			}
		}()
	}
	if err := tarDir(ctx, dir, filepath.Join(part, "stack.tar")); err != nil {
		_ = os.RemoveAll(part)
		return nil, err
	}
	for i, v := range volumes {
		p, err := volumePath(ctx, c, v)
		if err != nil {
			_ = os.RemoveAll(part)
			return nil, err
		}
		f := fmt.Sprintf("volumes/%d.tar", i)
		logf("Stack %s: volume %s", name, v)
		if err := tarDir(ctx, p, filepath.Join(part, f)); err != nil {
			_ = os.RemoveAll(part)
			return nil, err
		}
		m.Volumes = append(m.Volumes, BackupEntry{Name: v, File: f})
	}
	for i, b := range keep {
		f := fmt.Sprintf("binds/%d.tar", i)
		logf("Stack %s: folder %s", name, b)
		if err := tarDir(ctx, b, filepath.Join(part, f)); err != nil {
			_ = os.RemoveAll(part)
			return nil, err
		}
		m.Binds = append(m.Binds, BackupEntry{Name: b, File: f})
	}
	j, _ := json.MarshalIndent(m, "", " ")
	if err := os.WriteFile(filepath.Join(part, "manifest.json"), j, 0o600); err != nil {
		_ = os.RemoveAll(part)
		return nil, err
	}
	old := out + ".old"
	_ = os.RemoveAll(old)
	if _, err := os.Stat(out); err == nil {
		if err := os.Rename(out, old); err != nil {
			return nil, err
		}
	}
	if err := os.Rename(part, out); err != nil {
		return nil, err
	}
	_ = os.RemoveAll(old)
	return m, nil
}

// ReadManifest reads the manifest of a stack backup folder.
func ReadManifest(dir string) (*StackManifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("this folder is not a stack backup (no manifest.json)")
	}
	var m StackManifest
	if err := json.Unmarshal(b, &m); err != nil || ValidStack(m.Stack) != nil {
		return nil, fmt.Errorf("this folder is not a stack backup (no manifest.json)")
	}
	return &m, nil
}

var archiveRe = regexp.MustCompile(`^(volumes|binds)/[0-9]{1,4}\.tar$`)

func emptyDir(p string) bool {
	e, err := os.ReadDir(p)
	return err != nil || len(e) == 0
}

// RestoreStack restores a stack backup (folder dir) as stack name: its
// folder, its volumes (renamed for a new name) and its folders. Existing
// volumes or folders that are not empty are refused unless overwrite.
// The stack is not started.
func RestoreStack(ctx context.Context, c *Client, dir, name string, overwrite bool, logf func(string, ...any)) error {
	m, err := ReadManifest(dir)
	if err != nil {
		return err
	}
	if name == "" {
		name = m.Stack
	}
	if err := ValidStack(name); err != nil {
		return err
	}
	sdir := filepath.Join(StacksDir, name)
	if _, err := os.Stat(sdir); err == nil {
		return fmt.Errorf("a stack with this name already exists")
	}
	vname := func(v string) string {
		if name != m.Stack && strings.HasPrefix(v, m.Stack+"_") {
			return name + "_" + strings.TrimPrefix(v, m.Stack+"_")
		}
		return v
	}
	// Check everything first.
	for _, e := range append(append([]BackupEntry{}, m.Volumes...), m.Binds...) {
		if !archiveRe.MatchString(e.File) {
			return fmt.Errorf("this folder is not a stack backup (no manifest.json)")
		}
	}
	var conflicts []string
	for _, b := range m.Binds {
		if !filepath.IsAbs(b.Name) || filepath.Clean(b.Name) != b.Name {
			return fmt.Errorf("this folder is not a stack backup (no manifest.json)")
		}
		for _, s := range systemPaths {
			if under(b.Name, s) {
				return fmt.Errorf("this folder is not a stack backup (no manifest.json)")
			}
		}
		if !overwrite && !emptyDir(b.Name) {
			conflicts = append(conflicts, b.Name)
		}
	}
	if Available() {
		for _, v := range m.Volumes {
			if p, err := volumePath(ctx, c, vname(v.Name)); err == nil && !overwrite && !emptyDir(p) {
				conflicts = append(conflicts, vname(v.Name))
			}
		}
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("already there and not empty: %s (choose to replace them)", strings.Join(conflicts, ", "))
	}
	logf("Restoring the stack folder of %s", name)
	if err := untarDir(ctx, filepath.Join(dir, "stack.tar"), sdir); err != nil {
		_ = os.RemoveAll(sdir)
		return err
	}
	_ = os.Chmod(sdir, 0o750)
	if name != m.Stack {
		_ = UpdateMeta(name, func(mt *StackMeta) error { // a copy gets no webhook nor auto-update of its own
			if mt.Source != nil {
				mt.Source.Webhook, mt.Source.AutoPull = "", ""
			}
			mt.AutoUpdate = nil
			return nil
		})
	}
	for _, v := range m.Volumes {
		n := vname(v.Name)
		logf("Restoring volume %s", n)
		labels := map[string]string{}
		if strings.HasPrefix(n, name+"_") {
			labels = map[string]string{"com.docker.compose.project": name, "com.docker.compose.volume": strings.TrimPrefix(n, name+"_"), "com.docker.compose.version": "2"}
		}
		_ = c.Call(ctx, "POST", "/volumes/create", nil, map[string]any{"Name": n, "Labels": labels}, nil)
		p, err := volumePath(ctx, c, n)
		if err != nil {
			return err
		}
		if err := untarDir(ctx, filepath.Join(dir, v.File), p); err != nil {
			return err
		}
	}
	for _, b := range m.Binds {
		logf("Restoring folder %s", b.Name)
		if err := untarDir(ctx, filepath.Join(dir, b.File), b.Name); err != nil {
			return err
		}
	}
	return nil
}

// CloneResult says what a clone needs before it is started.
type CloneResult struct {
	Ports          []int    `json:"ports"`          // host ports the copy uses like the original
	ContainerNames []string `json:"containerNames"` // fixed container names (must change)
	Shared         []string `json:"shared"`         // folders the copy shares with the original
	Copied         []string `json:"copied"`         // folders copied for the copy
}

var containerNameKeyRe = regexp.MustCompile(`(?m)^\s+container_name:\s*["']?([^"'\s#]+)`)

// CloneStack copies stack src as dst: its folder, the content of its named
// volumes, and (data) copies of the folders it mounts outside the shared
// folders, renamed <folder>-<dst> in the copy's compose file and .env.
// The copy is not started: its ports and container names may clash.
func CloneStack(ctx context.Context, c *Client, src, dst string, data bool, shares []string, logf func(string, ...any)) (*CloneResult, error) {
	if err := ValidStack(src); err != nil {
		return nil, err
	}
	if err := ValidStack(dst); err != nil {
		return nil, err
	}
	sdir, ddir := filepath.Join(StacksDir, src), filepath.Join(StacksDir, dst)
	if _, err := os.Stat(filepath.Join(sdir, "compose.yaml")); err != nil {
		return nil, fmt.Errorf("stack %s not found", src)
	}
	if _, err := os.Stat(ddir); err == nil {
		return nil, fmt.Errorf("a stack with this name already exists")
	}
	res := &CloneResult{Ports: []int{}, ContainerNames: []string{}, Shared: []string{}, Copied: []string{}}
	if _, err := sys.RunOpts(ctx, sys.Opts{Timeout: time.Hour}, "cp", "-a", "--", sdir, ddir); err != nil {
		_ = os.RemoveAll(ddir)
		return nil, err
	}
	_ = os.RemoveAll(filepath.Join(ddir, historyDir))
	for _, f := range []string{".strata-app", customFile} {
		_ = os.Remove(filepath.Join(ddir, f))
	}
	_ = UpdateMeta(dst, func(m *StackMeta) error {
		if m.Source != nil {
			m.Source.Webhook, m.Source.AutoPull = "", ""
		}
		m.AutoUpdate = nil
		return nil
	})
	var volumes, binds []string
	if Available() {
		volumes, binds, _ = stackMounts(ctx, c, src)
	}
	keep, skipped := copiedBinds(src, binds, shares)
	yml, _ := os.ReadFile(filepath.Join(ddir, "compose.yaml"))
	env, _ := os.ReadFile(filepath.Join(ddir, ".env"))
	ys, es := string(yml), string(env)
	if data {
		for _, b := range keep {
			to := b + "-" + dst
			if _, err := os.Stat(to); err == nil {
				res.Shared = append(res.Shared, b)
				continue
			}
			logf("Copying %s to %s", b, to)
			if _, err := sys.RunOpts(ctx, sys.Opts{Timeout: 12 * time.Hour}, "cp", "-a", "--", b, to); err != nil {
				return nil, err
			}
			ys, es = replacePath(ys, b, to), replacePath(es, b, to)
			res.Copied = append(res.Copied, to)
		}
		for _, v := range volumes {
			if !strings.HasPrefix(v, src+"_") {
				continue // external volume: shared
			}
			n := dst + "_" + strings.TrimPrefix(v, src+"_")
			logf("Copying volume %s to %s", v, n)
			from, err := volumePath(ctx, c, v)
			if err != nil {
				return nil, err
			}
			labels := map[string]string{"com.docker.compose.project": dst, "com.docker.compose.volume": strings.TrimPrefix(n, dst+"_"), "com.docker.compose.version": "2"}
			if err := c.Call(ctx, "POST", "/volumes/create", nil, map[string]any{"Name": n, "Labels": labels}, nil); err != nil {
				return nil, err
			}
			to, err := volumePath(ctx, c, n)
			if err != nil {
				return nil, err
			}
			if _, err := sys.RunOpts(ctx, sys.Opts{Timeout: 12 * time.Hour}, "cp", "-a", "--", from+"/.", to+"/"); err != nil {
				return nil, err
			}
		}
	} else {
		res.Shared = append(res.Shared, keep...)
	}
	res.Shared = append(res.Shared, skipped...)
	if ys != string(yml) {
		_ = os.WriteFile(filepath.Join(ddir, "compose.yaml"), []byte(ys), 0o640)
	}
	if es != string(env) {
		_ = os.WriteFile(filepath.Join(ddir, ".env"), []byte(es), 0o600)
	}
	for _, m := range containerNameKeyRe.FindAllStringSubmatch(ys, -1) {
		res.ContainerNames = append(res.ContainerNames, m[1])
	}
	if cfg, err := allProfilesConfig(ctx, dst); err == nil {
		if svcs, _, err := ParseServices(cfg); err == nil {
			for _, s := range svcs {
				for _, p := range s.Ports {
					res.Ports = append(res.Ports, p.Host)
				}
			}
		}
	}
	sort.Ints(res.Ports)
	return res, nil
}

// replacePath replaces the folder from by to in a compose file or .env,
// where it stands as a whole path (followed by a separator, a quote, the
// end of a line or of the value).
func replacePath(s, from, to string) string {
	re := regexp.MustCompile(regexp.QuoteMeta(from) + `([/:"'\s]|$)`)
	return re.ReplaceAllString(s, strings.ReplaceAll(to, "$", "$$")+"${1}")
}
