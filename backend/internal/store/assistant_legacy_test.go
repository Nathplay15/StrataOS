package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The saved state also carries the default provider in the fields 0.15.5
// reads, so a downgrade keeps the assistant; reopening keeps the providers.
func TestSaveWritesLegacyAssistant(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Update(func(st *State) error {
		st.Settings.AssistantProviders = []AssistantProvider{
			{ID: "local1", Name: "Local", Kind: "endpoint", URL: "http://192.0.2.5:11434/v1", Model: "qwen3"},
			{ID: "gpt1", Name: "ChatGPT", Kind: "chatgpt", Model: "gpt-5.5", ChatGPTRefresh: "r", ChatGPTAccess: "a"},
		}
		st.Settings.AssistantDefault = "gpt1"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Settings struct {
			AssistantProvider string `json:"assistantProvider"`
			AssistantModel    string `json:"assistantModel"`
			ChatGPTRefresh    string `json:"chatgptRefresh"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(data, &old); err != nil {
		t.Fatal(err)
	}
	if old.Settings.AssistantProvider != "chatgpt" || old.Settings.AssistantModel != "gpt-5.5" || old.Settings.ChatGPTRefresh != "r" {
		t.Fatalf("legacy fields on disk: %+v", old.Settings)
	}
	s.Read(func(st *State) {
		if st.Settings.AssistantProvider != "" || st.Settings.ChatGPTRefresh != "" {
			t.Fatal("the legacy fields must stay empty in memory")
		}
	})
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s2.Read(func(st *State) {
		if len(st.Settings.AssistantProviders) != 2 || st.Settings.AssistantDefault != "gpt1" || st.Settings.AssistantProvider != "" {
			t.Fatalf("reopened: %+v", st.Settings.AssistantProviders)
		}
	})
}
