package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"strataos/internal/components"
	"strataos/internal/jobs"
	"strataos/internal/oscleanup"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// System space (System → Updates, Storage → Disks): what takes room on the
// system disk and the cleanup of what updates leave behind. After each
// successful update (and when the disk is nearly full) StrataOS empties the
// package cache, removes the packages nobody needs any more when the guard
// of internal/oscleanup agrees (old kernels included: the running one, the
// newest one and a fallback always stay) and trims the journal. "Free up
// space" shows the exact list first.

// spaceMount is the free space of one of the system file systems.
type spaceMount struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Free int64  `json:"free"`
	// Separate: its own file system (else it is part of /).
	Separate bool `json:"separate"`
}

type spacePkg struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Size    int64  `json:"size"`
}

// spacePlan is what "Free up space" would do.
type spacePlan struct {
	Mounts []spaceMount `json:"mounts"`
	// Kernels: old kernels (and their headers, modules) to remove.
	Kernels []spacePkg `json:"kernels"`
	// Packages: other packages installed as dependencies, needed no more.
	Packages []spacePkg `json:"packages"`
	// Kept: unused packages that stay all the same ("zfs-zed: ZFS").
	Kept []string `json:"kept"`
	// Refused: why no package is removed at all (the guard refused the
	// list: a kernel that must stay was in it), or apt failed.
	Refused []string `json:"refused"`
	// Cache: downloaded packages (apt-get clean).
	Cache int64 `json:"cache"`
	// Logs: the journal above its cap and the old rotated log files.
	Logs       int64 `json:"logs"`
	LogsTotal  int64 `json:"logsTotal"`
	JournalCap int64 `json:"journalCap"`
	// Docker: images left behind by app updates (-1: Docker is not running).
	Docker int64 `json:"docker"`
	// Total frees about that much.
	Total               int64           `json:"total"`
	Low                 bool            `json:"low"`
	CleanupAfterUpdates bool            `json:"cleanupAfterUpdates"`
	Last                *store.SpaceRun `json:"last,omitempty"`
}

// spaceMu runs one cleanup at a time.
var spaceMu sync.Mutex

// spaceTried: a cleanup ran while the disk was nearly full and it still is
// (the health item then says what the administrator must do).
var spaceTried atomic.Bool

// bootPath is the boot file system shown: the firmware partition of a
// Raspberry Pi, else /boot.
func bootPath() string {
	if fi, err := os.Stat("/boot/firmware"); err == nil && fi.IsDir() && !sameFS("/boot/firmware", "/") {
		return "/boot/firmware"
	}
	return "/boot"
}

func fsSize(p string) (size, free int64) {
	var st syscall.Statfs_t
	if syscall.Statfs(p, &st) != nil {
		return 0, -1
	}
	return int64(st.Blocks) * int64(st.Bsize), int64(st.Bavail) * int64(st.Bsize)
}

func devOf(p string) (uint64, bool) {
	var st syscall.Stat_t
	if syscall.Stat(p, &st) != nil {
		return 0, false
	}
	return uint64(st.Dev), true //nolint:unconvert // Dev is not uint64 on every architecture
}

func spaceMounts() []spaceMount {
	var out []spaceMount
	for _, p := range []string{"/", "/var", bootPath()} {
		size, free := fsSize(p)
		out = append(out, spaceMount{Path: p, Size: size, Free: free, Separate: p != "/" && !sameFS(p, "/")})
	}
	return out
}

// spaceLow tells whether the system disk is nearly full, with the free
// space of the root file system.
func spaceLow() (bool, int64) {
	size, free := fsSize("/")
	bootFree := int64(-1)
	if b := bootPath(); !sameFS(b, "/") {
		_, bootFree = fsSize(b)
	}
	return oscleanup.Low(size, free, bootFree), free
}

// freeByFS is the free space of each file system among /, /var and the boot
// one (by device), to measure what a cleanup freed.
func freeByFS() map[uint64]int64 {
	out := map[uint64]int64{}
	for _, p := range []string{"/", "/var", bootPath()} {
		if dev, ok := devOf(p); ok {
			_, out[dev] = fsSize(p)
		}
	}
	return out
}

func freedSince(before map[uint64]int64) int64 {
	var n int64
	for dev, f := range freeByFS() {
		if b, ok := before[dev]; ok && f > b {
			n += f - b
		}
	}
	return n
}

// spaceProtected: what a cleanup never removes (oscleanup.BaseProtected,
// the packages of every optional component, those StrataOS depends on and
// the Raspberry Pi kernels).
func spaceProtected() map[string]string {
	p := map[string]string{}
	for k, v := range oscleanup.BaseProtected {
		p[k] = v
	}
	for _, c := range components.All {
		for _, pkg := range c.Packages {
			p[pkg] = c.Name
		}
	}
	for k, v := range components.Protected(strataDepends()) {
		p[k] = v
	}
	for _, pkg := range rpiPackages {
		p[pkg] = "Raspberry Pi kernel"
	}
	return p
}

// installedKernelImages lists the installed versioned kernel images.
func installedKernelImages() []string {
	out, _ := sys.RunOpts(context.Background(), sys.Opts{AllowCodes: []int{1}}, "dpkg-query", "-W", "-f", "${Package}\t${db:Status-Abbrev}\n", "linux-image-*")
	var imgs []string
	for _, l := range strings.Split(out, "\n") {
		name, st, ok := strings.Cut(l, "\t")
		if ok && strings.HasPrefix(st, "ii") {
			if _, _, ok := oscleanup.KernelImage(name); ok {
				imgs = append(imgs, name)
			}
		}
	}
	return imgs
}

func manualPackages() []string {
	out, _ := sys.Run("apt-mark", "showmanual")
	var m []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			name, _, _ := strings.Cut(l, ":")
			m = append(m, name)
		}
	}
	return m
}

// packageSizes returns the installed size (bytes) of each package.
func packageSizes(pkgs []string) map[string]int64 {
	out := map[string]int64{}
	if len(pkgs) == 0 {
		return out
	}
	res, _ := sys.RunOpts(context.Background(), sys.Opts{AllowCodes: []int{1}}, "dpkg-query", append([]string{"-W", "-f", "${Package}\t${Installed-Size}\n"}, pkgs...)...)
	for _, l := range strings.Split(res, "\n") {
		name, kb, ok := strings.Cut(l, "\t")
		if n, err := strconv.ParseInt(strings.TrimSpace(kb), 10, 64); ok && err == nil {
			out[name] = n << 10
		}
	}
	return out
}

// spaceRemovals simulates "apt-get autoremove --purge" and checks the list
// with the guard (internal/oscleanup).
func spaceRemovals(ctx context.Context) (oscleanup.Result, error) {
	out, err := sys.RunOpts(ctx, sys.Opts{Env: aptEnv, Timeout: 2 * time.Minute}, "apt-get", "-s", "-o", "Debug::NoLocking=1", "autoremove", "--purge")
	if err != nil {
		return oscleanup.Result{Refused: []string{"apt: " + sys.OneLine(err.Error())}}, err
	}
	rs := oscleanup.ParseSimulation(out)
	if len(rs) == 0 {
		return oscleanup.Result{}, nil
	}
	return oscleanup.Check(rs, oscleanup.Facts{Running: runningKernel(), Images: installedKernelImages(), Manual: manualPackages(), Protected: spaceProtected()}), nil
}

func filesSize(root string, match func(path string, d fs.DirEntry) bool) int64 {
	var n int64
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() && (match == nil || match(p, d)) {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

// aptCacheSize: the downloaded packages and the package caches apt-get
// clean removes.
func aptCacheSize() int64 {
	return filesSize("/var/cache/apt", func(p string, d fs.DirEntry) bool {
		return strings.HasSuffix(p, ".deb") || strings.HasSuffix(p, ".bin") || strings.Contains(p, "/partial/")
	})
}

const journalDir = "/var/log/journal"

// rotatedLogRe: the old log files logrotate leaves (syslog.1, dpkg.log.2.gz).
var rotatedLogRe = regexp.MustCompile(`\.([0-9]+|gz|xz|zst|bz2)$`)

func rotatedLogs() []string {
	var out []string
	_ = filepath.WalkDir("/var/log", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p == journalDir {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() && rotatedLogRe.MatchString(d.Name()) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// dockerAwake: Docker runs (StrataOS never wakes it for a cleanup).
func dockerAwake() bool {
	out, _ := sys.Run("systemctl", "is-active", "docker")
	return strings.TrimSpace(out) == "active"
}

// danglingImages: the images no tag points to any more (left by app
// updates), with their total size.
func danglingImages(ctx context.Context) ([]string, int64) {
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 30 * time.Second}, "docker", "image", "ls", "-q", "--no-trunc", "-f", "dangling=true")
	if err != nil {
		return nil, 0
	}
	ids := strings.Fields(out)
	if len(ids) == 0 {
		return nil, 0
	}
	sizes, _ := sys.RunOpts(ctx, sys.Opts{Timeout: 30 * time.Second}, "docker", append([]string{"image", "inspect", "-f", "{{.Size}}"}, ids...)...)
	var n int64
	for _, f := range strings.Fields(sizes) {
		v, _ := strconv.ParseInt(f, 10, 64)
		n += v
	}
	return ids, n
}

func (s *Server) spaceSettings() store.SystemSpace {
	var sp store.SystemSpace
	s.store.Read(func(st *store.State) {
		sp = st.Space
		if sp.Last != nil {
			l := *sp.Last
			sp.Last = &l
		}
	})
	return sp
}

// spacePlanOf computes what "Free up space" would do.
func (s *Server) spacePlanOf(ctx context.Context) spacePlan {
	sp := s.spaceSettings()
	p := spacePlan{Mounts: spaceMounts(), Kernels: []spacePkg{}, Packages: []spacePkg{}, Kept: []string{}, Refused: []string{}, CleanupAfterUpdates: !sp.NoCleanup, Last: sp.Last, Docker: -1}
	p.Low, _ = spaceLow()
	res, _ := spaceRemovals(ctx)
	p.Kept = append(p.Kept, res.Kept...)
	p.Refused = append([]string{}, res.Refused...)
	var names []string
	for _, r := range res.Remove {
		names = append(names, r.Package)
	}
	sizes := packageSizes(names)
	for _, r := range res.Remove {
		x := spacePkg{Name: r.Package, Version: r.Version, Size: sizes[r.Package]}
		if oscleanup.IsKernelPackage(r.Package) {
			p.Kernels = append(p.Kernels, x)
		} else {
			p.Packages = append(p.Packages, x)
		}
		p.Total += x.Size
	}
	p.Cache = aptCacheSize()
	size, _ := fsSize("/")
	p.JournalCap = oscleanup.JournalCap(size)
	journal := filesSize(journalDir, nil)
	var rotated int64
	for _, f := range rotatedLogs() {
		if fi, err := os.Stat(f); err == nil {
			rotated += fi.Size()
		}
	}
	p.LogsTotal = filesSize("/var/log", nil)
	p.Logs = max(0, journal-p.JournalCap) + rotated
	if dockerAwake() {
		_, p.Docker = danglingImages(ctx)
	}
	p.Total += p.Cache + p.Logs + max(0, p.Docker)
	return p
}

var errSpaceBusy = errors.New("a cleanup of the system disk is already running")

// spaceCleanup frees space on the system disk: reason is "update" (after an
// update: package cache, unused packages, journal), "low" or "manual" (also
// the rotated logs and the dangling Docker images). With expect (manual),
// the packages must be the ones the administrator saw. A refusal of the
// guard only keeps the packages (logged), it is not a failure.
func (s *Server) spaceCleanup(ctx context.Context, j *jobs.Job, reason string, expect []string) (store.SpaceRun, error) {
	run := store.SpaceRun{At: time.Now(), Reason: reason}
	if !spaceMu.TryLock() {
		return run, errSpaceBusy
	}
	defer spaceMu.Unlock()
	before := freeByFS()
	full := reason != "update"
	// Packages nobody needs any more, old kernels included (looked at
	// first: the administrator saw a list).
	res, err := spaceRemovals(ctx)
	var names []string
	for _, r := range res.Remove {
		names = append(names, r.Package)
	}
	slices.Sort(names)
	if err == nil && len(res.Refused) == 0 && expect != nil && !slices.Equal(names, expect) {
		return run, errors.New("the list of packages to remove changed: look at it again")
	}
	run.Kept = res.Kept
	for _, k := range res.Kept {
		j.Logf("Kept: %s", k)
	}
	// The package cache.
	j.Logf("Package cache")
	if err := aptRun(ctx, j, "apt-get", "clean"); err != nil {
		j.Logf("apt-get clean: %v", err)
	}
	j.SetProgress(15)
	switch {
	case err != nil:
		run.Refused = res.Refused
		j.Logf("Unused packages: the simulation failed: %v", err)
	case len(res.Refused) > 0:
		run.Refused = res.Refused
		j.Logf("Unused packages kept (the check refused the list):")
		for _, k := range res.Refused {
			j.Logf("  %s", k)
		}
	case len(names) == 0:
		j.Logf("No unused package")
	default:
		// The same list, alone: a purge that would take anything else is not run.
		out, err := sys.RunOpts(ctx, sys.Opts{Env: aptEnv, Timeout: 2 * time.Minute}, "apt-get", append([]string{"-s", "-o", "Debug::NoLocking=1", "purge"}, names...)...)
		var again []string
		for _, r := range oscleanup.ParseSimulation(out) {
			again = append(again, r.Package)
		}
		slices.Sort(again)
		if err != nil || !slices.Equal(again, names) {
			run.Refused = []string{"the removal would take other packages: " + strings.Join(components.Without(again, names), ", ")}
			j.Logf("Unused packages kept: removing them would take other packages too")
			break
		}
		j.Logf("Removing %d unused package(s): %s", len(names), strings.Join(names, ", "))
		if err := aptRun(ctx, j, append([]string{"apt-get", "-y", "-o", "DPkg::Lock::Timeout=300", "purge"}, names...)...); err != nil {
			run.Failed = sys.OneLine(err.Error())
			j.Logf("Removal failed: %v", err)
		} else {
			run.Removed = names
		}
	}
	j.SetProgress(70)
	// The journal, down to its cap (journald keeps it there afterwards).
	size, _ := fsSize("/")
	capMB := oscleanup.JournalCap(size) >> 20
	if _, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: 5 * time.Minute}, "journalctl", fmt.Sprintf("--vacuum-size=%dM", capMB)); err != nil {
		j.Logf("journalctl: %v", err)
	}
	j.SetProgress(80)
	if full {
		n := 0
		for _, f := range rotatedLogs() {
			if os.Remove(f) == nil {
				n++
			}
		}
		j.Logf("%d old log file(s) removed", n)
		if dockerAwake() {
			if ids, sz := danglingImages(ctx); len(ids) > 0 {
				j.Logf("Removing %d unused Docker image(s) (%s)", len(ids), humanSize(sz))
				if _, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: 10 * time.Minute}, "docker", append([]string{"image", "rm"}, ids...)...); err != nil {
					j.Logf("docker image rm: %v", err)
				}
			}
		}
	}
	j.SetProgress(95)
	run.Freed = freedSince(before)
	j.Logf("Freed: %s", humanSize(run.Freed))
	_ = s.store.Update(func(st *store.State) error {
		r := run
		st.Space.Last = &r
		return nil
	})
	fleetInfoReset()
	return run, nil
}

// spaceAfterUpdate runs the cleanup at the end of a successful update, when
// the setting allows it; it never fails the update.
func (s *Server) spaceAfterUpdate(ctx context.Context, j *jobs.Job) {
	if s.spaceSettings().NoCleanup {
		return
	}
	j.Logf("Cleaning up the system disk after the update")
	run, err := s.spaceCleanup(ctx, j, "update", nil)
	if err != nil {
		j.Logf("Cleanup skipped: %v", err)
		return
	}
	s.spaceLog(run)
}

// spaceLog writes the result of an automatic cleanup in the system log.
func (s *Server) spaceLog(run store.SpaceRun) {
	if len(run.Refused) > 0 {
		s.store.Log("info", "system", "", "Unused packages kept on the system disk: "+strings.Join(run.Refused, "; "))
	}
	if run.Freed >= 1<<20 || len(run.Removed) > 0 {
		s.store.Log("info", "system", "", fmt.Sprintf("System disk cleaned up: %s freed", humanSize(run.Freed)))
	}
}

// spaceJob starts the cleanup as a job of its own (after a StrataOS or
// Debian release update, when the disk is nearly full), once apt is free.
func (s *Server) spaceJob(reason, user string, expect []string) jobs.Snapshot {
	return s.jobs.Start("apt", "Freeing up space on the system disk", user, func(ctx context.Context, j *jobs.Job) error {
		for i := 0; i < 180 && aptBusy(); i++ {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Second):
			}
		}
		run, err := s.spaceCleanup(ctx, j, reason, expect)
		if err != nil {
			return err
		}
		if reason != "manual" {
			s.spaceLog(run)
		}
		if reason == "low" {
			s.spaceLowResult(run)
		}
		return nil
	})
}

// spaceLowResult tells the administrators what the automatic cleanup of a
// nearly full disk did, or what they must do.
func (s *Server) spaceLowResult(run store.SpaceRun) {
	low, free := spaceLow()
	told := spaceTried.Swap(low)
	if run.Freed >= 1<<20 {
		s.notify("info", "System disk cleaned up", fmt.Sprintf("The system disk was nearly full: %s freed (downloaded packages, old kernels and logs)", humanSize(run.Freed)))
	}
	if low && !told {
		s.notify("warning", "System disk nearly full", fmt.Sprintf("Only %s left on the system disk and nothing more can be removed automatically: move apps or files to a data volume", humanSize(free)))
	}
}

// spaceBeforeUpdate frees space first when the disk is nearly full.
func (s *Server) spaceBeforeUpdate(ctx context.Context, j *jobs.Job) {
	if s.spaceSettings().NoCleanup {
		return
	}
	if low, _ := spaceLow(); !low {
		return
	}
	j.Logf("The system disk is nearly full: cleaning it up before the update")
	run, err := s.spaceCleanup(ctx, j, "low", nil)
	if err != nil {
		j.Logf("Cleanup skipped: %v", err)
		return
	}
	s.spaceLog(run)
	s.spaceLowResult(run)
}

// spaceLoop checks the free space every day (the first time a few minutes
// after the start) and cleans up a nearly full disk.
func (s *Server) spaceLoop() {
	time.Sleep(5 * time.Minute)
	for {
		low, _ := spaceLow()
		if !low {
			spaceTried.Store(false)
		} else if !s.spaceSettings().NoCleanup && !s.updateRunning() {
			s.spaceJob("low", "", nil)
		}
		time.Sleep(24 * time.Hour)
	}
}

// spaceAlerts: the health item of a nearly full system disk.
func (s *Server) spaceAlerts() []alert {
	low, free := spaceLow()
	if !low {
		return nil
	}
	msg := fmt.Sprintf("The system disk is nearly full (%s free): free up space in System → Updates", humanSize(free))
	if spaceTried.Load() {
		msg = fmt.Sprintf("The system disk is nearly full (%s free) and nothing more can be removed automatically: move apps or files to a data volume", humanSize(free))
	}
	return []alert{{Level: "warning", Message: msg, Key: "space:low"}}
}

// Journal cap: the package caps the journal at 200 MB
// (/usr/lib/systemd/journald.conf.d/60-strataos.conf); on a system disk
// under 32 GB this drop-in lowers it to 100 MB. journald is restarted when
// either changed.
const (
	journalPkgConf   = "/usr/lib/systemd/journald.conf.d/60-strataos.conf"
	journalSmallConf = "/etc/systemd/journald.conf.d/61-strataos-small-disk.conf"
)

func (s *Server) journalCapApply() {
	size, _ := fsSize("/")
	want := ""
	if c := oscleanup.JournalCap(size); c < 200<<20 {
		want = fmt.Sprintf("# Written by StrataOS: the system disk is under 32 GB.\n[Journal]\nSystemMaxUse=%dM\n", c>>20)
	}
	cur, _ := os.ReadFile(journalSmallConf)
	if string(cur) != want {
		if want == "" {
			_ = os.Remove(journalSmallConf)
		} else if err := os.MkdirAll(filepath.Dir(journalSmallConf), 0o755); err == nil {
			_ = sys.WriteFileAtomic(journalSmallConf, []byte(want), 0o644)
		}
	}
	pkg, _ := os.ReadFile(journalPkgConf)
	mark := filepath.Join(s.dataDir, "journald-cap")
	applied, _ := os.ReadFile(mark)
	state := string(pkg) + "\n--\n" + want
	if string(applied) == state || len(pkg) == 0 {
		return
	}
	if _, err := sys.Run("systemctl", "restart", "systemd-journald"); err == nil {
		_ = os.WriteFile(mark, []byte(state), 0o600)
	}
}

func (s *Server) spaceRoutes() {
	s.admin("GET /api/system/space", func(r *http.Request) (any, error) {
		return s.spacePlanOf(r.Context()), nil
	})
	// "Free up space": the packages the administrator saw (the job refuses
	// another list).
	s.admin("POST /api/system/space/clean", func(r *http.Request) (any, error) {
		var req struct {
			Packages []string `json:"packages"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if s.updateRunning() {
			return nil, &Error{Status: http.StatusConflict, Msg: "another package operation is already running"}
		}
		expect := append([]string{}, req.Packages...)
		for _, p := range expect {
			if !pkgNameRe.MatchString(p) {
				return nil, badRequest("invalid package name")
			}
		}
		slices.Sort(expect)
		s.audit(r, "system", "Cleanup of the system disk started")
		return s.spaceJob("manual", userOf(r), expect), nil
	})
	s.admin("PUT /api/system/space", func(r *http.Request) (any, error) {
		var req struct {
			CleanupAfterUpdates bool `json:"cleanupAfterUpdates"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		_ = s.store.Update(func(st *store.State) error {
			st.Space.NoCleanup = !req.CleanupAfterUpdates
			return nil
		})
		if req.CleanupAfterUpdates {
			s.audit(r, "system", "Cleanup after updates turned on")
		} else {
			s.audit(r, "system", "Cleanup after updates turned off")
		}
		return nil, nil
	})
}
