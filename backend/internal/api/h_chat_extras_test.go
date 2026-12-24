package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"strataos/internal/chat"
	"strataos/internal/store"
)

func chatExtrasServer(t *testing.T) map[string]*jarClient {
	t.Helper()
	_, c := chatServer(t)
	for _, l := range []*chat.Limiter{chatVoiceLimit, chatSearchLimit, chatSTTLimit} {
		max, win := l.Max, l.Window
		*l = chat.Limiter{Max: max, Window: win}
		t.Cleanup(func() { *l = chat.Limiter{Max: max, Window: win} })
	}
	inst, tr := chatSTTInstalled, chatTranscribe
	t.Cleanup(func() { chatSTTInstalled, chatTranscribe = inst, tr })
	chatSTTInstalled = func() bool { return false }
	return c
}

const testWebm = "\x1a\x45\xdf\xa3voice-recording-data"

func TestChatVoice(t *testing.T) {
	c := chatExtrasServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]
	_, v := alice.do("POST", "/api/chat/conversations", map[string]any{"title": "Courses", "members": []string{"bob"}})
	id := v["id"].(string)
	voice := "/api/chat/conversations/" + id + "/voice"

	if w := chatUpload(alice, voice+"?duration=4.2", "<html><script>alert(1)</script>"); w.Code != http.StatusBadRequest {
		t.Fatalf("not a recording: %d %s", w.Code, w.Body)
	}
	if w := chatUpload(alice, voice, testWebm); w.Code != http.StatusBadRequest {
		t.Fatalf("no duration: %d", w.Code)
	}
	if w := chatUpload(alice, voice+"?duration=400", testWebm); w.Code != http.StatusBadRequest {
		t.Fatalf("too long (default 5 min): %d", w.Code)
	}
	for name, cl := range map[string]*jarClient{"carl": carl, "admin": admin} {
		if w := chatUpload(cl, voice+"?duration=2", testWebm); w.Code != http.StatusNotFound {
			t.Fatalf("%s posts a voice message: %d", name, w.Code)
		}
	}
	w := chatUpload(alice, voice+"?duration=4.24", testWebm)
	if w.Code != http.StatusOK {
		t.Fatalf("voice: %d %s", w.Code, w.Body)
	}
	var m chat.Message
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	if m.File == nil || !m.File.Voice || m.File.Type != "audio/webm" || m.File.Duration != 4.2 {
		t.Fatalf("voice message: %+v", m.File)
	}
	// Played inline by the members, sandboxed.
	g := bob.req("GET", "/api/chat/conversations/"+id+"/files/"+m.File.ID, nil)
	if g.Code != http.StatusOK || g.Header().Get("Content-Type") != "audio/webm" || !strings.HasPrefix(g.Header().Get("Content-Disposition"), "inline") ||
		!strings.Contains(g.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("play: %d %v", g.Code, g.Header())
	}
	if g := carl.req("GET", "/api/chat/conversations/"+id+"/files/"+m.File.ID, nil); g.Code != http.StatusNotFound {
		t.Fatalf("carl plays: %d", g.Code)
	}
	if _, l := bob.do("GET", "/api/chat", nil); l["voiceMaxSec"].(float64) != chatVoiceDefault || l["transcribe"] != false {
		t.Fatalf("list: %v %v", l["voiceMaxSec"], l["transcribe"])
	}

	// The words: speech to text missing, then installed.
	tp := "/api/chat/conversations/" + id + "/messages/" + itoa(m.Seq) + "/transcribe"
	if code, _ := bob.do("POST", tp, nil); code != http.StatusConflict {
		t.Fatalf("not installed: %d", code)
	}
	chatSTTInstalled = func() bool { return true }
	runs := 0
	chatTranscribe = func(_ context.Context, path string) (string, error) {
		runs++
		if !strings.Contains(path, m.File.ID) {
			return "", errors.New("wrong file " + path)
		}
		return " Prends du pain\n en rentrant ", nil
	}
	for name, cl := range map[string]*jarClient{"carl": carl, "admin": admin} {
		if code, _ := cl.do("POST", tp, nil); code != http.StatusNotFound {
			t.Fatalf("%s transcribes: %d", name, code)
		}
	}
	code, out := bob.do("POST", tp, nil)
	if code != http.StatusOK || out["transcript"] != "Prends du pain en rentrant" {
		t.Fatalf("transcribe: %d %v", code, out)
	}
	if code, out := alice.do("POST", tp, nil); code != http.StatusOK || out["transcript"] != "Prends du pain en rentrant" || runs != 1 {
		t.Fatalf("second time (kept): %d %v runs=%d", code, out, runs)
	}
	_, tm := alice.do("POST", "/api/chat/conversations/"+id+"/messages", map[string]any{"text": "ok"})
	if code, _ := bob.do("POST", "/api/chat/conversations/"+id+"/messages/"+itoa(int64(tm["seq"].(float64)))+"/transcribe", nil); code != http.StatusNotFound {
		t.Fatalf("text message transcribed: %d", code)
	}

	// The search finds the words, for the members only.
	_, r := alice.do("GET", "/api/chat/search?q=PAIN", nil)
	if hits := r["hits"].([]any); len(hits) != 1 || hits[0].(map[string]any)["conv"] != id {
		t.Fatalf("search: %v", r)
	}
	for name, cl := range map[string]*jarClient{"carl": carl, "admin": admin} {
		if _, r := cl.do("GET", "/api/chat/search?q=pain", nil); len(r["hits"].([]any)) != 0 {
			t.Fatalf("%s finds %v", name, r)
		}
		if code, _ := cl.do("GET", "/api/chat/search?q=pain&conv="+id, nil); code != http.StatusNotFound {
			t.Fatalf("%s searches the conversation: %d", name, code)
		}
	}
	if _, r := bob.do("GET", "/api/chat/search?q=pain&conv=family", nil); len(r["hits"].([]any)) != 0 {
		t.Fatalf("other conversation: %v", r)
	}
}

func TestChatVoiceSettings(t *testing.T) {
	c := chatExtrasServer(t)
	admin, alice := c["admin"], c["alice"]
	for _, bad := range []int{-1, 5, chatVoiceMaxLimit + 1} {
		if code, _ := admin.do("PUT", "/api/chat/settings", map[string]any{"voiceMaxSec": bad}); code != http.StatusBadRequest {
			t.Fatalf("voiceMaxSec %d: %d", bad, code)
		}
	}
	if code, out := admin.do("PUT", "/api/chat/settings", map[string]any{"voiceMaxSec": 60}); code != http.StatusOK || out["voiceMaxSec"].(float64) != 60 {
		t.Fatalf("save: %d %v", code, out)
	}
	if w := chatUpload(alice, "/api/chat/conversations/family/voice?duration=70", testWebm); w.Code != http.StatusBadRequest {
		t.Fatalf("over the new limit: %d", w.Code)
	}
	if w := chatUpload(alice, "/api/chat/conversations/family/voice?duration=61", testWebm); w.Code != http.StatusOK {
		t.Fatalf("just at the limit: %d %s", w.Code, w.Body)
	}
}

func TestChatPushTargets(t *testing.T) {
	for _, c := range []struct {
		d  store.MobileDevice
		ok bool
	}{
		{store.MobileDevice{Browser: true, PushURL: "https://p.example/x", PushP256DH: "k"}, true},
		{store.MobileDevice{Browser: true, PushURL: "https://p.example/x"}, false},
		{store.MobileDevice{PushURL: "https://p.example/x", App: "0.15.1"}, false},
		{store.MobileDevice{PushURL: "https://p.example/x", App: "0.15.2"}, true},
		{store.MobileDevice{PushURL: "https://p.example/x", App: "0.16.0-beta1", PushP256DH: "k"}, true},
		{store.MobileDevice{PushURL: "https://p.example/x", App: "1.0"}, true},
		{store.MobileDevice{PushURL: "https://p.example/x", App: "garbage"}, false},
		{store.MobileDevice{App: "0.16.0"}, false},
		{store.MobileDevice{Kind: "desktop", PushURL: "https://p.example/x", App: "0.16.3"}, false},
	} {
		if got := chatPushable(c.d); got != c.ok {
			t.Errorf("%+v: %v", c.d, got)
		}
	}
	view := chat.View{Conversation: chat.Conversation{ID: "abc", Kind: chat.Group, Title: "Cousins"}}
	m := chat.Message{From: "alice", Time: time.Now(), Text: "secret plans", File: nil}
	enc := chatPushEvent("en", view, m, store.MobileDevice{PushURL: "x", PushP256DH: "k"})
	if enc.Subject != "alice · Cousins" || enc.Message != "secret plans" || enc.Kind != "chat" || enc.Link != "/chat?c=abc" || enc.ID != chatPushTag("abc") {
		t.Fatalf("encrypted: %+v", enc)
	}
	plain := chatPushEvent("en", view, m, store.MobileDevice{PushURL: "x"})
	if strings.Contains(plain.Subject+plain.Message, "alice") || strings.Contains(plain.Message, "secret") || plain.Link != "/chat?c=abc" {
		t.Fatalf("unencrypted carries the message: %+v", plain)
	}
	m.Text, m.File = "", &chat.File{Voice: true, Duration: 75}
	if v := chatPushEvent("en", view, m, store.MobileDevice{PushURL: "x", PushP256DH: "k"}); v.Message != "Sent a voice message (1:15)" {
		t.Fatalf("voice: %q", v.Message)
	}
}
