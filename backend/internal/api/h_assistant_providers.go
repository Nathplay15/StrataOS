package api

// Several AI providers for the assistant (0.15.6): the settings carry a list
// of providers (store.AssistantProvider) and the default one. This file
// masks them in the settings answers and merges an edited list with the
// saved one, keeping the 0.12.1 rules: a masked key is kept only while its
// address is unchanged, the ChatGPT tokens are only set by the sign-in.
// Older apps still read and write the single-provider fields: the answer
// mirrors the default provider in them, and a change made there applies to
// the default provider.

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"strataos/internal/store"
)

var assistantProviderIDRe = regexp.MustCompile(`^[a-z0-9]{1,24}$`)

// assistantLegacyView returns the single-provider fields as an older app
// sees them in GET /api/settings: the default provider, secrets masked.
func assistantLegacyView(set store.Settings) store.Settings {
	if p := set.AssistantProviderByID(""); p != nil {
		set = set.ProjectAssistant(p)
	}
	for _, p := range []*string{&set.AssistantKey, &set.ChatGPTAccess, &set.ChatGPTRefresh} {
		if *p != "" {
			*p = masked
		}
	}
	return set
}

// maskAssistantProviders hides the secrets of every provider.
func maskAssistantProviders(set *store.Settings) {
	ps := make([]store.AssistantProvider, len(set.AssistantProviders))
	for i, p := range set.AssistantProviders {
		for _, f := range []*string{&p.Key, &p.ChatGPTAccess, &p.ChatGPTRefresh} {
			if *f != "" {
				*f = masked
			}
		}
		ps[i] = p
	}
	set.AssistantProviders = ps
}

// mergeAssistantSettings handles the assistant part of PUT /api/settings:
// the providers are edited with PUT /api/assistant/providers only (a page
// holding an older copy of the list cannot undo a sign-in or a key), and a
// change of the single-provider fields applies to the default provider.
func mergeAssistantSettings(req *store.Settings, cur store.Settings) error {
	req.AssistantProviders, req.AssistantDefault = cur.AssistantProviders, cur.AssistantDefault
	return applyLegacyAssistant(req, cur)
}

// mergeAssistantProviders validates an edited list of providers against the
// saved ones (cur) and puts back the secrets the answer masked.
func mergeAssistantProviders(req *store.Settings, cur store.Settings) error {
	if len(req.AssistantProviders) > store.MaxAssistantProviders {
		return badRequest("too many assistant providers")
	}
	old := map[string]store.AssistantProvider{}
	for _, p := range cur.AssistantProviders {
		old[p.ID] = p
	}
	seen := map[string]bool{}
	out := make([]store.AssistantProvider, 0, len(req.AssistantProviders))
	for _, p := range req.AssistantProviders {
		if !assistantProviderIDRe.MatchString(p.ID) || seen[p.ID] {
			p.ID = store.NewProviderID()
		}
		seen[p.ID] = true
		prev, known := old[p.ID]
		if p.Kind == "" {
			p.Kind = "endpoint"
		}
		if p.Kind != "endpoint" && p.Kind != "chatgpt" {
			return badRequest("invalid assistant provider")
		}
		p.Name = strings.TrimSpace(p.Name)
		if len(p.Name) > 40 || strings.IndexFunc(p.Name, unicode.IsControl) >= 0 {
			return badRequest("invalid assistant provider name")
		}
		if p.Name == "" {
			p.Name = map[string]string{"endpoint": "AI", "chatgpt": "ChatGPT"}[p.Kind]
		}
		p.Model = strings.TrimSpace(p.Model)
		if p.Model != "" && !modelNameRe.MatchString(p.Model) {
			return badRequest("invalid model")
		}
		if p.Light != "" && p.Light != "on" && p.Light != "off" {
			return badRequest("invalid light mode")
		}
		p.URL = strings.TrimSpace(p.URL)
		if p.Kind == "chatgpt" {
			p.URL, p.Key = "", ""
		} else if p.URL != "" && !strings.HasPrefix(p.URL, "http://") && !strings.HasPrefix(p.URL, "https://") {
			return badRequest("invalid assistant URL")
		}
		if p.Key == masked {
			// A kept key is never sent to a new address: it may belong to
			// someone else.
			if known && prev.Key != "" && p.URL != prev.URL {
				return badRequest("the assistant address changed: type its API key again")
			}
			p.Key = ""
			if known {
				p.Key = prev.Key
			}
		} else {
			// What is often copied with a key (spaces, quotes, "Bearer ").
			p.Key = cleanAPIKey(p.Key)
		}
		if strings.ContainsAny(p.Key, "\n\r") {
			return badRequest("invalid characters")
		}
		// The account tokens come from the sign-in only.
		p.ChatGPTAccess, p.ChatGPTRefresh, p.ChatGPTAccount, p.ChatGPTEmail, p.ChatGPTExpires = "", "", "", "", time.Time{}
		if known && prev.Kind == "chatgpt" && p.Kind == "chatgpt" {
			p.ChatGPTAccess, p.ChatGPTRefresh, p.ChatGPTAccount = prev.ChatGPTAccess, prev.ChatGPTRefresh, prev.ChatGPTAccount
			p.ChatGPTEmail, p.ChatGPTExpires = prev.ChatGPTEmail, prev.ChatGPTExpires
		}
		out = append(out, p)
	}
	req.AssistantProviders = out
	if !seen[req.AssistantDefault] {
		req.AssistantDefault = ""
		if len(out) > 0 {
			req.AssistantDefault = out[0].ID
		}
	}
	return nil
}

// applyLegacyAssistant applies a change an older app made to the
// single-provider fields to the default provider (or a first provider),
// then clears those fields.
func applyLegacyAssistant(req *store.Settings, cur store.Settings) error {
	view := assistantLegacyView(cur)
	req.AssistantURL, req.AssistantModel = strings.TrimSpace(req.AssistantURL), strings.TrimSpace(req.AssistantModel)
	changed := req.AssistantURL != view.AssistantURL || req.AssistantKey != view.AssistantKey || req.AssistantModel != view.AssistantModel ||
		req.AssistantLight != view.AssistantLight || req.AssistantThink != view.AssistantThink
	oauth := strings.HasPrefix(req.AssistantProvider, "oauth:")
	if changed && !oauth && (req.AssistantURL != "" || req.AssistantModel != "") {
		if req.AssistantModel != "" && !modelNameRe.MatchString(req.AssistantModel) {
			return badRequest("invalid model")
		}
		if req.AssistantLight != "" && req.AssistantLight != "on" && req.AssistantLight != "off" {
			return badRequest("invalid light mode")
		}
		p := req.AssistantProviderByID("")
		if p == nil {
			if req.AssistantURL == "" {
				return badRequest("the assistant is not configured: set it up in Settings")
			}
			req.AssistantProviders = append(req.AssistantProviders, store.AssistantProvider{ID: store.NewProviderID(), Name: "AI", Kind: "endpoint"})
			p = &req.AssistantProviders[len(req.AssistantProviders)-1]
			req.AssistantDefault = p.ID
		}
		p.Model = req.AssistantModel
		if p.Kind == "endpoint" {
			if req.AssistantURL != "" && !strings.HasPrefix(req.AssistantURL, "http://") && !strings.HasPrefix(req.AssistantURL, "https://") {
				return badRequest("invalid assistant URL")
			}
			if req.AssistantKey == masked {
				if p.Key != "" && req.AssistantURL != p.URL {
					return badRequest("the assistant address changed: type its API key again")
				}
			} else {
				p.Key = req.AssistantKey
			}
			p.URL, p.Light, p.Think = req.AssistantURL, req.AssistantLight, req.AssistantThink
		}
	}
	if !oauth {
		req.AssistantURL, req.AssistantKey, req.AssistantModel, req.AssistantProvider = "", "", "", ""
		req.AssistantThink, req.AssistantLight = false, ""
		req.ChatGPTAccess, req.ChatGPTRefresh, req.ChatGPTAccount, req.ChatGPTEmail = "", "", "", ""
		req.ChatGPTExpires = time.Time{}
	}
	return nil
}

// assistantMigrate moves a single-provider setting written by an older
// version (a restored configuration backup, a test) into the providers.
func (s *Server) assistantMigrate() {
	var need bool
	s.store.Read(func(st *store.State) {
		set := st.Settings
		need = len(set.AssistantProviders) == 0 && (set.AssistantURL != "" || set.AssistantProvider == "chatgpt" && set.ChatGPTRefresh != "")
	})
	if need {
		_ = s.store.Update(func(st *store.State) error {
			st.Settings.MigrateAssistant()
			return nil
		})
	}
}

func (s *Server) assistantProviderRoutes() {
	// The providers with their secrets masked, and the default one.
	s.admin("GET /api/assistant/providers", func(r *http.Request) (any, error) {
		s.assistantMigrate()
		var set store.Settings
		s.store.Read(func(st *store.State) { set = st.Settings })
		maskAssistantProviders(&set)
		if set.AssistantProviders == nil {
			set.AssistantProviders = []store.AssistantProvider{}
		}
		return map[string]any{"providers": set.AssistantProviders, "default": set.AssistantDefault}, nil
	})

	s.admin("PUT /api/assistant/providers", func(r *http.Request) (any, error) {
		var req struct {
			Providers []store.AssistantProvider `json:"providers"`
			Default   string                    `json:"default"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		var saved store.Settings
		err := s.store.Update(func(st *store.State) error {
			next := st.Settings
			next.AssistantProviders, next.AssistantDefault = req.Providers, req.Default
			if err := mergeAssistantProviders(&next, st.Settings); err != nil {
				return err
			}
			// A new ChatGPT account is experimental (h_experimental.go).
			if !st.UI.Experimental && newChatGPTProvider(next.AssistantProviders, st.Settings.AssistantProviders) {
				return errExperimentalOff
			}
			st.Settings.AssistantProviders, st.Settings.AssistantDefault = next.AssistantProviders, next.AssistantDefault
			saved = st.Settings
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "assistant", "Assistant providers updated")
		maskAssistantProviders(&saved)
		return map[string]any{"providers": saved.AssistantProviders, "default": saved.AssistantDefault}, nil
	})
}

// newChatGPTProvider: the list adds a ChatGPT account provider that was not
// one before.
func newChatGPTProvider(next, cur []store.AssistantProvider) bool {
	for _, p := range next {
		if p.Kind != "chatgpt" {
			continue
		}
		if !slices.ContainsFunc(cur, func(q store.AssistantProvider) bool { return q.ID == p.ID && q.Kind == "chatgpt" }) {
			return true
		}
	}
	return false
}
