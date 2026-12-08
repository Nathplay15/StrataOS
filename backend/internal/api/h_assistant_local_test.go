package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/store"
)

// fakeOllama answers like Ollama's API: two models, a pull streamed in
// parts (the model's digest changes when changed is set), a delete.
type fakeOllama struct {
	mu      sync.Mutex
	models  map[string]string // name -> digest
	sizes   map[string]int64
	changed bool  // the next pull brings a new version
	layer   int64 // size of the part a pull downloads
	deleted []string
}

func newFakeOllama(t *testing.T) *fakeOllama {
	f := &fakeOllama{models: map[string]string{"llama3.2:3b": "aaa111", "mistral:7b": "bbb222"},
		sizes: map[string]int64{"llama3.2:3b": 2_019_393_189, "mistral:7b": 4_400_000_000}, layer: 1000}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/api/tags":
			var list []map[string]any
			for _, n := range []string{"llama3.2:3b", "mistral:7b", "qwen3:8b"} {
				if d, ok := f.models[n]; ok {
					list = append(list, map[string]any{"name": n, "model": n, "size": f.sizes[n], "digest": d,
						"modified_at": "2026-11-30T10:00:00Z", "details": map[string]any{"family": "llama", "parameter_size": "3.2B", "quantization_level": "Q4_K_M"}})
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"models": list})
		case "/api/pull":
			var req struct{ Name string }
			json.NewDecoder(r.Body).Decode(&req)
			w.Write([]byte(`{"status":"pulling manifest"}` + "\n"))
			if f.changed || f.models[req.Name] == "" {
				w.Write([]byte(`{"status":"pulling 6a0746a1ec1a","digest":"sha256:6a0746a1ec1a","total":` + itoa(f.layer) + `}` + "\n"))
				w.Write([]byte(`{"status":"pulling 6a0746a1ec1a","digest":"sha256:6a0746a1ec1a","total":` + itoa(f.layer) + `,"completed":` + itoa(f.layer/2) + `}` + "\n"))
				w.Write([]byte(`{"status":"pulling 6a0746a1ec1a","digest":"sha256:6a0746a1ec1a","total":` + itoa(f.layer) + `,"completed":` + itoa(f.layer) + `}` + "\n"))
				f.models[req.Name] = "new" + req.Name
				f.sizes[req.Name] = f.layer
			}
			w.Write([]byte(`{"status":"verifying sha256 digest"}` + "\n" + `{"status":"writing manifest"}` + "\n" + `{"status":"success"}` + "\n"))
		case "/api/delete":
			b, _ := io.ReadAll(r.Body)
			var req struct{ Model string }
			json.Unmarshal(b, &req)
			if _, ok := f.models[req.Model]; !ok {
				http.Error(w, `{"error":"model not found"}`, http.StatusNotFound)
				return
			}
			delete(f.models, req.Model)
			f.deleted = append(f.deleted, req.Model)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old, oldFree, oldMem := ollamaURL, ollamaFree, memTotal
	ollamaURL = srv.URL
	ollamaFree = func() int64 { return 50 * oneGB }
	memTotal = func() int64 { return 8 * 1024 * 1024 * 1024 }
	t.Cleanup(func() { ollamaURL, ollamaFree, memTotal = old, oldFree, oldMem })
	return f
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func waitJobDone(t *testing.T, s *Server, out map[string]any) jobs.Snapshot {
	t.Helper()
	id, _ := out["id"].(string)
	if id == "" {
		t.Fatalf("no job: %v", out)
	}
	for i := 0; i < 200; i++ {
		if j, ok := s.jobs.Get(id); ok && j.Status != jobs.Running {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not end")
	return jobs.Snapshot{}
}

func TestLocalModelsList(t *testing.T) {
	newFakeOllama(t)
	s := newTestServer(t)
	s.assistantModelRoutes()
	addTestUsers(s)
	admin := albumClient(t, s, "admin", "admin")
	code, out := admin.do("GET", "/api/assistant/models", nil)
	if code != http.StatusOK || out["reachable"] != true {
		t.Fatalf("list: %d %v", code, out)
	}
	models, _ := out["models"].([]any)
	if len(models) != 2 || models[0].(map[string]any)["digest"] != "aaa111" || models[0].(map[string]any)["family"] != "llama" {
		t.Errorf("models %v", models)
	}
	rec, _ := out["recommended"].([]any)
	fits := map[string]bool{}
	for _, m := range rec {
		mm := m.(map[string]any)
		fits[mm["name"].(string)] = mm["fits"].(bool)
		if mm["size"].(float64) <= 0 || mm["ram"].(float64) <= 0 {
			t.Errorf("recommended without sizes: %v", mm)
		}
	}
	// 8 GiB of RAM: the 8B model fits, the 14B one is too big.
	if !fits["llama3.2:3b"] || !fits["qwen3:8b"] || fits["qwen3:14b"] {
		t.Errorf("fits %v", fits)
	}
	// Ollama not running: said plainly.
	ollamaURL = "http://127.0.0.1:1"
	if code, out := admin.do("GET", "/api/assistant/models", nil); code != http.StatusOK || out["reachable"] != false {
		t.Errorf("unreachable: %d %v", code, out)
	}
}

func TestLocalModelsPullProgressAndSpace(t *testing.T) {
	f := newFakeOllama(t)
	s := newTestServer(t)
	s.assistantModelRoutes()
	addTestUsers(s)
	admin := albumClient(t, s, "admin", "admin")
	code, out := admin.do("POST", "/api/assistant/models/pull", map[string]any{"name": "qwen3:8b"})
	if code != http.StatusOK {
		t.Fatalf("pull: %d %v", code, out)
	}
	if j := waitJobDone(t, s, out); j.Status != jobs.Success || j.Progress != 100 {
		t.Errorf("pull job %+v", j)
	}
	// A recommended model that does not fit: refused before the download.
	ollamaFree = func() int64 { return 3 * oneGB }
	if code, out := admin.do("POST", "/api/assistant/models/pull", map[string]any{"name": "qwen3:14b"}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "not enough free space") {
		t.Errorf("too big: %d %v", code, out)
	}
	// Another model: stopped when its size arrives.
	f.layer = 5 * oneGB
	code, out = admin.do("POST", "/api/assistant/models/pull", map[string]any{"name": "big:70b"})
	if code != http.StatusOK {
		t.Fatalf("pull big: %d %v", code, out)
	}
	if j := waitJobDone(t, s, out); j.Status != jobs.Failed || !strings.Contains(j.Error, "not enough free space") {
		t.Errorf("big pull job %+v", j)
	}
}

func TestLocalModelsUpdate(t *testing.T) {
	f := newFakeOllama(t)
	s := newTestServer(t)
	s.assistantModelRoutes()
	addTestUsers(s)
	admin := albumClient(t, s, "admin", "admin")
	code, out := admin.do("POST", "/api/assistant/models/update", map[string]any{"name": "llama3.2:3b"})
	if code != http.StatusOK {
		t.Fatalf("update: %d %v", code, out)
	}
	j := waitJobDone(t, s, out)
	if j.Status != jobs.Success || !strings.Contains(j.Log, "already up to date") {
		t.Errorf("no change: %+v", j)
	}
	f.mu.Lock()
	f.changed = true
	f.mu.Unlock()
	_, out = admin.do("POST", "/api/assistant/models/update", map[string]any{"name": "llama3.2:3b"})
	if j := waitJobDone(t, s, out); !strings.Contains(j.Log, "updated") || strings.Contains(j.Log, "already up to date") {
		t.Errorf("changed: %+v", j)
	}
	_, out = admin.do("GET", "/api/assistant/models", nil)
	for _, m := range out["models"].([]any) {
		mm := m.(map[string]any)
		if mm["name"] == "llama3.2:3b" && (mm["checked"] == nil || mm["updated"] != true) {
			t.Errorf("last check not shown: %v", mm)
		}
	}
	if code, _ := admin.do("POST", "/api/assistant/models/update", map[string]any{"name": "absent:1b"}); code != http.StatusNotFound {
		t.Errorf("update of a model not installed: %d", code)
	}
}

func TestLocalModelsDeleteSwitchesTheAssistant(t *testing.T) {
	f := newFakeOllama(t)
	s := newTestServer(t)
	s.assistantModelRoutes()
	addTestUsers(s)
	_ = s.store.Update(func(st *store.State) error {
		st.Settings.AssistantProviders = []store.AssistantProvider{
			{ID: "loc", Name: "Local", Kind: "endpoint", URL: "http://127.0.0.1:11434/v1", Model: "llama3.2:3b"},
			{ID: "cloud", Name: "Mistral", Kind: "endpoint", URL: "https://api.mistral.ai/v1", Model: "llama3.2:3b"},
		}
		st.Settings.AssistantDefault = "loc"
		return nil
	})
	admin := albumClient(t, s, "admin", "admin")
	if _, out := admin.do("GET", "/api/assistant/models", nil); out["current"] != "llama3.2:3b" {
		t.Errorf("current model %v", out["current"])
	}
	code, out := admin.do("POST", "/api/assistant/models/delete", map[string]any{"name": "llama3.2:3b"})
	if code != http.StatusOK || out["freed"] != float64(2_019_393_189) || out["switched"] != "mistral:7b" {
		t.Fatalf("delete: %d %v", code, out)
	}
	var provs []store.AssistantProvider
	s.store.Read(func(st *store.State) { provs = st.Settings.AssistantProviders })
	if provs[0].Model != "mistral:7b" || provs[1].Model != "llama3.2:3b" {
		t.Errorf("providers %+v (only the local one switches)", provs)
	}
	// The last model: the assistant is left without one.
	_, out = admin.do("POST", "/api/assistant/models/delete", map[string]any{"name": "mistral:7b"})
	if out["switched"] != "" {
		t.Errorf("last model: %v", out)
	}
	if len(f.deleted) != 2 {
		t.Errorf("deleted %v", f.deleted)
	}
	// A model no provider uses: nothing switched.
	f.models["qwen3:8b"] = "ccc"
	if _, out = admin.do("POST", "/api/assistant/models/delete", map[string]any{"name": "qwen3:8b"}); out["switched"] != "-" {
		t.Errorf("unused model: %v", out)
	}
}

func TestSameModel(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"mistral", "mistral:latest", true},
		{"mistral:7b", "mistral:latest", false},
		{"hf.co/org/model", "hf.co/org/model:latest", true},
		{"Llama3.2:3B", "llama3.2:3b", true},
	} {
		if sameModel(c.a, c.b) != c.want {
			t.Errorf("%v", c)
		}
	}
}
