package chat

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Search finds messages by their words: in one conversation, or in all
// those of the reader. Only the conversations the reader is a member of
// are searched (administrators included); deleted messages are never
// found. Case and accents do not matter, every word must be there, in the
// text, the name of a file or the transcript of a voice message.

// Hit is a message found, with its conversation.
type Hit struct {
	Conv    string  `json:"conv"`
	Message Message `json:"message"`
}

const (
	// MaxQuery: characters of a search.
	MaxQuery = 200
	// DefaultHits: messages found returned at once.
	DefaultHits = 50
	MaxHits     = 200
)

func foldText(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		out = s
	}
	return strings.ToLower(out)
}

// SearchTerms splits a search into its words, folded (nil: nothing to search).
func SearchTerms(q string) []string {
	q = strings.TrimSpace(q)
	if utf8.RuneCountInString(q) > MaxQuery {
		q = string([]rune(q)[:MaxQuery])
	}
	terms := strings.Fields(foldText(q))
	if utf8.RuneCountInString(strings.Join(terms, "")) < 2 {
		return nil
	}
	return terms
}

func matches(m Message, terms []string) bool {
	if m.Deleted {
		return false
	}
	hay := m.Text + "\n" + m.Transcript
	if m.File != nil && !m.File.Voice {
		hay += "\n" + m.File.Name
	}
	hay = foldText(hay)
	for _, t := range terms {
		if !strings.Contains(hay, t) {
			return false
		}
	}
	return true
}

// Search returns the messages matching q, the most recent first, in the
// conversation id or ("" ) in every conversation of who, and whether
// there are more than limit.
func (s *Store) Search(who, id, q string, limit int) ([]Hit, bool, error) {
	if limit <= 0 {
		limit = DefaultHits
	}
	limit = min(limit, MaxHits)
	terms := SearchTerms(q)
	s.mu.Lock()
	defer s.mu.Unlock()
	var convs []*Conversation
	if id != "" {
		c, err := s.conv(who, id)
		if err != nil {
			return nil, false, err
		}
		convs = []*Conversation{c}
	} else {
		for _, c := range s.st.Convs {
			if s.isMember(c, who) {
				convs = append(convs, c)
			}
		}
	}
	out := []Hit{}
	if terms == nil {
		return out, false, nil
	}
	for _, c := range convs {
		all := s.loadLocked(c.ID)
		n := 0
		for i := len(all) - 1; i >= 0 && n <= limit; i-- {
			if matches(all[i], terms) {
				out = append(out, Hit{Conv: c.ID, Message: all[i]})
				n++
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Hit) int { return b.Message.Time.Compare(a.Message.Time) })
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}
