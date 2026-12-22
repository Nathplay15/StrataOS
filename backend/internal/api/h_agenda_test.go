package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

func agendaServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.agendaRoutes()
	oldGroups, oldLoc := agendaGroups, agendaLoc
	agendaGroups = func(u string) []string {
		if u == "carol" {
			return []string{"kids"}
		}
		return nil
	}
	paris, _ := time.LoadLocation("Europe/Paris")
	agendaLoc = func() *time.Location { return paris }
	t.Cleanup(func() { agendaGroups, agendaLoc = oldGroups, oldLoc })
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		for _, u := range []string{"alice", "bob", "carol"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		return nil
	})
	cl := map[string]*jarClient{"admin": albumClient(t, s, "admin", "admin")}
	for _, u := range []string{"alice", "bob", "carol"} {
		cl[u] = albumClient(t, s, u, "user")
	}
	return s, cl
}

func agendaList(t *testing.T, c *jarClient, path string) []map[string]any {
	t.Helper()
	w := c.req("GET", path, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	var out []map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func TestAgendaCalendarsAndSharing(t *testing.T) {
	_, cl := agendaServer(t)
	alice, bob, carol, admin := cl["alice"], cl["bob"], cl["carol"], cl["admin"]

	code, out := alice.do("GET", "/api/agenda", nil)
	cals, _ := out["calendars"].([]any)
	if code != 200 || len(cals) != 2 {
		t.Fatalf("calendars: %d %v", code, out)
	}
	if fam := cals[1].(map[string]any); fam["id"] != "family" || fam["kind"] != "family" || fam["manage"] != false {
		t.Errorf("family calendar for alice: %v", fam)
	}

	// An event in the family calendar is seen by everyone.
	ev := map[string]any{"title": "Grandma's birthday", "start": "2027-01-10T12:00:00+01:00", "end": "2027-01-10T15:00:00+01:00", "reminders": []int{60}}
	code, out = alice.do("POST", "/api/agenda/calendars/family/events", map[string]any{"event": ev})
	if code != 200 {
		t.Fatalf("create: %d %v", code, out)
	}
	famID, famTag := out["id"].(string), out["etag"].(string)
	if l := agendaList(t, bob, "/api/agenda/events?start=2027-01-01&end=2027-02-01"); len(l) != 1 || l[0]["title"] != "Grandma's birthday" {
		t.Errorf("bob's listing: %v", l)
	}

	// A private calendar of alice: invisible to bob, in every way.
	code, out = alice.do("POST", "/api/agenda/calendars", map[string]any{"name": "Work", "color": "#ff0000"})
	if code != 200 {
		t.Fatalf("new calendar: %d %v", code, out)
	}
	priv := out["id"].(string)
	code, out = alice.do("POST", "/api/agenda/calendars/"+priv+"/events", map[string]any{"event": map[string]any{"title": "Secret", "start": "2027-01-11T09:00:00+01:00", "end": "2027-01-11T10:00:00+01:00"}})
	if code != 200 {
		t.Fatalf("private event: %d %v", code, out)
	}
	secret := out["id"].(string)
	for _, c := range []struct{ m, p string }{
		{"GET", "/api/agenda/calendars/" + priv + "/events/" + secret},
		{"PUT", "/api/agenda/calendars/" + priv + "/events/" + secret},
		{"DELETE", "/api/agenda/calendars/" + priv + "/events/" + secret},
		{"POST", "/api/agenda/calendars/" + priv + "/events"},
		{"POST", "/api/agenda/calendars/" + priv + "/import"},
		{"GET", "/api/agenda/calendars/" + priv + "/export"},
		{"PUT", "/api/agenda/calendars/" + priv},
		{"DELETE", "/api/agenda/calendars/" + priv},
	} {
		w := bob.req(c.m, c.p, map[string]any{"event": map[string]any{"title": "x", "start": "2027-01-11T09:00:00Z"}, "name": "x"})
		if w.Code != http.StatusNotFound {
			t.Errorf("bob %s %s: %d %s", c.m, c.p, w.Code, w.Body)
		}
	}
	// Nor through the family calendar's path with another name.
	if w := bob.req("GET", "/api/agenda/calendars/family/events/"+secret, nil); w.Code != http.StatusNotFound {
		t.Errorf("secret through family: %d", w.Code)
	}
	for _, o := range agendaList(t, bob, "/api/agenda/events?start=2027-01-01&end=2027-02-01") {
		if o["title"] == "Secret" {
			t.Error("bob lists alice's private event")
		}
	}
	// The administrator does not see it either.
	for _, o := range agendaList(t, admin, "/api/agenda/events?start=2027-01-01&end=2027-02-01") {
		if o["title"] == "Secret" {
			t.Error("the administrator lists alice's private event")
		}
	}

	// Shared with the group "kids": carol sees and writes, cannot manage.
	if code, out := alice.do("PUT", "/api/agenda/calendars/"+priv, map[string]any{"name": "Work", "groups": []string{"kids"}}); code != http.StatusBadRequest {
		t.Errorf("alice names a group she is not in: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/agenda/calendars/"+priv, map[string]any{"name": "Work", "users": []string{"carol"}}); code != 200 {
		t.Fatalf("share: %d %v", code, out)
	}
	if w := carol.req("GET", "/api/agenda/calendars/"+priv+"/events/"+secret, nil); w.Code != 200 {
		t.Errorf("carol reads the shared event: %d", w.Code)
	}
	if code, _ := carol.do("PUT", "/api/agenda/calendars/"+priv, map[string]any{"name": "Mine now"}); code != http.StatusForbidden {
		t.Errorf("carol renames alice's calendar: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/agenda/calendars/"+priv, map[string]any{"name": "x", "users": []string{"nobody"}}); code != http.StatusBadRequest {
		t.Errorf("unknown account accepted: %d", code)
	}

	// The family calendar: managed by administrators only, never deleted.
	if code, _ := alice.do("PUT", "/api/agenda/calendars/family", map[string]any{"name": "Ours"}); code != http.StatusForbidden {
		t.Errorf("alice renames the family calendar: %d", code)
	}
	if code, _ := admin.do("PUT", "/api/agenda/calendars/family", map[string]any{"name": "Les Martin", "everyone": true}); code != 200 {
		t.Errorf("admin renames the family calendar: %d", code)
	}
	if code, _ := admin.do("DELETE", "/api/agenda/calendars/family", nil); code != http.StatusBadRequest {
		t.Errorf("family calendar deleted: %d", code)
	}

	// A stale version is refused, not overwritten.
	ev["title"] = "Grandma's 90th"
	if code, out := bob.do("PUT", "/api/agenda/calendars/family/events/"+famID, map[string]any{"event": ev, "etag": famTag}); code != 200 {
		t.Fatalf("bob edits: %d %v", code, out)
	}
	if code, _ := alice.do("PUT", "/api/agenda/calendars/family/events/"+famID, map[string]any{"event": ev, "etag": famTag}); code != http.StatusConflict {
		t.Errorf("stale edit: %d, want 409", code)
	}

	// Deleting alice's calendar: gone for carol too.
	if code, _ := alice.do("DELETE", "/api/agenda/calendars/"+priv, nil); code != 200 {
		t.Fatalf("delete calendar: %d", code)
	}
	if w := carol.req("GET", "/api/agenda/calendars/"+priv+"/events/"+secret, nil); w.Code != http.StatusNotFound {
		t.Errorf("deleted calendar still read: %d", w.Code)
	}

	// The app turned off by an administrator.
	if code, _ := alice.do("PUT", "/api/agenda/settings", map[string]any{"enabled": false}); code != http.StatusForbidden {
		t.Errorf("a user turns the app off: %d", code)
	}
	if code, _ := admin.do("PUT", "/api/agenda/settings", map[string]any{"enabled": false}); code != 200 {
		t.Fatal("admin cannot turn it off")
	}
	if w := alice.req("GET", "/api/agenda/events?start=2027-01-01&end=2027-02-01", nil); w.Code != http.StatusForbidden {
		t.Errorf("events while off: %d", w.Code)
	}
}

func TestAgendaRecurringAndContacts(t *testing.T) {
	_, cl := agendaServer(t)
	alice, bob := cl["alice"], cl["bob"]
	code, out := alice.do("POST", "/api/agenda/calendars/personal/events", map[string]any{"event": map[string]any{
		"title": "Piano", "start": "2027-03-01T17:00:00+01:00", "end": "2027-03-01T18:00:00+01:00",
		"repeat": map[string]any{"freq": "WEEKLY", "count": 5}}})
	if code != 200 {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)
	l := agendaList(t, alice, "/api/agenda/events?start=2027-03-01&end=2027-04-15")
	if len(l) != 5 || l[4]["start"] != "2027-03-29T17:00:00+02:00" {
		t.Fatalf("occurrences: %v", l)
	}
	if code, _ := alice.do("DELETE", "/api/agenda/calendars/personal/events/"+id+"?occurrence="+strings.ReplaceAll(l[1]["start"].(string), "+", "%2B"), nil); code != 200 {
		t.Fatalf("delete one: %d", code)
	}
	if l := agendaList(t, alice, "/api/agenda/events?start=2027-03-01&end=2027-04-15"); len(l) != 4 {
		t.Errorf("after deleting one time: %d", len(l))
	}
	// Bob's "personal" is his own.
	if w := bob.req("GET", "/api/agenda/calendars/personal/events/"+id, nil); w.Code != http.StatusNotFound {
		t.Errorf("bob reads alice's personal event: %d", w.Code)
	}
	if code, _ := alice.do("GET", "/api/agenda/events?start=2027-01-01&end=2030-01-01", nil); code != http.StatusBadRequest {
		t.Errorf("unbounded period: %d", code)
	}

	// A contact's birthday is in the agenda, and only in its owner's.
	code, out = alice.do("POST", "/api/agenda/contacts", map[string]any{"contact": map[string]any{"first": "Léa", "last": "Martin", "birthday": "2015-03-10", "phones": []map[string]string{{"type": "cell", "value": "+33 6 12 34 56 78"}}}})
	if code != 200 {
		t.Fatalf("contact: %d %v", code, out)
	}
	cid, ctag := out["id"].(string), out["etag"].(string)
	found := false
	for _, o := range agendaList(t, alice, "/api/agenda/events?start=2027-03-01&end=2027-04-01") {
		if o["birthday"] == true && o["title"] == "Léa Martin" && o["age"] == float64(12) {
			found = true
		}
	}
	if !found {
		t.Error("birthday not in the agenda")
	}
	if len(agendaList(t, bob, "/api/agenda/contacts")) != 0 {
		t.Error("bob lists alice's contacts")
	}
	for _, m := range []string{"PUT", "DELETE"} {
		if w := bob.req(m, "/api/agenda/contacts/"+cid, map[string]any{"contact": map[string]any{"name": "x"}}); w.Code != http.StatusNotFound {
			t.Errorf("bob %s alice's contact: %d", m, w.Code)
		}
	}
	if code, _ := alice.do("PUT", "/api/agenda/contacts/"+cid, map[string]any{"contact": map[string]any{"first": "Léa", "last": "Martin", "birthday": "2015-02-30"}, "etag": ctag}); code != http.StatusBadRequest {
		t.Errorf("bad birthday: %d", code)
	}

	// Export then import (.vcf and .ics).
	w := alice.req("GET", "/api/agenda/contacts/export", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "FN:Léa Martin") || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("vcf export: %d %s", w.Code, w.Body)
	}
	if code, out := bob.do("POST", "/api/agenda/contacts/import", map[string]any{"data": w.Body.String()}); code != 200 || out["imported"] != float64(1) {
		t.Errorf("vcf import: %d %v", code, out)
	}
	w = alice.req("GET", "/api/agenda/calendars/personal/export", nil)
	if w.Code != 200 || strings.Count(w.Body.String(), "BEGIN:VEVENT") != 1 || !strings.Contains(w.Body.String(), "EXDATE") {
		t.Fatalf("ics export: %d %s", w.Code, w.Body)
	}
	if code, out := bob.do("POST", "/api/agenda/calendars/personal/import", map[string]any{"data": w.Body.String()}); code != 200 || out["imported"] != float64(1) {
		t.Errorf("ics import: %d %v", code, out)
	}
	if code, _ := bob.do("POST", "/api/agenda/calendars/personal/import", map[string]any{"data": "<html>not a calendar</html>"}); code != http.StatusBadRequest {
		t.Errorf("garbage import: %d", code)
	}
}

func TestAgendaReminders(t *testing.T) {
	s, cl := agendaServer(t)
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range []string{"alice", "bob", "carol"} {
			st.User(u).MobileDevices = []store.MobileDevice{{ID: "d", Name: "Phone", PushURL: "https://push.example/x"}}
		}
		return nil
	})
	start := time.Now().Add(40 * time.Minute).Truncate(time.Minute)
	ev := func(title string) map[string]any {
		return map[string]any{"event": map[string]any{"title": title, "start": start.Format(time.RFC3339), "end": start.Add(time.Hour).Format(time.RFC3339), "reminders": []int{30}}}
	}
	cl["alice"].do("POST", "/api/agenda/calendars/personal/events", ev("Dentist"))
	cl["alice"].do("POST", "/api/agenda/calendars/family/events", ev("Dinner"))
	cl["carol"].do("PUT", "/api/agenda/calendars/family/mute", map[string]any{"muted": true})

	got := map[string][]string{}
	push := func(u string, e mobileEvent) { got[u] = append(got[u], e.Subject+" / "+e.Message) }
	sent := &agendaSent{Sent: map[string]time.Time{}}
	// Before the time: nothing.
	if n := s.agendaRemindPass(start.Add(-31*time.Minute), sent, push); len(n) != 0 {
		t.Fatalf("early: %v", n)
	}
	s.agendaRemindPass(start.Add(-29*time.Minute), sent, push)
	if len(got["alice"]) != 2 || len(got["bob"]) != 1 || len(got["carol"]) != 0 {
		t.Fatalf("sent: %v", got)
	}
	if !strings.Contains(got["bob"][0], "Dinner / ") {
		t.Errorf("message: %v", got["bob"])
	}
	// Once only.
	if n := s.agendaRemindPass(start.Add(-28*time.Minute), sent, push); len(n) != 0 {
		t.Errorf("sent twice: %v", n)
	}
	// After a long stop, old reminders are not sent late.
	late := &agendaSent{Sent: map[string]time.Time{}, Last: start.Add(-2 * time.Hour)}
	if n := s.agendaRemindPass(start.Add(10*time.Minute), late, push); len(n) != 0 {
		t.Errorf("late reminders sent: %v", n)
	}
}

// Over CalDAV, each account sees its own calendar and those shared with
// it, never another account's private one.
func TestAgendaCalDAVCollections(t *testing.T) {
	s, cl := agendaServer(t)
	_, out := cl["alice"].do("POST", "/api/agenda/calendars", map[string]any{"name": "Work"})
	priv := out["id"].(string)
	cl["alice"].do("POST", "/api/agenda/calendars/family/events", map[string]any{"event": map[string]any{"title": "Picnic", "start": "2027-06-01T12:00:00+02:00", "end": "2027-06-01T14:00:00+02:00"}})
	h := s.davHandler()
	h.Auth = func(w http.ResponseWriter, r *http.Request) (string, bool) { u, _, _ := r.BasicAuth(); return u, true }
	srv := httptest.NewServer(h)
	defer srv.Close()
	propfind := func(user, p string) (int, string) {
		req, _ := http.NewRequest("PROPFIND", srv.URL+p, strings.NewReader(`<?xml version="1.0"?><d:propfind xmlns:d="DAV:"><d:prop><d:displayname/></d:prop></d:propfind>`))
		req.SetBasicAuth(user, "x")
		req.Header.Set("Depth", "1")
		req.Header.Set("Content-Type", "application/xml")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	_, body := propfind("alice", "/caldav/alice/calendars/")
	if !strings.Contains(body, "/caldav/alice/calendars/family/") || !strings.Contains(body, "/caldav/alice/calendars/"+priv+"/") || !strings.Contains(body, "/caldav/alice/calendars/default/") {
		t.Errorf("alice's calendars:\n%s", body)
	}
	_, body = propfind("bob", "/caldav/bob/calendars/")
	if !strings.Contains(body, "/caldav/bob/calendars/family/") || strings.Contains(body, priv) {
		t.Errorf("bob's calendars:\n%s", body)
	}
	if code, _ := propfind("bob", "/caldav/bob/calendars/"+priv+"/"); code != http.StatusNotFound {
		t.Errorf("bob reaches alice's private calendar: %d", code)
	}
	_, body = propfind("bob", "/caldav/bob/calendars/family/")
	if !strings.Contains(body, ".ics") {
		t.Errorf("family event not listed over CalDAV:\n%s", body)
	}
}
