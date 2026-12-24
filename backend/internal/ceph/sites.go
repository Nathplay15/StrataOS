package ceph

// Ceph across sites (buildings). Two ways, chosen by the link between them:
//
//   - One cluster stretched over the sites, for links with a low latency
//     (every write waits for the other building): CRUSH gets a "datacenter"
//     level and the rules put copies in every site. Three sites: one copy
//     per site (size 3) and erasure coding with the same number of chunks in
//     every site. Two sites: Ceph's stretch mode (two copies per site,
//     size 4, a tiebreaker monitor at a third place).
//   - Two clusters, one per site, with asynchronous mirroring (RBD snapshot
//     mirroring, CephFS snapshot mirroring) when the link is slow or far:
//     see mirror.go.
//
// Everything here is pure (tested in sites_test.go): the API reads the
// cluster, asks these functions what to run, and runs it.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Names of the CRUSH objects StrataOS creates for sites.
const (
	// SiteType is the CRUSH level of a site (present in every default map).
	SiteType = "datacenter"
	// RuleSites: three sites, one copy per site.
	RuleSites = "strata-sites"
	// RuleStretch: two sites, two copies per site on different NAS.
	RuleStretch = "strata-stretch"
	// TiebreakerSite is the location given to the tiebreaker monitor.
	TiebreakerSite = "tiebreaker"
	// StretchSize and StretchMinSize are what stretch mode gives the pools.
	StretchSize    = 4
	StretchMinSize = 2
	// StretchMaxRTT is the round trip (ms) above which a stretched cluster
	// gets too slow: every write waits for the other site.
	StretchMaxRTT = 10.0
)

// Site is a building (a room, a data center) and the NAS it holds.
type Site struct {
	Name  string   `json:"name"`
	Hosts []string `json:"hosts"`
}

// Layout places the NAS of the cluster in 2 or 3 sites. With 2 sites a
// monitor at a third place (Tiebreaker, a NAS in no site) decides which site
// goes on when the link between them breaks.
type Layout struct {
	Sites      []Site `json:"sites"`
	Tiebreaker string `json:"tiebreaker,omitempty"`
}

// Stretch reports whether the layout uses Ceph's stretch mode (2 sites).
func (l Layout) Stretch() bool { return len(l.Sites) == 2 }

// SiteOf returns the site of a host ("" when in none).
func (l Layout) SiteOf(host string) string {
	for _, s := range l.Sites {
		if slices.Contains(s.Hosts, host) {
			return s.Name
		}
	}
	return ""
}

var siteNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,23}$`)

// ValidSiteName checks the name of a site (a CRUSH bucket name).
func ValidSiteName(n string) error {
	if !siteNameRe.MatchString(n) || n == "default" || n == TiebreakerSite || strings.HasSuffix(n, "-") {
		return fmt.Errorf("invalid site name %q (lower-case letters, digits and dashes)", n)
	}
	return nil
}

// Facts are what CheckLayout needs to know of the cluster.
type Facts struct {
	OSDHosts []string // NAS holding disks (CRUSH hosts with OSDs)
	Mons     []string // monitors (named after their NAS)
	ECPools  []string // erasure-coded pools (stretch mode refuses them)
}

// CheckLayout validates a layout against the cluster. It returns warnings
// (accepted, shown to the administrator) or the first blocking problem.
func CheckLayout(l Layout, f Facts) ([]string, error) {
	var warn []string
	if len(l.Sites) < 2 || len(l.Sites) > 3 {
		return nil, fmt.Errorf("choose 2 or 3 sites")
	}
	known := map[string]bool{}
	for _, h := range f.OSDHosts {
		known[h] = true
	}
	for _, m := range f.Mons {
		known[m] = true
	}
	seenSite := map[string]bool{}
	where := map[string]string{}
	for _, s := range l.Sites {
		if err := ValidSiteName(s.Name); err != nil {
			return nil, err
		}
		if seenSite[s.Name] {
			return nil, fmt.Errorf("two sites are named %s", s.Name)
		}
		if known[s.Name] {
			return nil, fmt.Errorf("the site %s has the name of a NAS: choose another name", s.Name)
		}
		seenSite[s.Name] = true
		for _, h := range s.Hosts {
			if !known[h] {
				return nil, fmt.Errorf("%s is not a Ceph node", h)
			}
			if o, dup := where[h]; dup {
				return nil, fmt.Errorf("%s is in two sites (%s and %s)", h, o, s.Name)
			}
			where[h] = s.Name
		}
	}
	for _, h := range f.OSDHosts {
		if where[h] == "" {
			return nil, fmt.Errorf("%s holds Ceph disks but is in no site", h)
		}
	}
	osdsIn := map[string]int{}
	monsIn := map[string]int{}
	for _, h := range f.OSDHosts {
		osdsIn[where[h]]++
	}
	for _, m := range f.Mons {
		if s := where[m]; s != "" {
			monsIn[s]++
		}
	}
	if l.Stretch() {
		if len(f.ECPools) > 0 {
			return nil, fmt.Errorf("Ceph's mode for two sites does not support erasure-coded pools (%s): remove them or use three sites", strings.Join(f.ECPools, ", "))
		}
		if l.Tiebreaker == "" {
			return nil, fmt.Errorf("two sites need a tiebreaker: a NAS with a monitor at a third place")
		}
		if !slices.Contains(f.Mons, l.Tiebreaker) {
			return nil, fmt.Errorf("the tiebreaker %s has no monitor: add one first", l.Tiebreaker)
		}
		if where[l.Tiebreaker] != "" {
			return nil, fmt.Errorf("the tiebreaker %s must be in neither site", l.Tiebreaker)
		}
		if slices.Contains(f.OSDHosts, l.Tiebreaker) {
			return nil, fmt.Errorf("the tiebreaker %s must not hold Ceph disks", l.Tiebreaker)
		}
		for _, m := range f.Mons {
			if m != l.Tiebreaker && where[m] == "" {
				return nil, fmt.Errorf("the monitor of %s is in no site", m)
			}
		}
		for _, s := range l.Sites {
			if osdsIn[s.Name] < 2 {
				return nil, fmt.Errorf("the site %s needs 2 NAS with Ceph disks at least (two copies per site, on different NAS)", s.Name)
			}
			if monsIn[s.Name] < 1 {
				return nil, fmt.Errorf("the site %s has no monitor", s.Name)
			}
			if monsIn[s.Name] < 2 {
				warn = append(warn, fmt.Sprintf("Two monitors per site are recommended (%s has one)", s.Name))
			}
		}
		if monsIn[l.Sites[0].Name] != monsIn[l.Sites[1].Name] {
			warn = append(warn, "The two sites have different numbers of monitors")
		}
		return warn, nil
	}
	if l.Tiebreaker != "" {
		return nil, fmt.Errorf("a tiebreaker is only used with two sites")
	}
	total := 0
	for _, m := range f.Mons {
		if where[m] == "" {
			return nil, fmt.Errorf("the monitor of %s is in no site", m)
		}
		total++
	}
	for _, s := range l.Sites {
		if osdsIn[s.Name] < 1 {
			return nil, fmt.Errorf("the site %s has no NAS with Ceph disks", s.Name)
		}
		if monsIn[s.Name] < 1 {
			return nil, fmt.Errorf("the site %s has no monitor", s.Name)
		}
		// Losing a site must leave a majority of monitors.
		if 2*(total-monsIn[s.Name]) <= total {
			return nil, fmt.Errorf("the site %s holds half of the monitors or more: without it the cluster would stop", s.Name)
		}
	}
	return warn, nil
}

// CrushNode is a bucket or an OSD of the CRUSH tree.
type CrushNode struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Children []int  `json:"children"`
}

// CrushTree is the tree of `ceph osd tree -f json`.
type CrushTree struct {
	Nodes []CrushNode
}

// ParseCrushTree reads the buckets of `ceph osd tree -f json`.
func ParseCrushTree(data []byte) (CrushTree, error) {
	var raw struct {
		Nodes []CrushNode `json:"nodes"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return CrushTree{}, fmt.Errorf("unexpected answer of ceph osd tree: %w", err)
	}
	return CrushTree{Nodes: raw.Nodes}, nil
}

func (t CrushTree) byName(name string) (CrushNode, bool) {
	for _, n := range t.Nodes {
		if n.Name == name {
			return n, true
		}
	}
	return CrushNode{}, false
}

func (t CrushTree) parent(id int) (CrushNode, bool) {
	for _, n := range t.Nodes {
		if slices.Contains(n.Children, id) {
			return n, true
		}
	}
	return CrushNode{}, false
}

// OSDHosts lists the hosts holding at least one OSD.
func (t CrushTree) OSDHosts() []string {
	var out []string
	for _, n := range t.Nodes {
		if n.Type != "host" {
			continue
		}
		for _, c := range n.Children {
			if c >= 0 {
				out = append(out, n.Name)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// SiteOf returns the site (datacenter bucket) above a host or OSD.
func (t CrushTree) SiteOf(name string) string {
	n, ok := t.byName(name)
	for i := 0; ok && i < 16; i++ {
		if n.Type == SiteType {
			return n.Name
		}
		n, ok = t.parent(n.ID)
	}
	return ""
}

// Sites lists the site buckets of the tree with their hosts.
func (t CrushTree) Sites() []Site {
	out := []Site{}
	for _, n := range t.Nodes {
		if n.Type != SiteType {
			continue
		}
		s := Site{Name: n.Name, Hosts: []string{}}
		for _, h := range t.Nodes {
			if h.Type == "host" && t.SiteOf(h.Name) == n.Name {
				s.Hosts = append(s.Hosts, h.Name)
			}
		}
		sort.Strings(s.Hosts)
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// CrushCommands are the ceph commands that give the tree the sites of the
// layout: site buckets under the root "default", the hosts with disks moved
// into their site, site buckets no longer used removed. Nothing is returned
// for what is already in place, so applying a layout twice is harmless.
func CrushCommands(t CrushTree, l Layout) ([][]string, error) {
	root, ok := t.byName("default")
	if !ok || root.Type != "root" {
		return nil, fmt.Errorf("the CRUSH map has no root named default")
	}
	var cmds [][]string
	for _, s := range l.Sites {
		if b, ok := t.byName(s.Name); ok {
			if b.Type != SiteType {
				return nil, fmt.Errorf("a CRUSH bucket named %s already exists (%s)", s.Name, b.Type)
			}
			if p, ok := t.parent(b.ID); !ok || p.ID != root.ID {
				cmds = append(cmds, []string{"osd", "crush", "move", s.Name, "root=default"})
			}
		} else {
			cmds = append(cmds, []string{"osd", "crush", "add-bucket", s.Name, SiteType}, []string{"osd", "crush", "move", s.Name, "root=default"})
		}
	}
	hosts := t.OSDHosts()
	for _, s := range l.Sites {
		for _, h := range s.Hosts {
			if !slices.Contains(hosts, h) {
				continue // a monitor without disks has no CRUSH bucket
			}
			if t.SiteOf(h) != s.Name {
				cmds = append(cmds, []string{"osd", "crush", "move", h, SiteType + "=" + s.Name})
			}
		}
	}
	for _, old := range t.Sites() {
		if slices.ContainsFunc(l.Sites, func(s Site) bool { return s.Name == old.Name }) {
			continue
		}
		// Its hosts with disks all moved (CheckLayout requires every one
		// to be in a site); any other host bucket keeps it.
		left := false
		for _, h := range old.Hosts {
			if !slices.Contains(hosts, h) {
				left = true
			}
		}
		if !left {
			cmds = append(cmds, []string{"osd", "crush", "rm", old.Name})
		}
	}
	return cmds, nil
}

// Rule is a CRUSH rule StrataOS writes into the map.
type Rule struct {
	Name  string
	Type  string // replicated | erasure
	Steps []string
}

// SitesRule puts one copy in each site (three sites, size 3).
func SitesRule() Rule {
	return Rule{Name: RuleSites, Type: "replicated", Steps: []string{
		"take default",
		"chooseleaf firstn 0 type " + SiteType,
		"emit",
	}}
}

// StretchRule puts two copies in each of two sites, on different NAS
// (the rule Ceph's documentation gives for stretch mode).
func StretchRule() Rule {
	return Rule{Name: RuleStretch, Type: "replicated", Steps: []string{
		"take default",
		"choose firstn 0 type " + SiteType,
		"chooseleaf firstn 2 type host",
		"emit",
	}}
}

// ECRuleName is the name of the rule (and profile) of an erasure code.
func ECRuleName(k, m int) string { return fmt.Sprintf("strata-ec-%d-%d", k, m) }

// ECRule spreads the k+m chunks evenly over the sites, each chunk of a site
// on a different NAS.
func ECRule(k, m, sites int) Rule {
	per := (k + m) / sites
	return Rule{Name: ECRuleName(k, m), Type: "erasure", Steps: []string{
		"set_chooseleaf_tries 5",
		"set_choose_tries 100",
		"take default",
		fmt.Sprintf("choose indep %d type %s", sites, SiteType),
		fmt.Sprintf("chooseleaf indep %d type host", per),
		"emit",
	}}
}

// Text renders the rule as in a decompiled CRUSH map.
func (r Rule) Text(id int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "rule %s {\n\tid %d\n\ttype %s\n", r.Name, id, r.Type)
	for _, s := range r.Steps {
		fmt.Fprintf(&b, "\tstep %s\n", s)
	}
	b.WriteString("}\n")
	return b.String()
}

var (
	ruleHeadRe = regexp.MustCompile(`(?m)^rule\s+(\S+)\s*\{`)
	ruleIDRe   = regexp.MustCompile(`(?m)^\s*id\s+(\d+)\s*$`)
	siteTypeRe = regexp.MustCompile(`(?m)^type\s+\d+\s+` + SiteType + `\s*$`)
)

// MapRules lists the rules of a decompiled CRUSH map (name → id).
func MapRules(text string) map[string]int {
	out := map[string]int{}
	heads := ruleHeadRe.FindAllStringSubmatchIndex(text, -1)
	for i, h := range heads {
		end := len(text)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		body := text[h[1]:end]
		if close := strings.Index(body, "}"); close >= 0 {
			body = body[:close]
		}
		name := text[h[2]:h[3]]
		if m := ruleIDRe.FindStringSubmatch(body); m != nil {
			id, _ := strconv.Atoi(m[1])
			out[name] = id
		}
	}
	return out
}

// AddRules adds the rules missing from a decompiled CRUSH map (text of
// crushtool -d) with free ids. A rule already there (same name) is kept as
// it is. It returns the new text, the id of every requested rule, and
// whether anything was added.
func AddRules(text string, rules ...Rule) (string, map[string]int, bool, error) {
	if !siteTypeRe.MatchString(text) {
		return "", nil, false, fmt.Errorf("the CRUSH map has no %s level", SiteType)
	}
	have := MapRules(text)
	next := 0
	for _, id := range have {
		next = max(next, id+1)
	}
	ids := map[string]int{}
	var add strings.Builder
	for _, r := range rules {
		if id, ok := have[r.Name]; ok {
			ids[r.Name] = id
			continue
		}
		if _, dup := ids[r.Name]; dup {
			continue
		}
		ids[r.Name] = next
		add.WriteString(r.Text(next))
		next++
	}
	if add.Len() == 0 {
		return text, ids, false, nil
	}
	const end = "# end crush map"
	if i := strings.LastIndex(text, end); i >= 0 {
		return text[:i] + add.String() + "\n" + text[i:], ids, true, nil
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text + add.String(), ids, true, nil
}

// EC is an erasure code: k data chunks, m coding chunks.
type EC struct {
	K int `json:"k"`
	M int `json:"m"`
}

// ECPresets are the codes offered for three sites (two chunks per site).
// 3+3 keeps working without a site; 4+2 uses less space but pauses until
// the site is back or the administrator lets it go on (see the guide).
var ECPresets = []EC{{K: 3, M: 3}, {K: 4, M: 2}}

// CheckEC validates an erasure code for the sites: the same number of
// chunks in every site, no more chunks in a site than it has NAS, and a
// whole site may be lost without losing data.
func CheckEC(e EC, l Layout, f Facts) error {
	if l.Stretch() || len(l.Sites) != 3 {
		return fmt.Errorf("erasure coding across sites needs three sites")
	}
	if e.K < 2 || e.M < 1 || e.K+e.M > 12 {
		return fmt.Errorf("invalid erasure code %d+%d", e.K, e.M)
	}
	n := len(l.Sites)
	if (e.K+e.M)%n != 0 {
		return fmt.Errorf("%d+%d chunks cannot be spread evenly over %d sites", e.K, e.M, n)
	}
	per := (e.K + e.M) / n
	if per > e.M {
		return fmt.Errorf("with %d+%d, losing a site loses %d chunks, more than the %d that can be rebuilt", e.K, e.M, per, e.M)
	}
	for _, s := range l.Sites {
		c := 0
		for _, h := range s.Hosts {
			if slices.Contains(f.OSDHosts, h) {
				c++
			}
		}
		if c < per {
			return fmt.Errorf("the site %s needs %d NAS with Ceph disks for %d+%d (one chunk per NAS)", s.Name, per, e.K, e.M)
		}
	}
	return nil
}

// KeepsWorking reports whether a pool with this code stays writable while
// one site is down: Ceph needs k+1 chunks (its default min_size).
func (e EC) KeepsWorking(sites int) bool {
	if sites < 1 {
		return false
	}
	return e.K+e.M-(e.K+e.M)/sites >= e.K+1
}

// Cmd is a command of the ceph or rbd tool.
type Cmd struct {
	Tool string   // ceph | rbd
	Args []string // without the connection arguments
}

func cephCmd(a ...string) Cmd { return Cmd{Tool: "ceph", Args: a} }

// ECPoolCmds creates an RBD pool whose data is erasure-coded across the
// sites: the pool keeps the image headers (replicated, one copy per site,
// as RBD needs), the pool <name>-data the data, and rbd_default_data_pool
// makes every new image of the pool use it, so nothing else changes for
// the volumes and VMs StrataOS puts in the pool.
func ECPoolCmds(name string, e EC, sites, pgs int) ([]Cmd, error) {
	data := name + "-data"
	if err := ValidPool(name); err != nil {
		return nil, err
	}
	if err := ValidPool(data); err != nil {
		return nil, err
	}
	rule := ECRuleName(e.K, e.M)
	p := strconv.Itoa(pgs)
	return []Cmd{
		cephCmd("osd", "erasure-code-profile", "set", rule, "k="+strconv.Itoa(e.K), "m="+strconv.Itoa(e.M), "crush-failure-domain=host", "crush-root=default"),
		cephCmd("osd", "pool", "create", data, p, p, "erasure", rule, rule),
		cephCmd("osd", "pool", "set", data, "allow_ec_overwrites", "true"),
		cephCmd("osd", "pool", "application", "enable", data, "rbd"),
		cephCmd("osd", "pool", "create", name, "16", "16", "replicated", RuleSites),
		cephCmd("osd", "pool", "set", name, "size", "3"),
		cephCmd("osd", "pool", "set", name, "min_size", "2"),
		cephCmd("osd", "pool", "application", "enable", name, "rbd"),
		{Tool: "rbd", Args: []string{"pool", "init", name}},
		{Tool: "rbd", Args: []string{"config", "pool", "set", name, "rbd_default_data_pool", data}},
	}, nil
}

// PoolSiteCmds moves an existing replicated pool onto the sites: the site
// rule, and with three sites at least 3 copies. Under stretch mode Ceph
// manages size and rule itself (enable_stretch_mode, new pools).
func PoolSiteCmds(p Pool, rule string, stretch bool) []Cmd {
	if stretch {
		return nil
	}
	cmds := []Cmd{cephCmd("osd", "pool", "set", p.Name, "crush_rule", rule)}
	if p.Size < 3 {
		cmds = append(cmds, cephCmd("osd", "pool", "set", p.Name, "size", "3"))
	}
	if p.MinSize != 2 {
		cmds = append(cmds, cephCmd("osd", "pool", "set", p.Name, "min_size", "2"))
	}
	return cmds
}

// MonLocationCmds tells the monitors their site (needed by stretch mode,
// shown per site otherwise).
func MonLocationCmds(l Layout, mons []string) []Cmd {
	var cmds []Cmd
	for _, m := range mons {
		site := l.SiteOf(m)
		if m == l.Tiebreaker && l.Stretch() {
			site = TiebreakerSite
		}
		if site == "" {
			continue
		}
		cmds = append(cmds, cephCmd("mon", "set_location", m, SiteType+"="+site))
	}
	return cmds
}

// StretchCmds turns on Ceph's stretch mode once the monitors know their
// site and the stretch rule exists. Ceph 18 cannot turn it off again.
func StretchCmds(l Layout) []Cmd {
	return []Cmd{
		cephCmd("mon", "set", "election_strategy", "connectivity"),
		cephCmd("mon", "enable_stretch_mode", l.Tiebreaker, RuleStretch, SiteType),
	}
}

// DefaultRuleCmd makes the pools created from now on use a rule.
func DefaultRuleCmd(id int) Cmd {
	return cephCmd("config", "set", "global", "osd_pool_default_crush_rule", strconv.Itoa(id))
}

// StretchState is the stretch mode part of `ceph osd dump -f json`.
type StretchState struct {
	Enabled    bool `json:"enabled"`
	Degraded   bool `json:"degraded"`   // a site is gone: running on one site
	Recovering bool `json:"recovering"` // the site is back, data catching up
	Sites      int  `json:"sites"`
}

// ParseStretchState reads the stretch mode of `ceph osd dump -f json`.
func ParseStretchState(data []byte) StretchState {
	var raw struct {
		Stretch struct {
			Enabled    bool `json:"stretch_mode_enabled"`
			Count      int  `json:"stretch_bucket_count"`
			Degraded   int  `json:"degraded_stretch_mode"`
			Recovering int  `json:"recovering_stretch_mode"`
		} `json:"stretch_mode"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return StretchState{}
	}
	s := raw.Stretch
	return StretchState{Enabled: s.Enabled, Degraded: s.Degraded != 0, Recovering: s.Recovering != 0, Sites: s.Count}
}

var monSiteRe = regexp.MustCompile(SiteType + `=([A-Za-z0-9_-]+)`)

// MonSites reads the site of every monitor and the tiebreaker from
// `ceph mon dump -f json`.
func MonSites(data []byte) (map[string]string, string, error) {
	var raw struct {
		Tiebreaker string `json:"tiebreaker_mon"`
		Mons       []struct {
			Name  string `json:"name"`
			Crush any    `json:"crush_location"`
		} `json:"mons"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, "", fmt.Errorf("unexpected answer of ceph mon dump: %w", err)
	}
	out := map[string]string{}
	for _, m := range raw.Mons {
		var loc string
		switch v := m.Crush.(type) {
		case string:
			loc = v
		case map[string]any:
			if s, ok := v[SiteType].(string); ok {
				loc = SiteType + "=" + s
			}
		}
		if x := monSiteRe.FindStringSubmatch(loc); x != nil {
			out[m.Name] = x[1]
		}
	}
	return out, raw.Tiebreaker, nil
}

// SiteHealth is the state of one site.
type SiteHealth struct {
	Name         string   `json:"name"`
	Hosts        []string `json:"hosts"`
	OSDs         int      `json:"osds"`
	OSDsUp       int      `json:"osdsUp"`
	OSDsIn       int      `json:"osdsIn"`
	Mons         int      `json:"mons"`
	MonsInQuorum int      `json:"monsInQuorum"`
	// State: ok, degraded (part of it down) or down (nothing answers).
	State string `json:"state"`
}

// SitesHealth sums up every site: its NAS, disks and monitors. The
// tiebreaker is reported as a site of its own when it has a location.
func SitesHealth(t CrushTree, osds []OSD, monSites map[string]string, quorum []string) []SiteHealth {
	sites := t.Sites()
	idx := map[string]int{}
	out := make([]SiteHealth, 0, len(sites)+1)
	for _, s := range sites {
		idx[s.Name] = len(out)
		out = append(out, SiteHealth{Name: s.Name, Hosts: s.Hosts})
	}
	for _, o := range osds {
		i, ok := idx[t.SiteOf(o.Name)]
		if !ok {
			continue
		}
		out[i].OSDs++
		if o.Status == "up" {
			out[i].OSDsUp++
		}
		if o.In {
			out[i].OSDsIn++
		}
	}
	names := make([]string, 0, len(monSites))
	for m := range monSites {
		names = append(names, m)
	}
	sort.Strings(names)
	for _, m := range names {
		s := monSites[m]
		i, ok := idx[s]
		if !ok {
			idx[s] = len(out)
			i = len(out)
			out = append(out, SiteHealth{Name: s, Hosts: []string{}})
		}
		if !slices.Contains(out[i].Hosts, m) {
			out[i].Hosts = append(out[i].Hosts, m)
		}
		out[i].Mons++
		if slices.Contains(quorum, m) {
			out[i].MonsInQuorum++
		}
	}
	for i := range out {
		s := &out[i]
		sort.Strings(s.Hosts)
		up, all := s.OSDsUp+s.MonsInQuorum, s.OSDs+s.Mons
		switch {
		case all == 0 || up == all:
			s.State = "ok"
		case up == 0:
			s.State = "down"
		default:
			s.State = "degraded"
		}
	}
	return out
}

var rttRe = regexp.MustCompile(`= [0-9.]+/([0-9.]+)/([0-9.]+)/`)

// ParsePing reads the average and maximum round trip (ms) of `ping -q`.
func ParsePing(out string) (avg, maxRTT float64, ok bool) {
	m := rttRe.FindStringSubmatch(out)
	if m == nil {
		return 0, 0, false
	}
	a, err1 := strconv.ParseFloat(m[1], 64)
	x, err2 := strconv.ParseFloat(m[2], 64)
	return a, x, err1 == nil && err2 == nil
}

// Recommend picks the way to spread data over sites from the slowest link
// measured (ms; negative when unknown): one stretched cluster when every
// link is fast, two clusters with mirroring otherwise.
func Recommend(worstRTT float64) string {
	if worstRTT < 0 {
		return ""
	}
	if worstRTT <= StretchMaxRTT {
		return "stretch"
	}
	return "mirror"
}

// ECPoolNames lists the erasure-coded pools of `ceph osd pool ls detail -f json`.
func ECPoolNames(data []byte) []string {
	var raw []struct {
		Name string `json:"pool_name"`
		Type int    `json:"type"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	var out []string
	for _, p := range raw {
		if p.Type == 3 {
			out = append(out, p.Name)
		}
	}
	return out
}
