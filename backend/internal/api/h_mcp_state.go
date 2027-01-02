package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// This file gives MCP clients the whole state of the NAS: nas_overview, one
// compact summary meant to be the first call, and one read tool per domain
// for the details. Every tool reads the same API routes as the web
// interface through apiCall, so the token's scopes, the administrator-only
// routes, the per-user filtering and the audit stay exactly those of the
// interface. The answers are then trimmed (empty and noisy fields) and
// passed through mcpRedact, which masks anything that looks like a secret.

// mcpInstructions is sent to the clients when they connect.
const mcpInstructions = `This is a StrataOS NAS. Call nas_overview first: one compact summary of its health, storage (RAID, pools, rebuilds, SSD caches, disks), shares and protocols, services, apps, updates, running tasks, backups, security and alerts. Then use the focused tools (storage_status, disk_health, list_shares, users_and_groups, list_services, network_status, list_apps, updates_status, list_tasks, data_protection, hardware_status, media_status, security_status, read_system_logs, get_settings…) for details, with their optional filters. Many details are for administrators only: they need an API token of an administrator account with the admin scope; with another token those sections are reported as not available, never guessed.`

// mcpFetchTimeout bounds one API read of a state tool (SMART, apt and the
// container engine can be slow; a stuck one must not hold the answer).
const mcpFetchTimeout = 20 * time.Second

// mcpRes is the answer of one in-process API read.
type mcpRes struct {
	Status int
	Out    any
}

func (m mcpRes) ok() bool { return m.Status/100 == 2 }

// reason explains a failed read in a few words.
func (m mcpRes) reason() string {
	switch {
	case m.Status == http.StatusForbidden:
		return "administrator only (needs an administrator's token with the admin scope)"
	case m.Status == http.StatusNotFound:
		return "not available on this NAS"
	case m.Status == http.StatusGatewayTimeout:
		return "timed out"
	}
	msg := ""
	if mm := jm(m.Out); mm != nil {
		msg = js(mm["error"])
	} else if s, ok := m.Out.(string); ok {
		msg = s
	}
	if msg == "" {
		msg = http.StatusText(m.Status)
	}
	return fmt.Sprintf("failed (%d): %s", m.Status, mcpClip(msg, 200))
}

// mcpFetch reads several API routes at once as the caller.
func (s *Server) mcpFetch(r *http.Request, paths ...string) map[string]mcpRes {
	out := make(map[string]mcpRes, len(paths))
	var mu sync.Mutex
	var wg sync.WaitGroup
	// What does not answer in time is given up, not left running.
	ctx, cancel := context.WithTimeout(r.Context(), mcpFetchTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	asked := map[string]bool{}
	for _, p := range paths {
		if asked[p] {
			continue
		}
		asked[p] = true
		wg.Add(1)
		go func(p string) {
			defer wg.Done()
			ch := make(chan mcpRes, 1)
			go func() {
				defer func() {
					if e := recover(); e != nil {
						ch <- mcpRes{Status: http.StatusInternalServerError, Out: fmt.Sprint(e)}
					}
				}()
				st, o := s.apiCall(r, http.MethodGet, p, nil)
				ch <- mcpRes{Status: st, Out: o}
			}()
			var res mcpRes
			select {
			case res = <-ch:
			case <-time.After(mcpFetchTimeout):
				res = mcpRes{Status: http.StatusGatewayTimeout, Out: "timed out"}
			}
			mu.Lock()
			out[p] = res
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	return out
}

// ---- Redaction and trimming ----

// mcpSecretKeyRe matches the field names holding credentials (compared
// lower case, without separators).
var mcpSecretKeyRe = regexp.MustCompile(`password|passwd|passphrase|secret|token|privatekey|privkey|presharedkey|psk$|wifikey|apikey|accesskey|authkey|licensekey|encryptionkey|credential|recoverycode|totp|^otp|cookie|^hash$|bearer|signingkey|webhook|(oauth|chatgpt)(access|refresh)`)

// mcpNotSecretRe: the fields about a credential that are no credential
// (a password policy, when a token expires, how many keys…).
var mcpNotSecretRe = regexp.MustCompile(`(policy|changed|changedat|expires|expiresat|expiry|age|days|required|minlength|length|scopes|count|enabled|set|ready|mode|kind|type|source)$`)

// mcpSecretValueRe matches values that are credentials whatever their field.
var mcpSecretValueRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----|^stt_[A-Za-z0-9]|^(ghp|gho|github_pat|glpat|xox[bpa])[-_][A-Za-z0-9]|^sk-[A-Za-z0-9-]{16,}|^tskey-|^cfm_[0-9a-f]`)

const mcpRedacted = "[redacted]"

// mcpSecretKey reports whether a field name designates a credential. Counts
// and flags ("tokens": 2, "hasPassword": true) are not values and stay.
func mcpSecretKey(k string) bool {
	n := strings.Map(func(c rune) rune {
		if c >= 'A' && c <= 'Z' {
			return c + 32
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			return c
		}
		return -1
	}, k)
	return mcpSecretKeyRe.MatchString(n) && !mcpNotSecretRe.MatchString(n)
}

// mcpRedact masks the credentials of a decoded JSON value, in place.
func mcpRedact(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if mcpSecretKey(k) {
				switch ev := e.(type) {
				case string:
					if ev != "" {
						x[k] = mcpRedacted
					}
				case map[string]any, []any:
					if mcpNonEmpty(ev) {
						x[k] = mcpRedacted
					}
				default:
					// numbers, flags: kept (counts, "has a password")
				}
				continue
			}
			x[k] = mcpRedact(e)
		}
		return x
	case []any:
		for i := range x {
			x[i] = mcpRedact(x[i])
		}
		return x
	case string:
		if mcpSecretValueRe.MatchString(x) {
			return mcpRedacted
		}
		return x
	}
	return v
}

func mcpNonEmpty(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		return len(x) > 0
	case []any:
		return len(x) > 0
	}
	return v != nil
}

// mcpTrimOpts says what mcpTrim removes.
type mcpTrimOpts struct {
	drop     map[string]bool // field names left out everywhere
	maxList  int             // items kept per list (0: 100)
	maxText  int             // characters kept per text (0: 800)
	maxDepth int             // nesting kept (0: 8)
}

func mcpDrop(keys ...string) map[string]bool {
	m := map[string]bool{}
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// mcpTrim removes what only costs context: null and empty values, zero
// dates, the fields of o.drop; long lists and texts are cut with a note.
func mcpTrim(v any, o mcpTrimOpts) any {
	if o.maxList == 0 {
		o.maxList = 100
	}
	if o.maxText == 0 {
		o.maxText = 800
	}
	if o.maxDepth == 0 {
		o.maxDepth = 8
	}
	return mcpTrimAt(v, o, 0)
}

func mcpTrimAt(v any, o mcpTrimOpts, depth int) any {
	switch x := v.(type) {
	case map[string]any:
		if depth >= o.maxDepth {
			return fmt.Sprintf("{%d fields}", len(x))
		}
		out := make(map[string]any, len(x))
		for k, e := range x {
			if o.drop[k] {
				continue
			}
			t := mcpTrimAt(e, o, depth+1)
			if mcpEmpty(t) {
				continue
			}
			out[k] = t
		}
		return out
	case []any:
		if depth >= o.maxDepth {
			return fmt.Sprintf("[%d items]", len(x))
		}
		n := min(len(x), o.maxList)
		out := make([]any, 0, n+1)
		for _, e := range x[:n] {
			out = append(out, mcpTrimAt(e, o, depth+1))
		}
		if len(x) > n {
			out = append(out, fmt.Sprintf("… %d more not shown", len(x)-n))
		}
		return out
	case string:
		return mcpClip(x, o.maxText)
	}
	return v
}

func mcpEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == "" || strings.HasPrefix(x, "0001-01-01T00:00:00")
	case map[string]any:
		return len(x) == 0
	case []any:
		return len(x) == 0
	}
	return false
}

// mcpClip cuts a text to n characters.
func mcpClip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut] + fmt.Sprintf("… (%d more characters)", len(s)-cut)
}

// mcpClean redacts then trims a decoded API answer.
func mcpClean(v any, o mcpTrimOpts) any {
	return mcpTrim(mcpRedact(v), o)
}

// ---- Small JSON accessors ----

func jm(v any) map[string]any { m, _ := v.(map[string]any); return m }
func ja(v any) []any          { a, _ := v.([]any); return a }
func js(v any) string         { s, _ := v.(string); return s }
func jf(v any) float64        { f, _ := v.(float64); return f }
func jb(v any) bool           { b, _ := v.(bool); return b }

// jlist returns a list, whether the answer is the list itself or holds it
// under key.
func jlist(v any, key string) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return ja(jm(v)[key])
}

// mcpBytes writes a size for people ("1.8 TB").
func mcpBytes(b float64) string {
	if b <= 0 {
		return "0 B"
	}
	units := []string{"B", "kB", "MB", "GB", "TB", "PB"}
	i := 0
	for b >= 1000 && i < len(units)-1 {
		b /= 1000
		i++
	}
	if i == 0 || b >= 100 {
		return fmt.Sprintf("%.0f %s", b, units[i])
	}
	return fmt.Sprintf("%.1f %s", b, units[i])
}

func mcpDuration(sec float64) string {
	d := time.Duration(sec) * time.Second
	days := int(d.Hours()) / 24
	h := int(d.Hours()) % 24
	m := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%dd %dh", days, h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

// mcpKeyText fills an English server text ({0}, {1}… are args).
func mcpKeyText(key string, args []any) string {
	for i, a := range args {
		key = strings.ReplaceAll(key, fmt.Sprintf("{%d}", i), fmt.Sprint(a))
	}
	return key
}

func mcpPct(used, total float64) float64 {
	if total <= 0 {
		return 0
	}
	return math.Round(used/total*1000) / 10
}

// mcpMatch reports whether an item of a list matches a name filter (case
// insensitive, on its usual name fields).
func mcpMatch(item any, name string) bool {
	if name == "" {
		return true
	}
	name = strings.ToLower(strings.TrimSpace(name))
	m := jm(item)
	for _, k := range []string{"name", "label", "id", "device", "path", "unit", "mountPoint", "username", "user", "stack", "app", "pool", "vg", "title", "type", "serial", "model"} {
		v := strings.ToLower(js(m[k]))
		if v == "" {
			continue
		}
		if v == name || strings.TrimPrefix(v, "/dev/") == strings.TrimPrefix(name, "/dev/") || strings.Contains(v, name) {
			return true
		}
	}
	return false
}

func mcpFilter(list []any, name string) []any {
	if name == "" {
		return list
	}
	out := []any{}
	for _, x := range list {
		if mcpMatch(x, name) {
			out = append(out, x)
		}
	}
	return out
}

// ---- nas_overview ----

// mcpOverviewPaths are the routes the overview reads; the administrator
// ones answer 403 to another token and are then listed as not available.
var mcpOverviewPaths = []string{
	"/api/system/info", "/api/system/overview", "/api/shares", "/api/jobs", "/api/notifications",
	"/api/storage/raid", "/api/storage/zfs", "/api/storage/disks", "/api/storage/ssd-wear",
	"/api/fileservices", "/api/system/services", "/api/apps", "/api/docker/stacks", "/api/store/builtin",
	"/api/docker/updates", "/api/system/updates/strata", "/api/system/updates/auto", "/api/backups",
	"/api/security/advisor", "/api/guard", "/api/system/certificates", "/api/ups", "/api/vms", "/api/lxc",
	"/api/s3", "/api/iscsi", "/api/schedules",
}

func (s *Server) mcpOverview(r *http.Request) map[string]any {
	res := s.mcpFetch(r, mcpOverviewPaths...)
	get := func(p string) any {
		if x := res[p]; x.ok() {
			return x.Out
		}
		return nil
	}
	unavailable := map[string]string{}
	need := func(section string, paths ...string) bool {
		for _, p := range paths {
			if !res[p].ok() {
				unavailable[section] = res[p].reason()
				return false
			}
		}
		return true
	}
	out := map[string]any{}
	admin := isAdmin(r)
	out["access"] = map[string]any{"user": userOf(r), "administrator": admin}
	if !admin {
		jm(out["access"])["note"] = "This token acts as a regular user: the sections for administrators are not available. An administrator's API token with the admin scope sees the whole NAS."
	}

	// NAS itself.
	if need("nas", "/api/system/info") {
		in := jm(get("/api/system/info"))
		nas := map[string]any{
			"hostname": in["hostname"], "version": in["version"], "os": in["os"],
			"uptime": mcpDuration(jf(in["uptime"])), "load": in["load"], "cpu": in["cpuModel"], "cores": in["cores"],
			"memory":     mcpBytes(jf(in["memTotal"])),
			"systemDisk": fmt.Sprintf("%s free of %s", mcpBytes(jf(in["rootFree"])), mcpBytes(jf(in["rootTotal"]))),
		}
		if p := strings.TrimSpace(js(in["vendor"]) + " " + js(in["product"])); p != "" {
			nas["hardware"] = p
		}
		hottest := 0.0
		for _, t := range ja(in["temps"]) {
			hottest = math.Max(hottest, jf(jm(t)["value"]))
		}
		if hottest > 0 {
			nas["hottestSensor"] = fmt.Sprintf("%.0f °C", hottest)
		}
		out["nas"] = nas
	}

	// Dashboard status and alerts.
	if need("status", "/api/system/overview") {
		ov := jm(get("/api/system/overview"))
		st := jm(ov["status"])
		status := map[string]any{"level": st["level"]}
		var items, notes []string
		for _, it := range ja(st["items"]) {
			m := jm(it)
			t := mcpKeyText(js(m["key"]), ja(m["args"]))
			if jb(m["known"]) {
				t += " (known, reminders off)"
			}
			items = append(items, js(m["level"])+": "+t)
		}
		for _, it := range ja(st["notes"]) {
			m := jm(it)
			notes = append(notes, mcpKeyText(js(m["key"]), ja(m["args"])))
		}
		if len(items) > 0 {
			status["toLookAt"] = items
		}
		if len(notes) > 0 {
			status["inProgress"] = notes
		}
		if sp := jm(st["space"]); jf(sp["total"]) > 0 {
			status["dataSpace"] = fmt.Sprintf("%s free of %s", mcpBytes(jf(sp["free"])), mcpBytes(jf(sp["total"])))
		}
		if u := js(st["updates"]); u != "" {
			status["updates"] = u
		}
		if rm := ja(st["remote"]); len(rm) > 0 {
			status["remoteAccess"] = rm
		}
		if pr := jm(st["protection"]); pr != nil {
			status["protection"] = mcpClean(pr, mcpTrimOpts{})
		}
		out["status"] = status
		alerts := []string{}
		for _, a := range ja(ov["alerts"]) {
			m := jm(a)
			t := js(m["level"]) + ": " + js(m["message"])
			if jb(m["known"]) {
				t += " (known)"
			}
			alerts = append(alerts, t)
		}
		out["alerts"] = mcpOr(alerts)
		cnt := jm(ov["containers"])
		out["counts"] = map[string]any{"disks": ov["disks"], "raidArrays": ov["raids"], "zfsPools": ov["pools"], "users": ov["users"], "shares": ov["shares"],
			"containersRunning": cnt["running"], "containersTotal": cnt["total"]}
	}

	// Storage.
	storage := map[string]any{}
	if ov := jm(get("/api/system/overview")); ov != nil {
		vols := []any{}
		for _, v := range ja(ov["volumes"]) {
			m := jm(v)
			e := map[string]any{"name": m["name"], "kind": m["kind"], "health": m["health"], "mount": m["mountPoint"]}
			if t := jf(m["total"]); t > 0 {
				e["size"] = mcpBytes(t)
				e["used"] = mcpBytes(jf(m["used"]))
				e["usedPercent"] = mcpPct(jf(m["used"]), t)
			}
			if jb(m["usb"]) {
				e["usb"] = true
			}
			vols = append(vols, e)
		}
		storage["volumes"] = vols
	}
	if need("storage.raid", "/api/storage/raid") {
		arrays := []any{}
		for _, a := range jlist(get("/api/storage/raid"), "") {
			m := jm(a)
			e := map[string]any{"name": m["name"], "level": m["level"], "health": m["health"], "state": m["state"], "size": mcpBytes(jf(m["size"])),
				"devices": fmt.Sprintf("%.0f of %.0f active", jf(m["activeDevices"]), jf(m["raidDevices"]))}
			if l := js(m["label"]); l != "" {
				e["label"] = l
			}
			if f := jf(m["failedDevices"]); f > 0 {
				e["failedDevices"] = f
			}
			if sp := jf(m["spareDevices"]); sp > 0 {
				e["spares"] = sp
			}
			if act := js(m["syncAction"]); act != "" {
				sync := map[string]any{"action": act, "progressPercent": m["syncProgress"]}
				if jb(m["initialSync"]) {
					sync["initialSync"] = true
				}
				if f := js(m["syncFinish"]); f != "" {
					sync["timeLeft"] = f
				}
				if sp := js(m["syncSpeed"]); sp != "" {
					sync["speed"] = sp
				}
				e["sync"] = sync
			}
			if u := js(m["usedBy"]); u != "" {
				e["usedBy"] = u
			}
			arrays = append(arrays, e)
		}
		storage["raidArrays"] = mcpOr(arrays)
	}
	if need("storage.zfs", "/api/storage/zfs") {
		z := jm(get("/api/storage/zfs"))
		pools := []any{}
		for _, p := range ja(z["pools"]) {
			m := jm(p)
			e := map[string]any{"name": m["name"], "health": m["health"], "size": mcpBytes(jf(m["size"])), "used": mcpBytes(jf(m["alloc"])),
				"usedPercent": mcpPct(jf(m["alloc"]), jf(m["size"])), "fragmentation": m["fragmentation"]}
			if sc := jm(m["scan"]); sc != nil {
				e["scan"] = mcpClean(sc, mcpTrimOpts{})
			}
			if pr := ja(m["problems"]); len(pr) > 0 {
				e["problems"] = mcpClean(pr, mcpTrimOpts{})
			}
			pools = append(pools, e)
		}
		if jb(z["broken"]) {
			storage["zfsBroken"] = true
		}
		storage["zfsPools"] = mcpOr(pools)
	}
	if need("storage.ssdCaches", "/api/storage/ssd-wear") {
		caches := []any{}
		for _, d := range jlist(get("/api/storage/ssd-wear"), "") {
			m := jm(d)
			for _, c := range ja(m["caches"]) {
				cm := jm(c)
				e := map[string]any{"ssd": m["device"], "kind": cm["kind"], "for": cm["name"], "mode": cm["mode"]}
				if hr := jf(cm["hitRatio"]); hr >= 0 && cm["hitRatio"] != nil {
					e["hitRatioPercent"] = math.Round(hr*10) / 10
				}
				caches = append(caches, e)
			}
		}
		storage["ssdCaches"] = mcpOr(caches)
	}
	if need("storage.disks", "/api/storage/disks") {
		disks := jlist(get("/api/storage/disks"), "")
		sum := map[string]any{"count": len(disks)}
		var attention []string
		hottest, hotName := 0.0, ""
		for _, d := range disks {
			m := jm(d)
			name := js(m["name"])
			if t := jf(m["temperature"]); t > hottest {
				hottest, hotName = t, name
			}
			var why []string
			if h, ok := m["healthy"].(bool); ok && !h {
				why = append(why, "SMART test failed")
			}
			if v := jm(m["health"]); v != nil && js(v["level"]) != "" && js(v["level"]) != "ok" && js(v["level"]) != "good" {
				why = append(why, js(v["level"])+": "+mcpKeyText(js(v["reason"]), ja(v["args"])))
			}
			for _, w := range ja(m["warnings"]) {
				why = append(why, js(w))
			}
			if len(why) > 0 {
				attention = append(attention, name+" ("+js(m["model"])+"): "+strings.Join(why, "; "))
			}
		}
		if hottest > 0 {
			sum["hottest"] = fmt.Sprintf("%s %.0f °C", hotName, hottest)
		}
		if len(attention) > 0 {
			sum["needAttention"] = attention
		} else {
			sum["needAttention"] = "none"
		}
		storage["disks"] = sum
	}
	if len(storage) > 0 {
		out["storage"] = storage
	}

	// Shares and file protocols.
	if need("shares", "/api/shares") {
		shares := []any{}
		for _, sh := range jlist(get("/api/shares"), "") {
			m := jm(sh)
			var proto []string
			if jb(m["smb"]) {
				proto = append(proto, "SMB")
			}
			if jb(m["nfs"]) {
				proto = append(proto, "NFS")
			}
			if jb(m["timeMachine"]) {
				proto = append(proto, "Time Machine")
			}
			e := map[string]any{"name": m["name"], "path": m["path"], "protocols": proto}
			for _, f := range []string{"guest", "encrypted", "locked", "frozen", "quotaFull"} {
				if jb(m[f]) {
					e[f] = true
				}
			}
			if q := jf(m["quotaGb"]); q > 0 {
				e["quota"] = fmt.Sprintf("%s used of %.0f GB", mcpBytes(jf(m["used"])), q)
			}
			shares = append(shares, e)
		}
		out["shares"] = mcpOr(shares)
	}
	fs := map[string]any{}
	if need("fileServices", "/api/fileservices") {
		c := jm(jm(get("/api/fileservices"))["config"])
		for _, k := range []string{"webdav", "calDAV", "ftp", "sftp"} {
			fs[k] = jb(c[k])
		}
	}
	if x := res["/api/s3"]; x.ok() {
		m := jm(x.Out)
		fs["s3"] = map[string]any{"enabled": m["enabled"], "running": m["running"], "buckets": len(ja(m["buckets"]))}
	}
	if x := res["/api/iscsi"]; x.ok() {
		fs["iscsiTargets"] = len(jlist(x.Out, "targets"))
	}
	if len(fs) > 0 {
		out["fileServices"] = fs
	}

	// Services.
	if need("services", "/api/system/services") {
		var running, stopped, failed []string
		for _, sv := range jlist(get("/api/system/services"), "") {
			m := jm(sv)
			name := js(m["name"])
			switch js(m["active"]) {
			case "active":
				running = append(running, name)
			case "failed":
				failed = append(failed, name)
			default:
				if js(m["enabled"]) == "enabled" {
					stopped = append(stopped, name+" (enabled but "+js(m["active"])+")")
				}
			}
		}
		sv := map[string]any{"running": mcpOr(running)}
		if len(failed) > 0 {
			sv["failed"] = failed
		}
		if len(stopped) > 0 {
			sv["stopped"] = stopped
		}
		out["services"] = sv
	}

	// Apps.
	apps := map[string]any{}
	if need("apps", "/api/apps", "/api/docker/stacks") {
		apps["installed"] = mcpOr(mcpInstalledApps(get("/api/apps"), get("/api/docker/stacks"), get("/api/docker/updates"), ""))
	}
	if x := res["/api/store/builtin"]; x.ok() {
		var on, off []string
		for _, a := range jlist(x.Out, "") {
			m := jm(a)
			if jb(m["enabled"]) {
				on = append(on, js(m["id"]))
			} else if jb(m["installed"]) {
				off = append(off, js(m["id"]))
			}
		}
		apps["builtinOn"] = on
		if len(off) > 0 {
			apps["builtinInstalledButOff"] = off
		}
	}
	if x := res["/api/vms"]; x.ok() {
		apps["virtualMachines"] = mcpStates(jlist(x.Out, "vms"), "running")
	}
	if x := res["/api/lxc"]; x.ok() {
		apps["lxcContainers"] = mcpStates(jlist(x.Out, "containers"), "running")
	}
	if len(apps) > 0 {
		out["apps"] = apps
	}

	// Updates.
	upd := map[string]any{}
	if need("updates", "/api/system/updates/strata") {
		m := jm(get("/api/system/updates/strata"))
		upd["strataos"] = map[string]any{"running": m["running"], "installed": m["installed"], "candidate": m["candidate"],
			"updateAvailable": js(m["candidate"]) != "" && js(m["candidate"]) != js(m["installed"]) && js(m["candidate"]) != "(none)",
			"lastCheck":       m["lastCheck"]}
	}
	if x := res["/api/system/updates/auto"]; x.ok() {
		m := jm(x.Out)
		upd["channel"] = m["channel"]
		upd["automatic"] = map[string]any{"strataos": m["strata"], "security": m["security"], "system": m["system"], "containers": m["containers"]}
	}
	if x := res["/api/docker/updates"]; x.ok() {
		m := jm(x.Out)
		upd["appContainerUpdates"] = m["available"]
	}
	if len(upd) > 0 {
		upd["more"] = "updates_status lists the system packages waiting"
		out["updates"] = upd
	}

	// Tasks.
	if need("tasks", "/api/jobs") {
		var runningJobs, failedJobs []any
		for _, j := range jlist(get("/api/jobs"), "") {
			m := jm(j)
			switch js(m["status"]) {
			case "running", "queued", "pending":
				runningJobs = append(runningJobs, map[string]any{"title": m["title"], "progressPercent": m["progress"], "started": m["started"], "user": m["user"], "id": m["id"]})
			case "failed", "error":
				if t, err := time.Parse(time.RFC3339Nano, js(m["finished"])); err == nil && time.Since(t) < 24*time.Hour {
					failedJobs = append(failedJobs, map[string]any{"title": m["title"], "error": mcpClip(js(m["error"]), 200), "finished": m["finished"]})
				}
			}
		}
		t := map[string]any{"running": mcpOr(runningJobs)}
		if len(failedJobs) > 0 {
			t["failedLast24h"] = failedJobs
		}
		out["tasks"] = t
	}

	// Backups and schedules.
	if need("backups", "/api/backups") {
		list := []any{}
		for _, b := range jlist(get("/api/backups"), "") {
			list = append(list, mcpBackupLine(jm(b)))
		}
		out["backups"] = mcpOr(list)
	}
	if x := res["/api/schedules"]; x.ok() {
		var failing []string
		n := 0
		for _, sc := range jlist(x.Out, "") {
			m := jm(sc)
			if jb(m["enabled"]) {
				n++
			}
			if h := ja(m["history"]); len(h) > 0 && js(jm(h[0])["status"]) == "failed" { // newest first
				failing = append(failing, js(m["name"])+": "+mcpClip(js(jm(h[0])["message"]), 160))
			}
		}
		sc := map[string]any{"enabled": n}
		if len(failing) > 0 {
			sc["lastRunFailed"] = failing
		}
		out["scheduledTasks"] = sc
	}

	// Notifications.
	if x := res["/api/notifications"]; x.ok() {
		m := jm(x.Out)
		var latest []string
		for _, it := range ja(m["items"]) {
			if len(latest) == 5 {
				break
			}
			im := jm(it)
			latest = append(latest, js(im["time"])+" "+js(im["level"])+": "+mcpClip(js(im["subject"])+" — "+js(im["message"]), 200))
		}
		if admin || len(latest) > 0 {
			out["notifications"] = map[string]any{"unread": m["unread"], "latest": latest}
		}
	}

	// Security.
	sec := map[string]any{}
	if need("security", "/api/security/advisor") {
		m := jm(get("/api/security/advisor"))
		sec["advisorScore"] = m["score"]
		var issues []string
		for _, it := range ja(m["items"]) {
			im := jm(it)
			if jb(im["ignored"]) || js(im["severity"]) == "info" {
				continue
			}
			issues = append(issues, js(im["severity"])+": "+js(im["title"]))
		}
		sec["advisorFindings"] = mcpOr(issues)
	}
	if x := res["/api/guard"]; x.ok() {
		sec["blockedAddresses"] = len(ja(jm(x.Out)["blocks"]))
	}
	if x := res["/api/system/certificates"]; x.ok() {
		for _, c := range ja(jm(x.Out)["certificates"]) {
			m := jm(c)
			if jb(m["active"]) {
				e := map[string]any{"source": m["source"], "subject": m["subject"], "expires": m["notAfter"]}
				if t, err := time.Parse(time.RFC3339, js(m["notAfter"])); err == nil {
					e["daysLeft"] = int(time.Until(t).Hours() / 24)
				}
				sec["httpsCertificate"] = e
			}
		}
	}
	if len(sec) > 0 {
		out["security"] = sec
	}

	// UPS.
	if x := res["/api/ups"]; x.ok() {
		m := jm(x.Out)
		if mode := js(jm(m["config"])["mode"]); mode != "" && mode != "off" {
			u := map[string]any{"mode": mode}
			if st := m["status"]; st != nil {
				u["status"] = mcpClean(st, mcpTrimOpts{})
			}
			if e := js(m["error"]); e != "" {
				u["error"] = e
			}
			out["ups"] = u
		} else {
			out["ups"] = "not configured"
		}
	}

	if len(unavailable) > 0 {
		out["notAvailable"] = unavailable
	}
	out["details"] = "storage_status, disk_health, list_shares, list_services, list_apps, updates_status, list_tasks, list_backups, data_protection, network_status, hardware_status, media_status, security_status, users_and_groups, read_system_logs"
	// Empty values and zero dates out, credentials masked.
	return jm(mcpClean(mcpGeneric(out), mcpTrimOpts{maxList: 200, maxText: 2000}))
}

// mcpGeneric turns typed values into plain decoded JSON (maps, lists),
// what the redaction and the trimming walk through.
func mcpGeneric(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var g any
	if json.Unmarshal(b, &g) != nil {
		return v
	}
	return g
}

func mcpOr(v any) any {
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			return "none"
		}
	case []string:
		if len(x) == 0 {
			return "none"
		}
		return x
	}
	return v
}

// mcpStates counts the items of a list per state ("3 of 5 running").
func mcpStates(list []any, on string) map[string]any {
	n := 0
	var names []string
	for _, x := range list {
		m := jm(x)
		st := js(m["state"])
		if st == on {
			n++
		}
		names = append(names, js(m["name"])+" ("+st+")")
	}
	out := map[string]any{"running": n, "total": len(list)}
	if len(names) > 0 && len(names) <= 30 {
		out["list"] = names
	}
	return out
}

// mcpBackupLine sums up a backup task: its last run and the next one.
func mcpBackupLine(m map[string]any) map[string]any {
	e := map[string]any{"id": m["id"], "name": m["name"], "kind": m["kind"], "enabled": m["enabled"], "destination": m["destType"]}
	if jb(m["running"]) {
		e["running"] = true
	}
	if n := m["nextRun"]; n != nil {
		e["nextRun"] = n
	}
	if h := ja(m["history"]); len(h) > 0 {
		last := jm(h[0]) // newest first
		e["lastRun"] = map[string]any{"started": last["started"], "status": last["status"], "message": mcpClip(js(last["message"]), 200)}
	} else {
		e["lastRun"] = "never"
	}
	return e
}

// mcpInstalledApps joins the installed apps of the App Center with the
// state of their stacks and the update check.
func mcpInstalledApps(appsOut, stacksOut, updatesOut any, name string) []any {
	am := jm(appsOut)
	names := map[string]string{}
	for _, a := range ja(am["apps"]) {
		m := jm(a)
		names[js(m["id"])] = js(m["name"])
	}
	stacks := map[string]map[string]any{}
	for _, st := range jlist(stacksOut, "") {
		m := jm(st)
		stacks[js(m["name"])] = m
	}
	upd := jm(jm(updatesOut)["stacks"])
	ports := jm(am["ports"])
	urls := jm(am["urls"])
	exposure := jm(am["exposure"])
	out := []any{}
	seen := map[string]bool{}
	add := func(app, display, stack string) {
		seen[stack] = true
		e := map[string]any{"app": display, "stack": stack}
		if app != "" {
			e["id"] = app
		}
		if st := stacks[stack]; st != nil {
			e["status"] = st["status"]
			e["containers"] = fmt.Sprintf("%.0f of %.0f running", jf(st["running"]), jf(st["services"]))
		} else {
			e["status"] = "unknown"
		}
		if jb(upd[stack]) {
			e["updateAvailable"] = true
		}
		if p := js(ports[app]); p != "" {
			e["webPort"] = p
		}
		if u := urls[stack]; u != nil {
			e["url"] = u
		}
		if x := jm(exposure[stack]); x != nil {
			if m := js(x["mode"]); m != "" {
				e["exposure"] = m
			}
		}
		if mcpMatch(e, name) {
			out = append(out, e)
		}
	}
	installed := jm(am["installed"])
	ids := make([]string, 0, len(installed))
	for id := range installed {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		d := names[id]
		if d == "" {
			d = id
		}
		add(id, d, js(installed[id]))
	}
	for _, c := range ja(am["custom"]) {
		m := jm(c)
		st := js(m["stack"])
		if st == "" || seen[st] {
			continue
		}
		d := js(m["name"])
		if d == "" {
			d = st
		}
		add("", d+" (custom)", st)
	}
	// Compose projects that are no app of the App Center.
	keys := make([]string, 0, len(stacks))
	for k := range stacks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !seen[k] {
			add("", k+" (compose project)", k)
		}
	}
	return out
}

// ---- Domain tools ----

// mcpSection is one API read of a domain tool.
type mcpSection struct {
	key  string // name in the answer
	path string
	// shape turns the answer into what the tool returns (nil: trimmed as is).
	shape func(out any, in mcpStateIn) any
	drop  []string // noisy fields left out
	// context: readable by any user, added to the administrator sections
	// (not enough on its own for the tool to answer).
	context bool
	maxList int // items kept per list (0: the default of mcpTrim)
}

// mcpStateIn gathers the optional arguments of the state tools (each tool
// advertises only its own: mcpNameIn, mcpTasksIn, mcpLogsIn or none).
type mcpStateIn struct {
	Name, Status, Unit, Grep string
	Priority, Lines          int
}

type mcpNameIn struct {
	Name string `json:"name,omitempty" jsonschema:"optional filter: only the items whose name (or id, device, path) contains this text"`
}

type mcpTasksIn struct {
	Status string `json:"status,omitempty" jsonschema:"running (default: the running tasks and the 30 latest), failed or all"`
	Name   string `json:"name,omitempty" jsonschema:"optional filter on the task title or type"`
}

type mcpLogsIn struct {
	Unit     string `json:"unit,omitempty" jsonschema:"a service unit such as smbd.service (default: the whole journal)"`
	Priority int    `json:"priority,omitempty" jsonschema:"highest priority to show, 0 emergency to 7 debug (default 6, info)"`
	Lines    int    `json:"lines,omitempty" jsonschema:"number of lines, at most 300 (default 100)"`
	Grep     string `json:"grep,omitempty" jsonschema:"only the lines containing this text"`
}

// mcpDomain runs the sections of a domain tool and assembles one answer.
func (s *Server) mcpDomain(r *http.Request, in mcpStateIn, sections []mcpSection) (*mcp.CallToolResult, any, error) {
	paths := make([]string, 0, len(sections))
	for _, sc := range sections {
		paths = append(paths, sc.path)
	}
	res := s.mcpFetch(r, paths...)
	out := map[string]any{}
	missing := map[string]string{}
	forbidden, answered := 0, 0
	for _, sc := range sections {
		x := res[sc.path]
		if x.ok() && !sc.context {
			answered++
		}
		if !x.ok() {
			missing[sc.key] = x.reason()
			if x.Status == http.StatusForbidden {
				forbidden++
			}
			continue
		}
		v := mcpRedact(x.Out)
		if sc.shape != nil {
			v = sc.shape(v, in)
		}
		out[sc.key] = mcpTrim(v, mcpTrimOpts{drop: mcpDrop(sc.drop...), maxList: sc.maxList})
	}
	if answered == 0 && forbidden > 0 {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{
			Text: "Administrator only: this tool needs an API token of an administrator account with the admin scope.",
		}}}, nil, nil
	}
	if len(missing) > 0 {
		out["notAvailable"] = missing
	}
	if in.Name != "" {
		out["filter"] = in.Name
	}
	return textResult(out)
}

// byName filters a list answer (or the list under key) on the name filter.
func byName(key string) func(any, mcpStateIn) any {
	return func(v any, in mcpStateIn) any {
		if key == "" {
			return mcpFilter(jlist(v, ""), in.Name)
		}
		m := jm(v)
		if m == nil {
			return v
		}
		m[key] = mcpFilter(ja(m[key]), in.Name)
		return m
	}
}

func (s *Server) mcpAddStateTools(srv *mcp.Server) {
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true}
	add := func(name, desc string, fn func(*http.Request, mcpStateIn) (*mcp.CallToolResult, any, error)) {
		t := &mcp.Tool{Name: name, Description: desc, Annotations: ro}
		switch name {
		case "list_tasks":
			mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in mcpTasksIn) (*mcp.CallToolResult, any, error) {
				return fn(requestFrom(ctx), mcpStateIn{Name: in.Name, Status: in.Status})
			})
		case "read_system_logs":
			mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in mcpLogsIn) (*mcp.CallToolResult, any, error) {
				return fn(requestFrom(ctx), mcpStateIn{Unit: in.Unit, Priority: in.Priority, Lines: in.Lines, Grep: in.Grep})
			})
		case "network_status", "updates_status", "hardware_status", "media_status":
			mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, any, error) {
				return fn(requestFrom(ctx), mcpStateIn{})
			})
		default:
			mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in mcpNameIn) (*mcp.CallToolResult, any, error) {
				return fn(requestFrom(ctx), mcpStateIn{Name: in.Name})
			})
		}
	}
	domain := func(name, desc string, sections ...mcpSection) {
		add(name, desc, func(r *http.Request, in mcpStateIn) (*mcp.CallToolResult, any, error) {
			return s.mcpDomain(r, in, sections)
		})
	}

	mcp.AddTool(srv, &mcp.Tool{Name: "nas_overview", Annotations: ro, Description: "START HERE. One compact summary of the whole NAS: health and alerts, storage (volumes, RAID arrays with rebuild/resync progress, ZFS pools and scrubs, SSD caches, disks needing attention, temperatures), shares and their protocols (SMB, NFS, Time Machine, WebDAV, FTP, SFTP, S3, iSCSI), services, installed apps and their state, virtual machines, updates and update channel, running and failed tasks, backups with their last result, scheduled tasks, notifications, security (advisor findings, blocked addresses, HTTPS certificate) and UPS. Sections a token may not read are listed under notAvailable."},
		func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, any, error) {
			return textResult(s.mcpOverview(requestFrom(ctx)))
		})

	domain("storage_status", "Details of the storage: volumes (file system, usage, health, shares on them), RAID arrays (level, members, rebuild/resync/check progress), ZFS pools (health, scrub or resilver, datasets), LVM groups and their SSD caches, SSD wear and cache hit ratios, cloud tiering. Optional name: one volume, array, pool or volume group. Volumes for any user; the rest administrator only.",
		mcpSection{key: "volumes", path: "/api/storage/volumes", shape: byName(""), drop: []string{"uuid", "devices"}},
		mcpSection{key: "raidArrays", path: "/api/storage/raid", shape: byName(""), drop: []string{"uuid"}},
		mcpSection{key: "zfs", path: "/api/storage/zfs", shape: byName("pools"), drop: []string{"status"}},
		mcpSection{key: "lvm", path: "/api/storage/lvm", shape: byName("")},
		mcpSection{key: "ssdWearAndCaches", path: "/api/storage/ssd-wear", shape: byName(""), drop: []string{"series", "advice"}},
		mcpSection{key: "cloudTiering", path: "/api/tiering", drop: []string{"files", "history"}},
	)
	add("disk_health", "The physical disks: model, size, kind (HDD, SSD, NVMe), port, temperature, power-on hours, SMART verdict, early warnings and what uses each disk (array, pool, volume). Optional name: one disk (sda, nvme0n1, a model or serial) — then its SMART report is added. Administrator only.",
		func(r *http.Request, in mcpStateIn) (*mcp.CallToolResult, any, error) {
			secs := []mcpSection{{key: "disks", path: "/api/storage/disks", shape: byName(""), drop: []string{"children", "uuid", "wwn", "partLabel"}}}
			if in.Name != "" {
				// The SMART report of the one disk the filter names.
				if x := s.mcpFetch(r, "/api/storage/disks")["/api/storage/disks"]; x.ok() {
					if l := mcpFilter(jlist(x.Out, ""), in.Name); len(l) == 1 {
						if dev := js(jm(l[0])["path"]); dev != "" {
							secs = append(secs, mcpSection{key: "smart", path: "/api/storage/disks/smart?device=" + url.QueryEscape(dev), drop: []string{"raw", "json", "output"}})
						}
					}
				}
			}
			return s.mcpDomain(r, in, secs)
		})
	domain("list_shares", "The shared folders and how they are reached: path, SMB, NFS (clients, options), Time Machine, guest access, per-user and per-group permissions, quota, encryption (locked or not), ransomware freeze; plus the file services (WebDAV, CalDAV, FTP, SFTP), S3 server, iSCSI targets and the open SMB sessions. Optional name: one share. Shares of the caller for any user; the rest administrator only.",
		mcpSection{key: "shares", path: "/api/shares", shape: byName(""), drop: []string{"cipherDir"}},
		mcpSection{key: "fileServices", path: "/api/fileservices"},
		mcpSection{key: "s3", path: "/api/s3"},
		mcpSection{key: "iscsi", path: "/api/iscsi"},
		mcpSection{key: "smbSessions", path: "/api/shares/sessions"},
	)
	add("users_and_groups", "The accounts: users (role, disabled, groups, two-factor on, passkeys, sign-in source), groups and the storage quotas. Optional name: one user, with their quotas. A regular user's token only gets their own quotas. Never returns passwords, recovery codes or keys.",
		func(r *http.Request, in mcpStateIn) (*mcp.CallToolResult, any, error) {
			secs := []mcpSection{
				{key: "users", path: "/api/users", shape: byName("")},
				{key: "groups", path: "/api/groups", shape: byName("")},
				{key: "myQuotas", path: "/api/me/quotas"},
			}
			if in.Name != "" && mcpNameRe.MatchString(in.Name) {
				secs = append(secs, mcpSection{key: "quotasOf " + in.Name, path: "/api/users/" + url.PathEscape(in.Name) + "/quotas"})
			}
			return s.mcpDomain(r, in, secs)
		})
	domain("list_services", "The system services of the NAS (SMB, NFS, SSH, Docker, VPN, media servers…) with their state (running, stopped, failed) and whether they start at boot. Optional name: one service. Administrator only.",
		mcpSection{key: "services", path: "/api/system/services", shape: byName("")},
	)
	domain("network_status", "The network: interfaces with their addresses, speed and state, bonds, VLANs, bridges, Wi-Fi (passwords masked), firewall rules, the VPN server and its peers, the remote access (tunnel, mesh VPN, domains and reverse proxy). Administrator only.",
		mcpSection{key: "network", path: "/api/system/network", drop: []string{"pending"}},
		mcpSection{key: "wifi", path: "/api/system/network/wifi"},
		mcpSection{key: "firewall", path: "/api/system/network/firewall"},
		mcpSection{key: "vpn", path: "/api/vpn", drop: []string{"users"}},
		mcpSection{key: "remoteTunnel", path: "/api/remote/tunnel"},
		mcpSection{key: "meshVpn", path: "/api/remote/tailscale"},
		mcpSection{key: "domainsAndReverseProxy", path: "/api/remote/domains"},
	)
	add("list_apps", "The apps: App Center apps with their state (running containers, update available, web port, address, exposure), custom apps and compose projects, the built-in apps turned on or off, the virtual machines and LXC containers. Optional name: one app or stack. Administrator only.",
		func(r *http.Request, in mcpStateIn) (*mcp.CallToolResult, any, error) {
			res := s.mcpFetch(r, "/api/apps", "/api/docker/stacks", "/api/docker/updates", "/api/store/builtin", "/api/vms", "/api/lxc")
			if !res["/api/apps"].ok() {
				return textErr("/api/apps", res["/api/apps"].Status, res["/api/apps"].reason())
			}
			out := map[string]any{"apps": mcpInstalledApps(res["/api/apps"].Out, res["/api/docker/stacks"].Out, res["/api/docker/updates"].Out, in.Name)}
			if x := res["/api/store/builtin"]; x.ok() {
				out["builtinApps"] = mcpTrim(mcpFilter(jlist(x.Out, ""), in.Name), mcpTrimOpts{drop: mcpDrop("data")})
			}
			if x := res["/api/vms"]; x.ok() {
				out["virtualMachines"] = mcpClean(mcpFilter(jlist(x.Out, "vms"), in.Name), mcpTrimOpts{drop: mcpDrop("uuid", "disks", "nics", "graphics", "xml")})
			}
			if x := res["/api/lxc"]; x.ok() {
				out["lxcContainers"] = mcpClean(mcpFilter(jlist(x.Out, "containers"), in.Name), mcpTrimOpts{})
			}
			return textResult(mcpClean(mcpGeneric(out), mcpTrimOpts{}))
		})
	domain("updates_status", "Updates: the StrataOS version running, installed and available, the update channel and automatic update settings (staged rollout), the Debian packages waiting, and the app container updates. Administrator only.",
		mcpSection{key: "strataos", path: "/api/system/updates/strata"},
		mcpSection{key: "automatic", path: "/api/system/updates/auto", drop: []string{"mirror"}},
		mcpSection{key: "systemPackages", path: "/api/system/updates", shape: func(v any, _ mcpStateIn) any {
			l := jlist(v, "")
			return map[string]any{"count": len(l), "packages": l}
		}, drop: []string{"source"}},
		mcpSection{key: "appContainers", path: "/api/docker/updates"},
	)
	add("list_tasks", "The background tasks (jobs) of the NAS: updates, backups, storage operations, installs… with progress, status and error. status: running (default, with the 30 latest), failed or all. Administrators see every task, other users their own.",
		func(r *http.Request, in mcpStateIn) (*mcp.CallToolResult, any, error) {
			return s.mcpDomain(r, in, []mcpSection{{key: "tasks", path: "/api/jobs", drop: []string{"log", "logKeys", "errorDetail"}, shape: func(v any, in mcpStateIn) any {
				all := mcpFilter(jlist(v, ""), in.Name)
				sort.SliceStable(all, func(i, j int) bool { return js(jm(all[i])["started"]) > js(jm(all[j])["started"]) })
				var out []any
				for i, j := range all {
					st := js(jm(j)["status"])
					switch in.Status {
					case "all":
						out = append(out, j)
					case "failed":
						if st == "failed" || st == "error" {
							out = append(out, j)
						}
					default:
						if st == "running" || st == "queued" || i < 30 {
							out = append(out, j)
						}
					}
				}
				if out == nil {
					return "none"
				}
				return out
			}}})
		})
	domain("data_protection", "Data protection beyond backups: the 3-2-1 rule assessment and restore tests, the scheduled tasks (snapshots with their retention, scrubs, RAID checks, actions) with their last runs, cloud sync tasks, folder sync (peer to peer) and the continuous replication to a standby NAS. Use list_backups for the backup tasks. Optional name: one task. Administrator only.",
		mcpSection{key: "protection", path: "/api/protection"},
		mcpSection{key: "schedules", path: "/api/schedules", shape: func(v any, in mcpStateIn) any {
			l := mcpFilter(jlist(v, ""), in.Name)
			for _, x := range l {
				if m := jm(x); m != nil {
					if h := ja(m["history"]); len(h) > 5 {
						m["history"] = h[:5] // newest first
					}
				}
			}
			return l
		}},
		mcpSection{key: "cloudSync", path: "/api/cloudsync", shape: byName("")},
		mcpSection{key: "folderSync", path: "/api/syncthing"},
		mcpSection{key: "replication", path: "/api/ha"},
	)
	domain("hardware_status", "The hardware: temperature sensors, fans and fan profile, the machine model, the UPS (battery, load, runtime, on battery or not) and the power use. Administrator only.",
		mcpSection{key: "system", path: "/api/system/info", context: true, shape: func(v any, _ mcpStateIn) any {
			m := jm(v)
			return map[string]any{"vendor": m["vendor"], "product": m["product"], "cpu": m["cpuModel"], "cores": m["cores"], "memory": mcpBytes(jf(m["memTotal"])), "temperatures": m["temps"]}
		}},
		mcpSection{key: "sensorsAndFans", path: "/api/hardware"},
		mcpSection{key: "ups", path: "/api/ups"},
		mcpSection{key: "energy", path: "/api/energy", drop: []string{"history", "series", "points"}},
	)
	domain("media_status", "Media: the media servers (installed, running, libraries, address), the DLNA server, and the cinema library (number of films and series). Media servers and DLNA administrator only.",
		mcpSection{key: "mediaServers", path: "/api/mediaservers"},
		mcpSection{key: "dlna", path: "/api/media/dlna"},
		mcpSection{key: "cinema", path: "/api/cinema", shape: func(v any, _ mcpStateIn) any {
			m := jm(v)
			kinds := map[string]int{}
			items := jlist(v, "items")
			for _, it := range items {
				k := js(jm(it)["kind"])
				if k == "" {
					k = "other"
				}
				kinds[k]++
			}
			out := map[string]any{"items": len(items), "byKind": kinds}
			for k, x := range m {
				if _, isList := x.([]any); !isList && k != "items" {
					if _, isMap := x.(map[string]any); !isMap {
						out[k] = x
					}
				}
			}
			return out
		}},
	)
	domain("security_status", "Security: the security advisor (score and findings), the two-factor policy, the address blocking (active blocks), the HTTPS certificates and their expiry, the ransomware protection, the antivirus, and the recent sign-ins (successes and failures; optional name: the sign-ins of one user). Administrator only.",
		mcpSection{key: "advisor", path: "/api/security/advisor", drop: []string{"stateKey"}},
		mcpSection{key: "twoFactorPolicy", path: "/api/security/2fa-policy"},
		mcpSection{key: "addressBlocking", path: "/api/guard", drop: []string{"myIp", "myIpLocal"}},
		mcpSection{key: "certificates", path: "/api/system/certificates"},
		mcpSection{key: "ransomware", path: "/api/ransomware"},
		mcpSection{key: "antivirus", path: "/api/antivirus"},
		mcpSection{key: "recentSignIns", path: "/api/logins", shape: func(v any, in mcpStateIn) any {
			l := mcpFilter(jlist(v, ""), in.Name)
			if len(l) > 30 {
				l = l[:30]
			}
			return l
		}},
	)
	add("read_system_logs", "Read the system journal of the NAS (newest first). Optional unit (e.g. smbd.service), priority (0-7, default 6 info), lines (default 100, max 300) and grep. Administrator only.",
		func(r *http.Request, in mcpStateIn) (*mcp.CallToolResult, any, error) {
			q := url.Values{}
			if in.Unit != "" {
				q.Set("unit", in.Unit)
			}
			p := in.Priority
			if p <= 0 || p > 7 {
				p = 6
			}
			q.Set("priority", fmt.Sprint(p))
			n := in.Lines
			if n <= 0 {
				n = 100
			}
			q.Set("lines", fmt.Sprint(min(n, 300)))
			if in.Grep != "" {
				q.Set("grep", in.Grep)
			}
			// The lines go through the redaction too (a private key or an
			// API token printed by a program is masked).
			return s.mcpDomain(r, mcpStateIn{}, []mcpSection{{key: "logs", path: "/api/system/logs?" + q.Encode(), maxList: 300}})
		})
	domain("get_settings", "The general settings of the NAS (name, language, time zone, notifications, thresholds, assistant, sign-in page…). Credentials are never returned. Optional name: only the settings whose name contains it. Administrator only.",
		mcpSection{key: "settings", path: "/api/settings", shape: func(v any, in mcpStateIn) any {
			m := jm(v)
			if in.Name == "" || m == nil {
				return v
			}
			out := map[string]any{}
			for k, x := range m {
				if strings.Contains(strings.ToLower(k), strings.ToLower(in.Name)) {
					out[k] = x
				}
			}
			return out
		}},
	)
}
