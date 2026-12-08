package api

// Local AI models managed in the interface (0.16): a short list of
// recommended models with their download size and the memory they need
// (marked too big from the real RAM), the free space checked before a
// download, updates that say whether anything changed, and the assistant
// moved to another model when the one it uses is removed.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"strataos/internal/docker"
	"strataos/internal/jobs"
	"strataos/internal/store"
)

// recommendedModel is a model of the short list. Sizes are those of the
// Ollama library (ollama.com/library, December 2026); RAM is what the model
// needs to answer at a usable speed (its size plus the context and the
// system), all in bytes.
type recommendedModel struct {
	Name string `json:"name"`
	// Tier: fast (small, quick even on a Raspberry Pi), balanced, better.
	Tier string `json:"tier"`
	Size int64  `json:"size"`
	RAM  int64  `json:"ram"`
	// Fits: this NAS has the RAM it needs.
	Fits bool `json:"fits"`
}

const oneGB = int64(1_000_000_000)

// oneGiB: the sizes of the list are in the binary units the interface
// shows (and the memory of a NAS is counted in), so "4 GB" reads 4 GB.
const oneGiB = int64(1 << 30)

// recommended: models that use the assistant's tools (function calling),
// smallest first.
var recommended = []recommendedModel{
	{Name: "qwen3:1.7b", Tier: "fast", Size: 14 * oneGiB / 10, RAM: 4 * oneGiB},
	{Name: "llama3.2:3b", Tier: "fast", Size: 2 * oneGiB, RAM: 4 * oneGiB},
	{Name: "qwen3:8b", Tier: "balanced", Size: 52 * oneGiB / 10, RAM: 8 * oneGiB},
	{Name: "qwen3:14b", Tier: "better", Size: 93 * oneGiB / 10, RAM: 16 * oneGiB},
}

// recommendedModels marks the models too big for ram bytes of memory.
func recommendedModels(ram int64) []recommendedModel {
	out := make([]recommendedModel, len(recommended))
	for i, m := range recommended {
		// 7% below the nominal size: the kernel and firmware keep some.
		m.Fits = ram <= 0 || ram >= m.RAM*93/100
		out[i] = m
	}
	return out
}

// memTotal is the RAM of the NAS in bytes (a variable for tests).
var memTotal = func() int64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "MemTotal:" {
			kb, _ := strconv.ParseInt(f[1], 10, 64)
			return kb * 1024
		}
	}
	return 0
}

// ollamaStack is the App Center stack of the Ollama app ("" if none).
func ollamaStack() string {
	for _, n := range docker.StackNames() {
		b, err := os.ReadFile(filepath.Join(docker.StacksDir, n, ".strata-app"))
		if err == nil && strings.TrimSpace(string(b)) == "ollama" {
			return n
		}
	}
	return ""
}

// ollamaFree is the free space where Ollama keeps its models, in bytes (a
// variable for tests; -1 when unknown).
var ollamaFree = func() int64 {
	dir := ""
	if st := ollamaStack(); st != "" {
		dir = docker.EnvValue(st, "DATA_DIR")
	}
	for _, d := range []string{dir, "/srv/strata/apps/ollama", "/srv/strata", "/"} {
		if d == "" || !strings.HasPrefix(d, "/") {
			continue
		}
		var fs syscall.Statfs_t
		if syscall.Statfs(d, &fs) == nil {
			return int64(fs.Bavail) * int64(fs.Bsize)
		}
	}
	return -1
}

// spaceNeeded: a model and its temporary copy during the download, plus
// room left for the rest of the NAS.
func spaceNeeded(size int64) int64 { return size + size/10 + oneGB }

func notEnoughSpace(need, free int64) error {
	return badRequest(fmt.Sprintf("not enough free space for this model: about %.1f GB needed, %.1f GB free", float64(need)/float64(oneGiB), float64(free)/float64(oneGiB)))
}

// checkModelSpace refuses a recommended model that does not fit in free
// (other models are checked while their size arrives, see ollamaPull).
func checkModelSpace(name string, free int64) error {
	if free < 0 {
		return nil
	}
	for _, m := range recommended {
		if sameModel(m.Name, name) && spaceNeeded(m.Size) > free {
			return notEnoughSpace(spaceNeeded(m.Size), free)
		}
	}
	return nil
}

// sameModel compares Ollama names, ":latest" being the default tag.
func sameModel(a, b string) bool {
	norm := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		if !strings.Contains(s[strings.LastIndex(s, "/")+1:], ":") {
			s += ":latest"
		}
		return s
	}
	return norm(a) == norm(b)
}

// ollamaList reads the installed models.
func ollamaList(ctx context.Context) ([]localModel, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := ollamaCall(ctx, http.MethodGet, "/api/tags", nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("Ollama answered %d", resp.StatusCode)
	}
	var tags ollamaTags
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&tags); err != nil {
		return nil, err
	}
	out := []localModel{}
	for _, m := range tags.Models {
		out = append(out, localModel{Name: m.Name, Size: m.Size, Family: m.Details.Family, Digest: m.Digest,
			ParameterSize: m.Details.ParameterSize, Quantization: m.Details.QuantizationLevel, Modified: m.ModifiedAt.Format(time.RFC3339)})
	}
	return out, nil
}

// ollamaDigest is the digest of an installed model ("" if it is not).
func ollamaDigest(ctx context.Context, name string) (string, error) {
	list, err := ollamaList(ctx)
	if err != nil {
		return "", err
	}
	for _, m := range list {
		if sameModel(m.Name, name) {
			return m.Digest, nil
		}
	}
	return "", nil
}

// ollamaPull downloads a model with progress. The size of each part is
// known when its download starts: the pull stops when the parts would not
// fit in free bytes (free < 0: unknown, not checked).
func ollamaPull(ctx context.Context, j *jobs.Job, name string, free int64) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	body, _ := json.Marshal(map[string]any{"name": name, "stream": true})
	resp, err := ollamaCall(ctx, http.MethodPost, "/api/pull", strings.NewReader(string(body)), "application/json")
	if err != nil {
		return fmt.Errorf("Ollama is unreachable (install the Ollama app)")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return fmt.Errorf("Ollama answered %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 16<<20))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	last := ""
	parts := map[string]int64{}
	var total int64
	for sc.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var line struct {
			Status    string `json:"status"`
			Digest    string `json:"digest"`
			Total     int64  `json:"total"`
			Completed int64  `json:"completed"`
			Error     string `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		if line.Error != "" {
			return fmt.Errorf("%s", line.Error)
		}
		if line.Digest != "" && line.Total > 0 && parts[line.Digest] == 0 {
			parts[line.Digest] = line.Total
			total += line.Total
			if free >= 0 && spaceNeeded(total)-oneGB > free {
				cancel()
				return notEnoughSpace(spaceNeeded(total), free)
			}
		}
		if line.Total > 0 {
			j.SetProgress(float64(line.Completed) / float64(line.Total) * 100)
		}
		if line.Status != "" && line.Total == 0 {
			j.Logf("%s", line.Status)
		}
		if line.Status != "" {
			last = line.Status
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	// Ollama ends a complete download with the status "success": a stream
	// cut before it is an incomplete model.
	return pullComplete(last)
}

// modelChecks remembers the last update of each model (until a restart).
var modelChecks = &checkLog{m: map[string]modelCheck{}}

type modelCheck struct {
	when    time.Time
	updated bool
}

type checkLog struct {
	mu sync.Mutex
	m  map[string]modelCheck
}

func (c *checkLog) set(name string, updated bool) {
	c.mu.Lock()
	c.m[name] = modelCheck{time.Now(), updated}
	c.mu.Unlock()
}

func (c *checkLog) drop(name string) {
	c.mu.Lock()
	for k := range c.m {
		if sameModel(k, name) {
			delete(c.m, k)
		}
	}
	c.mu.Unlock()
}

func (c *checkLog) snapshot() map[string]modelCheck {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]modelCheck, len(c.m))
	for k, v := range c.m {
		out[k] = v
	}
	return out
}

// localProvider: an assistant provider served by the Ollama of the NAS.
func localProvider(p store.AssistantProvider) bool {
	return p.Kind == "endpoint" && (strings.Contains(p.URL, "127.0.0.1:11434") || strings.Contains(p.URL, "localhost:11434"))
}

// localModelInUse is the local model the default provider uses ("" if the
// default is not local).
func (s *Server) localModelInUse() string {
	model := ""
	s.store.Read(func(st *store.State) {
		for _, p := range st.Settings.AssistantProviders {
			if localProvider(p) && (p.ID == st.Settings.AssistantDefault || model == "") {
				model = p.Model
			}
		}
	})
	return model
}

// switchLocalModel moves the local providers that used a removed model to
// the first other model, or to none; it returns the model chosen ("" for
// none) or "-" when no provider used it.
func (s *Server) switchLocalModel(removed string, others []string) (string, error) {
	next := ""
	if len(others) > 0 {
		next = others[0]
	}
	used := false
	err := s.store.Update(func(st *store.State) error {
		for i := range st.Settings.AssistantProviders {
			p := &st.Settings.AssistantProviders[i]
			if localProvider(*p) && p.Model != "" && sameModel(p.Model, removed) {
				p.Model, used = next, true
			}
		}
		return nil
	})
	if !used {
		return "-", err
	}
	return next, err
}
