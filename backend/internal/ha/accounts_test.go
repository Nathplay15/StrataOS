package ha

import (
	"strconv"
	"strings"
	"testing"
)

func smbLine(name string, uid int) string {
	return name + ":" + strconv.Itoa(uid) + ":" + strings.Repeat("X", 32) + ":" +
		strings.Repeat("A", 32) + ":[U          ]:LCT-1234ABCD:"
}

// Local tables of a typical secondary: system groups, no replicated user yet.
func localTables() (pw, gr map[string][]string) {
	pw = map[string][]string{
		"root": {"root", "x", "0", "0", "root", "/root", "/bin/bash"},
	}
	gr = map[string][]string{
		"root":   {"root", "x", "0", ""},
		"sudo":   {"sudo", "x", "27", ""},
		"users":  {"users", "x", "100", ""},
		"strata": {"strata", "x", "150", ""},
	}
	return pw, gr
}

func plannedUser(p importPlan, name string) bool {
	for _, u := range p.users {
		if u.Name == name {
			return true
		}
	}
	return false
}

func memberGroup(p importPlan, name string) (Group, bool) {
	for _, g := range p.memberGroups {
		if g.Name == name {
			return g, true
		}
	}
	return Group{}, false
}

// C1: a payload account is bounded to the regular-user ID range — in
// particular useradd -g 0 (root group) and a root UID are refused.
func TestPlanImportIDBounds(t *testing.T) {
	pw, gr := localTables()
	a := Accounts{Users: []Account{
		{Name: "alice", UID: 1000, GID: 1000},
		{Name: "eve", UID: 1001, GID: 0},      // primary group root
		{Name: "mallory", UID: 0, GID: 1002},  // UID root
		{Name: "sys", UID: 999, GID: 1003},    // system range
		{Name: "big", UID: 60000, GID: 1004},  // overflow range
		{Name: "huge", UID: 1005, GID: 60000}, // GID above the range
		{Name: "neg", UID: -1, GID: -1},       // negative
		{Name: "root", UID: 1006, GID: 1006},  // reserved name
		{Name: "Bad Name", UID: 1007, GID: 1007},
	}}
	p := planImport(a, pw, gr)
	if !plannedUser(p, "alice") {
		t.Fatalf("valid user refused: %v", p.problems)
	}
	for _, name := range []string{"eve", "mallory", "sys", "big", "huge", "neg", "root", "Bad Name"} {
		if plannedUser(p, name) {
			t.Errorf("user %q planned despite out-of-range/reserved identity", name)
		}
	}
	if len(p.problems) == 0 {
		t.Error("refusals must be reported")
	}
}

// C1: claiming a privileged group at a regular GID must not reach gpasswd
// on the real system group; a privileged group is never created either.
func TestPlanImportPrivilegedGroups(t *testing.T) {
	pw, gr := localTables()
	a := Accounts{
		// alice's primary GID differs from the GID claimed for sudo:
		// sharing it would (rightly) refuse alice too.
		Users: []Account{{Name: "alice", UID: 1002, GID: 1002}},
		Groups: []Group{
			{Name: "sudo", GID: 1000, Members: []string{"alice"}},   // local sudo is GID 27
			{Name: "docker", GID: 1005, Members: []string{"alice"}}, // absent locally
			{Name: "shadow", GID: 27, Members: []string{"alice"}},   // system GID
			{Name: "family", GID: 2000, Members: []string{"alice"}},
		},
	}
	p := planImport(a, pw, gr)
	for _, name := range []string{"sudo", "docker", "shadow"} {
		if _, ok := memberGroup(p, name); ok {
			t.Errorf("membership planned for privileged group %q", name)
		}
		for _, g := range p.createGroups {
			if g.Name == name {
				t.Errorf("privileged group %q planned for creation", name)
			}
		}
	}
	if g, ok := memberGroup(p, "family"); !ok || len(g.Members) != 1 || g.Members[0] != "alice" {
		t.Errorf("regular group lost: %+v (%v)", g, p.problems)
	}
}

// A privileged group that already exists here with the exact GID the
// primary sends (docker created by the Docker install on both NAS) keeps
// replicating membership — but only of replicated users.
func TestPlanImportExistingDockerGroup(t *testing.T) {
	pw, gr := localTables()
	gr["docker"] = []string{"docker", "x", "1005", ""}
	a := Accounts{
		Users:  []Account{{Name: "alice", UID: 1000, GID: 1000}},
		Groups: []Group{{Name: "docker", GID: 1005, Members: []string{"alice", "root", "mallory", "alice"}}},
	}
	p := planImport(a, pw, gr)
	g, ok := memberGroup(p, "docker")
	if !ok {
		t.Fatalf("existing docker group not replicated: %v", p.problems)
	}
	if len(g.Members) != 1 || g.Members[0] != "alice" {
		t.Errorf("docker members = %v, want [alice]", g.Members)
	}
	if len(p.createGroups) != 0 {
		t.Errorf("existing group planned for creation: %v", p.createGroups)
	}
}

// C1: members are validated against the replicated accounts — root, a
// non-replicated name and a comma injection never reach gpasswd; the
// duplicate private-group entries of the export merge.
func TestPlanImportMembersValidated(t *testing.T) {
	pw, gr := localTables()
	a := Accounts{
		Users: []Account{
			{Name: "alice", UID: 1000, GID: 1000},
			{Name: "bob", UID: 1001, GID: 1001},
		},
		Groups: []Group{
			{Name: "alice", GID: 1000},                           // private group, as exported per user
			{Name: "alice", GID: 1000, Members: []string{"bob"}}, // again from ListGroups
			{Name: "family", GID: 2000, Members: []string{"alice", "root", "mallory", "bob,root", "", "alice"}},
			{Name: "empty", GID: 2001, Members: []string{"root"}},
		},
	}
	p := planImport(a, pw, gr)
	if g, ok := memberGroup(p, "alice"); !ok || len(g.Members) != 1 || g.Members[0] != "bob" {
		t.Errorf("merged private group = %+v ok=%v", g, ok)
	}
	if g, _ := memberGroup(p, "family"); len(g.Members) != 1 || g.Members[0] != "alice" {
		t.Errorf("family members = %v, want [alice]", g.Members)
	}
	// A group whose only member is refused still applies (clears) its list.
	if g, ok := memberGroup(p, "empty"); !ok || len(g.Members) != 0 {
		t.Errorf("empty group = %+v ok=%v, want planned with no members", g, ok)
	}
}

// C1: the Samba import is filtered exactly like the export — only
// replicated users, matching UID, well-formed, once each.
func TestPlanImportSMBFiltered(t *testing.T) {
	pw, gr := localTables()
	a := Accounts{
		Users: []Account{{Name: "alice", UID: 1000, GID: 1000}},
		SMB: strings.Join([]string{
			smbLine("alice", 1000),
			smbLine("root", 0),
			smbLine("mallory", 1001),
			smbLine("alice", 1000), // duplicate
			"alice:notanuid:bad",
			"garbage",
		}, "\n"),
	}
	p := planImport(a, pw, gr)
	if p.smb != smbLine("alice", 1000)+"\n" {
		t.Errorf("filtered SMB = %q", p.smb)
	}
	// A line whose UID does not match the replicated account is dropped.
	a.SMB = smbLine("alice", 4242)
	if p := planImport(a, pw, gr); p.smb != "" {
		t.Errorf("UID-mismatched SMB line kept: %q", p.smb)
	}
}

// Password hashes must look like shadow fields; a plaintext or "x" is not
// fed to chpasswd -e. Locked hashes and lock markers still replicate.
func TestPlanImportShadowFormat(t *testing.T) {
	pw, gr := localTables()
	for name, shadow := range map[string]string{
		"plain":  "hunter2",
		"xfield": "x",
		"colon":  "$y$j9T$salt$hash:extra",
	} {
		a := Accounts{Users: []Account{{Name: name, UID: 1000, GID: 1000, Shadow: shadow}}}
		if p := planImport(a, pw, gr); plannedUser(p, name) {
			t.Errorf("shadow %q accepted", shadow)
		}
	}
	for _, shadow := range []string{"", "!", "*", "!$y$j9T$c2FsdA$abcdefghijklmnopqrstuvwxyz0123456789ABCD", "$6$rounds=5000$saltstring$abcdefghijklmnopqrstuvwxyz0123456789"} {
		a := Accounts{Users: []Account{{Name: "alice", UID: 1000, GID: 1000, Shadow: shadow}}}
		if p := planImport(a, pw, gr); !plannedUser(p, "alice") {
			t.Errorf("shadow %q refused: %v", shadow, p.problems)
		}
	}
}

// Identity collisions with local accounts are reported and left alone, and
// a primary GID that is a privileged group (here or in the payload) is
// refused. System groups of every payload (strata, users) skip silently.
func TestPlanImportCollisionsAndSystemGroups(t *testing.T) {
	pw, gr := localTables()
	pw["alice"] = []string{"alice", "x", "1000", "1000", "", "/home/alice", "/bin/bash"}
	gr["docker"] = []string{"docker", "x", "1005", ""}
	a := Accounts{
		Users: []Account{
			{Name: "alice", UID: 2000, GID: 2000}, // same name, other UID
			{Name: "bob", UID: 1000, GID: 1001},   // UID already alice's
			{Name: "carol", UID: 1002, GID: 1005}, // primary group docker here
		},
		Groups: []Group{
			{Name: "strata", GID: 150, Members: []string{"alice"}},
			{Name: "users", GID: 100, Members: []string{"alice"}},
		},
	}
	p := planImport(a, pw, gr)
	if len(p.users) != 0 {
		t.Errorf("colliding users planned: %v", p.users)
	}
	if len(p.memberGroups) != 0 || len(p.createGroups) != 0 {
		t.Errorf("system groups planned: %v %v", p.memberGroups, p.createGroups)
	}
	for _, prob := range p.problems {
		if strings.Contains(prob, "strata") || strings.Contains(prob, "users") {
			t.Errorf("system group reported as problem: %q", prob)
		}
	}
	// A primary GID claimed by a privileged group name in the payload is
	// refused even when a regular group claims the same GID after it.
	a = Accounts{
		Users: []Account{{Name: "dave", UID: 1003, GID: 2000}},
		Groups: []Group{
			{Name: "docker", GID: 2000},
			{Name: "family", GID: 2000},
		},
	}
	if p := planImport(a, pw, gr); plannedUser(p, "dave") {
		t.Error("primary GID claimed by docker in the payload accepted")
	}
}

// A fully hostile payload imports nothing: ImportAccounts must report the
// refusals without creating accounts or applying membership/Samba lines.
// (Every entry is refused at planning, so no system command runs.)
func TestImportAccountsHostilePayload(t *testing.T) {
	problems := ImportAccounts(Accounts{
		Users: []Account{
			{Name: "eve", UID: 1000, GID: 0, Shadow: "$y$j9T$c2FsdA$abcdefghijklmnopqrstuvwxyz0123456789ABCD"},
			{Name: "root", UID: 0, GID: 0},
		},
		// Out-of-range/invalid groups only: the sudo-at-a-regular-GID
		// claim is covered at planning level above, so this test can
		// never touch a real system group whatever the host has.
		Groups: []Group{
			{Name: "sudo", GID: 60000, Members: []string{"eve", "root"}},
			{Name: "Bad Group", GID: 2000, Members: []string{"eve"}},
		},
		SMB: smbLine("root", 0) + "\n" + smbLine("eve", 1000),
	})
	if len(problems) == 0 {
		t.Fatal("hostile payload produced no problem report")
	}
}
