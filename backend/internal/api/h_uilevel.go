package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/docker"
	"strataos/internal/lxc"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// Interface level (simple / advanced) and the getting-started list of the
// Overview. Simple mode hides the expert features from the menus, the
// desktop and the search, except those already in use: someone who made a
// virtual machine, a Docker container or a RAID array still sees them.

// uiInfo is what the interface needs to build its menus.
type uiInfo struct {
	Level string `json:"level"` // simple | advanced
	// InUse lists the advanced features already used on this NAS (ids of
	// the interface: vms, docker, raid, zfs…), shown in simple mode too.
	// Only administrators get it (their menus hold these features).
	InUse []string `json:"inUse"`
	// Assistant: an assistant provider is ready (the Assistant is hidden
	// from the users while none is).
	Assistant bool `json:"assistant"`
	// AppsOff lists the built-in apps an administrator turned off (notes, lists…):
	// they leave the menus, the desktop and the search.
	AppsOff []string `json:"appsOff"`
	// NotInstalled lists the StrataOS apps that are not installed
	// (h_appstore.go): out of every menu, administrators' too. They are
	// also in AppsOff, for older clients.
	NotInstalled []string `json:"notInstalled"`
	// Experimental: the experimental features are offered (Settings →
	// Experimental features, h_experimental.go); off, they are out of the
	// menus, the launcher, the search and the App Center.
	Experimental bool `json:"experimental"`
}

// featuresCache keeps the features in use for a short while: some come from
// commands (Docker, virsh, LVM), and GET /api/me is called on every load.
var featuresCache struct {
	sync.Mutex
	at   time.Time
	list []string
}

const featuresTTL = 30 * time.Second

func (s *Server) uiInfo(admin bool) uiInfo {
	var out uiInfo
	s.store.Read(func(st *store.State) {
		out.Level = store.UILevelAdvanced
		if !st.UI.Advanced() {
			out.Level = store.UILevelSimple
		}
		out.Assistant = assistantReady(&st.Settings)
		out.AppsOff = appsOff(st)
		out.NotInstalled = appsNotInstalled(st)
		out.Experimental = st.UI.Experimental
	})
	if s.listsOff() {
		out.AppsOff = append(out.AppsOff, "lists")
	}
	if s.petsOff() {
		out.AppsOff = append(out.AppsOff, "pets")
	}
	for _, id := range out.NotInstalled {
		if !slices.Contains(out.AppsOff, id) {
			out.AppsOff = append(out.AppsOff, id)
		}
	}
	out.InUse = []string{}
	if admin && out.Level == store.UILevelSimple {
		out.InUse = s.featuresInUse()
	}
	return out
}

// assistantReady: the default assistant provider can answer (the
// condition of GET /api/assistant/config "enabled", or any ready provider).
func assistantReady(set *store.Settings) bool {
	for _, p := range set.AssistantProviders {
		if p.Model != "" && (p.Kind == "chatgpt" && p.ChatGPTRefresh != "" || p.Kind != "chatgpt" && p.URL != "") {
			return true
		}
	}
	// Written by an older version, not migrated yet.
	return len(set.AssistantProviders) == 0 && set.AssistantModel != "" && (set.AssistantURL != "" || set.AssistantProvider == "chatgpt" && set.ChatGPTRefresh != "")
}

// featuresInUse lists the advanced features in use (cached).
func (s *Server) featuresInUse() []string {
	featuresCache.Lock()
	defer featuresCache.Unlock()
	if featuresCache.list != nil && time.Since(featuresCache.at) < featuresTTL {
		return slices.Clone(featuresCache.list)
	}
	list := s.computeFeaturesInUse()
	featuresCache.list, featuresCache.at = list, time.Now()
	return slices.Clone(list)
}

// forgetFeaturesInUse drops the cache (the level just changed).
func forgetFeaturesInUse() {
	featuresCache.Lock()
	featuresCache.list = nil
	featuresCache.Unlock()
}

func (s *Server) computeFeaturesInUse() []string {
	use := map[string]bool{}
	s.store.Read(func(st *store.State) { stateFeatures(st, use) })
	// Storage beyond plain volumes.
	if storage.ZFSAvailable() {
		if pools, _ := storage.ListZPools(false); len(pools) > 0 {
			use["zfs"] = true
		}
	}
	if dataArrays() {
		use["raid"] = true
	}
	if dataVGs() {
		use["lvm"] = true
	}
	// Virtual machines and LXC containers.
	if len(lxc.Names()) > 0 {
		use["vms"] = true
	} else if sys.Has("virsh") {
		if out, err := sys.Run("virsh", "--connect", "qemu:///system", "list", "--all", "--name"); err == nil && strings.TrimSpace(out) != "" {
			use["vms"] = true
		}
	}
	if s.dockerInUse() {
		use["docker"] = true
	}
	out := make([]string, 0, len(use))
	for k := range use {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// stateFeatures adds the advanced features the saved configuration uses.
func stateFeatures(st *store.State, use map[string]bool) {
	for _, sc := range st.Schedules {
		if !sc.Recommended {
			use["schedules"] = true
		}
		if sc.Type == "antivirus" {
			use["antivirus"] = true
		}
	}
	if len(st.Routines) > 0 {
		use["routines"] = true
	}
	if st.Ransom.Block || st.Ransom.Traps {
		use["antivirus"] = true
	}
	if st.ISCSI.Enabled || len(st.ISCSI.Targets) > 0 {
		use["iscsi"] = true
	}
	if st.Directory.Type != "" {
		use["directory"] = true
	}
	if st.HA.Role != "" || st.Cluster.ID != "" {
		use["ha"] = true
	}
	if st.Ceph.Local != nil || len(st.Ceph.External) > 0 {
		use["ceph"] = true
	}
	if f := st.Fleet; len(f.Members) > 0 || len(f.Managers) > 0 || len(f.Watched) > 0 {
		use["fleet"] = true
	}
	if len(st.OIDC) > 0 || st.SSO.Enabled || len(st.SSO.Clients) > 0 {
		use["sso"] = true
	}
	if st.UPS != nil && st.UPS.Mode != "" && st.UPS.Mode != "off" {
		use["ups"] = true
	}
	if e := st.Energy; len(e.Rules) > 0 || e.Night != nil || len(e.WoL) > 0 || len(e.Devices) > 0 {
		use["energy"] = true
	}
	if g := st.Guard.Config; len(g.Allow) > 0 || g.Geo.Enabled {
		use["guard"] = true
	}
	fs := st.Files
	if fs.WebDAV || fs.CalDAV || fs.FTP || fs.SFTP || st.S3.Enabled || len(st.S3.Buckets) > 0 {
		use["fileservices"] = true
	}
	for _, sh := range st.Shares {
		if sh.NFS {
			use["fileservices"] = true
		}
	}
	if len(st.NVR.Cameras) > 0 {
		use["surveillance"] = true
	}
	if len(st.Migrations) > 0 {
		use["migration"] = true
	}
	if len(st.Clouds) > 0 {
		use["cloudsync"] = true
	}
	if st.Tiering.Key != "" {
		use["tiering"] = true
	}
}

// dataArrays: an mdadm array other than the system mirror exists.
func dataArrays() bool {
	b, err := os.ReadFile("/proc/mdstat")
	if err != nil {
		return false
	}
	sysArr := systemArrays()
	for _, l := range strings.Split(string(b), "\n") {
		name, rest, ok := strings.Cut(l, " : ")
		if !ok || !strings.HasPrefix(name, "md") || !strings.Contains(rest, "active") && !strings.Contains(rest, "inactive") {
			continue
		}
		if !sysArr["/dev/"+strings.TrimSpace(name)] {
			return true
		}
	}
	return false
}

// dataVGs: an LVM volume group other than the one holding the system
// (Debian's own LVM layout) exists.
func dataVGs() bool {
	if !sys.Has("vgs") {
		return false
	}
	out, err := sys.Run("vgs", "--noheadings", "-o", "vg_name")
	if err != nil {
		return false
	}
	var sysVG string
	if src, err := sys.Run("findmnt", "-n", "-o", "SOURCE", "/"); err == nil {
		if vg, err := sys.Run("lvs", "--noheadings", "-o", "vg_name", strings.TrimSpace(src)); err == nil {
			sysVG = strings.TrimSpace(vg)
		}
	}
	for _, vg := range strings.Fields(out) {
		if vg != sysVG {
			return true
		}
	}
	return false
}

// dockerInUse: a Docker stack or container that the App Center did not
// install (the App Center itself stays visible in simple mode).
func (s *Server) dockerInUse() bool {
	apps := map[string]bool{}
	if entries, err := os.ReadDir(docker.StacksDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			dir := filepath.Join(docker.StacksDir, e.Name())
			if exists(filepath.Join(dir, ".strata-app")) || exists(filepath.Join(dir, ".strata-custom.json")) {
				apps[e.Name()] = true
			} else if exists(filepath.Join(dir, "compose.yaml")) || exists(filepath.Join(dir, "docker-compose.yml")) || exists(filepath.Join(dir, "compose.yml")) {
				return true // a stack written by hand
			}
		}
	}
	if !docker.Available() || s.docker == nil {
		return false
	}
	var list []struct {
		Labels map[string]string `json:"Labels"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if s.docker.Call(ctx, "GET", "/containers/json", map[string][]string{"all": {"1"}}, nil, &list) != nil {
		return false
	}
	for _, c := range list {
		if p := c.Labels["com.docker.compose.project"]; p == "" || !apps[p] {
			return true
		}
	}
	return false
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func (s *Server) uiRoutes() {
	s.experimentalRoutes()
	s.user("GET /api/ui", func(r *http.Request) (any, error) {
		return s.uiInfo(isAdmin(r)), nil
	})
	s.admin("PUT /api/ui/level", func(r *http.Request) (any, error) {
		var req struct {
			Level string `json:"level"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Level != store.UILevelSimple && req.Level != store.UILevelAdvanced {
			return nil, badRequest("invalid interface level")
		}
		if err := s.store.Update(func(st *store.State) error { st.UI.Level = req.Level; return nil }); err != nil {
			return nil, err
		}
		forgetFeaturesInUse()
		if req.Level == store.UILevelAdvanced {
			s.audit(r, "system", "Advanced features shown")
		} else {
			s.audit(r, "system", "Advanced features hidden (simple mode)")
		}
		return s.uiInfo(true), nil
	})
}

// uiFor is uiInfo for a sign-in answer.
func (s *Server) uiFor(role string) *uiInfo {
	x := s.uiInfo(role == "admin")
	return &x
}
