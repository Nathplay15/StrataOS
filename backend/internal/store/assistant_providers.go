package store

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// AssistantProvider is one configured AI provider of the assistant (0.15.6):
// an OpenAI-compatible endpoint (a cloud API with its key, or a local
// Ollama) or a connected ChatGPT account. Several can be configured; one is
// the default, and a conversation may pick another one and another model.
// Key and the ChatGPT tokens are secrets: masked in every settings answer,
// a masked key is kept only while the URL is unchanged, and the tokens are
// only set by the sign-in.
type AssistantProvider struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"` // "endpoint" | "chatgpt"
	URL   string `json:"url,omitempty"`
	Key   string `json:"key,omitempty"`
	Model string `json:"model,omitempty"`
	Think bool   `json:"think,omitempty"`
	Light string `json:"light,omitempty"` // "" automatic | "on" | "off"

	ChatGPTAccess  string    `json:"chatgptAccess,omitempty"`
	ChatGPTRefresh string    `json:"chatgptRefresh,omitempty"`
	ChatGPTAccount string    `json:"chatgptAccount,omitempty"`
	ChatGPTEmail   string    `json:"chatgptEmail,omitempty"`
	ChatGPTExpires time.Time `json:"chatgptExpires,omitempty"`
}

// MaxAssistantProviders bounds the configured providers.
const MaxAssistantProviders = 10

// NewProviderID returns a short random provider id.
func NewProviderID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// AssistantProviderByID returns the provider with this id ("" or unknown:
// the default one, else the first), or nil when none is configured.
func (s *Settings) AssistantProviderByID(id string) *AssistantProvider {
	if id == "" {
		id = s.AssistantDefault
	}
	for i := range s.AssistantProviders {
		if s.AssistantProviders[i].ID == id {
			return &s.AssistantProviders[i]
		}
	}
	if len(s.AssistantProviders) > 0 && (id == s.AssistantDefault || s.AssistantDefault == "") {
		return &s.AssistantProviders[0]
	}
	return nil
}

// ProjectAssistant returns the settings as one provider sees them: the
// single-provider fields (AssistantURL, AssistantKey, AssistantModel…, the
// ChatGPT tokens) filled from it, so the chat code works on one provider.
func (s Settings) ProjectAssistant(p *AssistantProvider) Settings {
	s.AssistantProviderID = p.ID
	s.AssistantURL, s.AssistantKey, s.AssistantModel = p.URL, p.Key, p.Model
	s.AssistantThink, s.AssistantLight = p.Think, p.Light
	s.AssistantProvider = ""
	if p.Kind == "chatgpt" {
		s.AssistantProvider = "chatgpt"
		s.AssistantURL, s.AssistantKey = "", ""
	}
	s.ChatGPTAccess, s.ChatGPTRefresh, s.ChatGPTAccount = p.ChatGPTAccess, p.ChatGPTRefresh, p.ChatGPTAccount
	s.ChatGPTEmail, s.ChatGPTExpires = p.ChatGPTEmail, p.ChatGPTExpires
	return s
}

// MigrateAssistant moves the single assistant setting of 0.15.5 and before
// into the first provider (the default), then clears it. A removed OAuth
// sign-in ("oauth:…") stays where it is.
func (s *Settings) MigrateAssistant() bool {
	if len(s.AssistantProviders) > 0 {
		s.clearLegacyAssistant()
		return false
	}
	var p AssistantProvider
	switch {
	case s.AssistantProvider == "chatgpt" && s.ChatGPTRefresh != "":
		p = AssistantProvider{Name: "ChatGPT", Kind: "chatgpt", Model: s.AssistantModel,
			ChatGPTAccess: s.ChatGPTAccess, ChatGPTRefresh: s.ChatGPTRefresh, ChatGPTAccount: s.ChatGPTAccount,
			ChatGPTEmail: s.ChatGPTEmail, ChatGPTExpires: s.ChatGPTExpires}
	case s.AssistantProvider == "" && s.AssistantURL != "":
		p = AssistantProvider{Name: "AI", Kind: "endpoint", URL: s.AssistantURL, Key: s.AssistantKey, Model: s.AssistantModel,
			Think: s.AssistantThink, Light: s.AssistantLight}
		if s.AssistantKey == "" {
			p.Name = "Local (Ollama)"
		}
	default:
		return false
	}
	p.ID = NewProviderID()
	s.AssistantProviders = []AssistantProvider{p}
	s.AssistantDefault = p.ID
	s.clearLegacyAssistant()
	return true
}

// WithLegacyAssistant returns the settings with the default provider copied
// into the single-provider fields, as 0.15.5 and before read them. A removed
// OAuth sign-in ("oauth:…") is left as it is.
func (s Settings) WithLegacyAssistant() Settings {
	if len(s.AssistantProvider) > 6 && s.AssistantProvider[:6] == "oauth:" {
		return s
	}
	p := s.AssistantProviderByID("")
	if p == nil {
		return s
	}
	s = s.ProjectAssistant(p)
	s.AssistantProviderID = ""
	return s
}

func (s *Settings) clearLegacyAssistant() {
	if len(s.AssistantProvider) > 6 && s.AssistantProvider[:6] == "oauth:" {
		return
	}
	s.AssistantURL, s.AssistantKey, s.AssistantModel, s.AssistantProvider = "", "", "", ""
	s.AssistantThink, s.AssistantLight = false, ""
	s.ChatGPTAccess, s.ChatGPTRefresh, s.ChatGPTAccount, s.ChatGPTEmail = "", "", "", ""
	s.ChatGPTExpires = time.Time{}
}
