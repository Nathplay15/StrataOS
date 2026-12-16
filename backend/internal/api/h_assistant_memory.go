package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"strataos/internal/store"
)

// Assistant memory and quotas (roadmap 0.18): what the assistant remembers
// for each account (visible and erasable by its owner, injected in the system
// prompt, writable by the model through the memory_remember tool after the
// user's confirmation), and a monthly token quota per account.

// maxMemoryLen caps one account's memory (the oldest notes are trimmed).
const maxMemoryLen = 20000

// assistantPromptFor is the system prompt with the user's memory appended.
func (s *Server) assistantPromptFor(user string) string {
	mem := s.assistantMemoryOf(user)
	if mem == "" {
		return assistantPrompt
	}
	return assistantPrompt + "\n\nThe user's memory (notes you saved for them with memory_remember; use them, do not ask again about what is in them):\n" + mem
}

// assistantMemoryOf returns the memory of an account ("" when none).
func (s *Server) assistantMemoryOf(user string) string {
	var mem string
	s.store.Read(func(st *store.State) { mem = st.AssistantMemory[user] })
	return mem
}

// assistantMemoryAppend appends one note (dated) to the memory of an account,
// trimming the oldest when the cap is reached.
func (s *Server) assistantMemoryAppend(user, note string) error {
	if note == "" {
		return fmt.Errorf("a note is required")
	}
	if len(note) > 2000 {
		return fmt.Errorf("the note is too long (2000 characters max)")
	}
	return s.store.Update(func(st *store.State) error {
		if st.AssistantMemory == nil {
			st.AssistantMemory = map[string]string{}
		}
		cur := st.AssistantMemory[user]
		entry := "- " + time.Now().Format("2006-01-02") + ": " + note + "\n"
		cur += entry
		if len(cur) > maxMemoryLen {
			// Trim from the top, keeping whole notes.
			cut := len(cur) - maxMemoryLen
			if i := strings.IndexByte(cur[cut:], '\n'); i >= 0 {
				cur = cur[cut+i+1:]
			} else {
				cur = cur[cut:]
			}
		}
		st.AssistantMemory[user] = cur
		return nil
	})
}

// assistantMonth is the usage bucket of the current month.
func assistantMonth() string { return time.Now().Format("2006-01") }

// assistantQuota returns the monthly token quota of an account (0 = unlimited):
// its own override, else the default.
func (s *Server) assistantQuota(user string) int64 {
	var q int64
	s.store.Read(func(st *store.State) {
		q = st.Settings.AssistantQuotaDefault
		if v, ok := st.Settings.AssistantQuotas[user]; ok {
			q = v
		}
	})
	return q
}

// assistantUsedMonth returns the tokens used by an account this month.
func (s *Server) assistantUsedMonth(user string) int64 {
	var n int64
	s.store.Read(func(st *store.State) {
		if m := st.AssistantUsage[user]; m != nil {
			n = m[assistantMonth()]
		}
	})
	return n
}

// assistantCheckQuota refuses a new chat turn when the account's monthly token
// quota is reached.
func (s *Server) assistantCheckQuota(r *http.Request) error {
	user := userOf(r)
	q := s.assistantQuota(user)
	if q <= 0 {
		return nil
	}
	if u := s.assistantUsedMonth(user); u >= q {
		return &Error{Status: http.StatusTooManyRequests, Msg: fmt.Sprintf("Monthly assistant quota reached for this account: %d tokens this month (limit %d). Ask an administrator to raise it in Settings, Assistant.", u, q)}
	}
	return nil
}

// assistantRecordUsage adds the tokens of a finished turn to the account's
// monthly counter. When the endpoint reported no usage (used == 0), the
// tokens are estimated from the conversation length (about 4 chars/token).
func (s *Server) assistantRecordUsage(user string, used int64, conv []assistantMessage, reply string) {
	if used <= 0 {
		var chars int
		for _, m := range conv {
			chars += len(m.Content)
		}
		used = int64((chars + len(reply)) / 4)
	}
	if used <= 0 {
		return
	}
	month := assistantMonth()
	_ = s.store.Update(func(st *store.State) error {
		if st.AssistantUsage == nil {
			st.AssistantUsage = map[string]map[string]int64{}
		}
		m := st.AssistantUsage[user]
		if m == nil {
			m = map[string]int64{}
			st.AssistantUsage[user] = m
		}
		m[month] += used
		trimUsageMonths(m, month, 13)
		return nil
	})
}

// trimUsageMonths keeps at most keep months of history, dropping the oldest
// ("2006-01" keys sort by date) and never the current month. Before 0.18.7
// it deleted keys in map order, so recent months could go and old ones stay.
func trimUsageMonths(m map[string]int64, current string, keep int) {
	if len(m) <= keep {
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if k != current {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if len(m) <= keep {
			break
		}
		delete(m, k)
	}
}

// assistantMemoryRoutes: the memory of the signed-in account (or of ?user= for
// an administrator), and the quota/usage numbers shown beside it.
func (s *Server) assistantMemoryRoutes() {
	target := func(r *http.Request) (string, error) {
		u := userOf(r)
		if q := strings.TrimSpace(r.URL.Query().Get("user")); q != "" {
			if !isAdmin(r) {
				return "", errForbidden
			}
			if _, err := s.usersExist([]string{q}); err != nil {
				return "", err
			}
			u = q
		}
		return u, nil
	}
	s.user("GET /api/assistant/memory", func(r *http.Request) (any, error) {
		u, err := target(r)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"user":      u,
			"memory":    s.assistantMemoryOf(u),
			"quota":     s.assistantQuota(u),
			"usedMonth": s.assistantUsedMonth(u),
			"month":     assistantMonth(),
			"maxLen":    maxMemoryLen,
		}, nil
	})
	s.user("PUT /api/assistant/memory", func(r *http.Request) (any, error) {
		u, err := target(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Memory string `json:"memory"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Memory) > maxMemoryLen {
			return nil, badRequest(fmt.Sprintf("the memory is too long (%d characters max)", maxMemoryLen))
		}
		if err := s.store.Update(func(st *store.State) error {
			if st.AssistantMemory == nil {
				st.AssistantMemory = map[string]string{}
			}
			st.AssistantMemory[u] = req.Memory
			return nil
		}); err != nil {
			return nil, err
		}
		s.audit(r, "assistant", "Assistant memory of "+u+" edited")
		return map[string]any{"ok": true}, nil
	})
	// POST /api/assistant/memory/notes appends one note (used by the
	// memory_remember tool and by AI clients through MCP).
	s.user("POST /api/assistant/memory/notes", func(r *http.Request) (any, error) {
		u, err := target(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Note string `json:"note"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.assistantMemoryAppend(u, strings.TrimSpace(req.Note)); err != nil {
			return nil, badRequest(err.Error())
		}
		s.audit(r, "assistant", "Assistant memory of "+u+" appended")
		return map[string]any{"ok": true, "memory": s.assistantMemoryOf(u)}, nil
	})
	s.user("DELETE /api/assistant/memory", func(r *http.Request) (any, error) {
		u, err := target(r)
		if err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error {
			delete(st.AssistantMemory, u)
			return nil
		}); err != nil {
			return nil, err
		}
		s.audit(r, "assistant", "Assistant memory of "+u+" erased")
		return map[string]any{"ok": true}, nil
	})
}
