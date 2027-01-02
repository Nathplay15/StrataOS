package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"strataos/internal/store"
)

// mcpStateServer is the MCP test server with the routes the state tools
// read from the store (the ones reading the hardware are left out: they
// answer 404, reported as not available), two accounts and their tokens.
func mcpStateServer(t *testing.T) (s *Server, url, bobTok, adminTok, adminMCPOnly string) {
	t.Helper()
	s, ts, bobTok := mcpServer(t)
	s.shareRoutes()
	s.userRoutes()
	s.backupRoutes()
	s.quotaRoutes()
	s.fileServiceRoutes()
	mcpStubRoutes(s)
	hash, _ := hashPassword("Secret-Pass-1")
	_ = s.store.Update(func(st *store.State) error {
		st.Settings.SMTPPassword = "smtp-secret-4242"
		st.Users = append(st.Users, &store.User{Username: "root1", Role: "admin", PasswordHash: hash})
		st.Shares = append(st.Shares,
			&store.Share{Name: "Public", Path: "/srv/strata/Public", SMB: true, Guest: true},
			&store.Share{Name: "Finance", Path: "/srv/strata/Finance", SMB: true, NFS: true, Permissions: map[string]string{"carol": "rw"}},
			&store.Share{Name: "Bobs", Path: "/srv/strata/Bobs", SMB: true, TimeMachine: true, Permissions: map[string]string{"bob": "rw"}},
		)
		st.Backups = append(st.Backups, &store.BackupTask{ID: "b1", Name: "Nightly offsite", Kind: "restic", DestType: "s3",
			Password: "repo-pass-4242", SecretKey: "s3-secret-4242", Cron: "0 2 * * *", Enabled: true,
			History: []store.ScheduleRun{{Status: "failed", Message: "repository unreachable"}, {Status: "success", Message: "older good run"}}})
		return nil
	})
	adminTok = createToken(t, s, "root1", []string{"mcp", "admin"}, 0)
	adminMCPOnly = createToken(t, s, "root1", []string{"mcp"}, 0)
	// A user with two-factor on: its secret must never come out.
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "carol", Role: "user", PasswordHash: hash, TOTPSecret: "JBSWY3DPEHPK3PXPTOTP", RecoveryCodes: []string{"$2a$recovery-hash"}})
		return nil
	})
	return s, ts.URL, bobTok, adminTok, adminMCPOnly
}

// mcpStubAnswers stand for the routes that read the hardware, the container
// engine or the system in the real server: administrator routes with the
// answers of a NAS rebuilding a RAID array and running an app.
var mcpStubAnswers = map[string]string{
	"/api/storage/raid":            `[{"name":"md0","device":"/dev/md0","label":"data","level":"raid5","size":3000000000000,"state":"clean, degraded, recovering","health":"rebuilding","raidDevices":4,"activeDevices":3,"failedDevices":0,"spareDevices":1,"syncAction":"recovery","syncProgress":42.5,"syncFinish":"37.2min","syncSpeed":"120000K/sec","members":[{"device":"/dev/sda1"}]}]`,
	"/api/storage/zfs":             `{"available":true,"pools":[{"name":"tank","health":"ONLINE","size":2000000000000,"alloc":500000000000,"free":1500000000000,"fragmentation":"3%","status":"raw zpool status text","scan":{"kind":"scrub","progress":12.5}}]}`,
	"/api/storage/disks":           `[{"name":"sda","path":"/dev/sda","model":"Red 4TB","serial":"S1","temperature":41,"healthy":true},{"name":"sdb","path":"/dev/sdb","model":"Old 2TB","serial":"S2","temperature":47,"healthy":false,"warnings":["12 reallocated sectors"]}]`,
	"/api/storage/ssd-wear":        `[{"device":"/dev/nvme0n1","model":"Fast SSD","kind":"nvme","caches":[{"kind":"lvm","name":"data/vol","mode":"writethrough","hitRatio":82.04}],"advice":[]}]`,
	"/api/storage/lvm":             `[]`,
	"/api/tiering":                 `{"enabled":false}`,
	"/api/apps":                    `{"apps":[{"id":"jellyfin","name":"Jellyfin media"}],"installed":{"jellyfin":"jellyfin"},"ports":{"jellyfin":"8096"},"urls":{},"exposure":{"jellyfin":{"mode":"local"}},"custom":[]}`,
	"/api/docker/stacks":           `[{"name":"jellyfin","status":"running","services":1,"running":1},{"name":"tools","status":"exited","services":2,"running":0}]`,
	"/api/docker/updates":          `{"available":1,"stacks":{"jellyfin":true},"containers":[]}`,
	"/api/store/builtin":           `[{"id":"photos","installed":true,"enabled":true},{"id":"music","installed":true,"enabled":false}]`,
	"/api/system/updates/auto":     `{"channel":"stable","strata":true,"security":true,"system":false,"containers":false}`,
	"/api/system/updates":          `[{"package":"openssl","current":"3.0.1","new":"3.0.2"}]`,
	"/api/security/advisor":        `{"score":80,"items":[{"id":"ssh","severity":"high","title":"SSH accepts passwords"},{"id":"i","severity":"info","title":"fine"}],"stateKey":"k"}`,
	"/api/guard":                   `{"blocks":[{"ip":"192.0.2.66","service":"web"}],"myIp":"192.0.2.9"}`,
	"/api/system/certificates":     `{"certificates":[{"source":"self-signed","subject":"nas","active":true,"notAfter":"2030-01-01T00:00:00Z"}]}`,
	"/api/ups":                     `{"installed":true,"config":{"mode":"usb","remotePassword":"ups-secret-4242"},"status":{"status":"OL","charge":100}}`,
	"/api/vms":                     `{"installed":true,"vms":[{"name":"win","state":"running"},{"name":"test","state":"shut off"}]}`,
	"/api/lxc":                     `{"installed":false,"containers":[]}`,
	"/api/s3":                      `{"enabled":true,"running":true,"buckets":[{"name":"b"}]}`,
	"/api/iscsi":                   `{"enabled":false,"targets":[]}`,
	"/api/schedules":               `[{"name":"Snapshots Finance","enabled":true,"history":[{"status":"failed","message":"dataset busy"},{"status":"success","message":"run 2"},{"status":"success","message":"run 3"},{"status":"success","message":"run 4"},{"status":"success","message":"run 5"},{"status":"success","message":"oldest run"}]}]`,
	"/api/hardware":                `{"fanProfile":"bios","sensors":[]}`,
	"/api/energy":                  `{"watts":31}`,
	"/api/mediaservers":            `[]`,
	"/api/media/dlna":              `{"enabled":false}`,
	"/api/protection":              `{"rule":{"copies":2}}`,
	"/api/cloudsync":               `[]`,
	"/api/syncthing":               `{"installed":false}`,
	"/api/ha":                      `{"installed":false}`,
	"/api/system/network/wifi":     `{"networks":[{"ssid":"home","psk":"wifi-secret-4242"}]}`,
	"/api/system/network/firewall": `{"enabled":true}`,
	"/api/vpn":                     `{"enabled":true,"peers":[{"name":"phone","publicKey":"pub","privateKey":"vpn-secret-4242"}]}`,
	"/api/remote/tunnel":           `{"running":true,"token":"tunnel-secret-4242"}`,
	"/api/remote/tailscale":        `{"installed":false}`,
	"/api/remote/domains":          `{"domains":[]}`,
	"/api/security/2fa-policy":     `{"required":false}`,
	"/api/ransomware":              `{"enabled":true}`,
	"/api/antivirus":               `{"installed":false}`,
	"/api/logins":                  `[]`,
	"/api/shares/sessions":         `[]`,
}

func mcpStubRoutes(s *Server) {
	have := map[string]bool{}
	for _, r := range s.recorded {
		have[r.Path] = true
	}
	for p, body := range mcpStubAnswers {
		if have[p] {
			continue
		}
		var v any
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			panic(p + ": " + err.Error())
		}
		// As the real routes that read with the request's context (Docker,
		// commands): nothing from a cancelled one (found by the e2e of 0.27,
		// a running app shown as stopped).
		s.admin("GET "+p, func(r *http.Request) (any, error) { return v, r.Context().Err() })
	}
	if !have["/api/cinema"] {
		s.user("GET /api/cinema", func(r *http.Request) (any, error) {
			return map[string]any{"items": []any{map[string]any{"kind": "movie"}, map[string]any{"kind": "movie"}, map[string]any{"kind": "series"}}}, nil
		})
	}
}

func callText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("%s: empty result", name)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func TestMCPOverviewAdmin(t *testing.T) {
	_, url, _, adminTok, _ := mcpStateServer(t)
	txt, isErr := callText(t, mcpClient(t, url, adminTok), "nas_overview", nil)
	if isErr {
		t.Fatalf("overview: %s", txt)
	}
	var ov map[string]any
	if err := json.Unmarshal([]byte(txt), &ov); err != nil {
		t.Fatalf("not JSON: %v\n%.300s", err, txt)
	}
	if !jb(jm(ov["access"])["administrator"]) {
		t.Fatalf("an admin-scope token of an administrator acts as one: %v", ov["access"])
	}
	for _, want := range []string{`"Finance"`, `"Public"`, `"Bobs"`, `"Time Machine"`, `"NFS"`, "Nightly offsite", "repository unreachable", `"hostname"`, `"fileServices"`,
		// RAID rebuild, pool scrub, SSD cache, disks needing attention.
		`"action": "recovery"`, `"progressPercent": 42.5`, `"timeLeft": "37.2min"`, `"3 of 4 active"`, `"kind": "scrub"`, `"mode": "writethrough"`, `"hitRatioPercent": 82`, "sdb (Old 2TB): SMART test failed; 12 reallocated sectors", "sdb 47 °C",
		// Apps, updates, security, UPS, VMs, schedules.
		`"app": "Jellyfin media"`, `"containers": "1 of 1 running"`, `"updateAvailable": true`, "tools (compose project)", `"photos"`, `"music"`, `"channel": "stable"`,
		"high: SSH accepts passwords", `"blockedAddresses": 1`, `"mode": "usb"`, "win (running)", "Snapshots Finance: dataset busy"} {
		if !strings.Contains(txt, want) {
			t.Errorf("overview lacks %s:\n%s", want, txt)
		}
	}
	for _, secret := range []string{"repo-pass-4242", "s3-secret-4242", "JBSWY3DP", "recovery-hash", "ups-secret-4242"} {
		if strings.Contains(txt, secret) {
			t.Errorf("overview leaks %s", secret)
		}
	}
	if strings.Contains(txt, "SSD accepts") || strings.Contains(txt, "info: fine") {
		t.Error("info findings are noise in the overview")
	}
}

// Every domain tool masks the credentials an answer could carry.
func TestMCPDomainToolsRedact(t *testing.T) {
	_, url, _, adminTok, _ := mcpStateServer(t)
	admin := mcpClient(t, url, adminTok)
	for tool, want := range map[string]string{
		"network_status":  "tunnel",
		"hardware_status": "usb",
		"get_settings":    "smtp",
		"storage_status":  "rebuilding",
		"list_apps":       "Jellyfin media",
		"updates_status":  "stable",
		"security_status": "SSH accepts passwords",
		"data_protection": "dataset busy",
		"media_status":    "series",
		"disk_health":     "reallocated",
	} {
		txt, isErr := callText(t, admin, tool, nil)
		if isErr || !strings.Contains(strings.ToLower(txt), strings.ToLower(want)) {
			t.Errorf("%s: %v, %q missing:\n%.600s", tool, isErr, want, txt)
		}
		if strings.Contains(txt, "-4242") {
			t.Errorf("%s leaks a secret:\n%s", tool, txt)
		}
	}
	// Histories are newest first: the latest runs are the ones kept.
	if txt, _ := callText(t, admin, "data_protection", nil); !strings.Contains(txt, "dataset busy") || strings.Contains(txt, "oldest run") {
		t.Errorf("data_protection must keep the latest runs:\n%s", txt)
	}
	// Filters.
	txt, _ := callText(t, admin, "storage_status", map[string]any{"name": "tank"})
	if !strings.Contains(txt, `"tank"`) || strings.Contains(txt, `"md0"`) || strings.Contains(txt, "raw zpool status") {
		t.Errorf("storage_status filtered on tank:\n%s", txt)
	}
	txt, _ = callText(t, admin, "list_apps", map[string]any{"name": "tools"})
	if !strings.Contains(txt, "tools (compose project)") || strings.Contains(txt, "Jellyfin") {
		t.Errorf("list_apps filtered:\n%s", txt)
	}
}

// A regular user's token (and an administrator's token without the admin
// scope) gets the user's view: its shares only, and the administrator
// sections reported as not available, not guessed.
func TestMCPOverviewRegularUser(t *testing.T) {
	_, url, bobTok, _, adminMCPOnly := mcpStateServer(t)
	for who, tok := range map[string]string{"bob": bobTok, "admin without admin scope": adminMCPOnly} {
		txt, isErr := callText(t, mcpClient(t, url, tok), "nas_overview", nil)
		if isErr {
			t.Fatalf("%s: %s", who, txt)
		}
		var ov map[string]any
		_ = json.Unmarshal([]byte(txt), &ov)
		if jb(jm(ov["access"])["administrator"]) {
			t.Fatalf("%s acts as an administrator", who)
		}
		na := jm(ov["notAvailable"])
		if !strings.Contains(js(na["backups"]), "administrator only") || !strings.Contains(js(na["storage.raid"]), "administrator only") {
			t.Fatalf("%s: admin sections must be listed as not available: %v", who, na)
		}
		if strings.Contains(txt, "Nightly offsite") {
			t.Fatalf("%s sees the backups", who)
		}
		if who == "bob" {
			if strings.Contains(txt, `"Finance"`) || !strings.Contains(txt, `"Bobs"`) || !strings.Contains(txt, `"Public"`) {
				t.Fatalf("bob must see his and the guest shares only:\n%s", txt)
			}
		}
	}
}

func TestMCPStateToolsAdminOnly(t *testing.T) {
	_, url, bobTok, adminTok, _ := mcpStateServer(t)
	bob := mcpClient(t, url, bobTok)
	for _, tool := range []string{"list_services", "network_status", "updates_status", "security_status", "hardware_status", "get_settings", "read_system_logs", "list_apps", "data_protection", "disk_health"} {
		txt, isErr := callText(t, bob, tool, nil)
		if !isErr || !strings.Contains(txt, "dministrator") {
			t.Errorf("%s for a regular user: %v %.200s", tool, isErr, txt)
		}
	}
	// Half-user tools answer with what the user may read.
	txt, isErr := callText(t, bob, "list_shares", nil)
	if isErr || strings.Contains(txt, "Finance") || !strings.Contains(txt, "Bobs") || !strings.Contains(txt, "fileServices") {
		t.Fatalf("list_shares for bob: %s", txt)
	}
	txt, isErr = callText(t, bob, "users_and_groups", map[string]any{"name": "carol"})
	if isErr || strings.Contains(txt, "carol\"") && strings.Contains(txt, "role") {
		t.Fatalf("users_and_groups for bob: %s", txt)
	}

	admin := mcpClient(t, url, adminTok)
	txt, isErr = callText(t, admin, "list_shares", map[string]any{"name": "fin"})
	if isErr || !strings.Contains(txt, "Finance") || strings.Contains(txt, "Bobs") {
		t.Fatalf("list_shares filtered: %s", txt)
	}
	txt, isErr = callText(t, admin, "users_and_groups", nil)
	if isErr || !strings.Contains(txt, "carol") {
		t.Fatalf("users_and_groups for the admin: %s", txt)
	}
	for _, secret := range []string{"JBSWY3DP", "recovery-hash", "$2a$", "$argon"} {
		if strings.Contains(txt, secret) {
			t.Fatalf("users_and_groups leaks %s", secret)
		}
	}
	txt, isErr = callText(t, admin, "list_backups", nil)
	if isErr || strings.Contains(txt, "repo-pass-4242") || strings.Contains(txt, "s3-secret-4242") || !strings.Contains(txt, "Nightly offsite") {
		t.Fatalf("list_backups: %s", txt)
	}
}

func TestMCPStateToolsListed(t *testing.T) {
	_, url, bobTok, _, _ := mcpStateServer(t)
	cs := mcpClient(t, url, bobTok)
	if ins := cs.InitializeResult().Instructions; !strings.Contains(ins, "nas_overview") {
		t.Fatalf("instructions: %q", ins)
	}
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*mcp.Tool{}
	for _, tl := range list.Tools {
		got[tl.Name] = tl
	}
	for _, name := range []string{"nas_overview", "storage_status", "disk_health", "list_shares", "users_and_groups", "list_services", "network_status", "list_apps", "updates_status", "list_tasks", "data_protection", "hardware_status", "media_status", "security_status", "read_system_logs", "get_settings"} {
		tl := got[name]
		if tl == nil {
			t.Errorf("%s not exposed", name)
			continue
		}
		if tl.Annotations == nil || !tl.Annotations.ReadOnlyHint {
			t.Errorf("%s is not marked read-only", name)
		}
	}
	for _, name := range []string{"app_action", "run_backup", "start_scrub", "check_updates"} {
		if tl := got[name]; tl == nil || !strings.Contains(tl.Description, "approval") {
			t.Errorf("write tool %s missing or not gated", name)
		}
	}
}

func TestMCPRedact(t *testing.T) {
	var v any
	_ = json.Unmarshal([]byte(`{
		"name": "nas", "password": "p4ss", "secretKey": "sk", "tokens": 3, "hasPassword": true,
		"passwordPolicy": {"minLength": 10}, "wifi": [{"ssid": "home", "psk": "wifi-pass"}],
		"vpn": {"privateKey": "priv", "publicKey": "pub", "presharedKey": "psk2"},
		"note": "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----",
		"list": ["stt_0123456789abcdef", "plain"], "secrets": {"key": "v"}, "emptySecret": "",
		"key": "The volume {0} is full", "tokenExpires": "2027-01-01", "totpSecret": "JBSW",
		"vaultToken": "vt", "sshPassword": "x", "accessKey": "AKIA", "authKey": "tskey-abc"
	}`), &v)
	m := mcpRedact(v).(map[string]any)
	b, _ := json.Marshal(m)
	out := string(b)
	for _, leak := range []string{"p4ss", `"sk"`, "wifi-pass", "priv\"", "psk2", "OPENSSH", "stt_0123", `"v"`, "JBSW", `"vt"`, "AKIA", "tskey"} {
		if strings.Contains(out, leak) {
			t.Errorf("leaks %s: %s", leak, out)
		}
	}
	for _, keep := range []string{`"tokens":3`, `"hasPassword":true`, `"minLength":10`, `"publicKey":"pub"`, `"ssid":"home"`, `"plain"`, `"key":"The volume {0} is full"`, `"tokenExpires":"2027-01-01"`, `"emptySecret":""`} {
		if !strings.Contains(out, keep) {
			t.Errorf("lost %s: %s", keep, out)
		}
	}
}

func TestMCPTrim(t *testing.T) {
	list := make([]any, 150)
	for i := range list {
		list[i] = map[string]any{"i": float64(i), "empty": "", "nil": nil, "zero": "0001-01-01T00:00:00Z", "flag": false, "log": "x"}
	}
	got := mcpTrim(map[string]any{"l": list, "text": strings.Repeat("é", 1000), "drop": map[string]any{}}, mcpTrimOpts{drop: mcpDrop("log")}).(map[string]any)
	l := got["l"].([]any)
	if len(l) != 101 || !strings.Contains(l[100].(string), "50 more") {
		t.Fatalf("list cap: %d %v", len(l), l[100])
	}
	first := l[0].(map[string]any)
	if _, ok := first["empty"]; ok || first["nil"] != nil || first["zero"] != nil || first["log"] != nil {
		t.Fatalf("noise kept: %v", first)
	}
	if first["flag"] != false {
		t.Fatalf("a false flag is information: %v", first)
	}
	if txt := got["text"].(string); len(txt) > 900 || !strings.Contains(txt, "more characters") {
		t.Fatalf("text clip: %d", len(txt))
	}
	if _, ok := got["drop"]; ok {
		t.Fatal("empty map kept")
	}
}

func TestMCPCheckWriteNewTools(t *testing.T) {
	for _, c := range []struct {
		tool string
		in   mcpWriteIn
		ok   bool
		act  string
	}{
		{"app_action", mcpWriteIn{ID: "jellyfin", Action: "start"}, true, "up"},
		{"app_action", mcpWriteIn{ID: "jellyfin", Action: "restart"}, true, "restart"},
		{"app_action", mcpWriteIn{ID: "jellyfin", Action: "down"}, false, ""},
		{"app_action", mcpWriteIn{ID: "jellyfin", Action: "update"}, false, ""},
		{"app_action", mcpWriteIn{ID: "../x", Action: "stop"}, false, ""},
		{"app_action", mcpWriteIn{ID: "Web/App", Action: "stop"}, false, ""},
		{"run_backup", mcpWriteIn{ID: "b1"}, true, ""},
		{"run_backup", mcpWriteIn{ID: "b1/../x"}, false, ""},
		{"start_scrub", mcpWriteIn{TargetKind: "zfs", Target: "tank"}, true, ""},
		{"start_scrub", mcpWriteIn{TargetKind: "raid", Target: "md0"}, true, ""},
		{"start_scrub", mcpWriteIn{TargetKind: "btrfs", Target: "data"}, true, ""},
		{"start_scrub", mcpWriteIn{TargetKind: "lvm", Target: "vg"}, false, ""},
		{"start_scrub", mcpWriteIn{TargetKind: "zfs", Target: "tank/../x"}, false, ""},
		{"check_updates", mcpWriteIn{Path: "/ignored"}, true, ""},
	} {
		got, err := mcpCheckWrite(c.tool, c.in)
		if (err == nil) != c.ok || (c.ok && got.Action != c.act) {
			t.Errorf("%s %+v: %+v %v", c.tool, c.in, got, err)
		}
		if c.tool == "check_updates" && got.Path != "" {
			t.Errorf("check_updates keeps arguments: %+v", got)
		}
	}
}

// The new write tools go through the same approval: the request names the
// backup the person approves.
func TestMCPRunBackupNeedsApproval(t *testing.T) {
	s, url, _, _, _ := mcpStateServer(t)
	wtok := createToken(t, s, "root1", []string{"mcp", "admin"}, 0)
	txt, isErr := callText(t, mcpClient(t, url, wtok), "run_backup", map[string]any{"id": "b1"})
	if isErr || !strings.Contains(txt, "APPROVAL REQUIRED") || !strings.Contains(txt, "Nightly offsite") {
		t.Fatalf("run_backup: %s", txt)
	}
	// Without the write scope it does not even file a request.
	txt, isErr = callText(t, mcpClient(t, url, createToken(t, s, "root1", []string{"mcp"}, 0)), "run_backup", map[string]any{"id": "b1"})
	if !isErr || !strings.Contains(txt, "write scope") {
		t.Fatalf("run_backup without write: %s", txt)
	}
}
