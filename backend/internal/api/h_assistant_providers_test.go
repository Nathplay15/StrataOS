package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"strataos/internal/store"
)

// The single setting of 0.15.5 becomes the first provider.
func TestAssistantMigrateProviders(t *testing.T) {
	set := store.Settings{AssistantURL: "http://127.0.0.1:11434/v1", AssistantModel: "qwen3:0.6b", AssistantLight: "on"}
	if !set.MigrateAssistant() || len(set.AssistantProviders) != 1 || set.AssistantURL != "" || set.AssistantModel != "" {
		t.Fatalf("endpoint: %+v", set)
	}
	p := set.AssistantProviders[0]
	if p.Kind != "endpoint" || p.Model != "qwen3:0.6b" || p.Light != "on" || p.Name != "Local (Ollama)" || set.AssistantDefault != p.ID {
		t.Fatalf("provider: %+v", p)
	}
	gpt := store.Settings{AssistantProvider: "chatgpt", AssistantModel: "gpt-5", ChatGPTRefresh: "rt", ChatGPTEmail: "a@b.c"}
	if !gpt.MigrateAssistant() || gpt.AssistantProviders[0].Kind != "chatgpt" || gpt.AssistantProviders[0].ChatGPTRefresh != "rt" || gpt.ChatGPTRefresh != "" {
		t.Fatalf("chatgpt: %+v", gpt)
	}
	if (&store.Settings{}).MigrateAssistant() {
		t.Fatal("nothing to migrate")
	}
}

// Providers: masked secrets, a masked key refused with a changed address,
// tokens never set by hand, and the choice of a provider per conversation.
func TestAssistantProviders(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{} // model -> Authorization
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		got[body.Model] = r.Header.Get("Authorization")
		mu.Unlock()
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok `+body.Model+`"}}]}`)
	}))
	t.Cleanup(llm.Close)
	s, ts, tok := chatgptServer(t)
	s.assistantProviderRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Settings.AssistantProviders = []store.AssistantProvider{
			{ID: "local", Name: "Local", Kind: "endpoint", URL: llm.URL, Model: "small"},
			{ID: "cloud", Name: "Cloud", Kind: "endpoint", URL: llm.URL + "/v1", Key: "sk-cloud", Model: "big"},
			{ID: "gpt", Name: "ChatGPT", Kind: "chatgpt", Model: "gpt-5", ChatGPTRefresh: "rt-secret"},
		}
		st.Settings.AssistantDefault = "local"
		return nil
	})
	out, code := assistantPost(t, ts, tok, "GET", "/api/assistant/providers", nil)
	if code != 200 || strings.Contains(string(out), "sk-cloud") || strings.Contains(string(out), "rt-secret") {
		t.Fatalf("list: %d %s", code, out)
	}
	var list struct {
		Providers []store.AssistantProvider `json:"providers"`
		Default   string                    `json:"default"`
	}
	_ = json.Unmarshal(out, &list)
	// A masked key with another address is refused.
	list.Providers[1].URL = "https://evil.example.net/v1"
	if out, code = assistantPost(t, ts, tok, "PUT", "/api/assistant/providers", list); code != 400 || !strings.Contains(string(out), "type its API key again") {
		t.Fatalf("moved key: %d %s", code, out)
	}
	list.Providers[1].URL = llm.URL + "/v1"
	list.Providers[2].ChatGPTRefresh = "forged" // never taken from a request
	list.Default = "cloud"
	if out, code = assistantPost(t, ts, tok, "PUT", "/api/assistant/providers", list); code != 200 {
		t.Fatalf("save: %d %s", code, out)
	}
	s.store.Read(func(st *store.State) {
		ps := st.Settings.AssistantProviders
		if ps[1].Key != "sk-cloud" || ps[2].ChatGPTRefresh != "rt-secret" || st.Settings.AssistantDefault != "cloud" {
			t.Fatalf("saved: %+v", ps)
		}
	})
	// The settings page cannot change the providers (older copies of it).
	var set map[string]any
	out, _ = assistantPost(t, ts, tok, "GET", "/api/settings", nil)
	_ = json.Unmarshal(out, &set)
	if set["assistantModel"] != "big" || set["assistantKey"] != "********" {
		t.Fatalf("legacy view: %v %v", set["assistantModel"], set["assistantKey"])
	}
	set["assistantProviders"] = []any{}
	set["assistantModel"] = "bigger" // an older app changing the model
	if out, code = assistantPost(t, ts, tok, "PUT", "/api/settings", set); code != 200 {
		t.Fatalf("settings: %d %s", code, out)
	}
	s.store.Read(func(st *store.State) {
		if len(st.Settings.AssistantProviders) != 3 || st.Settings.AssistantProviders[1].Model != "bigger" || st.Settings.AssistantModel != "" {
			t.Fatalf("after settings: %+v", st.Settings.AssistantProviders)
		}
	})
	// The config lists the providers, never a key.
	out, _ = assistantPost(t, ts, tok, "GET", "/api/assistant/config", nil)
	if strings.Contains(string(out), "sk-cloud") || !strings.Contains(string(out), `"default":"cloud"`) {
		t.Fatalf("config: %s", out)
	}
	// One conversation on the local provider, another model for it; the
	// conversation keeps its choice.
	out, code = assistantPost(t, ts, tok, "POST", "/api/assistant/chat", map[string]any{"messages": []map[string]string{{"role": "user", "content": "hi"}}, "provider": "local", "model": "tiny"})
	if code != 200 || !strings.Contains(string(out), "ok tiny") {
		t.Fatalf("chat: %d %s", code, out)
	}
	var reply struct {
		ConversationID string `json:"conversationId"`
	}
	_ = json.Unmarshal(out, &reply)
	out, _ = assistantPost(t, ts, tok, "POST", "/api/assistant/chat", map[string]any{"messages": []map[string]string{{"role": "user", "content": "hi"}, {"role": "assistant", "content": "ok"}, {"role": "user", "content": "again"}}, "conversationId": reply.ConversationID})
	if !strings.Contains(string(out), "ok tiny") {
		t.Fatalf("followed conversation: %s", out)
	}
	out, _ = assistantPost(t, ts, tok, "POST", "/api/assistant/chat", map[string]any{"messages": []map[string]string{{"role": "user", "content": "hi"}}})
	if !strings.Contains(string(out), "ok bigger") || got["bigger"] != "Bearer sk-cloud" || got["tiny"] != "" {
		t.Fatalf("default provider: %s %v", out, got)
	}
	if out, code = assistantPost(t, ts, tok, "POST", "/api/assistant/chat", map[string]any{"messages": []map[string]string{{"role": "user", "content": "hi"}}, "provider": "nope"}); code != 400 {
		t.Fatalf("unknown provider: %d %s", code, out)
	}
}

// The device-code sign-in against a mock of auth.openai.com: pending while
// the code is not approved, then the authorization code and its verifier
// are exchanged (form-encoded, device callback) and stored in a provider.
func TestChatGPTDeviceSignIn(t *testing.T) {
	var mu sync.Mutex
	approved := false
	var exchange url.Values
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/accounts/deviceauth/usercode":
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["client_id"] != chatgptClientID {
				t.Errorf("usercode request = %v", req)
			}
			_, _ = io.WriteString(w, `{"device_auth_id":"dev-1","user_code":"ABCD-1234","interval":"0"}`)
		case "/api/accounts/deviceauth/token":
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["device_auth_id"] != "dev-1" || req["user_code"] != "ABCD-1234" {
				t.Errorf("poll = %v", req)
			}
			if !approved {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = io.WriteString(w, `{"authorization_code":"ac-1","code_challenge":"x","code_verifier":"ver-1"}`)
		case "/oauth/token":
			_ = r.ParseForm()
			exchange = r.PostForm
			tokenAnswer(w, "at-d", "rt-d", 3600)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(auth.Close)
	overrideChatgptURLs(t, auth.URL+"/oauth/token", auth.URL)
	old := chatgptIssuer
	chatgptIssuer = auth.URL
	t.Cleanup(func() { chatgptIssuer = old })

	s, ts, tok := chatgptServer(t)
	out, code := assistantPost(t, ts, tok, "POST", "/api/assistant/chatgpt/device/start", map[string]string{})
	var start struct {
		ID, UserCode, Verification string
	}
	_ = json.Unmarshal(out, &start)
	if code != 200 || start.UserCode != "ABCD-1234" || start.Verification != auth.URL+"/codex/device" || strings.Contains(string(out), "dev-1") {
		t.Fatalf("start: %d %s", code, out)
	}
	out, code = assistantPost(t, ts, tok, "POST", "/api/assistant/chatgpt/device/poll", map[string]string{"id": start.ID})
	if code != 200 || !strings.Contains(string(out), `"done":false`) {
		t.Fatalf("pending: %d %s", code, out)
	}
	mu.Lock()
	approved = true
	mu.Unlock()
	s.chatgptMu.Lock()
	s.chatgptDevices[start.ID].next = s.chatgptDevices[start.ID].next.Add(-10 * time.Second)
	s.chatgptMu.Unlock()
	out, code = assistantPost(t, ts, tok, "POST", "/api/assistant/chatgpt/device/poll", map[string]string{"id": start.ID})
	if code != 200 || !strings.Contains(string(out), `"done":true`) || !strings.Contains(string(out), "bob@example.com") {
		t.Fatalf("approved: %d %s", code, out)
	}
	if exchange.Get("code") != "ac-1" || exchange.Get("code_verifier") != "ver-1" || exchange.Get("redirect_uri") != auth.URL+"/deviceauth/callback" || exchange.Get("grant_type") != "authorization_code" {
		t.Fatalf("exchange = %v", exchange)
	}
	s.store.Read(func(st *store.State) {
		p := st.Settings.AssistantProviderByID("")
		if p == nil || p.Kind != "chatgpt" || p.ChatGPTRefresh != "rt-d" || p.ChatGPTAccount != "acct-1" {
			t.Fatalf("provider = %+v", p)
		}
	})
	// The code is used once.
	if _, code = assistantPost(t, ts, tok, "POST", "/api/assistant/chatgpt/device/poll", map[string]string{"id": start.ID}); code != 400 {
		t.Fatalf("reused: %d", code)
	}
}

// A pasted address is checked with clear messages.
func TestChatGPTCallbackCheck(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "paste the address",
		"not a url":              "paste the whole callback address",
		"http://localhost:1455/": "carries no code",
		"http://localhost:1455/auth/callback?error=access_denied&error_description=The+user+said+no": "The user said no",
	} {
		if _, _, err := chatgptCallback(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", in, err)
		}
	}
	if c, st, err := chatgptCallback("  http://localhost:1455/auth/callback?code=c1&state=s1 "); err != nil || c != "c1" || st != "s1" {
		t.Fatalf("valid: %v", err)
	}
}

// The model lists: OpenAI-compatible /models, Ollama /api/tags, the Codex
// catalog of a ChatGPT account and its maintained fallback.
func TestAssistantProviderModels(t *testing.T) {
	catalogUp := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"qwen3:0.6b","details":{"parameter_size":"0.6B"}}]}`)
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer sk-x" {
				w.WriteHeader(401)
				_, _ = io.WriteString(w, `{"error":{"message":"Incorrect API key provided"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"data":[{"id":"gpt-b"},{"id":"gpt-a"}]}`)
		case "/codex/models":
			if !catalogUp || r.URL.Query().Get("client_version") == "" || r.Header.Get("Authorization") != "Bearer at" {
				w.WriteHeader(500)
				return
			}
			_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-hidden","visibility":"hide","priority":1},{"slug":"gpt-two","visibility":"list","priority":3},{"slug":"gpt-one","display_name":"GPT One","visibility":"list","priority":2}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	overrideChatgptURLs(t, srv.URL+"/token", srv.URL+"/codex")
	s, ts, tok := chatgptServer(t)
	s.assistantCatalogRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Settings.AssistantProviders = []store.AssistantProvider{
			{ID: "cloud", Kind: "endpoint", URL: srv.URL + "/v1", Key: "sk-x", Model: "gpt-a"},
			{ID: "gpt", Kind: "chatgpt", Model: "gpt-one", ChatGPTAccess: "at", ChatGPTRefresh: "rt", ChatGPTExpires: time.Now().Add(time.Hour)},
		}
		return nil
	})
	check := func(body any, want string) {
		t.Helper()
		out, code := assistantPost(t, ts, tok, "POST", "/api/assistant/providers/models", body)
		if code != 200 || !strings.Contains(string(out), want) {
			t.Fatalf("%v: %d %s", body, code, out)
		}
	}
	// srv is on 127.0.0.1: taken for an Ollama server, /api/tags first.
	check(map[string]string{"kind": "endpoint", "url": srv.URL + "/v1"}, `"id":"qwen3:0.6b","name":"qwen3:0.6b (0.6B)"`)
	check(map[string]string{"id": "gpt"}, `"listed":true,"models":[{"id":"gpt-one","name":"GPT One"},{"id":"gpt-two"}]`)
	catalogUp = false
	check(map[string]string{"id": "gpt"}, `"listed":false`)
	// A masked key with another address is refused.
	out, code := assistantPost(t, ts, tok, "POST", "/api/assistant/providers/models", map[string]string{"id": "cloud", "kind": "endpoint", "url": "https://evil.example.net/v1", "key": "********"})
	if code != 400 || !strings.Contains(string(out), "type its API key again") {
		t.Fatalf("moved key: %d %s", code, out)
	}
	// /models of an OpenAI-compatible key (Ollama detection off: not a
	// local address).
	set := store.Settings{AssistantURL: srv.URL + "/v1", AssistantKey: "sk-x"}
	models, err := openaiModels(t.Context(), set)
	if err != nil || len(models) != 2 || models[0].ID != "gpt-a" {
		t.Fatalf("openai: %v %v", models, err)
	}
	set.AssistantKey = "bad"
	if _, err := openaiModels(t.Context(), set); err == nil || !strings.Contains(err.Error(), "Incorrect API key") {
		t.Fatalf("refusal: %v", err)
	}
}
