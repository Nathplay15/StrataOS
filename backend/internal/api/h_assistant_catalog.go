package api

// The models a provider offers (0.15.6), for the model lists of the
// settings and of the assistant: GET /v1/models of an OpenAI-compatible
// key, /api/tags of an Ollama server, and for a ChatGPT account the
// catalog the Codex backend lists for it (GET /backend-api/codex/models,
// as the Codex CLI reads it), else a maintained list. The calls go out the
// way the chat does (llmClient, to the address the administrator set).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"strataos/internal/store"
)

// chatgptClientVersion is sent as client_version to the Codex catalog: the
// backend leaves out the models newer clients need.
const chatgptClientVersion = "0.173.0"

// chatgptKnownModels is the maintained list used when the catalog cannot be
// read (from openai/codex, codex-rs/models-manager/models.json, the models
// shown in its picker, December 2026).
var chatgptKnownModels = []string{"gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-terra", "gpt-6.1-sol", "gpt-6-astra", "gpt-6-sol", "gpt-6-luna",
	"gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5"}

type providerModel struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// providerModels lists the models of one provider (projected settings).
// listed=false: the list is the maintained one, not the provider's.
func (s *Server) providerModels(ctx context.Context, set store.Settings) (models []providerModel, listed bool, err error) {
	if set.AssistantProvider == "chatgpt" {
		models, err = s.chatgptModels(ctx, set)
		if err == nil && len(models) > 0 {
			return models, true, nil
		}
		for _, m := range chatgptKnownModels {
			models = append(models, providerModel{ID: m})
		}
		return models, false, nil
	}
	if set.AssistantURL == "" {
		return nil, false, badRequest("the assistant is not configured: set it up in Settings")
	}
	if isAnthropicEndpoint(set.AssistantURL) {
		models, err = anthropicModels(ctx, set)
		return models, err == nil, err
	}
	if isOllamaEndpoint(set.AssistantURL) {
		if models, err = ollamaModelsAt(ctx, set.AssistantURL); err == nil {
			return models, true, nil
		}
	}
	models, err = openaiModels(ctx, set)
	if err != nil {
		return nil, false, err
	}
	return models, true, nil
}

// getJSON performs one GET of the model list and decodes it; a refusal
// returns the provider's own words.
func getJSON(ctx context.Context, endpoint string, header http.Header, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return badRequest("invalid assistant URL")
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := llmClient.Do(req)
	if err != nil {
		return llmDoError(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		pe := &providerHTTPError{Status: resp.StatusCode, Msg: providerMessage(raw)}
		if pe.Msg != "" {
			return &Error{Status: http.StatusBadRequest, Msg: fmt.Sprintf("the assistant endpoint %s answered %d: %s", req.URL, resp.StatusCode, pe.Msg), Err: pe}
		}
		return &Error{Status: http.StatusBadRequest, Msg: fmt.Sprintf("the assistant endpoint %s answered %d", req.URL, resp.StatusCode), Err: pe}
	}
	if json.Unmarshal(raw, out) != nil {
		return badRequest(fmt.Sprintf("the assistant endpoint %s answered %d with an invalid body", req.URL, resp.StatusCode))
	}
	return nil
}

// openaiModels reads GET <base>/models (OpenAI, Mistral, Groq, OpenRouter,
// Ollama's /v1…).
func openaiModels(ctx context.Context, set store.Settings) ([]providerModel, error) {
	base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(set.AssistantURL), "/"), "/chat/completions")
	h := http.Header{}
	if set.AssistantKey != "" {
		h.Set("Authorization", "Bearer "+set.AssistantKey)
	}
	type entry struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var out struct {
		Data []entry `json:"data"`
	}
	var raw json.RawMessage
	if err := getJSON(ctx, base+"/models", h, &raw); err != nil {
		return nil, err
	}
	// {"data":[…]} for most providers; some document a bare list.
	if json.Unmarshal(raw, &out) != nil {
		_ = json.Unmarshal(raw, &out.Data)
	}
	var models []providerModel
	for _, m := range out.Data {
		if modelNameRe.MatchString(m.ID) {
			models = append(models, providerModel{ID: m.ID, Name: m.Name})
		}
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return models, nil
}

// ollamaModelsAt reads /api/tags of the Ollama server of an endpoint
// (http://host:11434/v1 → http://host:11434/api/tags).
func ollamaModelsAt(ctx context.Context, endpoint string) ([]providerModel, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return nil, badRequest("invalid assistant URL")
	}
	u.Path, u.RawQuery = "/api/tags", ""
	var tags ollamaTags
	if err := getJSON(ctx, u.String(), nil, &tags); err != nil {
		return nil, err
	}
	var models []providerModel
	for _, m := range tags.Models {
		name := m.Name
		if m.Details.ParameterSize != "" {
			name += " (" + m.Details.ParameterSize + ")"
		}
		models = append(models, providerModel{ID: m.Name, Name: name})
	}
	return models, nil
}

// chatgptModels reads the catalog the Codex backend offers the account.
func (s *Server) chatgptModels(ctx context.Context, set store.Settings) ([]providerModel, error) {
	acc, err := s.chatgptToken(ctx, set.AssistantProviderID, false)
	if err != nil {
		return nil, err
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+acc)
	h.Set("originator", "codex_cli_rs")
	if set.ChatGPTAccount != "" {
		h.Set("chatgpt-account-id", set.ChatGPTAccount)
	}
	var out struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
			Priority    int    `json:"priority"`
		} `json:"models"`
	}
	if err := getJSON(ctx, chatgptAPIBase+"/models?client_version="+chatgptClientVersion, h, &out); err != nil {
		return nil, err
	}
	sort.SliceStable(out.Models, func(i, j int) bool { return out.Models[i].Priority < out.Models[j].Priority })
	var models []providerModel
	for _, m := range out.Models {
		if (m.Visibility == "" || m.Visibility == "list") && modelNameRe.MatchString(m.Slug) {
			models = append(models, providerModel{ID: m.Slug, Name: m.DisplayName})
		}
	}
	return models, nil
}

func (s *Server) assistantCatalogRoutes() {
	// The models of a provider: a saved one by id, or the one being edited
	// in the settings (kind, url and key as typed; a masked key is the
	// saved one's, only with its address unchanged).
	s.admin("POST /api/assistant/providers/models", func(r *http.Request) (any, error) {
		var req store.AssistantProvider
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		s.assistantMigrate()
		var set store.Settings
		s.store.Read(func(st *store.State) { set = st.Settings })
		var saved *store.AssistantProvider
		for i := range set.AssistantProviders {
			if set.AssistantProviders[i].ID == req.ID {
				saved = &set.AssistantProviders[i]
			}
		}
		p := req
		switch {
		case req.Kind == "" && saved != nil:
			p = *saved // a saved provider as it is
		case req.Kind == "chatgpt":
			if saved == nil || saved.Kind != "chatgpt" {
				return nil, badRequest("no ChatGPT account is connected")
			}
			p = *saved
		default:
			p.Kind = "endpoint"
			p.URL = strings.TrimSpace(p.URL)
			if !strings.HasPrefix(p.URL, "http://") && !strings.HasPrefix(p.URL, "https://") {
				return nil, badRequest("invalid assistant URL")
			}
			if p.Key == masked {
				if saved == nil || saved.URL != p.URL {
					return nil, badRequest("the assistant address changed: type its API key again")
				}
				p.Key = saved.Key
			}
		}
		if p.ID == "" {
			p.ID = "edit"
		}
		models, listed, err := s.providerModels(r.Context(), set.ProjectAssistant(&p))
		if err != nil {
			return nil, err
		}
		if models == nil {
			models = []providerModel{}
		}
		return map[string]any{"models": models, "listed": listed}, nil
	})
}
