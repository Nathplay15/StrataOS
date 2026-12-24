package api

// AI providers in one click (0.16): a table of the usual providers with
// their real address (checked in their documentation, December 2026), the
// page where a key is made, and the models to prefer as default. The
// settings pick a preset, the administrator pastes the key, and
// POST /api/assistant/presets/check tests it by reading the provider's model
// list, then proposes a default model. The key is only used for that call:
// it is saved like any other provider key (masked afterwards).

import (
	"net/http"
	"slices"
	"strings"

	"strataos/internal/store"
)

// assistantPreset is one provider of the one-click list.
type assistantPreset struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	// KeyURL: the provider's page where an API key is created ("" for a
	// local engine, which needs none).
	KeyURL string `json:"keyUrl,omitempty"`
	// NeedsKey: false for a local engine.
	NeedsKey bool `json:"needsKey"`
	// Prefer: default models in order of preference; the first one the
	// provider lists is chosen (else its first model).
	Prefer []string `json:"prefer"`
	// Native: the provider is not OpenAI-compatible and is spoken to with
	// its own API (Anthropic's Messages API).
	Native string `json:"native,omitempty"`
	// NoSignIn: the provider documents no sign-in that an app installed on
	// a NAS can use with the person's account (checked for 0.21): the
	// interface says so, so nobody looks for one.
	NoSignIn bool `json:"noSignIn,omitempty"`
}

// assistantPresets: base URLs and key pages from each provider's
// documentation (see the release notes of 0.16 for the sources; Mistral's
// key page as its documentation gives it since 2026: docs.mistral.ai
// /admin/identity-access/api-keys).
var assistantPresets = []assistantPreset{
	{ID: "mistral", Name: "Mistral", URL: "https://api.mistral.ai/v1", KeyURL: "https://console.mistral.ai/home?profile_dialog=api-keys", NeedsKey: true, NoSignIn: true,
		Prefer: []string{"mistral-medium-latest", "mistral-large-latest", "mistral-small-latest"}},
	{ID: "deepseek", Name: "DeepSeek", URL: "https://api.deepseek.com", KeyURL: "https://platform.deepseek.com/api_keys", NeedsKey: true, NoSignIn: true,
		Prefer: []string{"deepseek-flash", "deepseek-v4-pro", "deepseek-chat"}},
	{ID: "kimi", Name: "Kimi (Moonshot)", URL: "https://api.moonshot.ai/v1", KeyURL: "https://platform.kimi.ai/console/api-keys", NeedsKey: true, NoSignIn: true,
		Prefer: []string{"kimi-k3", "kimi-k3.1-pro", "kimi-latest"}},
	{ID: "anthropic", Name: "Anthropic Claude", URL: "https://api.anthropic.com/v1", KeyURL: "https://platform.claude.com/keys/api-keys", NeedsKey: true, NoSignIn: true,
		Prefer: []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5"}, Native: "anthropic"},
	{ID: "openai", Name: "OpenAI", URL: "https://api.openai.com/v1", KeyURL: "https://platform.openai.com/api-keys", NeedsKey: true,
		Prefer: []string{"gpt-6.2-astra", "gpt-6.2-sol", "gpt-6-luna"}},
	{ID: "openrouter", Name: "OpenRouter", URL: "https://openrouter.ai/api/v1", KeyURL: "https://openrouter.ai/keys", NeedsKey: true,
		Prefer: []string{"anthropic/claude-opus-5-5", "openai/gpt-6.2-astra", "anthropic/claude-sonnet-5-5"}},
	{ID: "groq", Name: "Groq", URL: "https://api.groq.com/openai/v1", KeyURL: "https://console.groq.com/keys", NeedsKey: true,
		Prefer: []string{"openai/gpt-oss-120b", "llama-3.3-70b-versatile", "llama-3.1-8b-instant"}},
	{ID: "gemini", Name: "Google Gemini", URL: "https://generativelanguage.googleapis.com/v1beta/openai", KeyURL: "https://aistudio.google.com/apikey", NeedsKey: true,
		Prefer: []string{"gemini-3.8-flash", "gemini-flash-latest"}},
	{ID: "ollama", Name: "Local (Ollama)", URL: "http://127.0.0.1:11434/v1", NeedsKey: false,
		Prefer: []string{"qwen3:4b", "llama3.2:3b"}},
}

func findAssistantPreset(id string) *assistantPreset {
	for i := range assistantPresets {
		if assistantPresets[i].ID == id {
			return &assistantPresets[i]
		}
	}
	return nil
}

// pickDefaultModel returns the first preferred model the provider lists
// (exactly, or as "models/<id>" for Gemini), else the first listed model.
func pickDefaultModel(models []providerModel, prefer []string) string {
	for _, want := range prefer {
		for _, m := range models {
			if m.ID == want || strings.TrimPrefix(m.ID, "models/") == want {
				return want
			}
		}
	}
	if len(models) > 0 {
		return models[0].ID
	}
	return ""
}

func (s *Server) assistantPresetRoutes() {
	s.admin("GET /api/assistant/presets", func(r *http.Request) (any, error) {
		return map[string]any{"presets": assistantPresets}, nil
	})

	// Test a key: read the provider's model list with it and propose a
	// default model. Nothing is saved; the key is never written to a log.
	s.admin("POST /api/assistant/presets/check", func(r *http.Request) (any, error) {
		var req struct {
			Preset string `json:"preset"`
			Key    string `json:"key"`
			URL    string `json:"url"` // Ollama on another machine
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		p := findAssistantPreset(req.Preset)
		if p == nil {
			return nil, badRequest("unknown provider")
		}
		req.Key = cleanAPIKey(req.Key)
		if p.NeedsKey {
			if msg := apiKeyProblem(req.Key); msg != "" {
				return nil, badRequest(msg)
			}
		} else if len(req.Key) > 512 {
			return nil, badRequest("invalid characters")
		}
		u := p.URL
		if p.ID == "ollama" && strings.TrimSpace(req.URL) != "" {
			u = strings.TrimSpace(req.URL)
			if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
				return nil, badRequest("invalid assistant URL")
			}
		}
		var set store.Settings
		s.store.Read(func(st *store.State) { set = st.Settings })
		prov := store.AssistantProvider{ID: "edit", Kind: "endpoint", URL: u, Key: req.Key}
		models, _, err := s.providerModels(r.Context(), set.ProjectAssistant(&prov))
		if err != nil {
			return nil, keyCheckError(p, req.Key, err)
		}
		if models == nil {
			models = []providerModel{}
		}
		// A long list (OpenRouter has hundreds): the preferred ones first.
		slices.SortStableFunc(models, func(a, b providerModel) int {
			ia, ib := slices.Index(p.Prefer, a.ID), slices.Index(p.Prefer, b.ID)
			if ia < 0 {
				ia = len(p.Prefer)
			}
			if ib < 0 {
				ib = len(p.Prefer)
			}
			return ia - ib
		})
		return map[string]any{"ok": true, "url": u, "models": models, "model": pickDefaultModel(models, p.Prefer)}, nil
	})
}
