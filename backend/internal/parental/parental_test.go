package parental

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var paris = func() *time.Location {
	l, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		return time.FixedZone("CET", 3600)
	}
	return l
}()

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, paris)
	if err != nil {
		panic(err)
	}
	return t
}

func TestNormMAC(t *testing.T) {
	for in, want := range map[string]string{"AA-BB-CC-DD-EE-F0": "aa:bb:cc:dd:ee:f0", " 02:11:22:33:44:55 ": "02:11:22:33:44:55", "aabb.ccdd.eef0": "aa:bb:cc:dd:ee:f0"} {
		if got, err := NormMAC(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "zz:bb:cc:dd:ee:ff", "ff:ff:ff:ff:ff:ff", "01:00:5e:00:00:01", "00:00:00:00:00:00", "aa:bb:cc:dd:ee:ff:00:11", "aa:bb:cc;dd:ee:ff"} {
		if _, err := NormMAC(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if !Randomized("da:a1:19:00:00:01") || Randomized("a8:5e:45:00:00:01") {
		t.Fatal("randomized bit")
	}
}

func TestValidate(t *testing.T) {
	ok := Config{Devices: []Device{{MAC: "A8-5E-45-00-00-01", Name: " Tablette de Léa ", Child: "Léa", Filter: FilterFamily,
		Rules: []Rule{{Days: []int{4, 0, 1}, From: "21:00", To: "07:00"}}}}}
	if err := ok.Validate(nil); err != nil {
		t.Fatal(err)
	}
	d := ok.Devices[0]
	if d.MAC != "a8:5e:45:00:00:01" || d.Name != "Tablette de Léa" || d.Rules[0].Days[0] != 0 || d.Rules[0].Days[2] != 4 {
		t.Fatalf("normalized: %+v", d)
	}
	bad := []Config{
		{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Name: ""}}},
		{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Name: strings.Repeat("x", 65)}}},
		{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Name: "a\x00b"}}},
		{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Name: "x", Filter: "porn"}}},
		{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Name: "x"}, {MAC: "A8:5E:45:00:00:01", Name: "y"}}},
		{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Name: "x", Rules: []Rule{{Days: []int{}, From: "21:00", To: "07:00"}}}}},
		{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Name: "x", Rules: []Rule{{Days: []int{7}, From: "21:00", To: "07:00"}}}}},
		{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Name: "x", Rules: []Rule{{Days: []int{1, 1}, From: "21:00", To: "07:00"}}}}},
		{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Name: "x", Rules: []Rule{{Days: []int{1}, From: "25:00", To: "07:00"}}}}},
		{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Name: "x", Rules: []Rule{{Days: []int{1}, From: "7:00", To: "08:00"}}}}},
		{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Name: "x", Rules: []Rule{{Days: []int{1}, From: "08:00", To: "08:00"}}}}},
		{Devices: []Device{{MAC: "ff:ff:ff:ff:ff:ff", Name: "x"}}},
	}
	for i, c := range bad {
		if err := c.Validate(nil); err == nil {
			t.Errorf("%d accepted: %+v", i, c)
		}
	}
	many := Config{}
	for i := 0; i <= MaxDevices; i++ {
		many.Devices = append(many.Devices, Device{MAC: "a8:5e:45:00:00:01", Name: "x"})
	}
	if many.Validate(nil) == nil {
		t.Fatal("too many devices accepted")
	}
	// The NAS itself and the router are never controlled.
	p := Protected{"52:54:00:12:34:56": "the NAS itself", "a8:5e:45:00:00:99": "the router"}
	for mac := range p {
		c := Config{Devices: []Device{{MAC: strings.ToUpper(mac), Name: "x"}}}
		if err := c.Validate(p); err == nil || !strings.Contains(err.Error(), p[mac]) {
			t.Errorf("%s: %v", mac, err)
		}
	}
}

func TestSchedule(t *testing.T) {
	// School nights: Sunday to Thursday 21:00 → 07:00; Wednesday afternoon off.
	d := Device{MAC: "a8:5e:45:00:00:01", Rules: []Rule{{Days: []int{0, 1, 2, 3, 4}, From: "21:00", To: "07:00"}, {Days: []int{3}, From: "14:00", To: "16:00"}}}
	cases := []struct {
		now     string
		blocked bool
		until   string
	}{
		{"2026-12-21 20:59", false, ""},                // Monday
		{"2026-12-21 21:00", true, "2026-12-22 07:00"}, // Monday evening
		{"2026-12-22 06:59", true, "2026-12-22 07:00"}, // Tuesday morning (Monday's slot)
		{"2026-12-22 07:00", false, ""},
		{"2026-12-23 15:00", true, "2026-12-23 16:00"}, // Wednesday afternoon
		{"2026-12-25 23:00", false, ""},                // Friday night: free
		{"2026-12-26 06:00", false, ""},                // Saturday morning (Friday has no slot)
		{"2026-12-28 03:00", true, "2026-12-28 07:00"}, // Monday morning (Sunday's slot)
	}
	for _, c := range cases {
		st := d.State(at(c.now))
		if st.Blocked != c.blocked || (c.blocked && (st.Reason != ReasonSchedule || !st.Until.Equal(at(c.until)))) {
			t.Errorf("%s: %+v", c.now, st)
		}
	}
	if st := d.State(at("2026-12-21 12:00")); !st.NextOff.Equal(at("2026-12-21 21:00")) {
		t.Fatalf("next off: %v", st.NextOff)
	}
	if st := d.State(at("2026-12-25 12:00")); !st.NextOff.Equal(at("2026-12-27 21:00")) {
		t.Fatalf("next off after Friday: %v", st.NextOff)
	}
	// Extra time wins over the slot, not over a pause.
	d.BonusUntil = at("2026-12-21 21:30")
	if st := d.State(at("2026-12-21 21:10")); st.Blocked || !st.Bonus.Equal(d.BonusUntil) {
		t.Fatalf("bonus: %+v", st)
	}
	if st := d.State(at("2026-12-21 21:31")); !st.Blocked {
		t.Fatalf("after bonus: %+v", st)
	}
	d.Paused = true
	if st := d.State(at("2026-12-21 12:00")); !st.Blocked || st.Reason != ReasonPaused || !st.Until.IsZero() {
		t.Fatalf("paused: %+v", st)
	}
	d.PausedUntil = at("2026-12-21 13:00")
	if st := d.State(at("2026-12-21 13:00")); st.Blocked {
		t.Fatalf("pause over: %+v", st)
	}
}

func TestScheduleChainsSlots(t *testing.T) {
	// 20:00-00:00 then 00:00-07:00: one night, ends at 07:00.
	d := Device{Rules: []Rule{{Days: []int{1}, From: "20:00", To: "00:00"}, {Days: []int{2}, From: "00:00", To: "07:00"}}}
	st := d.State(at("2026-12-21 22:00"))
	if !st.Blocked || !st.Until.Equal(at("2026-12-22 07:00")) {
		t.Fatalf("%+v", st)
	}
}

func TestScheduleDST(t *testing.T) {
	// The night the clocks go back (25 October 2026 in Paris): the slot
	// still ends at 07:00 local time.
	d := Device{Rules: []Rule{{Days: []int{6}, From: "22:00", To: "07:00"}}}
	st := d.State(at("2026-10-25 02:30"))
	if !st.Blocked || !st.Until.Equal(at("2026-10-25 07:00")) {
		t.Fatalf("%+v", st)
	}
}

func TestExpireAndKeepRuntime(t *testing.T) {
	now := at("2026-12-21 12:00")
	c := Config{Devices: []Device{
		{MAC: "a8:5e:45:00:00:01", Paused: true, PausedUntil: now.Add(-time.Minute)},
		{MAC: "a8:5e:45:00:00:02", Paused: true},
		{MAC: "a8:5e:45:00:00:03", BonusUntil: now},
	}}
	if !c.Expire(now) || c.Devices[0].Paused || !c.Devices[1].Paused || !c.Devices[2].BonusUntil.IsZero() {
		t.Fatalf("%+v", c.Devices)
	}
	if c.Expire(now) {
		t.Fatal("changed twice")
	}
	next := Config{Devices: []Device{{MAC: "a8:5e:45:00:00:02"}, {MAC: "a8:5e:45:00:00:04", Paused: true}}}
	next.KeepRuntime(c)
	if !next.Devices[0].Paused || next.Devices[1].Paused {
		t.Fatalf("a save must neither resume nor pause: %+v", next.Devices)
	}
}

func TestRenderAndCheck(t *testing.T) {
	now := at("2026-12-21 22:00")
	c := Config{Enabled: true, Devices: []Device{
		{MAC: "a8:5e:45:00:00:01", Name: "a", Filter: FilterFamily, Rules: []Rule{{Days: []int{1}, From: "21:00", To: "07:00"}}},
		{MAC: "a8:5e:45:00:00:02", Name: "b", Filter: FilterStrict},
		{MAC: "a8:5e:45:00:00:03", Name: "c", Paused: true},
		{MAC: "a8:5e:45:00:00:04", Name: "d"},
	}}
	rs := Compute(c, now)
	if strings.Join(rs.Blocked, " ") != "a8:5e:45:00:00:01 a8:5e:45:00:00:03" || len(rs.Filter[FilterFamily]) != 1 || len(rs.Filter[FilterStrict]) != 1 {
		t.Fatalf("%+v", rs)
	}
	s := Render(rs)
	for _, want := range []string{
		"delete table inet strata_parental",
		"elements = { a8:5e:45:00:00:01, a8:5e:45:00:00:03 }",
		"type filter hook forward priority filter - 10; policy accept;",
		"ether saddr @paused counter drop",
		"ether saddr @filter_family meta nfproto ipv4 meta l4proto { tcp, udp } th dport 53 counter dnat ip to 1.1.1.3",
		"dnat ip to 185.228.168.168", "dnat ip6 to 2a0d:2a00:1::",
		"ether saddr @filtered meta l4proto { tcp, udp } th dport 853 counter drop",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	// Never the traffic of the NAS itself.
	for _, never := range []string{"hook input", "hook output", "flush ruleset", "ip saddr", "ip daddr"} {
		if strings.Contains(s, never) {
			t.Errorf("%q in\n%s", never, s)
		}
	}
	if err := Check(s); err != nil {
		t.Fatal(err)
	}
	// Off, or nothing to enforce: no table at all.
	c.Enabled = false
	if Render(Compute(c, now)) != "" {
		t.Fatal("disabled rendered a table")
	}
	if Render(Compute(Config{Enabled: true, Devices: []Device{{MAC: "a8:5e:45:00:00:04", Name: "d"}}}, now)) != "" {
		t.Fatal("empty ruleset rendered a table")
	}
	for _, bad := range []string{
		s + "table inet strata_parental {\n\tchain in {\n\t\ttype filter hook input priority filter; policy drop;\n\t}\n}\n",
		strings.Replace(s, "type filter hook forward priority filter - 10; policy accept;", "type filter hook forward priority filter - 10; policy drop;", 1),
		"flush ruleset\n" + s,
		strings.Replace(s, "ether saddr @paused counter drop", "ether saddr @paused counter accept", 1),
		strings.Replace(s, "table inet strata_parental {", "table inet strata_guard {", 1),
		s + "table ip nat {\n}\n",
	} {
		if err := Check(bad); !errors.Is(err, ErrUnsafe) {
			t.Errorf("accepted:\n%s", bad)
		}
	}
}

// fakeNft records the commands and fails on demand.
type fakeNft struct {
	loaded   string // table loaded now
	cmds     []string
	failLoad bool // nft -f fails
	failChk  bool // nft -c fails
	vanish   bool // the table is not there after a load
}

func (f *fakeNft) install(t *testing.T) {
	oldR, oldI, oldH := run, runInput, has
	t.Cleanup(func() { run, runInput, has = oldR, oldI, oldH })
	has = func(string) bool { return true }
	run = func(name string, args ...string) (string, error) {
		cmd := name + " " + strings.Join(args, " ")
		f.cmds = append(f.cmds, cmd)
		switch {
		case strings.HasPrefix(cmd, "nft list table inet "+Table):
			if f.loaded == "" {
				return "", errors.New("no such table")
			}
			return "table inet " + Table + " {\n}", nil
		case strings.HasPrefix(cmd, "nft delete table inet "+Table):
			f.loaded = ""
		}
		return "", nil
	}
	runInput = func(stdin, name string, args ...string) (string, error) {
		cmd := name + " " + strings.Join(args, " ")
		f.cmds = append(f.cmds, cmd)
		if cmd == "nft -c -f -" {
			if f.failChk {
				return "Error: syntax", errors.New("exit 1")
			}
			return "", nil
		}
		if f.failLoad {
			return "Error: no", errors.New("exit 1")
		}
		if f.vanish {
			f.loaded = ""
			return "", nil
		}
		f.loaded = stdin
		return "", nil
	}
}

func TestApplierRollsBack(t *testing.T) {
	f := &fakeNft{}
	f.install(t)
	var a Applier
	s1 := Render(Ruleset{Blocked: []string{"a8:5e:45:00:00:01"}})
	s2 := Render(Ruleset{Blocked: []string{"a8:5e:45:00:00:02"}})
	if err := a.Apply(s1); err != nil || f.loaded != s1 || a.Last() != s1 {
		t.Fatalf("apply: %v", err)
	}
	// Same script, table present: nothing run.
	n := len(f.cmds)
	if err := a.Apply(s1); err != nil || len(f.cmds) != n+1 { // only the presence check
		t.Fatalf("reapplied: %v %v", err, f.cmds[n:])
	}
	// nftables refuses the check: nothing changes.
	f.failChk = true
	if err := a.Apply(s2); err == nil || f.loaded != s1 || a.Last() != s1 {
		t.Fatalf("check failure: %v", err)
	}
	f.failChk = false
	// Load fails (one transaction): the previous table stays.
	f.failLoad = true
	if err := a.Apply(s2); err == nil || f.loaded != s1 || a.Last() != s1 {
		t.Fatalf("load failure: %v", err)
	}
	f.failLoad = false
	// Loaded but missing afterwards: the previous script is loaded again.
	f.vanish = true
	if err := a.Apply(s2); err == nil {
		t.Fatal("missing table not reported")
	}
	f.vanish = false
	if a.Last() != s1 {
		t.Fatal("last changed after a failure")
	}
	// An unsafe script never reaches nftables.
	n = len(f.cmds)
	if err := a.Apply("table inet strata_parental {\n\tchain in {\n\t\ttype filter hook input priority filter; policy drop;\n\t}\n}\n"); !errors.Is(err, ErrUnsafe) || len(f.cmds) != n {
		t.Fatalf("unsafe: %v %v", err, f.cmds[n:])
	}
	// Removing.
	if err := a.Apply(s1); err != nil {
		t.Fatal(err)
	}
	if err := a.Apply(""); err != nil || f.loaded != "" || a.Last() != "" {
		t.Fatalf("remove: %v", err)
	}
}

func TestClients(t *testing.T) {
	neigh := parseNeigh([]byte(`[
 {"dst":"10.99.0.23","dev":"wlan0","lladdr":"da:a1:19:00:00:01","state":["REACHABLE"]},
 {"dst":"fe80::d8a1:19ff:fe00:1","dev":"wlan0","lladdr":"da:a1:19:00:00:01","state":["STALE"]},
 {"dst":"192.0.2.1","dev":"eth0","lladdr":"a8:5e:45:00:00:99","state":["REACHABLE"]},
 {"dst":"192.0.2.40","dev":"eth0","lladdr":"a8:5e:45:00:00:40","state":["STALE"]},
 {"dst":"192.0.2.41","dev":"eth0","state":["FAILED"]},
 {"dst":"192.0.2.42","dev":"eth0","lladdr":"a8:5e:45:00:00:42","state":["INCOMPLETE"]}
]`))
	leases := parseLeases("1893456000 da:a1:19:00:00:01 10.99.0.23 tablette-lea 01:da:a1:19:00:00:01\n1000 aa:bb:cc:00:00:01 10.99.0.50 old *\nbroken line\n1893456000 a8:5e:45:00:00:77 10.99.0.77 * *\n")
	gw := parseGateways([]byte(`[{"dst":"default","gateway":"192.0.2.1","dev":"eth0"}]`))
	cl := buildClients(neigh, leases, gw, []string{"wlan0"}, at("2026-12-21 12:00"))
	if len(cl) != 4 {
		t.Fatalf("%+v", cl)
	}
	lea := cl[0]
	if lea.MAC != "da:a1:19:00:00:01" || lea.Hostname != "tablette-lea" || !lea.ViaNAS || !lea.Online || !lea.Random || strings.Join(lea.IPs, ",") != "10.99.0.23" {
		t.Fatalf("hotspot device: %+v", lea)
	}
	if cl[1].MAC != "a8:5e:45:00:00:77" || !cl[1].ViaNAS || cl[1].Online {
		t.Fatalf("lease only: %+v", cl[1])
	}
	var router Client
	for _, c := range cl {
		if c.MAC == "a8:5e:45:00:00:99" {
			router = c
		}
		if c.MAC == "aa:bb:cc:00:00:01" {
			t.Fatal("expired lease listed")
		}
	}
	if !router.Gateway || router.ViaNAS {
		t.Fatalf("router: %+v", router)
	}
	oldOwn := ownMACs
	ownMACs = func() []string { return []string{"52:54:00:12:34:56"} }
	t.Cleanup(func() { ownMACs = oldOwn })
	p := ProtectedNow(cl)
	if p["52:54:00:12:34:56"] == "" || p["a8:5e:45:00:00:99"] == "" || p["da:a1:19:00:00:01"] != "" {
		t.Fatalf("protected: %v", p)
	}
	if MACOf(cl, "192.0.2.40") != "a8:5e:45:00:00:40" || MACOf(cl, "::ffff:192.0.2.40") != "a8:5e:45:00:00:40" || MACOf(cl, "203.0.113.1") != "" {
		t.Fatal("MACOf")
	}
}

func TestCloneNeverNull(t *testing.T) {
	c := Config{Devices: []Device{{MAC: "a8:5e:45:00:00:01", Rules: []Rule{{Days: []int{1}, From: "21:00", To: "07:00"}}}, {MAC: "a8:5e:45:00:00:02"}}}
	k := c.Clone()
	if k.Devices[1].Rules == nil || Config.Clone(Config{}).Devices == nil {
		t.Fatal("nil slice")
	}
	k.Devices[0].Rules[0].Days[0] = 5
	if c.Devices[0].Rules[0].Days[0] != 1 {
		t.Fatal("shallow copy")
	}
}
