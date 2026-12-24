package api

// Ceph across sites (advanced mode, Ceph page → Sites): the cluster
// stretched over 2 or 3 buildings (CRUSH datacenter level, site rules,
// stretch mode, erasure coding per site) for fast links, and asynchronous
// mirroring between two clusters (RBD and CephFS snapshot mirroring) for
// slow ones. The pure part lives in internal/ceph (sites.go, mirror.go).

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"strataos/internal/ceph"
	"strataos/internal/jobs"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// cephSiteFacts reads what the site checks need: the CRUSH tree, the
// monitors, the pools.
type cephSiteFacts struct {
	tree    ceph.CrushTree
	osds    []ceph.OSD
	mons    []string
	pools   []ceph.Pool
	ecPools []string
	rules   []string
	stretch ceph.StretchState
	monSite map[string]string
	tieMon  string
}

func (s *Server) cephSiteFacts(ctx context.Context) (cephSiteFacts, error) {
	var f cephSiteFacts
	var raw []byte
	if err := ceph.Local.JSON(ctx, &raw, "osd", "tree"); err != nil {
		return f, err
	}
	var err error
	if f.tree, err = ceph.ParseCrushTree(raw); err != nil {
		return f, err
	}
	if f.osds, err = ceph.ParseOSDTree(raw); err != nil {
		return f, err
	}
	if err := ceph.Local.JSON(ctx, &raw, "mon", "dump"); err != nil {
		return f, err
	}
	if f.monSite, f.tieMon, err = ceph.MonSites(raw); err != nil {
		return f, err
	}
	var md struct {
		Mons []struct {
			Name string `json:"name"`
		} `json:"mons"`
	}
	_ = json.Unmarshal(raw, &md)
	for _, m := range md.Mons {
		f.mons = append(f.mons, m.Name)
	}
	sort.Strings(f.mons)
	if err := ceph.Local.JSON(ctx, &raw, "osd", "pool", "ls", "detail"); err != nil {
		return f, err
	}
	if f.pools, err = ceph.ParsePools(raw); err != nil {
		return f, err
	}
	f.ecPools = ceph.ECPoolNames(raw)
	if err := ceph.Local.JSON(ctx, &raw, "osd", "dump"); err == nil {
		f.stretch = ceph.ParseStretchState(raw)
	}
	if err := ceph.Local.JSON(ctx, &f.rules, "osd", "crush", "rule", "ls"); err != nil {
		return f, err
	}
	return f, nil
}

func (f cephSiteFacts) facts() ceph.Facts {
	return ceph.Facts{OSDHosts: f.tree.OSDHosts(), Mons: f.mons, ECPools: f.ecPools}
}

// layout is the layout the cluster has now (sites from CRUSH, tiebreaker
// from the monitors).
func (f cephSiteFacts) layout() ceph.Layout {
	l := ceph.Layout{Sites: f.tree.Sites()}
	// Monitors without disks belong to the site the monitors say.
	for i := range l.Sites {
		for m, site := range f.monSite {
			if site == l.Sites[i].Name && !slices.Contains(l.Sites[i].Hosts, m) {
				l.Sites[i].Hosts = append(l.Sites[i].Hosts, m)
			}
		}
		sort.Strings(l.Sites[i].Hosts)
	}
	if len(l.Sites) == 2 {
		l.Tiebreaker = f.tieMon
		if l.Tiebreaker == "" {
			for m, site := range f.monSite {
				if site == ceph.TiebreakerSite {
					l.Tiebreaker = m
				}
			}
		}
	}
	return l
}

// mode: stretch (two sites, stretch mode on), sites (three sites with their
// rule), or "" (not spread over sites yet).
func (f cephSiteFacts) mode() string {
	switch {
	case f.stretch.Enabled:
		return "stretch"
	case slices.Contains(f.rules, ceph.RuleSites) && len(f.tree.Sites()) == 3:
		return "sites"
	}
	return ""
}

// cephRun runs ceph/rbd commands in a job, each one logged.
func cephRun(ctx context.Context, j *jobs.Job, cmds []ceph.Cmd) error {
	for _, c := range cmds {
		j.Logf("%s %s", c.Tool, strings.Join(c.Args, " "))
		var err error
		if c.Tool == "rbd" {
			_, err = ceph.Local.RBD(ctx, c.Args...)
		} else {
			_, err = ceph.Local.Ceph(ctx, c.Args...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// cephAddRules adds CRUSH rules to the map (crushtool, as Ceph's
// documentation does for rules the CLI cannot make) and returns their ids.
func cephAddRules(ctx context.Context, j *jobs.Job, rules ...ceph.Rule) (map[string]int, error) {
	dir, err := os.MkdirTemp("", "strata-crush")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	bin, txt, out := filepath.Join(dir, "map"), filepath.Join(dir, "map.txt"), filepath.Join(dir, "new")
	if _, err := ceph.Local.Ceph(ctx, "osd", "getcrushmap", "-o", bin); err != nil {
		return nil, err
	}
	if _, err := sys.RunCtx(ctx, "crushtool", "-d", bin, "-o", txt); err != nil {
		return nil, err
	}
	text, err := os.ReadFile(txt)
	if err != nil {
		return nil, err
	}
	updated, ids, changed, err := ceph.AddRules(string(text), rules...)
	if err != nil || !changed {
		return ids, err
	}
	if err := os.WriteFile(txt, []byte(updated), 0o600); err != nil {
		return nil, err
	}
	if _, err := sys.RunCtx(ctx, "crushtool", "-c", txt, "-o", out); err != nil {
		return nil, err
	}
	for _, r := range rules {
		j.Logf("CRUSH rule %s", r.Name)
	}
	if _, err := ceph.Local.Ceph(ctx, "osd", "setcrushmap", "-i", out); err != nil {
		return nil, err
	}
	return ids, nil
}

// cephSitesPoolFix gives a pool just created the placement of the sites
// (called after the usual pool creation, see cephCreatePool).
func (s *Server) cephSitesPoolFix(ctx context.Context, j *jobs.Job, names ...string) {
	f, err := s.cephSiteFacts(ctx)
	if err != nil || f.mode() == "" {
		return
	}
	for _, p := range f.pools {
		if !slices.Contains(names, p.Name) {
			continue
		}
		var cmds []ceph.Cmd
		if f.mode() == "stretch" {
			if p.Size != ceph.StretchSize {
				cmds = []ceph.Cmd{{Tool: "ceph", Args: []string{"osd", "pool", "set", p.Name, "crush_rule", ceph.RuleStretch}},
					{Tool: "ceph", Args: []string{"osd", "pool", "set", p.Name, "size", strconv.Itoa(ceph.StretchSize)}},
					{Tool: "ceph", Args: []string{"osd", "pool", "set", p.Name, "min_size", strconv.Itoa(ceph.StretchMinSize)}}}
			}
		} else {
			cmds = ceph.PoolSiteCmds(p, ceph.RuleSites, false)
		}
		if err := cephRun(ctx, j, cmds); err != nil {
			j.Logf("Placement of %s over the sites: %v", p.Name, err)
		}
	}
}

type cephSiteHost struct {
	Name   string `json:"name"`
	Member string `json:"member,omitempty"`
	Addr   string `json:"addr,omitempty"`
	OSDs   int    `json:"osds"`
	Mon    bool   `json:"mon"`
	Site   string `json:"site,omitempty"`
}

type cephFSMirror struct {
	FS          string              `json:"fs"`
	Peers       []ceph.FSMirrorPeer `json:"peers"`
	Directories int                 `json:"directories"`
	Failed      int                 `json:"failed"`
	Error       string              `json:"error,omitempty"`
}

// cephMirrorOf is the mirroring state of an RBD pool ("" mode when off).
func cephMirrorOf(ctx context.Context, pool string) (ceph.MirrorPool, error) {
	p := ceph.MirrorPool{Pool: pool, Peers: []ceph.MirrorPeer{}, States: map[string]int{}, Images: []ceph.MirrorImage{}}
	out, err := ceph.Local.RBD(ctx, "mirror", "pool", "info", "--format", "json", pool)
	if err != nil {
		return p, err
	}
	if err := ceph.ParseMirrorInfo([]byte(out), &p); err != nil {
		return p, err
	}
	if p.Mode == "" || p.Mode == "disabled" {
		return p, nil
	}
	if out, err := ceph.Local.RBD(ctx, "mirror", "pool", "status", "--verbose", "--format", "json", pool); err == nil {
		_ = ceph.ParseMirrorStatus([]byte(out), &p)
	}
	return p, nil
}

// cephPing measures the round trip to an address (ms; ok false when it
// does not answer).
func cephPing(ctx context.Context, addr string) (avg, maxRTT float64, ok bool) {
	if net.ParseIP(addr) == nil {
		return 0, 0, false
	}
	out, _ := sys.RunOpts(ctx, sys.Opts{Timeout: 10 * time.Second}, "ping", "-n", "-q", "-c", "5", "-i", "0.2", "-W", "2", addr)
	return ceph.ParsePing(out)
}

func (s *Server) cephRBDPool(ctx context.Context, name string) error {
	if err := ceph.ValidPool(name); err != nil {
		return badErr(err)
	}
	pools, _, err := ceph.Local.Pools(ctx)
	if err != nil {
		return err
	}
	for _, p := range pools {
		if p.Name == name && slices.Contains(p.Apps, "rbd") {
			return nil
		}
	}
	return notFound("RBD pool not found")
}

// cephEnsureMirror installs (once) and starts the mirror daemon of kind on
// this NAS.
func cephEnsureMirror(ctx context.Context, j *jobs.Job, kind string) error {
	if !ceph.MirrorInstalled(kind) {
		pkg := ceph.MirrorPackage(kind)
		j.Logf("Installing %s", pkg)
		if _, err := sys.RunOpts(ctx, sys.Opts{Timeout: 10 * time.Minute, Env: []string{"DEBIAN_FRONTEND=noninteractive"}}, "apt-get", "install", "-y", "--no-install-recommends", pkg); err != nil {
			return fmt.Errorf("cannot install %s: %w", pkg, err)
		}
	}
	j.Logf("Mirroring daemon on this NAS")
	return ceph.StartMirrorDaemon(ctx, kind, sysHostname())
}

func (s *Server) cephRBDMirrors() []store.CephRBDMirror {
	var out []store.CephRBDMirror
	s.store.Read(func(st *store.State) { out = slices.Clone(st.Ceph.RBDMirrors) })
	return out
}

func (s *Server) cephSitesRoutes() {
	s.admin("GET /api/ceph/sites", func(r *http.Request) (any, error) {
		if s.cephLocal() == nil {
			return nil, badRequest("this NAS is not a Ceph node")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		f, err := s.cephSiteFacts(ctx)
		if err != nil {
			return nil, err
		}
		var quorum []string
		if st, err := ceph.Local.Status(ctx); err == nil {
			quorum = st.Quorum
		}
		lay := f.layout()
		hosts := map[string]*cephSiteHost{}
		host := func(n string) *cephSiteHost {
			if h, ok := hosts[n]; ok {
				return h
			}
			h := &cephSiteHost{Name: n, Site: lay.SiteOf(n)}
			if m, ok := s.cephMemberByName(n); ok {
				h.Member, h.Addr = m.ID, m.Addr
			}
			hosts[n] = h
			return h
		}
		for _, o := range f.osds {
			if o.Host != "" {
				host(o.Host).OSDs++
			}
		}
		for _, m := range f.mons {
			host(m).Mon = true
		}
		for _, m := range s.cephMembers() {
			host(m.Name)
		}
		list := make([]cephSiteHost, 0, len(hosts))
		for _, h := range hosts {
			list = append(list, *h)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
		presets := []map[string]any{}
		for _, e := range ceph.ECPresets {
			presets = append(presets, map[string]any{"k": e.K, "m": e.M, "keepsWorking": e.KeepsWorking(3)})
		}
		health := ceph.SitesHealth(f.tree, f.osds, f.monSite, quorum)
		out := map[string]any{
			"mode": f.mode(), "layout": lay, "stretch": f.stretch, "health": health, "hosts": list,
			"ecPools": append([]string{}, f.ecPools...), "ecPresets": presets, "maxRtt": ceph.StretchMaxRTT,
			"rbdMirrorInstalled": ceph.MirrorInstalled(ceph.MirrorRBD), "fsMirrorInstalled": ceph.MirrorInstalled(ceph.MirrorFS),
		}
		// Mirroring of the RBD pools and filesystems.
		every := map[string]store.CephRBDMirror{}
		for _, m := range s.cephRBDMirrors() {
			every[m.Pool] = m
		}
		type rbdRow struct {
			ceph.MirrorPool
			Every     int       `json:"every,omitempty"`
			Last      time.Time `json:"last,omitzero"`
			LastError string    `json:"lastError,omitempty"`
			Here      bool      `json:"here"` // set up from this NAS
			Error     string    `json:"error,omitempty"`
		}
		var mu sync.Mutex
		var wg sync.WaitGroup
		rbd := []rbdRow{}
		for _, p := range f.pools {
			if !slices.Contains(p.Apps, "rbd") || strings.HasSuffix(p.Name, "-data") && slices.Contains(f.ecPools, p.Name) {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				mp, err := cephMirrorOf(ctx, p.Name)
				row := rbdRow{MirrorPool: mp}
				if err != nil {
					row.Error = err.Error()
				}
				if m, ok := every[p.Name]; ok {
					row.Every, row.Last, row.LastError, row.Here = m.Every, m.Last, m.LastError, true
				}
				mu.Lock()
				rbd = append(rbd, row)
				mu.Unlock()
			}()
		}
		fs := []cephFSMirror{}
		var raw []byte
		var daemons []ceph.FSMirrorDaemon
		if ceph.Local.JSON(ctx, &raw, "fs", "snapshot", "mirror", "daemon", "status") == nil {
			daemons, _ = ceph.ParseFSMirrorDaemons(raw)
		}
		if ceph.Local.JSON(ctx, &raw, "fs", "ls") == nil {
			fss, _ := ceph.ParseFSList(raw)
			for _, x := range fss {
				row := cephFSMirror{FS: x.Name, Peers: []ceph.FSMirrorPeer{}}
				var pr []byte
				if err := ceph.Local.JSON(ctx, &pr, "fs", "snapshot", "mirror", "peer_list", x.Name); err != nil {
					row.Error = err.Error()
				} else if peers, err := ceph.ParseFSPeers(pr); err == nil {
					row.Peers = peers
				}
				for _, d := range daemons {
					if d.FS == x.Name {
						row.Directories, row.Failed = d.Directories, d.Failed
					}
				}
				fs = append(fs, row)
			}
		}
		wg.Wait()
		sort.Slice(rbd, func(i, j int) bool { return rbd[i].Pool < rbd[j].Pool })
		out["rbdMirrors"], out["fsMirrors"] = rbd, fs
		return out, nil
	})

	// Measures the link from this NAS to every Ceph node, to choose between
	// a stretched cluster and mirroring.
	s.admin("GET /api/ceph/sites/links", func(r *http.Request) (any, error) {
		type link struct {
			Name string  `json:"name"`
			Addr string  `json:"addr"`
			Avg  float64 `json:"avg"`
			Max  float64 `json:"max"`
			OK   bool    `json:"ok"`
		}
		c := s.clusterState()
		links := make([]link, 0, len(c.Members))
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, m := range c.Members {
			if m.ID == c.Self || m.Addr == "" {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				a, x, ok := cephPing(r.Context(), m.Addr)
				mu.Lock()
				links = append(links, link{Name: m.Name, Addr: m.Addr, Avg: a, Max: x, OK: ok})
				mu.Unlock()
			}()
		}
		wg.Wait()
		sort.Slice(links, func(i, j int) bool { return links[i].Name < links[j].Name })
		worst := -1.0
		for _, l := range links {
			if l.OK {
				worst = max(worst, l.Avg)
			}
		}
		return map[string]any{"links": links, "worst": worst, "recommend": ceph.Recommend(worst), "maxRtt": ceph.StretchMaxRTT}, nil
	})

	// Places the NAS in sites: CRUSH datacenter level, site rule, monitor
	// locations, existing pools moved; with two sites, stretch mode.
	s.admin("POST /api/ceph/sites", func(r *http.Request) (any, error) {
		var req struct {
			ceph.Layout
			Confirm bool `json:"confirm"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if s.cephLocal() == nil {
			return nil, badRequest("this NAS is not a Ceph node")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		f, err := s.cephSiteFacts(ctx)
		if err != nil {
			return nil, err
		}
		lay := req.Layout
		for i := range lay.Sites {
			lay.Sites[i].Name = strings.TrimSpace(lay.Sites[i].Name)
		}
		if _, err := ceph.CheckLayout(lay, f.facts()); err != nil {
			return nil, badErr(err)
		}
		if f.stretch.Enabled {
			cur := f.layout()
			names := func(l ceph.Layout) []string {
				var n []string
				for _, s := range l.Sites {
					n = append(n, s.Name)
				}
				sort.Strings(n)
				return n
			}
			if !lay.Stretch() || !slices.Equal(names(cur), names(lay)) || cur.Tiebreaker != lay.Tiebreaker {
				return nil, badRequest("the two-site mode is on: Ceph 18 cannot turn it off, only NAS can be placed in the existing sites")
			}
		} else if lay.Stretch() && !req.Confirm {
			return nil, badRequest("confirm the two-site mode: it cannot be turned off again")
		}
		s.audit(r, "ceph", fmt.Sprintf("Placing the Ceph NAS in %d sites", len(lay.Sites)))
		user := userOf(r)
		return s.cephJob("Placing the Ceph NAS in sites", user, func(ctx context.Context, j *jobs.Job) error {
			warn, err := ceph.CheckLayout(lay, f.facts())
			if err != nil {
				return err
			}
			for _, w := range warn {
				j.Logf("Warning: %s", w)
			}
			moves, err := ceph.CrushCommands(f.tree, lay)
			if err != nil {
				return err
			}
			var cmds []ceph.Cmd
			for _, m := range moves {
				cmds = append(cmds, ceph.Cmd{Tool: "ceph", Args: m})
			}
			if err := cephRun(ctx, j, cmds); err != nil {
				return err
			}
			rule := ceph.SitesRule()
			if lay.Stretch() {
				rule = ceph.StretchRule()
			}
			ids, err := cephAddRules(ctx, j, rule)
			if err != nil {
				return err
			}
			if err := cephRun(ctx, j, ceph.MonLocationCmds(lay, f.mons)); err != nil {
				return err
			}
			cmds = []ceph.Cmd{ceph.DefaultRuleCmd(ids[rule.Name])}
			if lay.Stretch() {
				if !f.stretch.Enabled {
					cmds = append(cmds, ceph.StretchCmds(lay)...)
				}
			} else {
				for _, p := range f.pools {
					if !slices.Contains(f.ecPools, p.Name) {
						cmds = append(cmds, ceph.PoolSiteCmds(p, ceph.RuleSites, false)...)
					}
				}
			}
			if err := cephRun(ctx, j, cmds); err != nil {
				return err
			}
			j.Logf("Ceph now moves the data so that every site holds its copies: this can take hours, the cluster stays usable meanwhile")
			s.store.Log("info", "ceph", user, fmt.Sprintf("Ceph NAS placed in %d sites", len(lay.Sites)))
			return nil
		})
	})

	// Creates an RBD pool whose data is erasure-coded across three sites.
	s.admin("POST /api/ceph/sites/ec-pools", func(r *http.Request) (any, error) {
		var req struct {
			Name string `json:"name"`
			K    int    `json:"k"`
			M    int    `json:"m"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if s.cephLocal() == nil {
			return nil, badRequest("this NAS is not a Ceph node")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		f, err := s.cephSiteFacts(ctx)
		if err != nil {
			return nil, err
		}
		if f.mode() != "sites" {
			return nil, badRequest("place the NAS in three sites first")
		}
		e := ceph.EC{K: req.K, M: req.M}
		if err := ceph.CheckEC(e, f.layout(), f.facts()); err != nil {
			return nil, badErr(err)
		}
		if _, err := ceph.ECPoolCmds(req.Name, e, 3, 32); err != nil {
			return nil, badErr(err)
		}
		for _, p := range f.pools {
			if p.Name == req.Name || p.Name == req.Name+"-data" {
				return nil, badRequest("a pool of this name already exists")
			}
		}
		s.audit(r, "ceph", fmt.Sprintf("Creating the erasure-coded pool %s (%d+%d)", req.Name, e.K, e.M))
		return s.cephJob("Creating the Ceph pool "+req.Name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			if _, err := cephAddRules(ctx, j, ceph.ECRule(e.K, e.M, 3)); err != nil {
				return err
			}
			cmds, err := ceph.ECPoolCmds(req.Name, e, 3, s.cephPGs(ctx, 32))
			if err != nil {
				return err
			}
			if err := cephRun(ctx, j, cmds); err != nil {
				return err
			}
			if !e.KeepsWorking(3) {
				j.Logf("While a site is down this pool pauses until the site is back (see the guide to let it go on)")
			}
			return nil
		})
	})

	// RBD mirroring: turns it on for a pool on this site, and with a token
	// of the other site connects both (two ways, so the copy can come back).
	s.admin("POST /api/ceph/mirror/rbd/{pool}", func(r *http.Request) (any, error) {
		var req struct {
			Site  string `json:"site"`
			Token string `json:"token"`
			Every int    `json:"every"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		pool := r.PathValue("pool")
		if s.cephLocal() == nil {
			return nil, badRequest("this NAS is not a Ceph node")
		}
		if err := ceph.ValidSiteName(req.Site); err != nil {
			return nil, badErr(err)
		}
		token := ""
		if strings.TrimSpace(req.Token) != "" {
			t, info, err := ceph.CheckRBDToken(req.Token)
			if err != nil {
				return nil, badErr(err)
			}
			if l := s.cephLocal(); info.FSID == l.FSID {
				return nil, badRequest("this token comes from this cluster: paste the token of the other site")
			}
			token = t
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := s.cephRBDPool(ctx, pool); err != nil {
			return nil, err
		}
		every := int(ceph.MirrorEvery(cmp0(req.Every, 60)).Minutes())
		s.audit(r, "ceph", "Mirroring the pool "+pool+" to another site")
		return s.cephJob("Mirroring of the pool "+pool, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			if err := cephEnsureMirror(ctx, j, ceph.MirrorRBD); err != nil {
				return err
			}
			mp, err := cephMirrorOf(ctx, pool)
			if err != nil {
				return err
			}
			if mp.Mode == "" || mp.Mode == "disabled" {
				if _, err := ceph.Local.RBD(ctx, "mirror", "pool", "enable", "--site-name", req.Site, pool, "image"); err != nil {
					return err
				}
			} else if mp.SiteName != "" && mp.SiteName != req.Site {
				j.Logf("The pool is already mirrored as site %s", mp.SiteName)
			}
			j.Logf("Pool %s mirrored as site %s", pool, req.Site)
			if token != "" {
				path, clean, err := ceph.WriteToken(token)
				if err != nil {
					return err
				}
				defer clean()
				if _, err := ceph.Local.RBD(ctx, "mirror", "pool", "peer", "bootstrap", "import", "--site-name", req.Site, "--direction", "rx-tx", pool, path); err != nil {
					return err
				}
				j.Logf("Connected to the other site")
			}
			if err := s.store.Update(func(st *store.State) error {
				i := slices.IndexFunc(st.Ceph.RBDMirrors, func(m store.CephRBDMirror) bool { return m.Pool == pool })
				if i < 0 {
					st.Ceph.RBDMirrors = append(st.Ceph.RBDMirrors, store.CephRBDMirror{Pool: pool, Every: every})
				} else {
					st.Ceph.RBDMirrors[i].Every = every
				}
				return nil
			}); err != nil {
				return err
			}
			s.cephMirrorPool(ctx, pool, true)
			return nil
		})
	})

	// The token the other site pastes (holds a key: shown once, never logged).
	s.admin("POST /api/ceph/mirror/rbd/{pool}/token", func(r *http.Request) (any, error) {
		pool := r.PathValue("pool")
		if s.cephLocal() == nil {
			return nil, badRequest("this NAS is not a Ceph node")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		if err := s.cephRBDPool(ctx, pool); err != nil {
			return nil, err
		}
		mp, err := cephMirrorOf(ctx, pool)
		if err != nil {
			return nil, err
		}
		if mp.Mode == "" || mp.Mode == "disabled" {
			return nil, badRequest("turn mirroring on for this pool first")
		}
		out, err := ceph.Local.RBD(ctx, "mirror", "pool", "peer", "bootstrap", "create", "--site-name", mp.SiteName, pool)
		if err != nil {
			return nil, err
		}
		tok, _, err := ceph.CheckRBDToken(out)
		if err != nil {
			return nil, err
		}
		s.audit(r, "ceph", "Mirroring token of the pool "+pool+" created")
		return map[string]string{"token": tok}, nil
	})

	s.admin("PUT /api/ceph/mirror/rbd/{pool}", func(r *http.Request) (any, error) {
		var req struct {
			Every int `json:"every"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		pool := r.PathValue("pool")
		every := int(ceph.MirrorEvery(req.Every).Minutes())
		found := false
		err := s.store.Update(func(st *store.State) error {
			for i := range st.Ceph.RBDMirrors {
				if st.Ceph.RBDMirrors[i].Pool == pool {
					st.Ceph.RBDMirrors[i].Every, found = every, true
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, notFound("this pool is not mirrored from this NAS")
		}
		s.audit(r, "ceph", fmt.Sprintf("Mirroring of the pool %s every %d minutes", pool, every))
		return map[string]int{"every": every}, nil
	})

	// Failover and failback: promote (this site takes over; force when the
	// other site is unreachable), demote (this site hands over), resync
	// (this site's copy is thrown away and copied again from the other),
	// snapshot (copy now, before a planned switch).
	s.admin("POST /api/ceph/mirror/rbd/{pool}/{action}", func(r *http.Request) (any, error) {
		var req struct {
			Force bool `json:"force"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		pool, action := r.PathValue("pool"), r.PathValue("action")
		if action != "promote" && action != "demote" && action != "resync" && action != "snapshot" {
			return nil, notFound("unknown action")
		}
		if s.cephLocal() == nil {
			return nil, badRequest("this NAS is not a Ceph node")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := s.cephRBDPool(ctx, pool); err != nil {
			return nil, err
		}
		s.audit(r, "ceph", fmt.Sprintf("Mirroring of the pool %s: %s", pool, action))
		return s.cephJob("Mirroring of the pool "+pool, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			switch action {
			case "promote":
				args := []string{"mirror", "pool", "promote"}
				if req.Force {
					args = append(args, "--force")
				}
				if _, err := ceph.Local.RBD(ctx, append(args, pool)...); err != nil {
					return err
				}
				j.Logf("This site now holds the writable copy of %s", pool)
			case "demote":
				if _, err := ceph.Local.RBD(ctx, "mirror", "pool", "demote", pool); err != nil {
					return err
				}
				j.Logf("This site now holds a read-only copy of %s", pool)
			case "resync":
				mp, err := cephMirrorOf(ctx, pool)
				if err != nil {
					return err
				}
				n := 0
				for _, img := range mp.Images {
					if img.Primary {
						continue
					}
					if _, err := ceph.Local.RBD(ctx, "mirror", "image", "resync", pool+"/"+img.Name); err != nil {
						return err
					}
					n++
				}
				j.Logf("%d images copied again from the other site", n)
			case "snapshot":
				if errs := s.cephMirrorPool(ctx, pool, true); errs != "" {
					return fmt.Errorf("%s", errs)
				}
				j.Logf("Mirror snapshots taken")
			}
			return nil
		})
	})

	s.admin("DELETE /api/ceph/mirror/rbd/{pool}", func(r *http.Request) (any, error) {
		pool := r.PathValue("pool")
		if s.cephLocal() == nil {
			return nil, badRequest("this NAS is not a Ceph node")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := s.cephRBDPool(ctx, pool); err != nil {
			return nil, err
		}
		s.audit(r, "ceph", "Mirroring of the pool "+pool+" stopped")
		return s.cephJob("Mirroring of the pool "+pool, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			mp, err := cephMirrorOf(ctx, pool)
			if err != nil {
				return err
			}
			for _, img := range mp.Images {
				args := []string{"mirror", "image", "disable"}
				if !img.Primary {
					args = append(args, "--force")
				}
				if _, err := ceph.Local.RBD(ctx, append(args, pool+"/"+img.Name)...); err != nil {
					j.Logf("%s: %v", img.Name, err)
				}
			}
			for _, p := range mp.Peers {
				if _, err := ceph.Local.RBD(ctx, "mirror", "pool", "peer", "remove", pool, p.UUID); err != nil {
					j.Logf("%s: %v", p.SiteName, err)
				}
			}
			if mp.Mode != "" && mp.Mode != "disabled" {
				if _, err := ceph.Local.RBD(ctx, "mirror", "pool", "disable", pool); err != nil {
					return err
				}
			}
			left := 0
			_ = s.store.Update(func(st *store.State) error {
				st.Ceph.RBDMirrors = slices.DeleteFunc(st.Ceph.RBDMirrors, func(m store.CephRBDMirror) bool { return m.Pool == pool })
				left = len(st.Ceph.RBDMirrors)
				return nil
			})
			if left == 0 {
				if err := ceph.StopMirrorDaemon(ctx, ceph.MirrorRBD, sysHostname()); err != nil {
					j.Logf("Mirroring daemon: %v", err)
				}
			}
			j.Logf("Mirroring of %s stopped: each site keeps its own copy", pool)
			return nil
		})
	})

	// CephFS mirroring, receiving site: the token the sending site pastes.
	s.admin("POST /api/ceph/mirror/fs/{fs}/token", func(r *http.Request) (any, error) {
		var req struct {
			Site string `json:"site"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		fs := r.PathValue("fs")
		if s.cephLocal() == nil {
			return nil, badRequest("this NAS is not a Ceph node")
		}
		if err := ceph.ValidPool(fs); err != nil {
			return nil, badErr(err)
		}
		if err := ceph.ValidSiteName(req.Site); err != nil {
			return nil, badErr(err)
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		if _, err := ceph.Local.Ceph(ctx, "mgr", "module", "enable", "mirroring"); err != nil {
			return nil, err
		}
		user := "client.mirror-remote"
		if _, err := ceph.Local.Ceph(ctx, "fs", "authorize", fs, user, "/", "rwps"); err != nil && !strings.Contains(err.Error(), "already") {
			return nil, err
		}
		var res struct {
			Token string `json:"token"`
		}
		if err := ceph.Local.JSON(ctx, &res, "fs", "snapshot", "mirror", "peer_bootstrap", "create", fs, user, req.Site); err != nil {
			return nil, err
		}
		tok, _, err := ceph.CheckFSToken(res.Token)
		if err != nil {
			return nil, err
		}
		s.audit(r, "ceph", "Mirroring token of the filesystem "+fs+" created")
		return map[string]string{"token": tok}, nil
	})

	// CephFS mirroring, sending site: connects to the receiving site and
	// mirrors folders from their snapshots (taken every few hours).
	s.admin("POST /api/ceph/mirror/fs/{fs}", func(r *http.Request) (any, error) {
		var req struct {
			Token string   `json:"token"`
			Paths []string `json:"paths"`
			Hours int      `json:"hours"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		fs := r.PathValue("fs")
		if s.cephLocal() == nil {
			return nil, badRequest("this NAS is not a Ceph node")
		}
		if err := ceph.ValidPool(fs); err != nil {
			return nil, badErr(err)
		}
		tok, info, err := ceph.CheckFSToken(req.Token)
		if err != nil {
			return nil, badErr(err)
		}
		if info.FSID == s.cephLocal().FSID {
			return nil, badRequest("this token comes from this cluster: paste the token of the other site")
		}
		var paths []string
		for _, p := range req.Paths {
			c, err := ceph.CleanSubPath(strings.TrimSpace(p))
			if err != nil {
				return nil, badErr(err)
			}
			if !slices.Contains(paths, c) {
				paths = append(paths, c)
			}
		}
		if len(paths) == 0 || len(paths) > 32 {
			return nil, badRequest("choose the folders to mirror")
		}
		hours := min(max(req.Hours, 1), 24)
		s.audit(r, "ceph", "Mirroring the filesystem "+fs+" to another site")
		return s.cephJob("Mirroring of the filesystem "+fs, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			if err := cephEnsureMirror(ctx, j, ceph.MirrorFS); err != nil {
				return err
			}
			for _, m := range []string{"mirroring", "snap_schedule"} {
				if _, err := ceph.Local.Ceph(ctx, "mgr", "module", "enable", m); err != nil {
					return err
				}
			}
			if _, err := ceph.Local.Ceph(ctx, "fs", "snapshot", "mirror", "enable", fs); err != nil {
				return err
			}
			var pr []byte
			have := false
			if ceph.Local.JSON(ctx, &pr, "fs", "snapshot", "mirror", "peer_list", fs) == nil {
				peers, _ := ceph.ParseFSPeers(pr)
				have = slices.ContainsFunc(peers, func(p ceph.FSMirrorPeer) bool { return p.SiteName == info.SiteName })
			}
			if !have {
				if _, err := ceph.Local.Ceph(ctx, "fs", "snapshot", "mirror", "peer_bootstrap", "import", fs, tok); err != nil {
					return err
				}
				j.Logf("Connected to the site %s", info.SiteName)
			}
			for _, p := range paths {
				if _, err := ceph.Local.Ceph(ctx, "fs", "snapshot", "mirror", "add", fs, p); err != nil && !strings.Contains(err.Error(), "already") {
					return err
				}
				j.Logf("Folder %s mirrored", p)
				if _, err := ceph.Local.Ceph(ctx, "fs", "snap-schedule", "add", p, strconv.Itoa(hours)+"h", "--fs", fs); err != nil && !strings.Contains(err.Error(), "exist") {
					j.Logf("Snapshots of %s not scheduled (%v): only the snapshots you take are copied", p, err)
					continue
				}
				_, _ = ceph.Local.Ceph(ctx, "fs", "snap-schedule", "retention", "add", p, "h", "24", "--fs", fs)
			}
			return nil
		})
	})

	s.admin("DELETE /api/ceph/mirror/fs/{fs}", func(r *http.Request) (any, error) {
		fs := r.PathValue("fs")
		if s.cephLocal() == nil {
			return nil, badRequest("this NAS is not a Ceph node")
		}
		if err := ceph.ValidPool(fs); err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "ceph", "Mirroring of the filesystem "+fs+" stopped")
		return s.cephJob("Mirroring of the filesystem "+fs, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			if _, err := ceph.Local.Ceph(ctx, "fs", "snapshot", "mirror", "disable", fs); err != nil {
				return err
			}
			// Stop the daemon when no other filesystem is mirrored.
			var raw []byte
			others := false
			if ceph.Local.JSON(ctx, &raw, "fs", "ls") == nil {
				fss, _ := ceph.ParseFSList(raw)
				for _, x := range fss {
					var pr []byte
					if x.Name != fs && ceph.Local.JSON(ctx, &pr, "fs", "snapshot", "mirror", "peer_list", x.Name) == nil {
						if peers, _ := ceph.ParseFSPeers(pr); len(peers) > 0 {
							others = true
						}
					}
				}
			}
			if !others {
				if err := ceph.StopMirrorDaemon(ctx, ceph.MirrorFS, sysHostname()); err != nil {
					j.Logf("Mirroring daemon: %v", err)
				}
			}
			j.Logf("Mirroring of %s stopped: each site keeps its own copy", fs)
			return nil
		})
	})
}

func cmp0(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// cephMirrorBusy keeps one mirror tick at a time.
var cephMirrorBusy atomic.Bool

// cephMirrorTick takes the mirror snapshots that are due (cephLoop, every
// minute, in the background: a large pool must not hold the volume mounts).
func (s *Server) cephMirrorTick() {
	if !cephMirrorBusy.CompareAndSwap(false, true) {
		return
	}
	defer cephMirrorBusy.Store(false)
	for _, m := range s.cephRBDMirrors() {
		if time.Since(m.Last) < ceph.MirrorEvery(m.Every) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		s.cephMirrorPool(ctx, m.Pool, false)
		cancel()
	}
}

// cephMirrorPool turns mirroring on for the images of a mirrored pool that
// do not have it yet (new volumes and VM disks) and takes a mirror snapshot
// of the images whose primary copy is here. It returns the errors met ("").
func (s *Server) cephMirrorPool(ctx context.Context, pool string, now bool) string {
	var errs []string
	imgs, err := ceph.Local.Images(ctx, pool)
	if err != nil {
		errs = append(errs, err.Error())
	}
	for _, img := range imgs {
		spec := pool + "/" + img.Name
		out, err := ceph.Local.RBD(ctx, "info", "--format", "json", spec)
		if err != nil {
			errs = append(errs, img.Name+": "+err.Error())
			continue
		}
		enabled, primary, err := ceph.ImageMirroring([]byte(out))
		if err != nil {
			errs = append(errs, img.Name+": "+err.Error())
			continue
		}
		if !enabled {
			if _, err := ceph.Local.RBD(ctx, "mirror", "image", "enable", spec, "snapshot"); err != nil {
				errs = append(errs, img.Name+": "+err.Error())
				continue
			}
			primary = true
		}
		if primary {
			if _, err := ceph.Local.RBD(ctx, "mirror", "image", "snapshot", spec); err != nil {
				errs = append(errs, img.Name+": "+err.Error())
			}
		}
	}
	msg := strings.Join(errs, "; ")
	if len(msg) > 500 {
		msg = msg[:500] + "…"
	}
	if msg != "" && !now {
		slog.Warn("ceph mirror snapshots", "pool", pool, "err", msg)
	}
	_ = s.store.Update(func(st *store.State) error {
		for i := range st.Ceph.RBDMirrors {
			if st.Ceph.RBDMirrors[i].Pool == pool {
				st.Ceph.RBDMirrors[i].Last, st.Ceph.RBDMirrors[i].LastError = time.Now(), msg
			}
		}
		return nil
	})
	return msg
}
