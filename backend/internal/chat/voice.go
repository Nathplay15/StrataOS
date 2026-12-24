package chat

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Voice messages: a short recording made in the conversation (the browser
// or the Android app records it), kept like the other files of the
// conversation (private to its members, counted in the sender's space).
// A member can have its words written down by the local speech-to-text
// when it is installed: the transcript is kept with the message, for
// everyone, and found by the search.

// Voice recordings: the containers browsers record in, recognized from
// their first bytes (never from what the browser says), and the type
// they are stored and played as.
var voiceSigs = []struct {
	ok   func(b []byte) bool
	typ  string
	ext  string
	name string
}{
	{func(b []byte) bool { return bytes.HasPrefix(b, []byte{0x1a, 0x45, 0xdf, 0xa3}) }, "audio/webm", ".webm", "WebM"},
	{func(b []byte) bool { return bytes.HasPrefix(b, []byte("OggS")) }, "audio/ogg", ".ogg", "Ogg"},
	{func(b []byte) bool { return len(b) >= 12 && string(b[4:8]) == "ftyp" }, "audio/mp4", ".m4a", "MP4"},
	{func(b []byte) bool {
		return bytes.HasPrefix(b, []byte("ID3")) || len(b) >= 2 && b[0] == 0xff && b[1]&0xe0 == 0xe0
	}, "audio/mpeg", ".mp3", "MP3"},
	{func(b []byte) bool { return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE" }, "audio/wave", ".wav", "WAV"},
}

// VoiceType returns the type and file extension of a recording from its
// first bytes ("" when it is not a recording the chat plays).
func VoiceType(head []byte) (ctype, ext string) {
	for _, v := range voiceSigs {
		if v.ok(head) {
			return v.typ, v.ext
		}
	}
	return "", ""
}

// VoiceLength writes a duration in seconds as m:ss.
func VoiceLength(sec float64) string {
	n := max(0, int(math.Round(sec)))
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}

// PostVoice sends a voice message: r is the recording (read up to
// maxSize bytes), duration its length in seconds (checked by the caller).
func (s *Store) PostVoice(who, id string, head []byte, r io.Reader, duration float64, maxSize int64, quota func(int64) error) (Message, error) {
	ctype, ext := VoiceType(head)
	if ctype == "" {
		return Message{}, invalid("this is not a voice recording the chat can play")
	}
	if duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
		return Message{}, invalid("the recording is empty")
	}
	f := &File{ID: newID(), Name: "voice-" + time.Now().Format("2006-01-02-150405") + ext, Type: ctype,
		Voice: true, Duration: math.Round(duration*10) / 10}
	return s.postFile(who, id, f, io.MultiReader(bytes.NewReader(head), r), maxSize, quota)
}

// voiceLocked finds a voice message of a conversation of who.
func (s *Store) voiceLocked(who, id string, seq int64) (*Conversation, int, error) {
	c, err := s.conv(who, id)
	if err != nil {
		return nil, 0, err
	}
	all := s.loadLocked(id)
	i, ok := slices.BinarySearchFunc(all, seq, bySeq)
	if !ok || all[i].Deleted || all[i].File == nil || !all[i].File.Voice {
		return nil, 0, ErrMessage
	}
	return c, i, nil
}

// VoiceMessage returns a voice message and the path of its recording, for
// a member of its conversation.
func (s *Store) VoiceMessage(who, id string, seq int64) (Message, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, i, err := s.voiceLocked(who, id, seq)
	if err != nil {
		return Message{}, "", err
	}
	m := s.msgs[id][i]
	return m, filepath.Join(s.dir, "files", id, m.File.ID), nil
}

// CleanTranscript keeps the words of a recording as plain text of a
// message (MaxText characters at most, cut at a word).
func CleanTranscript(t string) string {
	t = strings.Join(strings.Fields(strings.Map(dropControl, strings.ToValidUTF8(t, ""))), " ")
	if utf8.RuneCountInString(t) > MaxText {
		t = string([]rune(t)[:MaxText-1])
		if i := strings.LastIndexByte(t, ' '); i > MaxText/2 {
			t = t[:i]
		}
		t += "…"
	}
	return t
}

// SetTranscript keeps the words of a voice message (a member asked for
// them); every member sees them.
func (s *Store) SetTranscript(who, id string, seq int64, text string) (Message, error) {
	text = CleanTranscript(text)
	if text == "" {
		return Message{}, invalid("no words were heard in this recording")
	}
	s.mu.Lock()
	c, i, err := s.voiceLocked(who, id, seq)
	if err != nil {
		s.mu.Unlock()
		return Message{}, err
	}
	m := s.msgs[id][i]
	m.Transcript = text
	if err := s.appendLocked(id, m); err != nil {
		s.mu.Unlock()
		return Message{}, err
	}
	s.msgs[id][i] = m
	to := slices.Clone(s.members(c))
	s.mu.Unlock()
	s.emit(Event{Type: "updated", Conv: id, Message: &m, To: to})
	return m, nil
}
