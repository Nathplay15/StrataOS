package chat

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
)

// Backup is a conversation with its messages, as kept in the encrypted
// part of the configuration backup. Photos and files are not in it: their
// messages come back without them.
type Backup struct {
	Conversation
	Messages []Message `json:"messages"`
}

// Export returns every conversation with its messages.
func (s *Store) Export() []Backup {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Backup{}
	for _, c := range s.st.Convs {
		if c.LastSeq == 0 && c.Kind == Family {
			continue
		}
		out = append(out, Backup{Conversation: *c, Messages: slices.Clone(s.loadLocked(c.ID))})
	}
	return out
}

// Has tells whether a conversation is here already (the family one counts
// once it has messages).
func (s *Store) Has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(id)
	return c != nil && (c.Kind != Family || c.LastSeq > 0)
}

// Import adds a conversation of a backup that is not here; one that exists
// is never overwritten. Its members have read it all.
func (s *Store) Import(b Backup) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.find(b.ID)
	if cur != nil && (cur.Kind != Family || cur.LastSeq > 0) {
		return nil
	}
	if b.Kind != Family && b.Kind != Group && b.Kind != Direct || !validID(b.ID) || (b.Kind == Family) != (b.ID == FamilyID) {
		return invalid("invalid conversation")
	}
	var buf bytes.Buffer
	msgs := []Message{}
	var last int64
	for _, m := range b.Messages {
		if m.Seq <= last {
			continue
		}
		last = m.Seq
		if t, err := CleanText(m.Text); err == nil {
			m.Text = t
		} else {
			m.Text = ""
		}
		m.Transcript = CleanTranscript(m.Transcript)
		if m.File != nil {
			m.File.Name = CleanFileName(m.File.Name)
		}
		line, err := json.Marshal(m)
		if err != nil {
			return err
		}
		buf.Write(append(line, '\n'))
		msgs = append(msgs, m)
	}
	if err := os.WriteFile(s.msgPath(b.ID), buf.Bytes(), 0o600); err != nil {
		return err
	}
	c := b.Conversation
	c.LastSeq = last
	if cur != nil {
		cur.LastSeq, cur.LastTime, cur.LastFrom, cur.Preview = c.LastSeq, c.LastTime, c.LastFrom, c.Preview
	} else {
		s.st.Convs = append(s.st.Convs, &c)
	}
	s.msgs[b.ID] = msgs
	for _, m := range s.members(&c) {
		if s.st.Read[m] == nil {
			s.st.Read[m] = map[string]int64{}
		}
		s.st.Read[m][b.ID] = last
	}
	return s.save()
}

func validID(id string) bool {
	if id == FamilyID {
		return true
	}
	if len(id) != 18 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
