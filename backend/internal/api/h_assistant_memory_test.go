package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"strataos/internal/store"
)

func TestAssistantMemoryRoutes(t *testing.T) {
	s := newTestServer(t)
	s.assistantRoutes()
	addTestUsers(s)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	u := albumClient(t, s, "alice", "user")

	// Empty at first, with the quota numbers.
	code, out := u.do("GET", "/api/assistant/memory", nil)
	if code != http.StatusOK {
		t.Fatalf("GET: %d %v", code, out)
	}
	if out["memory"] != "" || out["quota"] != float64(0) || out["usedMonth"] != float64(0) {
		t.Fatalf("empty memory expected: %v", out)
	}

	// Edit (with the cap enforced), then read back.
	if code, out := u.do("PUT", "/api/assistant/memory", map[string]any{"memory": "- likes dark mode\n"}); code != http.StatusOK {
		t.Fatalf("PUT: %d %v", code, out)
	}
	if code, out := u.do("GET", "/api/assistant/memory", nil); code != 200 || out["memory"] != "- likes dark mode\n" {
		t.Fatalf("GET after PUT: %d %v", code, out)
	}
	if code, _ := u.do("PUT", "/api/assistant/memory", map[string]any{"memory": strings.Repeat("x", maxMemoryLen+1)}); code != http.StatusBadRequest {
		t.Fatalf("over-cap PUT should fail: %d", code)
	}
	// A non-admin cannot touch another account's memory.
	if code, _ := u.do("PUT", "/api/assistant/memory?user=bob", map[string]any{"memory": "x"}); code != http.StatusForbidden {
		t.Fatalf("other user as non-admin: %d", code)
	}
	// An admin can, for an existing account only.
	adm := albumClient(t, s, "admin", "admin")
	if code, _ := adm.do("PUT", "/api/assistant/memory?user=bob", map[string]any{"memory": "- bob note\n"}); code != http.StatusOK {
		t.Fatalf("admin PUT for bob: %d", code)
	}
	if code, _ := adm.do("PUT", "/api/assistant/memory?user=ghost", map[string]any{"memory": "x"}); code != http.StatusBadRequest {
		t.Fatalf("admin PUT for unknown account should fail: %d", code)
	}
	// Append one note (the memory_remember tool path).
	if code, out := u.do("POST", "/api/assistant/memory/notes", map[string]any{"note": "likes tea"}); code != http.StatusOK {
		t.Fatalf("POST notes: %d %v", code, out)
	}
	if code, out := u.do("GET", "/api/assistant/memory", nil); code != 200 || !strings.Contains(out["memory"].(string), "likes tea") {
		t.Fatalf("after POST notes: %d %v", code, out)
	}
	if code, _ := u.do("POST", "/api/assistant/memory/notes", map[string]any{"note": "  "}); code != http.StatusBadRequest {
		t.Fatalf("empty note should fail: %d", code)
	}
	// Erase.
	if code, _ := u.do("DELETE", "/api/assistant/memory", nil); code != http.StatusOK {
		t.Fatalf("DELETE: %d", code)
	}
	if code, out := u.do("GET", "/api/assistant/memory", nil); code != 200 || out["memory"] != "" {
		t.Fatalf("after DELETE: %d %v", code, out)
	}
}

func TestAssistantMemoryAppend(t *testing.T) {
	s := newTestServer(t)
	if err := s.assistantMemoryAppend("alice", "first note"); err != nil {
		t.Fatal(err)
	}
	if err := s.assistantMemoryAppend("alice", "second note"); err != nil {
		t.Fatal(err)
	}
	mem := s.assistantMemoryOf("alice")
	if !strings.Contains(mem, "first note") || !strings.Contains(mem, "second note") {
		t.Fatalf("memory should hold both notes:\n%s", mem)
	}
	if err := s.assistantMemoryAppend("alice", ""); err == nil {
		t.Fatal("empty note should fail")
	}
	if err := s.assistantMemoryAppend("alice", strings.Repeat("x", 2001)); err == nil {
		t.Fatal("over-long note should fail")
	}
	// The prompt carries the memory.
	p := s.assistantPromptFor("alice")
	if !strings.Contains(p, "first note") || !strings.Contains(p, assistantPrompt[:40]) {
		t.Fatalf("prompt should carry the memory")
	}
	if p := s.assistantPromptFor("nobody"); p != assistantPrompt {
		t.Fatalf("no memory: the plain prompt")
	}
	// The cap trims the oldest notes, keeping whole lines.
	long := strings.Repeat("y", 500)
	for i := 0; i < 60; i++ {
		if err := s.assistantMemoryAppend("alice", long); err != nil {
			t.Fatal(err)
		}
	}
	if mem := s.assistantMemoryOf("alice"); len(mem) > maxMemoryLen {
		t.Fatalf("memory over cap: %d", len(mem))
	} else if !strings.HasPrefix(mem, "- ") {
		t.Fatalf("trim should keep whole notes, got: %.40q", mem)
	}
}

func TestAssistantQuota(t *testing.T) {
	s := newTestServer(t)
	s.assistantRoutes()
	addTestUsers(s)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		// A configured local endpoint so the chat route reaches the quota check.
		st.Settings.AssistantDefault = "p1"
		st.Settings.AssistantProviders = []store.AssistantProvider{{ID: "p1", Name: "Local", Kind: "endpoint", URL: "http://127.0.0.1:11434", Model: "test"}}
		st.Settings.AssistantQuotaDefault = 1000
		st.Settings.AssistantQuotas = map[string]int64{"alice": 50}
		st.AssistantUsage = map[string]map[string]int64{"alice": {assistantMonth(): 50}}
		return nil
	})
	u := albumClient(t, s, "alice", "user")
	bob := albumClient(t, s, "bob", "user")
	msg := map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hi"}}}

	// alice is over her own quota (50/50): the chat is refused with 429.
	if w := u.req("POST", "/api/assistant/chat", msg); w.Code != http.StatusTooManyRequests {
		t.Fatalf("alice over quota: %d %s", w.Code, w.Body.String())
	}
	// Same for the streamed variant.
	if w := u.req("POST", "/api/assistant/chat/stream", msg); w.Code != http.StatusTooManyRequests {
		t.Fatalf("alice over quota (stream): %d %s", w.Code, w.Body.String())
	}
	// bob uses the default (1000) and is under it: not refused by the quota
	// (the chat itself fails for lack of endpoint, but not with 429).
	if w := bob.req("POST", "/api/assistant/chat", msg); w.Code == http.StatusTooManyRequests {
		t.Fatalf("bob should not be quota-blocked: %d %s", w.Code, w.Body.String())
	}

	// Usage recording: real usage when reported, estimate otherwise.
	s.assistantRecordUsage("bob", 120, nil, "")
	if got := s.assistantUsedMonth("bob"); got != 120 {
		t.Fatalf("recorded usage: %d", got)
	}
	s.assistantRecordUsage("bob", 0, []assistantMessage{{Role: "user", Content: strings.Repeat("a", 400)}}, "")
	if got := s.assistantUsedMonth("bob"); got != 220 { // 400/4 = 100 estimated
		t.Fatalf("estimated usage: %d", got)
	}
	// Quota of the account overrides the default; 0 = unlimited.
	if q := s.assistantQuota("alice"); q != 50 {
		t.Fatalf("alice quota: %d", q)
	}
	if q := s.assistantQuota("bob"); q != 1000 {
		t.Fatalf("bob quota (default): %d", q)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Settings.AssistantQuotaDefault = 0
		return nil
	})
	if q := s.assistantQuota("bob"); q != 0 {
		t.Fatalf("0 quota means unlimited: %d", q)
	}
}

// The monthly usage history keeps the 13 most recent months: the oldest go
// first, the current month always stays (map order used to decide).
func TestTrimUsageMonthsDropsOldest(t *testing.T) {
	for range 20 { // map order is random: try it several times
		m := map[string]int64{}
		for y := 2025; y <= 2026; y++ {
			for mo := 1; mo <= 12; mo++ {
				m[fmt.Sprintf("%d-%02d", y, mo)] = 1
			}
		}
		trimUsageMonths(m, "2026-12", 13)
		if len(m) != 13 {
			t.Fatalf("%d months kept", len(m))
		}
		for _, k := range []string{"2025-12", "2026-01", "2026-11", "2026-12"} {
			if _, ok := m[k]; !ok {
				t.Fatalf("recent month %s dropped: %v", k, m)
			}
		}
		if _, ok := m["2025-11"]; ok {
			t.Fatalf("old month kept: %v", m)
		}
	}
}
