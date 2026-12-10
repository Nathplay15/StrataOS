package market

// Conversion fixes of 0.17.1: many apps of the Portainer, CasaOS and ZimaOS
// stores were left out for details that change nothing to what they get on
// the NAS (a network "name", "UDP" in capitals, a variable the template
// forgot to declare, a multi-line description…). They are converted now; what
// would give an app more rights (privileged mode, the Docker socket, GPUs,
// host folders) still goes through Analyze and the approvals unchanged.

import (
	"regexp"
	"sort"
	"strings"

	"strataos/internal/docker"
)

// normalizeForeign rewrites the harmless variants of a foreign compose file
// in place: the network and volume "name" (a global Docker name: the stack
// keeps its own), port protocols in capitals, services of an optional
// profile (not started by default: dropped), deploy.replicas, stray spaces
// around volume paths.
func normalizeForeign(doc map[string]any) {
	for _, top := range []string{"networks", "volumes"} {
		m, _ := doc[top].(map[string]any)
		for _, v := range m {
			if def, ok := v.(map[string]any); ok && def["external"] == nil {
				delete(def, "name")
			}
		}
	}
	services, _ := doc["services"].(map[string]any)
	// Services of a profile only start when it is asked for: what a plain
	// "docker compose up" runs is the rest.
	var profiled []string
	for name, svc := range services {
		if m, ok := svc.(map[string]any); ok && m["profiles"] != nil {
			profiled = append(profiled, name)
		}
	}
	if len(profiled) < len(services) {
		for _, name := range profiled {
			delete(services, name)
		}
	}
	for _, svc := range services {
		m, ok := svc.(map[string]any)
		if !ok {
			continue
		}
		delete(m, "profiles")
		if d, ok := m["deploy"].(map[string]any); ok {
			delete(d, "replicas")
			if len(d) == 0 {
				delete(m, "deploy")
			}
		}
		if ports, ok := m["ports"].([]any); ok {
			for i, p := range ports {
				switch v := p.(type) {
				case string:
					if j := strings.LastIndexByte(v, '/'); j >= 0 {
						ports[i] = v[:j+1] + strings.ToLower(v[j+1:])
					}
				case map[string]any:
					if s, ok := v["protocol"].(string); ok {
						v["protocol"] = strings.ToLower(s)
					}
				}
			}
		}
		if vols, ok := m["volumes"].([]any); ok {
			for i, v := range vols {
				if s, ok := v.(string); ok {
					parts := strings.Split(s, ":")
					for j := range parts {
						parts[j] = strings.TrimSpace(parts[j])
					}
					vols[i] = strings.Join(parts, ":")
					// A named volume the file forgot to declare (Docker
					// creates it anyway): declared, local.
					if src := parts[0]; len(parts) > 1 && namedVolume.MatchString(src) {
						top, _ := doc["volumes"].(map[string]any)
						if top == nil {
							top = map[string]any{}
							doc["volumes"] = top
						}
						if _, ok := top[src]; !ok {
							top[src] = nil
						}
					}
				}
			}
		}
	}
}

var namedVolume = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// varRef matches the variables a compose file uses: ${NAME…} or $NAME ($$
// is a literal dollar, skipped by the caller).
var varRef = regexp.MustCompile(`\$\$|\$\{([A-Za-z_][A-Za-z0-9_]*)((?::?[-?+])([^}]*))?\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// secretName tells a variable that holds a secret: generated at install.
var secretName = regexp.MustCompile(`PASS|SECRET|TOKEN|_KEY$|^KEY$|APP_KEY|PRIVATE`)

// declareMissing declares, as variables of the app, the variables the compose
// file uses that the template forgot: their default is the one written in
// the file (${X:-default}), secrets are generated at install. Reserved names
// and lower-case ones are left (Analyze tells).
func declareMissing(compose string, vars []docker.AppVar) []docker.AppVar {
	have := map[string]bool{}
	for _, v := range vars {
		have[v.Key] = true
	}
	var add []docker.AppVar
	for _, m := range varRef.FindAllStringSubmatch(compose, -1) {
		if m[0] == "$$" {
			continue
		}
		name, op, def := m[1], "", ""
		if name == "" {
			name = m[4]
		} else if m[2] != "" {
			op, def = strings.TrimLeft(m[2][:len(m[2])-len(m[3])], ":"), m[3]
		}
		if have[name] || !envKeyRe.MatchString(name) || reservedVar.MatchString(name) {
			continue
		}
		have[name] = true
		v := docker.AppVar{Key: name, Label: cut(name, 80), Type: "text"}
		if op == "-" && len(def) <= 512 && !strings.ContainsAny(def, "$\n") {
			v.Default = def
		}
		if secretName.MatchString(name) {
			v.Type, v.Default = "password", ""
		}
		add = append(add, v)
	}
	if len(vars)+len(add) > 30 {
		return vars
	}
	return append(vars, add...)
}

// Plain-words groups of the reasons an app was left out, for the interface
// (the details stay listed under each group).
type RejectGroup struct {
	Reason string   `json:"reason"`
	Count  int      `json:"count"`
	Apps   []string `json:"apps"`
}

var rejectReasons = []struct {
	match  []string
	reason string
}{
	{[]string{"Swarm"}, "Docker Swarm stacks: they need several servers"},
	{[]string{"build is not allowed", "an image is required"}, "Built from source code on the NAS: not allowed, only ready-made images"},
	{[]string{"deploy device reservations", "runtime is not allowed"}, "Need an NVIDIA graphics card: not supported for store apps yet"},
	{[]string{"docker.sock", "Docker socket"}, "Control Docker itself: not allowed for store apps"},
	{[]string{"stack templates", "stack compose file", "compose stack", "stack repository", "stack template"}, "Their compose file could not be downloaded: refresh the store later"},
	{[]string{"undeclared variable", "is required", "variable"}, "Use settings the store does not describe"},
	{[]string{"too many"}, "Too large: too many services or settings"},
	{[]string{"env_file", "configs", "secrets", "extends", "include"}, "Read extra files next to the compose file: not supported"},
	{[]string{"volume", "mount", "home folders", "path"}, "Folder settings StrataOS cannot check"},
	{[]string{"network"}, "Network settings StrataOS cannot check"},
	{[]string{"duplicate"}, "The same app twice in the store"},
	{[]string{"name", "description", "version", "icon", "homepage", "id"}, "Incomplete description in the store"},
}

// Summarize groups left-out apps by reason in plain words, the largest group
// first.
func Summarize(bad []Invalid) []RejectGroup {
	idx := map[string]int{}
	var out []RejectGroup
	for _, b := range bad {
		reason := "Other settings StrataOS does not accept"
		for _, r := range rejectReasons {
			for _, m := range r.match {
				if strings.Contains(b.Error, m) {
					reason = r.reason
					break
				}
			}
			if reason != "Other settings StrataOS does not accept" {
				break
			}
		}
		i, ok := idx[reason]
		if !ok {
			i = len(out)
			idx[reason] = i
			out = append(out, RejectGroup{Reason: reason})
		}
		out[i].Count++
		out[i].Apps = append(out[i].Apps, b.ID)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	if out == nil {
		out = []RejectGroup{}
	}
	return out
}

// sortInvalid orders left-out apps by id (a converted catalog is then the
// same bytes from one fetch to the next).
func sortInvalid(bad []Invalid) {
	sort.SliceStable(bad, func(i, j int) bool { return bad[i].ID < bad[j].ID })
}
