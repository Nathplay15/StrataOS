package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"strataos/internal/store"
)

// Every preset has an https address (Ollama: local http), a key page when
// it needs a key, preferred models, and a unique id.
func TestAssistantPresetsTable(t *testing.T) {
	seen := map[string]bool{}
	want := []string{"mistral", "deepseek", "kimi", "anthropic", "openai", "openrouter", "groq", "gemini", "ollama"}
	for _, p := range assistantPresets {
		if seen[p.ID] {
			t.Fatalf("duplicate preset %s", p.ID)
		}
		seen[p.ID] = true
		if p.NeedsKey && (!strings.HasPrefix(p.URL, "https://") || !strings.HasPrefix(p.KeyURL, "https://")) {
			t.Errorf("%s: cloud presets use https: %q %q", p.ID, p.URL, p.KeyURL)
		}
		if len(p.Prefer) == 0 {
			t.Errorf("%s: no preferred model", p.ID)
		}
		for _, m := range p.Prefer {
			if !modelNameRe.MatchString(m) {
				t.Errorf("%s: invalid model %q", p.ID, m)
			}
		}
	}
	for _, id := range want {
		if !seen[id] {
			t.Errorf("missing preset %s", id)
		}
	}
	if !isAnthropicEndpoint(findAssistantPreset("anthropic").URL) || isAnthropicEndpoint(findAssistantPreset("openai").URL) {
		t.Fatal("Anthropic detection")
	}
	if findAssistantPreset("ollama").NeedsKey {
		t.Fatal("Ollama needs no key")
	}
}

func TestPickDefaultModel(t *testing.T) {
	ms := []providerModel{{ID: "a"}, {ID: "models/gemini-3.8-flash"}, {ID: "big"}}
	if got := pickDefaultModel(ms, []string{"nope", "big"}); got != "big" {
		t.Fatal(got)
	}
	if got := pickDefaultModel(ms, []string{"gemini-3.8-flash"}); got != "gemini-3.8-flash" {
		t.Fatal(got)
	}
	if got := pickDefaultModel(ms, []string{"x"}); got != "a" {
		t.Fatal(got)
	}
	if pickDefaultModel(nil, []string{"x"}) != "" {
		t.Fatal("empty list")
	}
}

func TestAnthropicBase(t *testing.T) {
	for in, want := range map[string]string{
		"https://api.anthropic.com/v1":           "https://api.anthropic.com/v1",
		"https://api.anthropic.com/v1/":          "https://api.anthropic.com/v1",
		"https://api.anthropic.com":              "https://api.anthropic.com/v1",
		"https://api.anthropic.com/v1/messages/": "https://api.anthropic.com/v1",
	} {
		if got := anthropicBase(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// The conversation in the OpenAI shape becomes a Messages request: system
// apart, tool calls as tool_use, consecutive tool answers in one user turn,
// and kept native blocks (thinking) sent back unchanged.
func TestAnthropicBody(t *testing.T) {
	set := store.Settings{AssistantModel: "claude-opus-5-5"}
	tc1 := llmToolCall{ID: "t1", Type: "function"}
	tc1.Function.Name, tc1.Function.Arguments = "nas_status", `{}`
	tc2 := llmToolCall{ID: "t2", Type: "function"}
	tc2.Function.Name, tc2.Function.Arguments = "list_disks", `{"x":"y"}`
	native := json.RawMessage(`[{"type":"thinking","thinking":"hm","signature":"sig"},{"type":"tool_use","id":"t3","name":"list_volumes","input":{}}]`)
	conv := []assistantMessage{
		{Role: "system", Content: assistantPrompt},
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "let me look", ToolCalls: []llmToolCall{tc1, tc2}},
		{Role: "tool", ToolCallID: "t1", Content: "ok"},
		{Role: "tool", ToolCallID: "t2", Content: ""},
		{Role: "assistant", Native: native},
		{Role: "tool", ToolCallID: "t3", Content: "vols"},
	}
	b := anthropicBody(set, conv, true)
	if b["system"] != assistantPrompt || b["stream"] != true || b["model"] != "claude-opus-5-5" || b["fallbacks"] != "default" {
		t.Fatalf("body: %v", b)
	}
	raw, _ := json.Marshal(b["messages"])
	var msgs []struct {
		Role    string           `json:"role"`
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(raw, &msgs); err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 5 {
		t.Fatalf("messages: %s", raw)
	}
	if msgs[1].Role != "assistant" || len(msgs[1].Content) != 3 || msgs[1].Content[1]["type"] != "tool_use" || msgs[1].Content[2]["input"].(map[string]any)["x"] != "y" {
		t.Fatalf("assistant: %s", raw)
	}
	if msgs[2].Role != "user" || len(msgs[2].Content) != 2 || msgs[2].Content[1]["content"] != "(empty)" {
		t.Fatalf("tool results in one user turn: %s", raw)
	}
	if msgs[3].Content[0]["type"] != "thinking" || msgs[3].Content[0]["signature"] != "sig" {
		t.Fatalf("native blocks sent back: %s", raw)
	}
	tools, _ := b["tools"].([]map[string]any)
	if len(tools) == 0 || tools[0]["input_schema"] == nil {
		t.Fatal("tools")
	}
	if _, ok := anthropicBody(store.Settings{AssistantModel: "claude-haiku-4-5"}, conv, false)["fallbacks"]; ok {
		t.Fatal("fallbacks only for the models that take them")
	}
}

// A streamed answer: text, thinking and a tool call whose input arrives in
// pieces; the blocks are kept for the next request.
func TestAnthropicReadStream(t *testing.T) {
	stream := strings.Join([]string{
		`event: message_start`, `data: {"type":"message_start","message":{"id":"m"}}`,
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"let me"}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"SIG"}}`,
		`data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Hello "}}`,
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"there"}}`,
		`data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"tu1","name":"list_files","input":{}}}`,
		`data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`,
		`data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"/Documents\"}"}}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
		`data: {"type":"message_stop"}`,
	}, "\n")
	var text, think string
	msg, err := anthropicReadStream(strings.NewReader(stream), func(s string) { text += s }, func(s string) { think += s })
	if err != nil {
		t.Fatal(err)
	}
	if text != "Hello there" || think != "let me" || msg.Content != "Hello there" {
		t.Fatalf("text %q think %q", text, think)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].ID != "tu1" || msg.ToolCalls[0].Function.Arguments != `{"path":"/Documents"}` {
		t.Fatalf("tool calls: %+v", msg.ToolCalls)
	}
	if !strings.Contains(string(msg.Native), `"signature":"SIG"`) {
		t.Fatalf("native: %s", msg.Native)
	}
	// A refusal without any answer is an error in words.
	if _, err := anthropicReadStream(strings.NewReader(`data: {"type":"message_delta","delta":{"stop_reason":"refusal"}}`), func(string) {}, func(string) {}); err == nil {
		t.Fatal("refusal")
	}
}

// The native API is called with x-api-key and anthropic-version, never with
// a Bearer header; the model list is read from /v1/models.
func TestAnthropicChatAndModels(t *testing.T) {
	var gotPath, gotKey, gotVersion, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotKey, gotVersion, gotAuth = r.URL.Path, r.Header.Get("x-api-key"), r.Header.Get("anthropic-version"), r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"claude-opus-5-5","display_name":"Claude Opus 5.5"},{"id":"claude-haiku-5-5"}],"has_more":false}`)
		case "/v1/messages":
			_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn"}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	set := store.Settings{AssistantURL: srv.URL + "/v1", AssistantKey: "sk-ant-test", AssistantModel: "claude-opus-5-5"}
	ms, err := anthropicModels(context.Background(), set)
	if err != nil || len(ms) != 2 || ms[0].Name != "Claude Opus 5.5" || gotPath != "/v1/models" {
		t.Fatalf("models: %v %v", ms, err)
	}
	s := &Server{}
	resp, err := s.anthropicChat(context.Background(), set, []assistantMessage{{Role: "user", Content: "hello"}})
	if err != nil || resp.Choices[0].Message.Content != "hi" {
		t.Fatalf("chat: %v %v", resp, err)
	}
	if gotKey != "sk-ant-test" || gotVersion != anthropicVersion || gotAuth != "" {
		t.Fatalf("headers: key %q version %q auth %q", gotKey, gotVersion, gotAuth)
	}
}

// The preset check tests the key against the provider's model list and
// picks a default model; a missing key or an unknown preset is refused.
func TestAssistantPresetCheck(t *testing.T) {
	var auth string
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `[{"id":"mistral-tiny"},{"id":"mistral-medium-latest"}]`)
	}))
	defer llm.Close()
	old := assistantPresets
	t.Cleanup(func() { assistantPresets = old })
	assistantPresets = []assistantPreset{{ID: "mistral", Name: "Mistral", URL: llm.URL + "/v1", KeyURL: "https://x", NeedsKey: true, Prefer: []string{"mistral-medium-latest"}}}
	s, ts, tok := chatgptServer(t)
	s.assistantPresetRoutes()
	call := func(body string) (int, map[string]any) {
		req, _ := http.NewRequest("POST", ts.URL+"/api/assistant/presets/check", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	if code, out := call(`{"preset":"mistral","key":" \"Bearer sk-1234567890abcdef\"\n"}`); code != 200 || out["model"] != "mistral-medium-latest" || auth != "Bearer sk-1234567890abcdef" {
		t.Fatalf("check: %d %v %q", code, out, auth)
	}
	if code, _ := call(`{"preset":"mistral","key":""}`); code != 400 {
		t.Fatalf("no key: %d", code)
	}
	if code, _ := call(`{"preset":"nope","key":"k"}`); code != 400 {
		t.Fatalf("unknown: %d", code)
	}
}
