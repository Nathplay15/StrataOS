package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"strataos/internal/sys"
)

// Moving Docker's data to another volume (api/docker_move.go): Docker's
// own folder (images, containers, volumes: its data-root) and the data
// folders of the App Center apps (/srv/strata/<volume>/apps/<app>).

// DaemonConfig is Docker Engine's configuration file; StrataOS sets only
// its data-root (and storage-driver), the other keys are kept.
var DaemonConfig = "/etc/docker/daemon.json"

// DefaultDataRoot is Docker's folder when daemon.json does not set one.
const DefaultDataRoot = "/var/lib/docker"

// DataFolder is Docker's folder on a data volume (/srv/strata/<v>/.strata-docker).
const DataFolder = ".strata-docker"

// OldSuffix ends the name of Docker's previous folder after a move
// (/var/lib/docker.strata-old), kept until deleted from the page.
const OldSuffix = ".strata-old"

// OldAppsFolder holds the previous data folders of the apps after a move
// (/srv/strata/<v>/.strata-apps.old/<app>).
const OldAppsFolder = ".strata-apps.old"

// SystemTarget is the target of a move back to the system disk (0.25):
// Docker's folder goes back to DefaultDataRoot, the apps' folders to where
// new apps go when no volume is chosen.
const SystemTarget = "system"

// movingSuffix ends the name of a copy being made (removed if it fails).
const movingSuffix = ".strata-moving"

// readDaemonConfig returns daemon.json's content (nil when there is none).
func readDaemonConfig() ([]byte, error) {
	b, err := os.ReadFile(DaemonConfig)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// ReadDaemonConfig returns daemon.json's content and whether it exists.
func ReadDaemonConfig() ([]byte, bool, error) {
	b, err := readDaemonConfig()
	return b, b != nil, err
}

// DataRootOf is the data-root set in a daemon.json content (the default
// when none: no file, no key, or an unreadable file).
func DataRootOf(content []byte) string {
	var m map[string]any
	if len(bytes.TrimSpace(content)) == 0 || json.Unmarshal(content, &m) != nil {
		return DefaultDataRoot
	}
	for _, k := range []string{"data-root", "graph"} {
		if v, ok := m[k].(string); ok && strings.HasPrefix(v, "/") {
			return filepath.Clean(v)
		}
	}
	return DefaultDataRoot
}

// DataRoot is Docker's folder as configured (running or not).
func DataRoot() string {
	b, _ := readDaemonConfig()
	return DataRootOf(b)
}

// WithDataRoot returns the daemon.json content cur with data-root set to
// root (the default root removes the key) and, when driver is given and
// none is set, storage-driver set to it: a copied overlay2 folder stays
// overlay2 whatever the file system of the new volume would make Docker
// choose for an empty one. The other keys are kept. An empty result means
// "no file".
func WithDataRoot(cur []byte, root, driver string) ([]byte, error) {
	m := map[string]any{}
	if len(bytes.TrimSpace(cur)) > 0 {
		if err := json.Unmarshal(cur, &m); err != nil {
			return nil, fmt.Errorf("%s is not valid JSON: %v", DaemonConfig, err)
		}
	}
	delete(m, "graph") // the old name of data-root
	if root == "" || filepath.Clean(root) == DefaultDataRoot {
		delete(m, "data-root")
	} else {
		m["data-root"] = filepath.Clean(root)
	}
	if _, ok := m["storage-driver"]; !ok && driver != "" {
		m["storage-driver"] = driver
	}
	if len(m) == 0 {
		return nil, nil
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// WriteDaemonConfig writes daemon.json (nil content removes it).
func WriteDaemonConfig(content []byte) error {
	if content == nil {
		if err := os.Remove(DaemonConfig); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(DaemonConfig), 0o755); err != nil {
		return err
	}
	tmp := DaemonConfig + ".strata-tmp"
	if err := os.WriteFile(tmp, content, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, DaemonConfig)
}

// ContainerdImages tells whether a daemon.json content turns on the
// containerd image store: images are then kept by containerd, outside
// Docker's folder, and a move of that folder alone would lose them.
func ContainerdImages(content []byte) bool {
	var m struct {
		Features map[string]bool `json:"features"`
	}
	_ = json.Unmarshal(content, &m)
	return m.Features["containerd-snapshotter"]
}

// RootDriver is the storage driver of the images kept in a Docker folder
// (the folder under image/), "" when it holds no image yet.
func RootDriver(root string) string {
	entries, err := os.ReadDir(filepath.Join(root, "image"))
	if err != nil {
		return ""
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// MovableDriver tells whether the images of that storage driver can be
// copied file by file to another volume: overlay2 (Debian's default) and
// vfs. The btrfs and zfs drivers keep them as subvolumes or datasets a
// copy would flatten; "" is an empty Docker.
func MovableDriver(d string) bool {
	return d == "" || d == "overlay2" || d == "vfs"
}

// RoomNeeded is the free space a move of used bytes asks on the new
// volume: the data, a tenth more, and 1 GB for what the apps write next.
func RoomNeeded(used int64) int64 { return used + used/10 + 1<<30 }

// RoomError says plainly why the volume (or the system disk) is too small.
type RoomError struct {
	Need, Free int64
	System     bool // the system disk
}

func (e *RoomError) Error() string {
	if e.System {
		return fmt.Sprintf("not enough free space on the system disk: the move needs %s, the system disk has %s free", SizeText(e.Need), SizeText(e.Free))
	}
	return fmt.Sprintf("not enough free space on that volume: the move needs %s, the volume has %s free", SizeText(e.Need), SizeText(e.Free))
}

// MoveRoom checks there is room for used bytes on a volume with free bytes.
func MoveRoom(used, free int64) error { return moveRoom(used, free, false) }

// MoveRoomSystem is MoveRoom for the system disk.
func MoveRoomSystem(used, free int64) error { return moveRoom(used, free, true) }

func moveRoom(used, free int64, system bool) error {
	if need := RoomNeeded(used); free < need {
		return &RoomError{Need: need, Free: free, System: system}
	}
	return nil
}

// SizeText writes a size for people (MB below 1 GB).
func SizeText(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%d MB", (n+(1<<20)-1)>>20)
}

// MoveEstimate is about how long the apps stay stopped for used bytes: a
// copy at 80 MB/s, the check reading both copies at 150 MB/s, and two
// minutes to stop and start Docker and the apps.
func MoveEstimate(used int64) time.Duration {
	sec := used/(80<<20) + used/(150<<20) + 120
	return time.Duration(sec) * time.Second
}

// AppFolder is the data folder of one or more stacks moved to the new
// volume, From → To.
type AppFolder struct {
	From   string   `json:"from"`
	To     string   `json:"to"`
	Stacks []string `json:"stacks"`
}

// AppFolderOf is the app data folder StrataOS manages that holds p:
// /srv/strata/<volume>/apps/<app> (isVolume tells the mount points of the
// data volumes), or /srv/strata/apps/<app> on the system disk when there
// was no data volume at the install. "" for any other path (shared
// folders, media, downloads…), which a move leaves alone.
func AppFolderOf(p string, isVolume func(string) bool) string {
	p = pathpkg.Clean(p)
	rest, ok := strings.CutPrefix(p, storageRoot+"/")
	if !ok {
		return ""
	}
	parts := strings.Split(rest, "/")
	bad := func(s string) bool { return s == "" || s == "." || s == ".." || strings.HasPrefix(s, ".") }
	if len(parts) >= 3 && parts[1] == "apps" && isVolume(storageRoot+"/"+parts[0]) {
		if bad(parts[2]) {
			return ""
		}
		return storageRoot + "/" + parts[0] + "/apps/" + parts[2]
	}
	if len(parts) >= 2 && parts[0] == "apps" && !isVolume(storageRoot+"/apps") {
		if bad(parts[1]) {
			return ""
		}
		return storageRoot + "/apps/" + parts[1]
	}
	return ""
}

// EnvPaths returns the absolute paths among the values of a .env file
// (KEY="value", KEY='value' or KEY=value).
func EnvPaths(env string) []string {
	var out []string
	for _, l := range strings.Split(env, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		_, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		if strings.HasPrefix(v, "/") {
			out = append(out, v)
		}
	}
	return out
}

// PlanAppFolders lists the app data folders the stacks use (by stack
// name, the content of its .env) that are not on the volume target yet,
// with where each goes: target/apps/<app> (target "": /srv/strata/apps/<app>
// on the system disk).
func PlanAppFolders(envs map[string]string, target string, isVolume func(string) bool) []AppFolder {
	appsDir := storageRoot + "/apps"
	if target != "" {
		appsDir = pathpkg.Join(target, "apps")
	}
	byFrom := map[string]*AppFolder{}
	names := make([]string, 0, len(envs))
	for n := range envs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		for _, p := range EnvPaths(envs[name]) {
			f := AppFolderOf(p, isVolume)
			if f == "" || strings.HasPrefix(f, appsDir+"/") {
				continue
			}
			a := byFrom[f]
			if a == nil {
				a = &AppFolder{From: f, To: pathpkg.Join(appsDir, pathpkg.Base(f))}
				byFrom[f] = a
			}
			if len(a.Stacks) == 0 || a.Stacks[len(a.Stacks)-1] != name {
				a.Stacks = append(a.Stacks, name)
			}
		}
	}
	out := make([]AppFolder, 0, len(byFrom))
	for _, a := range byFrom {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].From < out[j].From })
	return out
}

// RewritePaths replaces in content every folder of moves (old → new) that
// stands as a whole path: followed by "/", a quote, ":", a space, the end
// of a line or of the text, never as the start of a longer name
// (/srv/strata/a/apps/nextcloud2 stays when nextcloud moves).
func RewritePaths(content string, moves map[string]string) string {
	froms := make([]string, 0, len(moves))
	for f := range moves {
		froms = append(froms, f)
	}
	// Longest first: a folder inside another moved one is matched whole.
	sort.Slice(froms, func(i, j int) bool { return len(froms[i]) > len(froms[j]) })
	var b strings.Builder
	i := 0
outer:
	for i < len(content) {
		for _, f := range froms {
			if strings.HasPrefix(content[i:], f) && (i == 0 || !pathByte(content[i-1])) {
				end := i + len(f)
				if end == len(content) || boundary(content[end]) {
					b.WriteString(moves[f])
					i = end
					continue outer
				}
			}
		}
		b.WriteByte(content[i])
		i++
	}
	return b.String()
}

func boundary(c byte) bool {
	return c == '/' || c == '"' || c == '\'' || c == ':' || c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' || c == ']' || c == '}'
}

// pathByte: a byte that would make the match the middle of a longer path.
func pathByte(c byte) bool {
	return c == '/' || c == '.' || c == '-' || c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// StackFiles are the files of a stack (in StacksDir/<name>) that may name
// its data folders.
var StackFiles = []string{".env", "compose.yaml", OverrideFile, GPUOverrideFile, MediaOverrideFile}

// OldAppName is where an app's data folder goes after a move:
// <volume>/.strata-apps.old/<app> (/srv/strata/.strata-apps.old/<app> for
// the system disk).
func OldAppName(from string) string {
	apps := filepath.Dir(from) // …/apps
	return filepath.Join(filepath.Dir(apps), OldAppsFolder, filepath.Base(from))
}

// OldRootName is where Docker's previous folder goes after a move.
func OldRootName(root string) string { return filepath.Clean(root) + OldSuffix }

// FreeName returns p, or p with the date and time when p exists.
func FreeName(p string, now time.Time) string {
	if _, err := os.Lstat(p); err != nil {
		return p
	}
	return p + "-" + now.Format("20060102-150405")
}

// OldCopyOK tells whether p is a copy a move left (and so may be deleted
// from the page): Docker's previous folder (…<OldSuffix>[-date]) under
// /var/lib or a volume, or a previous app folder in <OldAppsFolder>.
func OldCopyOK(p string) bool {
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) || strings.Contains(p, "/../") {
		return false
	}
	base := filepath.Base(p)
	underVolumes := strings.HasPrefix(p, storageRoot+"/")
	if strings.HasPrefix(filepath.Base(filepath.Dir(p)), OldAppsFolder) && underVolumes && base != "." && !strings.HasPrefix(base, ".") {
		return true
	}
	if i := strings.Index(base, OldSuffix); i > 0 {
		tail := base[i+len(OldSuffix):]
		if tail != "" && !strings.HasPrefix(tail, "-") {
			return false
		}
		if name := base[:i]; name != DataFolder && name != "docker" {
			return false
		}
		return underVolumes || strings.HasPrefix(p, DefaultDataRoot+OldSuffix)
	}
	return false
}

// MovingName is the name of the copy being made of p.
func MovingName(p string) string { return p + movingSuffix }

// DiskUsage is the size of a folder in bytes, staying on its file system
// (the folders of running containers are mounts inside Docker's).
func DiskUsage(p string) (int64, error) {
	out, err := sys.RunOpts(context.Background(), sys.Opts{Timeout: 30 * time.Minute}, "du", "-sbx", "--", p)
	if err != nil {
		return 0, fmt.Errorf("du %s: %s %v", p, strings.TrimSpace(out), err)
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return 0, errors.New("du: no output")
	}
	return strconv.ParseInt(f[0], 10, 64)
}

// VerifyClean tells whether rsync's checksum comparison (dry run, one
// line per difference) found nothing left to copy.
func VerifyClean(out string) bool { return strings.TrimSpace(out) == "" }

// CopyVerified copies the folder from to the new folder to (made, must not
// exist), keeping hard links, extended attributes (overlay2 marks its
// folders with them), devices and owners, then compares every file with
// the original by its content: the dry run must list nothing. An error
// leaves to removed. Nothing may write in from meanwhile.
func CopyVerified(ctx context.Context, from, to string, logf func(string, ...any)) error {
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("%s already exists", to)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(to, 0o711); err != nil {
		return err
	}
	fail := func(err error) error {
		_ = os.RemoveAll(to)
		return err
	}
	logf("copying %s to %s", from, to)
	o := sys.Opts{Timeout: 72 * time.Hour}
	if out, err := sys.RunOpts(ctx, o, "rsync", "-aHX", "--numeric-ids", "--", from+"/", to+"/"); err != nil {
		return fail(fmt.Errorf("copy: %s %v", lastLines(out, 5), err))
	}
	logf("checking the copy of %s", from)
	out, err := sys.RunOpts(ctx, o, "rsync", "-aHXc", "--numeric-ids", "--delete", "--dry-run", "--out-format=%n", "--", from+"/", to+"/")
	if err != nil {
		return fail(fmt.Errorf("check: %s %v", lastLines(out, 5), err))
	}
	if !VerifyClean(out) {
		return fail(fmt.Errorf("the copy differs from the original: %s", lastLines(out, 5)))
	}
	return nil
}

func lastLines(s string, n int) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	if len(l) > n {
		l = append([]string{"…"}, l[len(l)-n:]...)
	}
	return strings.Join(l, ", ")
}

// ProbeOverlay checks that Docker's overlay2 driver can work on the file
// system of dir: it mounts a small overlay in a scratch folder there.
// Btrfs works; ZFS from OpenZFS 2.2.
func ProbeOverlay(dir string) error {
	tmp, err := os.MkdirTemp(dir, ".strata-overlay-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, d := range []string{"lower", "upper", "work", "merged"} {
		if err := os.Mkdir(filepath.Join(tmp, d), 0o700); err != nil {
			return err
		}
	}
	opts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s", filepath.Join(tmp, "lower"), filepath.Join(tmp, "upper"), filepath.Join(tmp, "work"))
	merged := filepath.Join(tmp, "merged")
	if out, err := sys.Run("mount", "-t", "overlay", "overlay", "-o", opts, merged); err != nil {
		return fmt.Errorf("this volume's file system cannot hold Docker's images (overlay): %s", strings.TrimSpace(out))
	}
	_, _ = sys.Run("umount", merged)
	return nil
}

// ComposeDown removes the containers of a stack (its volumes and data
// folders stay): they are made again from the stack's files afterwards.
func ComposeDown(ctx context.Context, name string) error {
	_, err := compose(ctx, name, nil, "down")
	return err
}

// ComposeStop stops the containers of a stack.
func ComposeStop(ctx context.Context, name string) error {
	_, err := compose(ctx, name, nil, "stop")
	return err
}

// ComposeUp starts a stack again (makes the containers whose settings
// changed).
func ComposeUp(ctx context.Context, name string) error {
	_, err := compose(ctx, name, nil, "up", "-d")
	return err
}

// DataDropIn ties docker.service to the volume holding its folder: Docker
// waits for the volume at boot (fstab mounts, and ZFS pools mounted by
// zfs-mount.service), and does not start when the volume is missing
// rather than make an empty folder on the system disk underneath.
var DataDropIn = "/etc/systemd/system/docker.service.d/strata-data.conf"

// DataDropInText is the drop-in for Docker's folder on volume.
func DataDropInText(volume string) string {
	q := strings.NewReplacer(`\`, `\\`, " ", `\x20`, "%", "%%").Replace(volume)
	return "# Written by StrataOS: Docker keeps its data on this volume.\n[Unit]\nRequiresMountsFor=" + q + "\nAfter=zfs-mount.service\n\n[Service]\nExecStartPre=/usr/bin/mountpoint -q " + q + "\n"
}

// WriteDataDropIn writes the drop-in (nil content removes it) and reloads
// systemd.
func WriteDataDropIn(content []byte) error {
	if content == nil {
		if err := os.Remove(DataDropIn); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(DataDropIn), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(DataDropIn, content, 0o644); err != nil {
			return err
		}
	}
	if _, err := os.Stat("/run/systemd/system"); err == nil && os.Geteuid() == 0 {
		_, _ = sys.Run("systemctl", "daemon-reload")
	}
	return nil
}

// EmptyOrMissing tells whether p does not exist or is an empty folder (a
// move may then put its copy there).
func EmptyOrMissing(p string) bool {
	fi, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil || !fi.IsDir() {
		return false
	}
	entries, err := os.ReadDir(p)
	return err == nil && len(entries) == 0
}

// ReadDataDropIn returns the drop-in's content (nil when there is none).
func ReadDataDropIn() []byte {
	b, err := os.ReadFile(DataDropIn)
	if err != nil {
		return nil
	}
	return b
}
