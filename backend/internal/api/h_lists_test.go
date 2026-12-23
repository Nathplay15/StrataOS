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
	"strataos/internal/lists"
	"strataos/internal/store"
)

func listsServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.listsRoutes()
	oldOf, oldAll := listGroupsOf, listAllGroups
	listGroupsOf = func(u string) []string {
		switch u {
		case "alice", "marie":
			return []string{"famille"}
		}
		return []string{}
	}
	listAllGroups = func() ([]accounts.Group, error) {
		return []accounts.Group{{Name: "famille", Members: []string{"alice", "marie"}}, {Name: "travail", Members: []string{"bob"}}}, nil
	}
	t.Cleanup(func() { listGroupsOf, listAllGroups = oldOf, oldAll })
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		for _, u := range []string{"alice", "marie", "bob"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		return nil
	})
	c := map[string]*jarClient{}
	for _, u := range []string{"admin", "alice", "marie", "bob"} {
		role := "user"
		if u == "admin" {
			role = "admin"
		}
		c[u] = albumClient(t, s, u, role)
	}
	return s, c
}

func listIDs(t *testing.T, c *jarClient) []string {
	t.Helper()
	w := c.req("GET", "/api/lists", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/lists: %d %s", w.Code, w.Body)
	}
	var out []map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	ids := []string{}
	for _, l := range out {
		ids = append(ids, l["id"].(string))
	}
	return ids
}

func TestListsSharingAndAuthorization(t *testing.T) {
	_, c := listsServer(t)
	alice, marie, bob, admin := c["alice"], c["marie"], c["bob"], c["admin"]

	code, out := alice.do("POST", "/api/lists", map[string]any{"name": "Courses", "kind": "shopping"})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)
	if code, out := alice.do("POST", "/api/lists/"+id+"/items", map[string]any{"text": "Lait", "qty": "2"}); code != http.StatusOK || out["text"] != "Lait" {
		t.Fatalf("add: %d %v", code, out)
	}

	// Private: nobody else sees it, not even an administrator; changing
	// it answers "not found".
	for _, who := range []*jarClient{marie, bob, admin} {
		if ids := listIDs(t, who); len(ids) != 0 {
			t.Fatalf("private list seen: %v", ids)
		}
		for _, call := range [][2]string{{"GET", "/api/lists/" + id}, {"POST", "/api/lists/" + id + "/items"}, {"PUT", "/api/lists/" + id}, {"DELETE", "/api/lists/" + id}, {"POST", "/api/lists/" + id + "/clear"}} {
			if code, _ := who.do(call[0], call[1], map[string]any{"text": "x", "name": "x"}); code != http.StatusNotFound {
				t.Fatalf("%s %s by another account: %d, want 404", call[0], call[1], code)
			}
		}
	}

	// Shared with the group "famille": marie (member) sees it and checks
	// items off; bob does not.
	if code, out := alice.do("PUT", "/api/lists/"+id, map[string]any{"share": map[string]any{"mode": "group", "group": "travail"}}); code != http.StatusBadRequest {
		t.Fatalf("group alice is not in: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/lists/"+id, map[string]any{"share": map[string]any{"mode": "group", "group": "famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	if ids := listIDs(t, marie); len(ids) != 1 {
		t.Fatalf("marie: %v", ids)
	}
	if ids := listIDs(t, bob); len(ids) != 0 {
		t.Fatalf("bob: %v", ids)
	}
	code, out = marie.do("POST", "/api/lists/"+id+"/items", map[string]any{"text": "Pain"})
	if code != http.StatusOK {
		t.Fatalf("marie adds: %d %v", code, out)
	}
	pain := out["id"].(string)
	if code, out := marie.do("PUT", "/api/lists/"+id+"/items/"+pain, map[string]any{"done": true}); code != http.StatusOK || out["doneBy"] != "marie" {
		t.Fatalf("marie checks off: %d %v", code, out)
	}
	// Only the owner renames, shares or deletes.
	if code, _ := marie.do("PUT", "/api/lists/"+id, map[string]any{"name": "Mine"}); code != http.StatusForbidden {
		t.Fatalf("marie renames: %d", code)
	}
	if code, _ := marie.do("DELETE", "/api/lists/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("marie deletes: %d", code)
	}
	// An item of another list cannot be reached through this one.
	_, other := bob.do("POST", "/api/lists", map[string]any{"name": "Bob", "kind": "tasks"})
	_, bi := bob.do("POST", "/api/lists/"+other["id"].(string)+"/items", map[string]any{"text": "secret"})
	if code, _ := marie.do("PUT", "/api/lists/"+id+"/items/"+bi["id"].(string), map[string]any{"done": true}); code != http.StatusNotFound {
		t.Fatalf("item of another list: %d", code)
	}

	// The same product still to buy is not added twice.
	if code, out := marie.do("POST", "/api/lists/"+id+"/items", map[string]any{"text": "lait", "qty": "3"}); code != http.StatusOK || out["qty"] != "3" {
		t.Fatalf("again: %d %v", code, out)
	}
	_, full := alice.do("GET", "/api/lists/"+id, nil)
	l := full["list"].(map[string]any)
	if items := l["items"].([]any); len(items) != 2 {
		t.Fatalf("items: %v", items)
	}
	if rec, _ := l["recent"].([]any); len(rec) != 0 {
		t.Fatalf("recent while still in the basket: %v", l["recent"])
	}
	if code, out := alice.do("POST", "/api/lists/"+id+"/clear", nil); code != http.StatusOK || out["removed"] != float64(1) {
		t.Fatalf("clear: %d %v", code, out)
	}
	// Bought and cleared: offered again.
	_, full = alice.do("GET", "/api/lists/"+id, nil)
	if rec, _ := full["list"].(map[string]any)["recent"].([]any); len(rec) != 1 || rec[0] != "Pain" {
		t.Fatalf("recent: %v", full["list"])
	}

	// Shared with people: an unknown account is refused, bob gets it.
	if code, _ := alice.do("PUT", "/api/lists/"+id, map[string]any{"share": map[string]any{"mode": "people", "users": []string{"typo"}}}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d", code)
	}
	alice.do("PUT", "/api/lists/"+id, map[string]any{"share": map[string]any{"mode": "people", "users": []string{"bob"}}})
	if ids := listIDs(t, bob); len(ids) != 2 {
		t.Fatalf("bob after share: %v", ids)
	}
	if ids := listIDs(t, marie); len(ids) != 0 {
		t.Fatalf("marie after share change: %v", ids)
	}

	// Sizes and texts are checked.
	if code, _ := alice.do("POST", "/api/lists/"+id+"/items", map[string]any{"text": strings.Repeat("x", 300)}); code != http.StatusBadRequest {
		t.Fatalf("long text: %d", code)
	}
	if code, _ := alice.do("POST", "/api/lists/"+id+"/items", map[string]any{"text": "  "}); code != http.StatusBadRequest {
		t.Fatalf("empty text: %d", code)
	}
	if code, _ := alice.do("POST", "/api/lists", map[string]any{"name": "x", "kind": "secret"}); code != http.StatusBadRequest {
		t.Fatalf("bad kind: %d", code)
	}

	// The people alice can pick: the members of her groups.
	_, ppl := alice.do("GET", "/api/lists/people", nil)
	if p := ppl["people"].([]any); len(p) != 1 || p[0].(map[string]any)["name"] != "marie" {
		t.Fatalf("people: %v", ppl)
	}

	if code, _ := alice.do("DELETE", "/api/lists/"+id, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	if ids := listIDs(t, bob); len(ids) != 1 {
		t.Fatalf("bob after delete: %v", ids)
	}
}

func TestListsTasksAndReminders(t *testing.T) {
	s, c := listsServer(t)
	alice, marie, bob := c["alice"], c["marie"], c["bob"]
	_, out := alice.do("POST", "/api/lists", map[string]any{"name": "Maison", "kind": "tasks", "share": map[string]any{"mode": "group", "group": "famille"}})
	id := out["id"].(string)

	now := time.Now()
	day := now.Format(lists.DateLayout)
	// The assignee must have the list.
	if code, _ := alice.do("POST", "/api/lists/"+id+"/items", map[string]any{"text": "Poubelles", "due": day, "assignee": "bob"}); code != http.StatusBadRequest {
		t.Fatalf("assignee without the list: %d", code)
	}
	if code, _ := alice.do("POST", "/api/lists/"+id+"/items", map[string]any{"text": "x", "time": "10:00"}); code != http.StatusBadRequest {
		t.Fatalf("time without a day: %d", code)
	}
	code, out := alice.do("POST", "/api/lists/"+id+"/items", map[string]any{
		"text": "Sortir les poubelles", "due": day, "time": "00:00", "assignee": "marie", "remind": true,
		"repeat": map[string]any{"unit": "week", "every": 1, "days": []int{int(now.Weekday())}},
	})
	if code != http.StatusOK {
		t.Fatalf("task: %d %v", code, out)
	}
	task := out["id"].(string)

	// Marie has it today, alice too (her list) only when unassigned.
	_ = s // listsToday is per account
	if got := s.listsToday("marie"); len(got) != 1 || got[0].Item.ID != task {
		t.Fatalf("marie today: %+v", got)
	}
	if got := s.listsToday("alice"); len(got) != 0 {
		t.Fatalf("alice today: %+v", got)
	}

	// The reminder goes to marie, once.
	sent := s.listsRemind(now)
	if len(sent) != 1 || strings.Join(sent[0].to, ",") != "marie" {
		t.Fatalf("reminders: %+v", sent)
	}
	if again := s.listsRemind(now.Add(time.Minute)); len(again) != 0 {
		t.Fatalf("sent twice: %+v", again)
	}

	// Done: it moves to next week and stays open.
	code, out = marie.do("PUT", "/api/lists/"+id+"/items/"+task, map[string]any{"done": true})
	want := now.AddDate(0, 0, 7).Format(lists.DateLayout)
	if code != http.StatusOK || out["done"] != false || out["due"] != want || out["lastDoneBy"] != "marie" {
		t.Fatalf("done: %d %v (want due %s)", code, out, want)
	}
	// Removing the repetition.
	if code, out := alice.do("PUT", "/api/lists/"+id+"/items/"+task, map[string]any{"noRepeat": true}); code != http.StatusOK || out["repeat"] != nil {
		t.Fatalf("no repeat: %d %v", code, out)
	}
	if code, _ := bob.do("GET", "/api/lists/today", nil); code != http.StatusOK {
		t.Fatalf("bob today: %d", code)
	}
}

func TestListsTurnedOffAndTV(t *testing.T) {
	_, c := listsServer(t)
	alice, admin, bob := c["alice"], c["admin"], c["bob"]
	_, out := alice.do("POST", "/api/lists", map[string]any{"name": "Courses"})
	id := out["id"].(string)
	alice.do("POST", "/api/lists/"+id+"/items", map[string]any{"text": "Pommes", "qty": "1 kg"})

	// The TV shows only the lists their owner put there.
	w := bob.req("GET", "/api/tv/lists", nil)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("tv before: %d %s", w.Code, w.Body)
	}
	if code, _ := bob.do("PUT", "/api/lists/"+id, map[string]any{"tv": true}); code != http.StatusNotFound {
		t.Fatalf("bob puts alice's list on the TV: %d", code)
	}
	alice.do("PUT", "/api/lists/"+id, map[string]any{"tv": true})
	w = bob.req("GET", "/api/tv/lists", nil)
	if !strings.Contains(w.Body.String(), "Pommes") {
		t.Fatalf("tv after: %s", w.Body)
	}

	// Only an administrator turns the app off; then every route refuses.
	if code, _ := alice.do("PUT", "/api/lists/settings", map[string]any{"enabled": false}); code != http.StatusForbidden {
		t.Fatalf("user turns it off: %d", code)
	}
	if code, _ := admin.do("PUT", "/api/lists/settings", map[string]any{"enabled": false}); code != http.StatusOK {
		t.Fatalf("admin turns it off: %d", code)
	}
	if code, _ := alice.do("GET", "/api/lists", nil); code != http.StatusForbidden {
		t.Fatalf("off: %d", code)
	}
	if _, out := alice.do("GET", "/api/lists/settings", nil); out["enabled"] != false {
		t.Fatalf("settings: %v", out)
	}
	if w := bob.req("GET", "/api/tv/lists", nil); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("tv when off: %s", w.Body)
	}
	admin.do("PUT", "/api/lists/settings", map[string]any{"enabled": true})
	if code, _ := alice.do("GET", "/api/lists", nil); code != http.StatusOK {
		t.Fatalf("on again: %d", code)
	}
}

func TestListsEventsStream(t *testing.T) {
	s, c := listsServer(t)
	alice, marie := c["alice"], c["marie"]
	_, out := alice.do("POST", "/api/lists", map[string]any{"name": "Courses", "share": map[string]any{"mode": "people", "users": []string{"marie"}}})
	shared := out["id"].(string)
	_, out = alice.do("POST", "/api/lists", map[string]any{"name": "Secret"})
	private := out["id"].(string)

	ts := httptest.NewServer(s)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/lists/events", nil)
	req.Host = testHost
	req.Header.Set("X-Strata", "1")
	for k, v := range marie.jar {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	br := bufio.NewReader(resp.Body)
	if line, _ := br.ReadString('\n'); !strings.HasPrefix(line, ": ok") {
		t.Fatalf("first line %q", line)
	}
	// A change of alice's private list is not told to marie; the shared one is.
	alice.do("POST", "/api/lists/"+private+"/items", map[string]any{"text": "cadeau"})
	alice.do("POST", "/api/lists/"+shared+"/items", map[string]any{"text": "Lait"})
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			if strings.Contains(data, private) {
				t.Fatalf("private list told: %s", data)
			}
			if strings.Contains(data, shared) {
				break
			}
		}
	}
}

// A deleted account's lists go; it leaves the others' sharing and tasks.
func TestListsUserGone(t *testing.T) {
	s, c := listsServer(t)
	_, own := c["bob"].do("POST", "/api/lists", map[string]any{"name": "Bob", "kind": "tasks"})
	_, other := c["alice"].do("POST", "/api/lists", map[string]any{"name": "Maison", "kind": "tasks"})
	if code, _ := c["alice"].do("PUT", "/api/lists/"+other["id"].(string), map[string]any{"share": map[string]any{"mode": "people", "users": []string{"bob"}}}); code != http.StatusOK {
		t.Fatalf("share: %d", code)
	}
	s.listsUserGone("bob")
	s.lists().Read(func(d *lists.Data) {
		for _, l := range d.Lists {
			if l.ID == own["id"] {
				t.Error("bob's list kept")
			}
			if l.ID == other["id"] && len(l.Share.Users) != 0 {
				t.Errorf("bob still in the sharing: %v", l.Share.Users)
			}
		}
	})
}
