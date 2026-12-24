package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCleanAPIKey(t *testing.T) {
	for in, want := range map[string]string{
		"  sk-abc  ":                   "sk-abc",
		"\"sk-abc\"\n":                 "sk-abc",
		"Bearer sk-abc":                "sk-abc",
		"bearer   sk-abc":              "sk-abc",
		"MISTRAL_API_KEY=abcd1234":     "abcd1234",
		"export":                       "export",
		"sk-​abc":                      "sk-abc",
		"abc==":                        "abc==",
		"'sk-ant-api03-xyz'":           "sk-ant-api03-xyz",
		"DEEPSEEK_API_KEY=\"sk-1234\"": "sk-1234",
	} {
		if got := cleanAPIKey(in); got != want {
			t.Errorf("cleanAPIKey(%q) = %q, want %q", in, got, want)
		}
	}
	if apiKeyProblem("") == "" || apiKeyProblem("sk-abc def ghij klmn") == "" || apiKeyProblem("short") == "" || apiKeyProblem(strings.Repeat("a", 600)) == "" {
		t.Fatal("bad keys accepted")
	}
	if p := apiKeyProblem("sk-1234567890abcdef"); p != "" {
		t.Fatal(p)
	}
}

// Each refusal of the provider becomes a plain sentence that says what to
// do, with the provider's answer kept as the technical detail.
func TestAssistantPresetCheckErrors(t *testing.T) {
	var status int
	var body string
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer llm.Close()
	old := assistantPresets
	t.Cleanup(func() { assistantPresets = old })
	assistantPresets = []assistantPreset{
		{ID: "kimi", Name: "Kimi", URL: llm.URL + "/v1", KeyURL: "https://x", NeedsKey: true, Prefer: []string{"kimi-k3"}},
		{ID: "anthropic", Name: "Anthropic Claude", URL: llm.URL + "/v1", KeyURL: "https://x", NeedsKey: true, Prefer: []string{"claude-opus-5-5"}, Native: "anthropic"},
	}
	s, ts, tok := chatgptServer(t)
	s.assistantPresetRoutes()
	call := func(preset, key string) (int, map[string]string) {
		b, _ := json.Marshal(map[string]string{"preset": preset, "key": key})
		req, _ := http.NewRequest("POST", ts.URL+"/api/assistant/presets/check", strings.NewReader(string(b)))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	const key = "sk-1234567890abcdef"
	for _, c := range []struct {
		preset, key string
		status      int
		body        string
		code, words string
	}{
		{"kimi", key, 401, `{"error":{"type":"incorrect_api_key_error","message":"Incorrect API key provided"}}`, "auth", "Kimi refused the key"},
		{"kimi", "sk-ant-api03-abcdefghijkl", 401, `{"error":{"message":"Invalid Authentication"}}`, "auth", "looks like a key of Anthropic Claude"},
		{"kimi", key, 429, `{"error":{"type":"exceeded_current_quota_error","message":"Account balance is insufficient or the account has been disabled"}}`, "no-credit", "no credit left"},
		{"kimi", key, 429, `{"error":{"type":"rate_limit_reached_error","message":"Organization-level RPM limit reached"}}`, "busy", "too many requests"},
		{"kimi", key, 503, `oops`, "provider-down", "not available right now"},
		{"anthropic", key, 402, `{"type":"error","error":{"type":"billing_error","message":"Your credit balance is too low"}}`, "no-credit", "Anthropic Claude account has no credit"},
		{"anthropic", key, 403, `{"type":"error","error":{"type":"permission_error","message":"no"}}`, "forbidden", "does not allow it here"},
		{"anthropic", "sk-ant-api03-abcdefghijkl", 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, "auth", "Anthropic Claude refused the key"},
	} {
		status, body = c.status, c.body
		code, out := call(c.preset, c.key)
		if code != 400 || out["code"] != c.code || !strings.Contains(out["error"], c.words) || !strings.Contains(out["detail"], fmt.Sprint(c.status)) {
			t.Errorf("%s %d: %d %v", c.preset, c.status, code, out)
		}
		if strings.Contains(out["error"], key) || strings.Contains(out["detail"], key) {
			t.Errorf("the key is repeated in the answer: %v", out)
		}
	}
	// A 404 (wrong address) keeps the endpoint's own words.
	status, body = 404, `{"message":"not here"}`
	if code, out := call("kimi", key); code != 400 || !strings.Contains(out["error"], "answered 404: not here") {
		t.Errorf("404: %d %v", code, out)
	}
	if code, out := call("kimi", "sk-12 34"); code != 400 || !strings.Contains(out["error"], "too short") && !strings.Contains(out["error"], "spaces") {
		t.Errorf("spaces: %d %v", code, out)
	}
}
