package chat

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestVoiceType(t *testing.T) {
	for _, c := range []struct {
		head []byte
		typ  string
	}{
		{[]byte{0x1a, 0x45, 0xdf, 0xa3, 1, 2}, "audio/webm"},
		{[]byte("OggS\x00\x02"), "audio/ogg"},
		{[]byte("\x00\x00\x00\x18ftypM4A \x00"), "audio/mp4"},
		{[]byte("ID3\x04"), "audio/mpeg"},
		{[]byte("RIFF\x00\x00\x00\x00WAVEfmt "), "audio/wave"},
		{[]byte("<svg onload=alert(1)>"), ""},
		{[]byte("%PDF-1.7"), ""},
		{nil, ""},
	} {
		if got, _ := VoiceType(c.head); got != c.typ {
			t.Errorf("%q: %q, want %q", c.head, got, c.typ)
		}
	}
	if VoiceLength(0) != "0:00" || VoiceLength(65.4) != "1:05" || VoiceLength(-3) != "0:00" {
		t.Error("VoiceLength")
	}
}

func TestVoiceMessage(t *testing.T) {
	s, evs := testStore(t)
	g, err := s.CreateGroup("alice", "Courses", []string{"bob"})
	if err != nil {
		t.Fatal(err)
	}
	webm := append([]byte{0x1a, 0x45, 0xdf, 0xa3}, bytes.Repeat([]byte{7}, 100)...)
	if _, err := s.PostVoice("alice", g.ID, []byte("hello"), strings.NewReader(""), 3, 1<<20, nil); err == nil {
		t.Fatal("not a recording, accepted")
	}
	if _, err := s.PostVoice("alice", g.ID, webm, strings.NewReader(""), 0, 1<<20, nil); err == nil {
		t.Fatal("no duration, accepted")
	}
	if _, err := s.PostVoice("carl", g.ID, webm, strings.NewReader(""), 2, 1<<20, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger: %v", err)
	}
	if _, err := s.PostVoice("alice", g.ID, webm[:4], bytes.NewReader(webm[4:]), 2, 50, nil); err == nil {
		t.Fatal("too large, accepted")
	}
	m, err := s.PostVoice("alice", g.ID, webm[:4], bytes.NewReader(webm[4:]), 12.345, 1<<20, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !m.File.Voice || m.File.Type != "audio/webm" || m.File.Duration != 12.3 || m.File.Size != int64(len(webm)) || !strings.HasSuffix(m.File.Name, ".webm") {
		t.Fatalf("voice: %+v", m.File)
	}
	if v, _ := s.Get("bob", g.ID); v.Preview != "🎤 0:12" || v.Unread != 1 {
		t.Fatalf("view: %+v", v)
	}
	if s.Usage("alice") != int64(len(webm)) {
		t.Fatal("usage")
	}
	_, path, err := s.VoiceMessage("bob", g.ID, m.Seq)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, webm) {
		t.Fatal("recording")
	}
	if _, _, err := s.VoiceMessage("carl", g.ID, m.Seq); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger reads: %v", err)
	}
	// Only voice messages get a transcript, only by members.
	tm, _ := s.Post("bob", g.ID, "ok")
	if _, err := s.SetTranscript("bob", g.ID, tm.Seq, "x"); !errors.Is(err, ErrMessage) {
		t.Fatalf("text transcript: %v", err)
	}
	if _, err := s.SetTranscript("carl", g.ID, m.Seq, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger transcript: %v", err)
	}
	if _, err := s.SetTranscript("bob", g.ID, m.Seq, "  \n "); err == nil {
		t.Fatal("empty transcript kept")
	}
	*evs = nil
	got, err := s.SetTranscript("bob", g.ID, m.Seq, " Achète du\tpain\x07 s'il te plaît ")
	if err != nil || got.Transcript != "Achète du pain s'il te plaît" {
		t.Fatalf("transcript %q %v", got.Transcript, err)
	}
	if len(*evs) != 1 || (*evs)[0].Type != "updated" || (*evs)[0].Message.Transcript == "" {
		t.Fatalf("events %+v", *evs)
	}
	// Kept on disk (the journal is read again from scratch).
	s2, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	s2.Accounts = s.Accounts
	h, _ := s2.History("alice", g.ID, 0, 0)
	if len(h) != 2 || h[0].Transcript != "Achète du pain s'il te plaît" || !h[0].File.Voice {
		t.Fatalf("reloaded %+v", h)
	}
	hits, _, _ := s2.Search("alice", "", "pain plait", 0)
	if len(hits) != 1 || hits[0].Message.Seq != m.Seq {
		t.Fatalf("search transcript: %+v", hits)
	}
	// Deleted: the recording and its words are gone.
	if err := s2.DeleteMessage("alice", g.ID, m.Seq); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("recording kept")
	}
	if hits, _, _ := s2.Search("alice", "", "pain", 0); len(hits) != 0 {
		t.Fatalf("deleted found: %+v", hits)
	}
	if _, _, err := s2.VoiceMessage("alice", g.ID, m.Seq); !errors.Is(err, ErrMessage) {
		t.Fatalf("deleted voice: %v", err)
	}
	if long := CleanTranscript(strings.Repeat("mot ", 3000)); len([]rune(long)) > MaxText || !strings.HasSuffix(long, "…") {
		t.Fatalf("long transcript: %d", len([]rune(long)))
	}
}

func TestSearch(t *testing.T) {
	s, _ := testStore(t)
	g, _ := s.CreateGroup("alice", "Vacances", []string{"bob"})
	d, _ := s.Direct("bob", "carl")
	_, _ = s.Post("alice", FamilyID, "Le gâteau est prêt")
	_, _ = s.Post("bob", g.ID, "On part en Été à la mer")
	_, _ = s.Post("carl", d.ID, "Secret: le gateau d'anniversaire")
	_, _ = s.PostFile("alice", g.ID, "Plan-ete.pdf", "application/pdf", strings.NewReader("%PDF"), 1<<20, nil)
	gone, _ := s.Post("alice", FamilyID, "gâteau supprimé")
	_ = s.DeleteMessage("alice", FamilyID, gone.Seq)

	words := func(hs []Hit) []string {
		var out []string
		for _, h := range hs {
			out = append(out, h.Conv+":"+h.Message.Text+h.Message.File.nameOr())
		}
		return out
	}
	// Accents and case do not matter; only the reader's conversations.
	hits, _, err := s.Search("alice", "", "GATEAU", 0)
	if err != nil || len(hits) != 1 || hits[0].Conv != FamilyID {
		t.Fatalf("alice gateau: %v %v", words(hits), err)
	}
	hits, _, _ = s.Search("carl", "", "gateau", 0)
	if len(hits) != 2 || hits[0].Conv != d.ID {
		t.Fatalf("carl gateau (newest first): %v", words(hits))
	}
	// The administrator is not in the group nor the direct conversation.
	hits, _, _ = s.Search("admin", "", "ete", 0)
	if len(hits) != 0 {
		t.Fatalf("admin sees %v", words(hits))
	}
	hits, _, _ = s.Search("bob", "", "ete", 0)
	if len(hits) != 2 {
		t.Fatalf("bob ete (text and file name): %v", words(hits))
	}
	// Every word must be there.
	if hits, _, _ = s.Search("bob", "", "été plage", 0); len(hits) != 0 {
		t.Fatalf("two words: %v", words(hits))
	}
	// One conversation: a stranger gets "not found".
	if _, _, err := s.Search("admin", g.ID, "ete", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger in a conversation: %v", err)
	}
	if hits, _, _ := s.Search("bob", d.ID, "ete", 0); len(hits) != 0 {
		t.Fatalf("other conversation: %v", words(hits))
	}
	// Too short: nothing.
	if hits, _, _ := s.Search("bob", "", " e ", 0); len(hits) != 0 {
		t.Fatalf("one letter: %v", words(hits))
	}
	// The limit.
	for range 5 {
		_, _ = s.Post("bob", g.ID, "encore la mer")
	}
	hits, more, _ := s.Search("bob", g.ID, "mer", 3)
	if len(hits) != 3 || !more {
		t.Fatalf("limit: %d %v", len(hits), more)
	}
}

func (f *File) nameOr() string {
	if f == nil {
		return ""
	}
	return " [" + f.Name + "]"
}
