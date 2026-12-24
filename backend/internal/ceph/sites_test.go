package ceph

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// A tree as `ceph osd tree -f json` gives it: root default, hosts a1 a2
// (site-a), b1 b2 directly under the root, c1 under an old site "old".
const treeJSON = `{"nodes":[
 {"id":-1,"name":"default","type":"root","children":[-10,-4,-5,-20]},
 {"id":-10,"name":"site-a","type":"datacenter","children":[-2,-3]},
 {"id":-2,"name":"a1","type":"host","children":[0]},
 {"id":-3,"name":"a2","type":"host","children":[1]},
 {"id":-4,"name":"b1","type":"host","children":[2]},
 {"id":-5,"name":"b2","type":"host","children":[3]},
 {"id":-20,"name":"old","type":"datacenter","children":[-6]},
 {"id":-6,"name":"c1","type":"host","children":[4]},
 {"id":0,"name":"osd.0","type":"osd","status":"up","reweight":1},
 {"id":1,"name":"osd.1","type":"osd","status":"up","reweight":1},
 {"id":2,"name":"osd.2","type":"osd","status":"down","reweight":1},
 {"id":3,"name":"osd.3","type":"osd","status":"up","reweight":0},
 {"id":4,"name":"osd.4","type":"osd","status":"up","reweight":1}
],"stray":[]}`

func tree(t *testing.T) CrushTree {
	t.Helper()
	tr, err := ParseCrushTree([]byte(treeJSON))
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestValidSiteName(t *testing.T) {
	for _, ok := range []string{"paris", "bldg-2", "a"} {
		if ValidSiteName(ok) != nil {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "Paris", "default", "tiebreaker", "2nd", "a b", "x-", "a=b", strings.Repeat("a", 25)} {
		if ValidSiteName(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCrushTree(t *testing.T) {
	tr := tree(t)
	if got := tr.OSDHosts(); !reflect.DeepEqual(got, []string{"a1", "a2", "b1", "b2", "c1"}) {
		t.Errorf("OSDHosts = %v", got)
	}
	if tr.SiteOf("a1") != "site-a" || tr.SiteOf("osd.1") != "site-a" || tr.SiteOf("b1") != "" || tr.SiteOf("c1") != "old" {
		t.Error("SiteOf")
	}
	want := []Site{{Name: "old", Hosts: []string{"c1"}}, {Name: "site-a", Hosts: []string{"a1", "a2"}}}
	if got := tr.Sites(); !reflect.DeepEqual(got, want) {
		t.Errorf("Sites = %v", got)
	}
}

func threeSites() Layout {
	return Layout{Sites: []Site{{Name: "site-a", Hosts: []string{"a1", "a2"}}, {Name: "site-b", Hosts: []string{"b1", "b2"}}, {Name: "site-c", Hosts: []string{"c1"}}}}
}

func TestCrushCommands(t *testing.T) {
	cmds, err := CrushCommands(tree(t), threeSites())
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"osd", "crush", "add-bucket", "site-b", "datacenter"},
		{"osd", "crush", "move", "site-b", "root=default"},
		{"osd", "crush", "add-bucket", "site-c", "datacenter"},
		{"osd", "crush", "move", "site-c", "root=default"},
		{"osd", "crush", "move", "b1", "datacenter=site-b"},
		{"osd", "crush", "move", "b2", "datacenter=site-b"},
		{"osd", "crush", "move", "c1", "datacenter=site-c"},
		{"osd", "crush", "rm", "old"},
	}
	if !reflect.DeepEqual(cmds, want) {
		t.Errorf("commands:\n%v\nwant\n%v", cmds, want)
	}
	// Already in place: nothing to do.
	done := `{"nodes":[{"id":-1,"name":"default","type":"root","children":[-10]},{"id":-10,"name":"site-a","type":"datacenter","children":[-2]},{"id":-2,"name":"a1","type":"host","children":[0]},{"id":0,"name":"osd.0","type":"osd"}]}`
	tr, _ := ParseCrushTree([]byte(done))
	if cmds, err := CrushCommands(tr, Layout{Sites: []Site{{Name: "site-a", Hosts: []string{"a1", "mon-only"}}}}); err != nil || len(cmds) != 0 {
		t.Errorf("idempotent: %v %v", cmds, err)
	}
	// A bucket of another type with the site's name is refused.
	if _, err := CrushCommands(tree(t), Layout{Sites: []Site{{Name: "a1"}}}); err == nil {
		t.Error("host name as site accepted")
	}
	if _, err := CrushCommands(CrushTree{}, threeSites()); err == nil {
		t.Error("map without root accepted")
	}
}

func TestCheckLayoutThreeSites(t *testing.T) {
	f := Facts{OSDHosts: []string{"a1", "a2", "b1", "b2", "c1"}, Mons: []string{"a1", "b1", "c1"}}
	if w, err := CheckLayout(threeSites(), f); err != nil || len(w) != 0 {
		t.Fatalf("valid layout: %v %v", w, err)
	}
	bad := map[string]func(l *Layout, f *Facts){
		"one site":           func(l *Layout, f *Facts) { l.Sites = l.Sites[:1] },
		"host unassigned":    func(l *Layout, f *Facts) { l.Sites[2].Hosts = nil },
		"host twice":         func(l *Layout, f *Facts) { l.Sites[1].Hosts = append(l.Sites[1].Hosts, "a1") },
		"unknown host":       func(l *Layout, f *Facts) { l.Sites[0].Hosts = append(l.Sites[0].Hosts, "zz") },
		"duplicate site":     func(l *Layout, f *Facts) { l.Sites[1].Name = "site-a" },
		"site named as NAS":  func(l *Layout, f *Facts) { l.Sites[1].Name = "a1" },
		"site without mon":   func(l *Layout, f *Facts) { f.Mons = []string{"a1", "a2", "b1"} },
		"tiebreaker with 3":  func(l *Layout, f *Facts) { l.Tiebreaker = "c1" },
		"majority in a site": func(l *Layout, f *Facts) { f.Mons = []string{"a1", "a2", "b1", "c1"} },
	}
	for name, mod := range bad {
		l := threeSites()
		ff := Facts{OSDHosts: append([]string{}, f.OSDHosts...), Mons: append([]string{}, f.Mons...)}
		mod(&l, &ff)
		if _, err := CheckLayout(l, ff); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// 5 monitors, 2+2+1: losing a site of two leaves 3 of 5.
	f5 := Facts{OSDHosts: f.OSDHosts, Mons: []string{"a1", "a2", "b1", "b2", "c1"}}
	if _, err := CheckLayout(threeSites(), f5); err != nil {
		t.Errorf("2+2+1 monitors: %v", err)
	}
}

func twoSites() Layout {
	return Layout{Sites: []Site{{Name: "east", Hosts: []string{"a1", "a2"}}, {Name: "west", Hosts: []string{"b1", "b2"}}}, Tiebreaker: "t"}
}

func TestCheckLayoutStretch(t *testing.T) {
	f := Facts{OSDHosts: []string{"a1", "a2", "b1", "b2"}, Mons: []string{"a1", "a2", "b1", "b2", "t"}}
	if w, err := CheckLayout(twoSites(), f); err != nil || len(w) != 0 {
		t.Fatalf("valid stretch layout: %v %v", w, err)
	}
	f3 := Facts{OSDHosts: f.OSDHosts, Mons: []string{"a1", "b1", "t"}}
	if w, err := CheckLayout(twoSites(), f3); err != nil || len(w) != 2 {
		t.Errorf("one monitor per site: want 2 warnings, got %v %v", w, err)
	}
	bad := map[string]func(l *Layout, f *Facts){
		"no tiebreaker":          func(l *Layout, f *Facts) { l.Tiebreaker = "" },
		"tiebreaker without mon": func(l *Layout, f *Facts) { f.Mons = []string{"a1", "b1"}; f.OSDHosts = append(f.OSDHosts, "t") },
		"tiebreaker in a site":   func(l *Layout, f *Facts) { l.Tiebreaker = "a1" },
		"tiebreaker with disks":  func(l *Layout, f *Facts) { f.OSDHosts = append(f.OSDHosts, "t") },
		"one NAS in a site":      func(l *Layout, f *Facts) { l.Sites[1].Hosts = []string{"b1"}; f.OSDHosts = []string{"a1", "a2", "b1"} },
		"site without monitor":   func(l *Layout, f *Facts) { f.Mons = []string{"a1", "a2", "t"} },
		"monitor in no site":     func(l *Layout, f *Facts) { f.Mons = append(f.Mons, "x"); l.Sites[0].Hosts = []string{"a1", "a2"} },
		"erasure-coded pools":    func(l *Layout, f *Facts) { f.ECPools = []string{"ec"} },
	}
	for name, mod := range bad {
		l := twoSites()
		ff := Facts{OSDHosts: append([]string{}, f.OSDHosts...), Mons: append([]string{}, f.Mons...)}
		mod(&l, &ff)
		if _, err := CheckLayout(l, ff); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRuleTexts(t *testing.T) {
	want := "rule strata-stretch {\n\tid 2\n\ttype replicated\n\tstep take default\n\tstep choose firstn 0 type datacenter\n\tstep chooseleaf firstn 2 type host\n\tstep emit\n}\n"
	if got := StretchRule().Text(2); got != want {
		t.Errorf("stretch rule:\n%s", got)
	}
	want = "rule strata-sites {\n\tid 1\n\ttype replicated\n\tstep take default\n\tstep chooseleaf firstn 0 type datacenter\n\tstep emit\n}\n"
	if got := SitesRule().Text(1); got != want {
		t.Errorf("sites rule:\n%s", got)
	}
	want = "rule strata-ec-4-2 {\n\tid 3\n\ttype erasure\n\tstep set_chooseleaf_tries 5\n\tstep set_choose_tries 100\n\tstep take default\n\tstep choose indep 3 type datacenter\n\tstep chooseleaf indep 2 type host\n\tstep emit\n}\n"
	if got := ECRule(4, 2, 3).Text(3); got != want {
		t.Errorf("EC rule:\n%s", got)
	}
}

const crushText = `# begin crush map
tunable choose_total_tries 50

# devices
device 0 osd.0 class hdd

# types
type 0 osd
type 1 host
type 8 datacenter
type 11 root

# buckets
root default {
	id -1
	alg straw2
	hash 0
}

# rules
rule replicated_rule {
	id 0
	type replicated
	step take default
	step chooseleaf firstn 0 type host
	step emit
}
rule strata-sites {
	id 4
	type replicated
	step take default
	step chooseleaf firstn 0 type datacenter
	step emit
}

# end crush map
`

func TestAddRules(t *testing.T) {
	if got := MapRules(crushText); !reflect.DeepEqual(got, map[string]int{"replicated_rule": 0, "strata-sites": 4}) {
		t.Fatalf("MapRules = %v", got)
	}
	out, ids, changed, err := AddRules(crushText, SitesRule(), ECRule(3, 3, 3), ECRule(3, 3, 3))
	if err != nil || !changed {
		t.Fatal(err, changed)
	}
	if !reflect.DeepEqual(ids, map[string]int{"strata-sites": 4, "strata-ec-3-3": 5}) {
		t.Errorf("ids = %v", ids)
	}
	if !strings.Contains(out, "rule strata-ec-3-3 {\n\tid 5\n") || !strings.HasSuffix(out, "\n# end crush map\n") || strings.Count(out, "rule strata-sites") != 1 {
		t.Errorf("map:\n%s", out)
	}
	// Applying again changes nothing.
	again, ids2, changed, err := AddRules(out, SitesRule(), ECRule(3, 3, 3))
	if err != nil || changed || again != out || ids2["strata-ec-3-3"] != 5 {
		t.Errorf("second pass: changed=%v err=%v ids=%v", changed, err, ids2)
	}
	if _, _, _, err := AddRules(strings.Replace(crushText, "type 8 datacenter\n", "", 1), StretchRule()); err == nil {
		t.Error("map without datacenter level accepted")
	}
	// Without the end marker the rules are appended.
	out, _, _, err = AddRules(strings.TrimSuffix(crushText, "# end crush map\n"), StretchRule())
	if err != nil || !strings.HasSuffix(out, "step emit\n}\n") {
		t.Errorf("append: %v\n%s", err, out)
	}
}

func TestCheckEC(t *testing.T) {
	f := Facts{OSDHosts: []string{"a1", "a2", "b1", "b2", "c1", "c2"}, Mons: []string{"a1", "b1", "c1"}}
	l := Layout{Sites: []Site{{Name: "a", Hosts: []string{"a1", "a2"}}, {Name: "b", Hosts: []string{"b1", "b2"}}, {Name: "c", Hosts: []string{"c1", "c2"}}}}
	for _, e := range ECPresets {
		if err := CheckEC(e, l, f); err != nil {
			t.Errorf("%v: %v", e, err)
		}
	}
	for _, e := range []EC{{2, 1}, {4, 1}, {1, 2}, {6, 6}, {4, 5}} {
		if err := CheckEC(e, l, f); e == (EC{2, 1}) && err != nil {
			t.Errorf("2+1 refused: %v", err)
		} else if e != (EC{2, 1}) && err == nil {
			t.Errorf("%v accepted", e)
		}
	}
	short := Layout{Sites: []Site{{Name: "a", Hosts: []string{"a1", "a2"}}, {Name: "b", Hosts: []string{"b1", "b2"}}, {Name: "c", Hosts: []string{"c1"}}}}
	if err := CheckEC(EC{3, 3}, short, f); err == nil {
		t.Error("site with one NAS accepted for two chunks per site")
	}
	if err := CheckEC(EC{2, 2}, twoSites(), f); err == nil {
		t.Error("EC on two sites accepted")
	}
	if !(EC{3, 3}).KeepsWorking(3) || (EC{4, 2}).KeepsWorking(3) || (EC{2, 1}).KeepsWorking(3) {
		t.Error("KeepsWorking")
	}
}

func TestECPoolCmds(t *testing.T) {
	cmds, err := ECPoolCmds("vms", EC{4, 2}, 3, 32)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, c := range cmds {
		lines = append(lines, c.Tool+" "+strings.Join(c.Args, " "))
	}
	want := []string{
		"ceph osd erasure-code-profile set strata-ec-4-2 k=4 m=2 crush-failure-domain=host crush-root=default",
		"ceph osd pool create vms-data 32 32 erasure strata-ec-4-2 strata-ec-4-2",
		"ceph osd pool set vms-data allow_ec_overwrites true",
		"ceph osd pool application enable vms-data rbd",
		"ceph osd pool create vms 16 16 replicated strata-sites",
		"ceph osd pool set vms size 3",
		"ceph osd pool set vms min_size 2",
		"ceph osd pool application enable vms rbd",
		"rbd pool init vms",
		"rbd config pool set vms rbd_default_data_pool vms-data",
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("commands:\n%s", strings.Join(lines, "\n"))
	}
	if _, err := ECPoolCmds("../x", EC{4, 2}, 3, 32); err == nil {
		t.Error("bad name accepted")
	}
	if _, err := ECPoolCmds(strings.Repeat("a", 62), EC{4, 2}, 3, 32); err == nil {
		t.Error("name too long for -data accepted")
	}
}

func TestPoolAndMonCommands(t *testing.T) {
	got := PoolSiteCmds(Pool{Name: "rbd", Size: 2, MinSize: 1}, RuleSites, false)
	if len(got) != 3 || strings.Join(got[0].Args, " ") != "osd pool set rbd crush_rule strata-sites" || got[1].Args[5] != "3" || got[2].Args[5] != "2" {
		t.Errorf("PoolSiteCmds = %v", got)
	}
	if got := PoolSiteCmds(Pool{Name: "rbd", Size: 3, MinSize: 2}, RuleSites, false); len(got) != 1 {
		t.Errorf("pool already sized: %v", got)
	}
	if got := PoolSiteCmds(Pool{Name: "rbd", Size: 3, MinSize: 2}, RuleStretch, true); got != nil {
		t.Errorf("stretch: %v", got)
	}
	mons := MonLocationCmds(twoSites(), []string{"a1", "b1", "t", "x"})
	var lines []string
	for _, c := range mons {
		lines = append(lines, strings.Join(c.Args, " "))
	}
	want := []string{"mon set_location a1 datacenter=east", "mon set_location b1 datacenter=west", "mon set_location t datacenter=tiebreaker"}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("mon locations: %v", lines)
	}
	st := StretchCmds(twoSites())
	if strings.Join(st[1].Args, " ") != "mon enable_stretch_mode t strata-stretch datacenter" || strings.Join(st[0].Args, " ") != "mon set election_strategy connectivity" {
		t.Errorf("stretch: %v", st)
	}
	if strings.Join(DefaultRuleCmd(4).Args, " ") != "config set global osd_pool_default_crush_rule 4" {
		t.Error("default rule")
	}
}

func TestStretchAndMonSites(t *testing.T) {
	st := ParseStretchState([]byte(`{"epoch":5,"stretch_mode":{"stretch_mode_enabled":true,"stretch_bucket_count":2,"degraded_stretch_mode":1,"recovering_stretch_mode":0,"stretch_mode_bucket":8}}`))
	if st != (StretchState{Enabled: true, Degraded: true, Sites: 2}) {
		t.Errorf("stretch = %+v", st)
	}
	if (ParseStretchState([]byte(`{"epoch":1}`)) != StretchState{}) || (ParseStretchState([]byte(`x`)) != StretchState{}) {
		t.Error("no stretch")
	}
	dump := `{"epoch":3,"tiebreaker_mon":"t","stretch_mode":true,"mons":[
	 {"name":"a1","crush_location":"{datacenter=east}"},
	 {"name":"b1","crush_location":{"datacenter":"west"}},
	 {"name":"t","crush_location":"{datacenter=tiebreaker}"},
	 {"name":"x","crush_location":"{}"}]}`
	sites, tb, err := MonSites([]byte(dump))
	if err != nil || tb != "t" || !reflect.DeepEqual(sites, map[string]string{"a1": "east", "b1": "west", "t": "tiebreaker"}) {
		t.Errorf("MonSites = %v %q %v", sites, tb, err)
	}
}

func TestSitesHealth(t *testing.T) {
	tr := tree(t)
	osds, _ := ParseOSDTree([]byte(treeJSON))
	h := SitesHealth(tr, osds, map[string]string{"a1": "site-a", "c1": "old", "t": "tiebreaker"}, []string{"a1"})
	byName := map[string]SiteHealth{}
	for _, s := range h {
		byName[s.Name] = s
	}
	if a := byName["site-a"]; a.OSDs != 2 || a.OSDsUp != 2 || a.Mons != 1 || a.MonsInQuorum != 1 || a.State != "ok" {
		t.Errorf("site-a = %+v", a)
	}
	if o := byName["old"]; o.OSDs != 1 || o.Mons != 1 || o.MonsInQuorum != 0 || o.State != "degraded" {
		t.Errorf("old = %+v", o)
	}
	if tb := byName["tiebreaker"]; tb.Mons != 1 || tb.State != "down" || !reflect.DeepEqual(tb.Hosts, []string{"t"}) {
		t.Errorf("tiebreaker = %+v", tb)
	}
	if len(h) != 3 {
		t.Errorf("sites = %d", len(h))
	}
}

func TestPingAndRecommend(t *testing.T) {
	out := "--- 192.0.2.5 ping statistics ---\n3 packets transmitted, 3 received, 0% packet loss, time 402ms\nrtt min/avg/max/mdev = 0.310/0.452/0.611/0.123 ms\n"
	avg, mx, ok := ParsePing(out)
	if !ok || avg != 0.452 || mx != 0.611 {
		t.Errorf("ParsePing = %v %v %v", avg, mx, ok)
	}
	if _, _, ok := ParsePing("3 packets transmitted, 0 received, 100% packet loss"); ok {
		t.Error("lost pings parsed")
	}
	if Recommend(-1) != "" || Recommend(2) != "stretch" || Recommend(10) != "stretch" || Recommend(25) != "mirror" {
		t.Error("Recommend")
	}
}

const testKey = "AQBSdFRiAAAAABAAhYqOzKwRFT1CRGlWbTOKEQ=="

func token(m map[string]string) string {
	b, _ := json.Marshal(m)
	return base64.StdEncoding.EncodeToString(b)
}

func TestMirrorTokens(t *testing.T) {
	good := map[string]string{"fsid": "0b1e5c3a-7d4f-4c1e-9a2b-3c4d5e6f7a8b", "client_id": "rbd-mirror-peer", "key": testKey, "mon_host": "[v2:192.0.2.1:3300/0,v1:192.0.2.1:6789/0]"}
	canon, info, err := CheckRBDToken(" " + token(good) + "\n")
	if err != nil || info.FSID != good["fsid"] || info.Client != "rbd-mirror-peer" {
		t.Fatalf("good token: %v %+v", err, info)
	}
	if canon != token(good) {
		t.Error("canonical form")
	}
	for name, mod := range map[string]func(m map[string]string){
		"bad key":   func(m map[string]string) { m["key"] = "secret" },
		"bad fsid":  func(m map[string]string) { m["fsid"] = "x" },
		"bad mon":   func(m map[string]string) { m["mon_host"] = "a;rm -rf /" },
		"bad user":  func(m map[string]string) { m["client_id"] = "../x" },
		"no client": func(m map[string]string) { delete(m, "client_id") },
	} {
		m := map[string]string{}
		for k, v := range good {
			m[k] = v
		}
		mod(m)
		if _, _, err := CheckRBDToken(token(m)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, _, err := CheckRBDToken("not base64 at all, really not a token!!"); err == nil {
		t.Error("garbage accepted")
	}
	fs := map[string]string{"fsid": good["fsid"], "filesystem": "cephfs", "user": "client.mirror-remote", "site_name": "west", "key": testKey, "mon_host": "192.0.2.1"}
	_, fi, err := CheckFSToken(token(fs))
	if err != nil || fi.FS != "cephfs" || fi.SiteName != "west" {
		t.Errorf("fs token: %v %+v", err, fi)
	}
	fs["user"] = "mirror"
	if _, _, err := CheckFSToken(token(fs)); err == nil {
		t.Error("fs token without client. accepted")
	}
}

func TestMirrorStatus(t *testing.T) {
	var p MirrorPool
	if err := ParseMirrorInfo([]byte(`{"mode":"image","site_name":"east","peers":[{"uuid":"u1","direction":"rx-tx","site_name":"west","mirror_uuid":"m","client_name":"client.rbd-mirror-peer"}]}`), &p); err != nil {
		t.Fatal(err)
	}
	if p.Mode != "image" || p.SiteName != "east" || len(p.Peers) != 1 || p.Peers[0].SiteName != "west" || p.Peers[0].Direction != "rx-tx" {
		t.Errorf("info = %+v", p)
	}
	status := `{"summary":{"health":"WARNING","daemon_health":"OK","image_health":"WARNING","states":{"replaying":1,"stopped":1}},
	 "images":[{"name":"vm-2","state":"up+replaying","description":"replaying","peer_sites":[{"site_name":"west","state":"up+stopped"}]},
	 {"name":"vm-1","state":"up+stopped","description":"local image is primary","peer_sites":[{"site_name":"west","state":"up+replaying"}]}]}`
	if err := ParseMirrorStatus([]byte(status), &p); err != nil {
		t.Fatal(err)
	}
	if p.Health != "WARNING" || p.States["replaying"] != 1 || len(p.Images) != 2 || p.Images[0].Name != "vm-1" || !p.Images[0].Primary || p.Images[1].Primary || p.Images[0].PeerState != "up+replaying" {
		t.Errorf("status = %+v", p)
	}
	en, pr, err := ImageMirroring([]byte(`{"name":"vm-1","mirroring":{"mode":"snapshot","state":"enabled","global_id":"g","primary":true}}`))
	if err != nil || !en || !pr {
		t.Error("image mirroring")
	}
	en, pr, err = ImageMirroring([]byte(`{"name":"vm-1"}`))
	if err != nil || en || pr {
		t.Error("image without mirroring")
	}
	peers, err := ParseFSPeers([]byte(`{"f3ea4e15-6d77-4f28-aee3-d4b3b4b1e5c7":{"client_name":"client.mirror-remote","site_name":"west","fs_name":"cephfs"}}`))
	if err != nil || len(peers) != 1 || peers[0].SiteName != "west" || peers[0].FS != "cephfs" {
		t.Errorf("peers = %v %v", peers, err)
	}
	ds, err := ParseFSMirrorDaemons([]byte(`[{"daemon_id":4115,"filesystems":[{"filesystem_id":1,"name":"cephfs","directory_count":2,"peers":[{"uuid":"u","remote":{"client_name":"client.mirror-remote","cluster_name":"west","fs_name":"cephfs"},"stats":{"failure_count":1,"recovery_count":0}}]}]}]`))
	if err != nil || len(ds) != 1 || ds[0].Directories != 2 || ds[0].Failed != 1 {
		t.Errorf("daemons = %v %v", ds, err)
	}
	if MirrorUnit(MirrorRBD, "nas1") != "ceph-rbd-mirror@rbd-mirror.nas1.service" || MirrorUnit(MirrorFS, "nas1") != "cephfs-mirror@cephfs-mirror.nas1.service" {
		t.Error("units")
	}
	if MirrorEvery(1).Minutes() != 5 || MirrorEvery(60).Minutes() != 60 || MirrorEvery(1e6).Hours() != 24 {
		t.Error("MirrorEvery")
	}
}

func TestECPoolNames(t *testing.T) {
	got := ECPoolNames([]byte(`[{"pool_name":"rbd","type":1},{"pool_name":"vms-data","type":3,"erasure_code_profile":"strata-ec-4-2"}]`))
	if !reflect.DeepEqual(got, []string{"vms-data"}) {
		t.Errorf("ECPoolNames = %v", got)
	}
}
