package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/chat"
	"strataos/internal/store"
)

func chatServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.chatRoutes()
	s.uiRoutes()
	old := chatGroupsOf
	chatGroupsOf = func() []accounts.Group {
		return []accounts.Group{{Name: "famille", Members: []string{"alice", "bob"}}}
	}
	t.Cleanup(func() { chatGroupsOf = old })
	// Fresh rate limits for each test (the same names come back).
	for _, l := range []*chat.Limiter{chatMsgMinute, chatMsgHour, chatFileLimit, chatConvLimit} {
		max, win := l.Max, l.Window
		*l = chat.Limiter{Max: max, Window: win}
		t.Cleanup(func() { *l = chat.Limiter{Max: max, Window: win} })
	}
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range []string{"alice", "bob", "carl"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		return nil
	})
	c := map[string]*jarClient{}
	for _, u := range []string{"alice", "bob", "carl"} {
		c[u] = albumClient(t, s, u, "user")
	}
	c["admin"] = albumClient(t, s, "admin", "admin")
	return s, c
}

func TestChatAccess(t *testing.T) {
	_, c := chatServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	code, v := alice.do("POST", "/api/chat/conversations", map[string]any{"title": "Vacances", "members": []string{"bob"}})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, v)
	}
	id := v["id"].(string)
	if code, m := alice.do("POST", "/api/chat/conversations/"+id+"/messages", map[string]any{"text": "<img src=x onerror=alert(1)>"}); code != http.StatusOK {
		t.Fatalf("post: %d %v", code, m)
	}
	if w := chatUpload(alice, "/api/chat/conversations/"+id+"/files?name=photo.png", "\x89PNG\r\n\x1a\n0000"); w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	_, msgs := bob.do("GET", "/api/chat/conversations/"+id+"/messages", nil)
	list := msgs["messages"].([]any)
	if len(list) != 2 {
		t.Fatalf("bob reads: %v", msgs)
	}
	file := list[1].(map[string]any)["file"].(map[string]any)
	fid := file["id"].(string)
	if file["type"] != "image/png" {
		t.Fatalf("type from content: %v", file)
	}

	// Not a member: every route answers "not found", administrators too.
	for name, cl := range map[string]*jarClient{"carl": carl, "admin": admin} {
		for _, rq := range []struct{ m, p string }{
			{"GET", "/api/chat/conversations/" + id}, {"PUT", "/api/chat/conversations/" + id},
			{"DELETE", "/api/chat/conversations/" + id}, {"POST", "/api/chat/conversations/" + id + "/leave"},
			{"PUT", "/api/chat/conversations/" + id + "/mute"}, {"GET", "/api/chat/conversations/" + id + "/messages"},
			{"GET", "/api/chat/conversations/" + id + "/messages?after=0"},
			{"POST", "/api/chat/conversations/" + id + "/messages"}, {"DELETE", "/api/chat/conversations/" + id + "/messages/1"},
			{"PUT", "/api/chat/conversations/" + id + "/read"}, {"GET", "/api/chat/conversations/" + id + "/files/" + fid},
		} {
			if w := cl.req(rq.m, rq.p, map[string]any{"text": "pwned", "title": "x", "members": []string{name}, "seq": 1}); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		if w := chatUpload(cl, "/api/chat/conversations/"+id+"/files?name=x", "x"); w.Code != http.StatusNotFound {
			t.Errorf("%s upload: %d", name, w.Code)
		}
		_, l := cl.do("GET", "/api/chat", nil)
		for _, x := range l["conversations"].([]any) {
			if x.(map[string]any)["id"] == id {
				t.Errorf("%s lists the conversation", name)
			}
		}
	}
	// bob cannot delete alice's message nor rename her group.
	if code, _ := bob.do("DELETE", "/api/chat/conversations/"+id+"/messages/1", nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes: %d", code)
	}
	if code, _ := bob.do("PUT", "/api/chat/conversations/"+id, map[string]any{"title": "x"}); code != http.StatusForbidden {
		t.Fatalf("bob renames: %d", code)
	}
	// Unknown people refuse the whole conversation.
	if code, _ := alice.do("POST", "/api/chat/conversations", map[string]any{"title": "x", "members": []string{"bobb"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d", code)
	}

	// The photo is shown inline, sandboxed; anything else is a download.
	w := bob.req("GET", "/api/chat/conversations/"+id+"/files/"+fid, nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "inline") ||
		!strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("photo headers: %d %v", w.Code, w.Header())
	}
	if w := chatUpload(alice, "/api/chat/conversations/"+id+"/files?name=page.png", "<html><script>alert(1)</script></html>"); w.Code != http.StatusOK {
		t.Fatalf("upload html: %d", w.Code)
	} else {
		var m chat.Message
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		g := bob.req("GET", "/api/chat/conversations/"+id+"/files/"+m.File.ID, nil)
		if g.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(g.Header().Get("Content-Disposition"), "attachment") {
			t.Fatalf("html named .png served as %v", g.Header())
		}
	}

	// The family conversation has everyone; direct conversations are private.
	_, d := alice.do("POST", "/api/chat/direct", map[string]any{"user": "bob"})
	did := d["id"].(string)
	if code, _ := carl.do("GET", "/api/chat/conversations/"+did+"/messages", nil); code != http.StatusNotFound {
		t.Fatalf("carl reads a direct conversation: %d", code)
	}
	if code, _ := carl.do("POST", "/api/chat/conversations/family/messages", map[string]any{"text": "coucou"}); code != http.StatusOK {
		t.Fatalf("carl writes to the family: %d", code)
	}
	if _, l := alice.do("GET", "/api/chat", nil); l["unread"].(float64) != 1 {
		t.Fatalf("alice unread: %v", l["unread"])
	}
	// People: the other accounts and the groups.
	_, p := alice.do("GET", "/api/chat/people", nil)
	if us := p["users"].([]any); len(us) != 3 {
		t.Fatalf("people: %v", p)
	}
}

func TestChatLimitsAndSettings(t *testing.T) {
	s, c := chatServer(t)
	alice, admin := c["alice"], c["admin"]
	chatMsgMinute.Max = 3
	for i := range 3 {
		if code, _ := alice.do("POST", "/api/chat/conversations/family/messages", map[string]any{"text": "m"}); code != http.StatusOK {
			t.Fatalf("message %d: %d", i, code)
		}
	}
	if code, _ := alice.do("POST", "/api/chat/conversations/family/messages", map[string]any{"text": "m"}); code != http.StatusTooManyRequests {
		t.Fatalf("rate limit: %d", code)
	}
	if code, _ := c["bob"].do("POST", "/api/chat/conversations/family/messages", map[string]any{"text": strings.Repeat("a", chat.MaxText+1)}); code != http.StatusBadRequest {
		t.Fatalf("long message: %d", code)
	}
	// Files: size limit.
	_ = s.store.Update(func(st *store.State) error { st.ChatApp.FileMB = 1; return nil })
	if w := chatUpload(c["bob"], "/api/chat/conversations/family/files?name=big", strings.Repeat("a", 1<<20+1)); w.Code != http.StatusRequestEntityTooLarge && w.Code != http.StatusBadRequest {
		t.Fatalf("big file: %d", w.Code)
	}
	// Settings: administrators only; off hides the app and refuses the API.
	if code, _ := alice.do("PUT", "/api/chat/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("user changes settings: %d", code)
	}
	if code, out := admin.do("PUT", "/api/chat/settings", map[string]any{"off": true}); code != http.StatusOK || out["off"] != true {
		t.Fatalf("turn off: %d %v", code, out)
	}
	if code, _ := c["bob"].do("GET", "/api/chat", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	if _, ui := alice.do("GET", "/api/ui", nil); !strings.Contains(strings.Join(anyStrings(ui["appsOff"]), ","), "chat") {
		t.Fatalf("appsOff: %v", ui["appsOff"])
	}
}

func chatUpload(c *jarClient, path string, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://"+c.host+path, strings.NewReader(body))
	r.Header.Set("Origin", "https://"+c.host)
	r.Header.Set("Content-Type", "application/octet-stream")
	for k, v := range c.jar {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	c.s.ServeHTTP(w, r)
	return w
}

func anyStrings(v any) []string {
	var out []string
	l, _ := v.([]any)
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// Live updates go to the members of a conversation only.
func TestChatEventsOnlyToMembers(t *testing.T) {
	s, c := chatServer(t)
	srv := httptest.NewServer(s)
	defer srv.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel() // ends the streams before the server closes
	listen := func(who string) <-chan string {
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/chat/events", nil)
		req.Host = testHost
		for k, v := range c[who].jar {
			req.AddCookie(&http.Cookie{Name: k, Value: v})
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s events: %d", who, resp.StatusCode)
		}
		out := make(chan string, 32)
		go func() {
			defer resp.Body.Close()
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
				if l := sc.Text(); strings.HasPrefix(l, "data: ") && l != "data: {}" {
					out <- strings.TrimPrefix(l, "data: ")
				}
			}
			close(out)
		}()
		return out
	}
	bobEv, carlEv := listen("bob"), listen("carl")
	_, v := c["alice"].do("POST", "/api/chat/conversations", map[string]any{"title": "Secret", "members": []string{"bob"}})
	id := v["id"].(string)
	c["alice"].do("POST", "/api/chat/conversations/"+id+"/messages", map[string]any{"text": "surprise"})
	got := false
	deadline := time.After(3 * time.Second)
	for !got {
		select {
		case e := <-bobEv:
			if strings.Contains(e, "surprise") {
				got = true
			}
		case <-deadline:
			t.Fatal("bob got no live message")
		}
	}
	c["alice"].do("POST", "/api/chat/conversations/family/messages", map[string]any{"text": "for all"})
	for {
		select {
		case e := <-carlEv:
			if strings.Contains(e, id) || strings.Contains(e, "surprise") {
				t.Fatalf("carl received %s", e)
			}
			if strings.Contains(e, "for all") {
				return
			}
		case <-time.After(3 * time.Second):
			t.Fatal("carl got no family message")
		}
	}
}
