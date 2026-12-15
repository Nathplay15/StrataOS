package ha

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"strataos/internal/accounts"
	"strataos/internal/sys"
)

// Account is a Linux account to recreate identically on the peer.
type Account struct {
	Name     string `json:"name"`
	UID      int    `json:"uid"`
	GID      int    `json:"gid"`
	Gecos    string `json:"gecos"`
	Shell    string `json:"shell"`
	Shadow   string `json:"shadow"` // crypt(3) hash from /etc/shadow
	Disabled bool   `json:"disabled"`
}

// Group is a Linux group with its numeric ID and members.
type Group struct {
	Name    string   `json:"name"`
	GID     int      `json:"gid"`
	Members []string `json:"members"`
}

// Accounts is what the primary sends: identities and Samba password hashes.
type Accounts struct {
	Users  []Account `json:"users"`
	Groups []Group   `json:"groups"`
	SMB    string    `json:"smb"` // pdbedit smbpasswd export
}

// Replicated identities live in the regular-user ID range StrataOS manages
// (the same bounds as accounts.ListGroups and the configuration import):
// system IDs below it — root, sudo, docker-as-system-group… — and the
// overflow/nobody range above it are never created or assigned from a peer
// payload, whatever the payload claims.
const (
	minReplicatedID = 1000
	maxReplicatedID = 60000 // exclusive
	maxReplicated   = 4096  // users or groups per sync
	maxMembers      = 16384 // member names scanned per group
)

func validReplicatedID(id int) bool { return id >= minReplicatedID && id < maxReplicatedID }

var (
	// A shadow field as exported from /etc/shadow: a crypt(3) hash,
	// optionally locked with "!", or a lock marker alone. Anything else
	// (a plaintext, "x", a crafted field) is refused rather than fed to
	// chpasswd -e.
	shadowRe = regexp.MustCompile(`^!?(\$(y|gy|7|2[aby]|5|6|1)\$[./A-Za-z0-9$=,+-]{8,300}|\*+)?$`)
	// One smbpasswd line as pdbedit exports it (same shape the
	// configuration import accepts).
	smbLineRe = regexp.MustCompile(`^([a-z_][a-z0-9_-]{0,31}):([0-9]+):[0-9A-FX]{32}:[0-9A-FX]{32}:\[[A-Z ]{11}\]:LCT-[0-9A-F]{8}:$`)
)

func readColon(path string) map[string][]string {
	out := map[string][]string{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Split(sc.Text(), ":")
		if len(p) > 1 {
			out[p[0]] = p
		}
	}
	return out
}

// filterSMB keeps only the smbpasswd lines of the given replicated users
// (name and UID must both match), well-formed and once per user. It is the
// filter applied on export, and applied again on import so a payload can
// never plant a Samba password for an account that is not being replicated
// (root included). Returns the kept text and how many lines were dropped.
func filterSMB(smb string, users map[string]int) (string, int) {
	var keep []string
	seen := map[string]bool{}
	dropped := 0
	for _, l := range strings.Split(smb, "\n") {
		l = strings.TrimRight(l, "\r")
		if l == "" {
			continue
		}
		m := smbLineRe.FindStringSubmatch(l)
		if m == nil || seen[m[1]] {
			dropped++
			continue
		}
		uid, err := strconv.Atoi(m[2])
		if want, ok := users[m[1]]; err != nil || !ok || want != uid {
			dropped++
			continue
		}
		seen[m[1]] = true
		keep = append(keep, l)
	}
	if len(keep) == 0 {
		return "", dropped
	}
	return strings.Join(keep, "\n") + "\n", dropped
}

// ExportAccounts collects the given users and groups from the system.
func ExportAccounts(users, groups []string) (Accounts, error) {
	pw, sh, gr := readColon("/etc/passwd"), readColon("/etc/shadow"), readColon("/etc/group")
	var a Accounts
	for _, u := range users {
		p, ok := pw[u]
		if !ok || len(p) < 7 {
			continue // directory account: nothing to copy
		}
		uid, _ := strconv.Atoi(p[2])
		gid, _ := strconv.Atoi(p[3])
		acc := Account{Name: u, UID: uid, GID: gid, Gecos: p[4], Shell: p[6]}
		if s, ok := sh[u]; ok && len(s) > 1 {
			acc.Shadow = s[1]
			acc.Disabled = strings.HasPrefix(s[1], "!")
		}
		a.Users = append(a.Users, acc)
		// The primary group of each user (same name) goes along.
		for name, g := range gr {
			if len(g) >= 3 && g[2] == p[3] && name == u {
				a.Groups = append(a.Groups, Group{Name: name, GID: gid})
			}
		}
	}
	for _, name := range groups {
		g, ok := gr[name]
		if !ok || len(g) < 4 {
			continue
		}
		gid, _ := strconv.Atoi(g[2])
		var members []string
		if g[3] != "" {
			members = strings.Split(g[3], ",")
		}
		a.Groups = append(a.Groups, Group{Name: name, GID: gid, Members: members})
	}
	if sys.Has("pdbedit") {
		tmp, err := os.CreateTemp("", "strata-smb-")
		if err == nil {
			tmp.Close()
			defer os.Remove(tmp.Name())
			if _, err := sys.Run("pdbedit", "-e", "smbpasswd:"+tmp.Name()); err == nil {
				b, _ := os.ReadFile(tmp.Name())
				// Only the accounts that are replicated, in the exact
				// shape the import accepts (symmetric filter).
				want := map[string]int{}
				for _, u := range a.Users {
					want[u.Name] = u.UID
				}
				a.SMB, _ = filterSMB(string(b), want)
			}
		}
	}
	return a, nil
}

// importPlan is the validated subset of a peer payload: what may actually
// be written on this NAS. Planning is pure (given the local passwd/group
// tables) so the refusal rules are testable without touching the system.
type importPlan struct {
	createGroups []Group   // absent locally, to groupadd
	memberGroups []Group   // membership to apply (re-checked after creation)
	users        []Account // validated accounts to create or update
	smb          string    // filtered smbpasswd lines
	problems     []string
}

// planImport validates a payload against the local account tables. Nothing
// outside the regular-user ID range, no reserved or (new) privileged group,
// no member or Samba line for a non-replicated account survives planning.
func planImport(a Accounts, pw, gr map[string][]string) importPlan {
	var plan importPlan
	problem := func(format string, args ...any) {
		plan.problems = append(plan.problems, fmt.Sprintf(format, args...))
	}
	if len(a.Users) > maxReplicated || len(a.Groups) > maxReplicated {
		problem("too many accounts in the replication (%d users, %d groups): only the first %d of each are considered", len(a.Users), len(a.Groups), maxReplicated)
	}

	// Local GID -> group name, to spot a payload ID that already belongs
	// to a privileged group here.
	localGIDName := map[int]string{}
	for name, g := range gr {
		if len(g) >= 3 {
			if gid, err := strconv.Atoi(g[2]); err == nil {
				localGIDName[gid] = name
			}
		}
	}
	localUIDName := map[int]string{}
	for name, p := range pw {
		if len(p) >= 3 {
			if uid, err := strconv.Atoi(p[2]); err == nil {
				localUIDName[uid] = name
			}
		}
	}

	// Groups first: users reference their primary GID. The export lists a
	// per-user private group and may list it again with its members, so
	// duplicates with the same GID merge their member lists.
	merged := map[string]*Group{}
	var groupOrder []string
	payloadGIDName := map[int]string{}
	for i, g := range a.Groups {
		if i >= maxReplicated {
			break
		}
		if prev, ok := merged[g.Name]; ok {
			if prev.GID != g.GID {
				problem("group %q sent twice with GIDs %d and %d: the second is ignored", g.Name, prev.GID, g.GID)
				continue
			}
			prev.Members = append(prev.Members, g.Members...)
			continue
		}
		g := g
		merged[g.Name] = &g
		groupOrder = append(groupOrder, g.Name)
		// A GID claimed by a privileged name stays privileged for the
		// primary-GID check below, whatever order the claims arrive in.
		if _, ok := payloadGIDName[g.GID]; !ok || accounts.SensitiveGroup(g.Name) {
			payloadGIDName[g.GID] = g.Name
		}
	}
	for _, name := range groupOrder {
		g := *merged[name]
		if g.GID < minReplicatedID {
			// System groups (strata, users…) are part of every payload
			// and are never replicated as-is; skip silently, as before.
			// Their membership is not applied either: this is what stops
			// a payload naming "sudo" with a regular GID below from
			// reaching gpasswd through the system group.
			continue
		}
		if !validReplicatedID(g.GID) {
			problem("group %q refused: GID %d is outside the replicated range", g.Name, g.GID)
			continue
		}
		// Privileged names are reserved for ValidName; they get their
		// own, stricter rule below instead of the generic refusal.
		if err := accounts.ValidName(g.Name); err != nil && !accounts.SensitiveGroup(g.Name) {
			problem("group %q refused: %v", g.Name, err)
			continue
		}
		cur, exists := gr[g.Name]
		if exists && (len(cur) < 3 || cur[2] != strconv.Itoa(g.GID)) {
			// The name exists here with another GID (e.g. "sudo" claimed
			// at GID 1000): never touch its membership.
			here := "?"
			if len(cur) >= 3 {
				here = cur[2]
			}
			problem("group %s has GID %s here, %d on the primary", g.Name, here, g.GID)
			continue
		}
		if accounts.SensitiveGroup(g.Name) && !exists {
			// A privileged group (docker…) is never created from a
			// payload. One that already exists here with the very same
			// GID keeps replicating its membership: that is the
			// primary's deliberate Docker-access choice, not a new grant
			// of a system group.
			problem("group %q refused: privileged groups are not created by replication", g.Name)
			continue
		}
		if !exists {
			if owner, taken := localGIDName[g.GID]; taken {
				problem("group %s refused: GID %d already belongs to %s here", g.Name, g.GID, owner)
				continue
			}
			plan.createGroups = append(plan.createGroups, g)
		}
		plan.memberGroups = append(plan.memberGroups, g)
	}

	// Users.
	seenName := map[string]bool{}
	seenUID := map[int]bool{}
	userUID := map[string]int{}
	for i, u := range a.Users {
		if i >= maxReplicated {
			break
		}
		switch {
		case accounts.ValidName(u.Name) != nil:
			problem("user %q refused: invalid or reserved name", u.Name)
			continue
		case !validReplicatedID(u.UID):
			problem("user %s refused: UID %d is outside the replicated range", u.Name, u.UID)
			continue
		case !validReplicatedID(u.GID):
			// useradd -g 0 would make the account a member of root.
			problem("user %s refused: primary GID %d is outside the replicated range", u.Name, u.GID)
			continue
		case u.Shadow != "" && !shadowRe.MatchString(u.Shadow):
			problem("user %s refused: malformed password hash", u.Name)
			continue
		case seenName[u.Name] || seenUID[u.UID]:
			problem("user %s refused: sent twice (name or UID %d)", u.Name, u.UID)
			continue
		}
		if owner := localGIDName[u.GID]; accounts.SensitiveGroup(owner) {
			problem("user %s refused: primary GID %d is the privileged group %s here", u.Name, u.GID, owner)
			continue
		}
		if owner := payloadGIDName[u.GID]; accounts.SensitiveGroup(owner) {
			problem("user %s refused: primary GID %d is the privileged group %s on the primary", u.Name, u.GID, owner)
			continue
		}
		if cur, ok := pw[u.Name]; ok {
			if len(cur) < 3 || cur[2] != strconv.Itoa(u.UID) {
				here := "?"
				if len(cur) >= 3 {
					here = cur[2]
				}
				problem("user %s has UID %s here, %d on the primary", u.Name, here, u.UID)
				continue
			}
		} else if owner, taken := localUIDName[u.UID]; taken {
			problem("user %s refused: UID %d already belongs to %s here", u.Name, u.UID, owner)
			continue
		}
		seenName[u.Name], seenUID[u.UID] = true, true
		userUID[u.Name] = u.UID
		plan.users = append(plan.users, u)
	}

	// Membership: only replicated users, once each. A member the primary
	// removed (or never replicated) does not stay behind, and a name that
	// is not a replicated account — root, a system account, a comma
	// injection — never reaches gpasswd.
	for i := range plan.memberGroups {
		g := &plan.memberGroups[i]
		if len(g.Members) > maxMembers {
			problem("group %s: too many members, only the first %d are considered", g.Name, maxMembers)
			g.Members = g.Members[:maxMembers]
		}
		var members []string
		seen := map[string]bool{}
		dropped := 0
		for _, m := range g.Members {
			if _, ok := userUID[m]; !ok || seen[m] {
				dropped++
				continue
			}
			seen[m] = true
			members = append(members, m)
		}
		if dropped > 0 {
			problem("group %s: %d member(s) ignored (not replicated accounts)", g.Name, dropped)
		}
		g.Members = members
	}

	// Samba passwords: same filter as on export.
	var dropped int
	plan.smb, dropped = filterSMB(a.SMB, userUID)
	if dropped > 0 {
		problem("Samba passwords: %d line(s) ignored (not replicated accounts or malformed)", dropped)
	}
	return plan
}

// ImportAccounts recreates groups and users with the same IDs, password
// hashes and Samba passwords. Accounts with the same name but another ID are
// reported and left alone. The payload is validated by planImport first:
// out-of-range IDs, privileged groups and non-replicated members or Samba
// lines are refused and reported, never applied.
func ImportAccounts(a Accounts) []string {
	pw, gr := readColon("/etc/passwd"), readColon("/etc/group")
	plan := planImport(a, pw, gr)
	problems := plan.problems
	for _, g := range plan.createGroups {
		if _, err := sys.Run("groupadd", "-g", strconv.Itoa(g.GID), "--", g.Name); err != nil {
			problems = append(problems, "group "+g.Name+": "+err.Error())
		}
	}
	done := map[string]int{} // users actually present after this import
	for _, u := range plan.users {
		shell := "/usr/sbin/nologin"
		if u.Shell == "/bin/bash" {
			shell = "/bin/bash"
		}
		gecos := strings.NewReplacer(":", "", "\n", "", "\r", "", ",", "").Replace(u.Gecos)
		if _, ok := pw[u.Name]; ok {
			_, _ = sys.Run("usermod", "-c", gecos, "-s", shell, "--", u.Name)
		} else if _, err := sys.Run("useradd", "-M", "-u", strconv.Itoa(u.UID), "-g", strconv.Itoa(u.GID), "-s", shell, "-c", gecos, "--", u.Name); err != nil {
			problems = append(problems, "user "+u.Name+": "+err.Error())
			continue
		}
		done[u.Name] = u.UID
		if u.Shadow != "" {
			// chpasswd -e reads "name:hash" on stdin: the hash never shows in ps.
			if _, err := sys.RunInput(u.Name+":"+u.Shadow+"\n", "chpasswd", "-e"); err != nil {
				problems = append(problems, "password of "+u.Name+": "+err.Error())
			}
		}
	}
	// Membership is applied only to a group that now exists here with the
	// exact GID the primary sent (creation may have failed), and only for
	// users that were actually imported. An empty list clears the group:
	// removals on the primary replicate too.
	gr = readColon("/etc/group")
	for _, g := range plan.memberGroups {
		cur, ok := gr[g.Name]
		if !ok || len(cur) < 3 || cur[2] != strconv.Itoa(g.GID) {
			continue
		}
		var members []string
		for _, m := range g.Members {
			if _, ok := done[m]; ok {
				members = append(members, m)
			}
		}
		if _, err := sys.Run("gpasswd", "-M", strings.Join(members, ","), "--", g.Name); err != nil {
			problems = append(problems, "members of group "+g.Name+": "+err.Error())
		}
	}
	if smb, _ := filterSMB(plan.smb, done); smb != "" && sys.Has("pdbedit") {
		tmp, err := os.CreateTemp("", "strata-smb-")
		if err == nil {
			_ = tmp.Chmod(0o600)
			_, _ = tmp.WriteString(smb)
			tmp.Close()
			defer os.Remove(tmp.Name())
			if out, err := sys.Run("pdbedit", "-i", "smbpasswd:"+tmp.Name()); err != nil {
				problems = append(problems, "Samba passwords: "+lastLine(out+" "+err.Error()))
			}
		}
	}
	return problems
}
