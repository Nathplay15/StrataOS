package api

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/school"
	"strataos/internal/store"
)

// schoolServer: mum adds the children; dad is in the "parents" group; lea
// is a child with her own account; carl is a stranger.
func schoolServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.schoolRoutes()
	s.agendaRoutes()
	oldG, oldL, oldAG, oldLoc := schoolGroupsOf, schoolGroups, agendaGroups, agendaLoc
	groupsOf := func(u string) []string {
		if u == "dad" || u == "mum" {
			return []string{"parents"}
		}
		return nil
	}
	schoolGroupsOf, agendaGroups = groupsOf, groupsOf
	schoolGroups = func() []string { return []string{"parents"} }
	paris, _ := time.LoadLocation("Europe/Paris")
	agendaLoc = func() *time.Location { return paris }
	t.Cleanup(func() { schoolGroupsOf, schoolGroups, agendaGroups, agendaLoc = oldG, oldL, oldAG, oldLoc })
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range []string{"mum", "dad", "lea", "carl"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		return nil
	})
	c := map[string]*jarClient{}
	for _, u := range []string{"mum", "dad", "lea", "carl"} {
		c[u] = albumClient(t, s, u, "user")
	}
	c["admin"] = albumClient(t, s, "admin", "admin")
	return s, c
}

// schoolAgendaTitles lists the titles the Agenda shows to c in January 2027.
func schoolAgendaTitles(t *testing.T, c *jarClient) []string {
	t.Helper()
	var out []string
	for _, o := range agendaList(t, c, "/api/agenda/events?start=2027-01-01&end=2027-02-01") {
		out = append(out, o["title"].(string))
	}
	return out
}

func TestSchoolAccess(t *testing.T) {
	_, c := schoolServer(t)
	mum, dad, lea, carl, admin := c["mum"], c["dad"], c["lea"], c["carl"], c["admin"]

	code, ch := mum.do("POST", "/api/school", map[string]any{"name": "Léa", "grade": "CM1", "account": "lea"})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, ch)
	}
	id := ch["id"].(string)
	if ch["mine"] != true || ch["canEdit"] != true {
		t.Fatalf("view: %v", ch)
	}
	if code, out := mum.do("POST", "/api/school", map[string]any{"name": "x", "account": "nobody"}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d %v", code, out)
	}
	if code, _ := mum.do("POST", "/api/school", map[string]any{"name": strings.Repeat("x", 100<<10)}); code != http.StatusBadRequest && code != http.StatusRequestEntityTooLarge {
		t.Fatalf("huge body: %d", code)
	}
	code, ch = mum.do("POST", "/api/school/"+id+"/homework", map[string]any{"subject": "Maths", "text": "<b>Ex 3</b>", "due": "2027-01-05"})
	if code != http.StatusOK {
		t.Fatalf("homework: %d %v", code, ch)
	}
	hid := ch["homework"].([]any)[0].(map[string]any)["id"].(string)
	code, ch = mum.do("POST", "/api/school/"+id+"/events", map[string]any{"kind": "trip", "title": "Musée", "day": "2027-01-15", "start": "08:30", "end": "17:00", "bring": "Pique-nique", "slip": true})
	if code != http.StatusOK {
		t.Fatalf("event: %d %v", code, ch)
	}
	eid := ch["events"].([]any)[0].(map[string]any)["id"].(string)
	if ch["inAgenda"] != true {
		t.Fatalf("not in the agenda: %v", ch)
	}

	// Strangers (an administrator too) see nothing and change nothing.
	for _, who := range []*jarClient{dad, carl, admin} {
		for _, rq := range [][2]string{
			{"GET", "/api/school/" + id}, {"PUT", "/api/school/" + id}, {"DELETE", "/api/school/" + id}, {"PUT", "/api/school/" + id + "/share"},
			{"PUT", "/api/school/" + id + "/timetable"}, {"POST", "/api/school/" + id + "/homework"}, {"PUT", "/api/school/" + id + "/homework/" + hid},
			{"PUT", "/api/school/" + id + "/homework/" + hid + "/done"}, {"DELETE", "/api/school/" + id + "/homework/" + hid},
			{"POST", "/api/school/" + id + "/events"}, {"PUT", "/api/school/" + id + "/events/" + eid}, {"DELETE", "/api/school/" + id + "/events/" + eid},
		} {
			body := map[string]any{"name": "x", "text": "x", "due": "2027-01-05", "title": "x", "day": "2027-01-05", "done": true, "users": []string{"carl"}}
			if code, out := who.do(rq[0], rq[1], body); code != http.StatusNotFound {
				t.Fatalf("%s %s by a stranger: %d %v", rq[0], rq[1], code, out)
			}
		}
		_, list := who.do("GET", "/api/school", nil)
		if n := len(list["children"].([]any)); n != 0 {
			t.Fatalf("a stranger lists %d children", n)
		}
		if titles := schoolAgendaTitles(t, who); len(titles) != 0 {
			t.Fatalf("a stranger sees the school events in the agenda: %v", titles)
		}
	}

	// The child: sees, ticks, changes nothing else; the event is in her agenda.
	code, ch = lea.do("GET", "/api/school/"+id, nil)
	if code != http.StatusOK || ch["isMe"] != true || ch["canEdit"] != false || ch["canTick"] != true {
		t.Fatalf("child view: %d %v", code, ch)
	}
	if hw := ch["homework"].([]any)[0].(map[string]any); hw["text"] != "<b>Ex 3</b>" {
		t.Fatalf("text kept as text: %v", hw)
	}
	if sh := ch["share"].(map[string]any); len(sh["users"].([]any)) != 0 {
		t.Fatalf("the child sees the sharing: %v", sh)
	}
	if code, out := lea.do("PUT", "/api/school/"+id+"/homework/"+hid+"/done", map[string]any{"done": true}); code != http.StatusOK {
		t.Fatalf("child tick: %d %v", code, out)
	}
	for _, rq := range [][2]string{{"POST", "/api/school/" + id + "/homework"}, {"PUT", "/api/school/" + id + "/events/" + eid}, {"PUT", "/api/school/" + id}} {
		if code, _ := lea.do(rq[0], rq[1], map[string]any{"name": "x", "text": "x", "due": "2027-01-05", "title": "x", "day": "2027-01-05"}); code != http.StatusForbidden {
			t.Fatalf("child %s %s: %d", rq[0], rq[1], code)
		}
	}
	for _, rq := range [][2]string{{"DELETE", "/api/school/" + id}, {"PUT", "/api/school/" + id + "/share"}} {
		if code, _ := lea.do(rq[0], rq[1], map[string]any{"users": []string{"carl"}}); code != http.StatusForbidden {
			t.Fatalf("child %s %s: %d", rq[0], rq[1], code)
		}
	}
	if titles := schoolAgendaTitles(t, lea); !slices.Contains(titles, "Léa: School trip · Musée") {
		t.Fatalf("child agenda: %v", titles)
	}

	// Shared with the parents group, read only: dad sees, cannot tick.
	if code, out := mum.do("PUT", "/api/school/"+id+"/share", map[string]any{"groups": []string{"parents"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	if code, out := mum.do("PUT", "/api/school/"+id+"/share", map[string]any{"groups": []string{"nope"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d %v", code, out)
	}
	if code, _ := dad.do("GET", "/api/school/"+id, nil); code != http.StatusOK {
		t.Fatalf("dad: %d", code)
	}
	if code, _ := dad.do("PUT", "/api/school/"+id+"/homework/"+hid+"/done", map[string]any{"done": false}); code != http.StatusForbidden {
		t.Fatalf("read-only tick: %d", code)
	}
	if titles := schoolAgendaTitles(t, dad); len(titles) != 1 {
		t.Fatalf("dad agenda: %v", titles)
	}

	// The event changes, the copy follows; deleted, it leaves the agenda.
	if code, out := mum.do("PUT", "/api/school/"+id+"/events/"+eid, map[string]any{"kind": "trip", "title": "Château", "day": "2027-01-16"}); code != http.StatusOK {
		t.Fatalf("event update: %d %v", code, out)
	}
	if titles := schoolAgendaTitles(t, lea); len(titles) != 1 || titles[0] != "Léa: School trip · Château" {
		t.Fatalf("after update: %v", titles)
	}
	if code, _ := mum.do("DELETE", "/api/school/"+id+"/events/"+eid, nil); code != http.StatusOK {
		t.Fatal("event delete")
	}
	if titles := schoolAgendaTitles(t, lea); len(titles) != 0 {
		t.Fatalf("after delete: %v", titles)
	}

	// Deleting the child removes its calendar from everyone's agenda.
	if code, _ := mum.do("DELETE", "/api/school/"+id, nil); code != http.StatusOK {
		t.Fatal("delete")
	}
	_, ag := lea.do("GET", "/api/agenda", nil)
	for _, x := range ag["calendars"].([]any) {
		if strings.Contains(x.(map[string]any)["name"].(string), "Léa") {
			t.Fatalf("calendar left: %v", x)
		}
	}
}

func TestSchoolAgendaOptOutAndSettings(t *testing.T) {
	s, c := schoolServer(t)
	mum, admin := c["mum"], c["admin"]
	_, ch := mum.do("POST", "/api/school", map[string]any{"name": "Tom"})
	id := ch["id"].(string)
	_, _ = mum.do("POST", "/api/school/"+id+"/events", map[string]any{"title": "Kermesse", "day": "2027-01-20"})
	if titles := schoolAgendaTitles(t, mum); len(titles) != 1 {
		t.Fatalf("agenda: %v", titles)
	}
	rev := ch["rev"].(float64) + 1
	if code, out := mum.do("PUT", "/api/school/"+id, map[string]any{"name": "Tom", "noAgenda": true, "rev": rev}); code != http.StatusOK {
		t.Fatalf("opt out: %d %v", code, out)
	}
	if titles := schoolAgendaTitles(t, mum); len(titles) != 0 {
		t.Fatalf("still in the agenda: %v", titles)
	}
	if code, _ := mum.do("PUT", "/api/school/"+id, map[string]any{"name": "Tom", "rev": 1}); code != http.StatusConflict {
		t.Fatalf("stale revision: %d", code)
	}

	// Off: the API refuses, the menus hide it.
	if code, _ := mum.do("PUT", "/api/school/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatal("settings by a user")
	}
	if code, _ := admin.do("PUT", "/api/school/settings", map[string]any{"off": true}); code != http.StatusOK {
		t.Fatal("settings")
	}
	if code, _ := mum.do("GET", "/api/school", nil); code != http.StatusForbidden {
		t.Fatal("off but open")
	}
	var off []string
	s.store.Read(func(st *store.State) { off = appsOff(st) })
	if !slices.Contains(off, "school") {
		t.Fatalf("appsOff: %v", off)
	}
}

func TestSchoolBackupAndUserGone(t *testing.T) {
	s, c := schoolServer(t)
	mum := c["mum"]
	_, ch := mum.do("POST", "/api/school", map[string]any{"name": "Léa", "account": "lea"})
	id := ch["id"].(string)
	_, _ = mum.do("POST", "/api/school/"+id+"/events", map[string]any{"title": "Kermesse", "day": "2027-01-20"})
	backup := s.schoolBackup()
	if len(backup) != 1 || backup[0].Calendar != "" || len(backup[0].Events) != 1 {
		t.Fatalf("backup: %+v", backup)
	}

	// The owner's account goes: the child and its calendar go.
	_, ch = mum.do("GET", "/api/school/"+id, nil)
	cal := ch["calendar"].(string)
	s.schoolUserGone("mum")
	if db, _ := s.schoolDB(); db.Count() != 0 {
		t.Fatal("child kept")
	}
	s.store.Read(func(st *store.State) {
		if st.AgendaCalendar(cal) != nil {
			t.Fatal("calendar kept")
		}
	})
	if _, err := os.Stat(filepath.Join(s.agendaDir(), "calendars", cal)); err == nil {
		t.Fatal("calendar files kept in place")
	}

	// Restored from the backup: the child and a new calendar.
	sec := s.schoolPlan(backup, &confbackup.Config{})
	if len(sec.Items) != 1 || sec.Items[0].Action != confbackup.Create {
		t.Fatalf("plan: %+v", sec)
	}
	db, _ := s.schoolDB()
	if err := db.Import(backup[0]); err != nil {
		t.Fatal(err)
	}
	if got, err := db.Get(school.Who{User: "mum"}, id); err == nil {
		s.schoolSyncAgenda(db, got)
	}
	got, err := db.Get(school.Who{User: "mum"}, id)
	if err != nil || got.Calendar == "" || len(got.Events) != 1 {
		t.Fatalf("restored: %v %+v", err, got)
	}
}

// The School calendar in the Agenda is a copy its owner's School app keeps:
// the readers of a child (read only there, the child itself) cannot write
// in it through the Agenda or CalDAV.
func TestSchoolAgendaCalendarReadOnly(t *testing.T) {
	s, c := schoolServer(t)
	mum, dad, lea := c["mum"], c["dad"], c["lea"]
	code, ch := mum.do("POST", "/api/school", map[string]any{"name": "Léa", "account": "lea"})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, ch)
	}
	id := ch["id"].(string)
	if code, out := mum.do("POST", "/api/school/"+id+"/events", map[string]any{"kind": "trip", "title": "Musée", "day": "2027-01-15"}); code != http.StatusOK {
		t.Fatalf("event: %d %v", code, out)
	}
	if code, out := mum.do("PUT", "/api/school/"+id+"/share", map[string]any{"groups": []string{"parents"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	var cal string
	s.store.Read(func(st *store.State) {
		for _, x := range st.Agenda.Calendars {
			if x.Owner == "mum" {
				cal = x.ID
			}
		}
	})
	if cal == "" {
		t.Fatal("no school calendar")
	}
	evs := agendaList(t, dad, "/api/agenda/events?start=2027-01-01&end=2027-02-01")
	if len(evs) != 1 {
		t.Fatalf("dad sees %v", evs)
	}
	name, _ := evs[0]["id"].(string)
	ev := map[string]any{"title": "x", "start": "2027-01-10T12:00:00+01:00", "end": "2027-01-10T13:00:00+01:00"}
	for _, who := range []*jarClient{dad, lea} {
		for _, rq := range []struct{ m, p string }{
			{"POST", "/api/agenda/calendars/" + cal + "/events"},
			{"PUT", "/api/agenda/calendars/" + cal + "/events/" + name},
			{"DELETE", "/api/agenda/calendars/" + cal + "/events/" + name},
			{"POST", "/api/agenda/calendars/" + cal + "/import"},
		} {
			if code, out := who.do(rq.m, rq.p, map[string]any{"event": ev, "data": "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n"}); code != http.StatusForbidden {
				t.Errorf("%s %s by a reader: %d %v", rq.m, rq.p, code, out)
			}
		}
	}
	// Moving one of dad's own events into it is refused too.
	code, out := dad.do("POST", "/api/agenda/calendars/personal/events", map[string]any{"event": ev})
	if code != http.StatusOK {
		t.Fatalf("own event: %d %v", code, out)
	}
	if code, out := dad.do("PUT", "/api/agenda/calendars/personal/events/"+out["id"].(string), map[string]any{"event": ev, "calendar": cal}); code != http.StatusForbidden {
		t.Errorf("move into the school calendar: %d %v", code, out)
	}
	if titles := schoolAgendaTitles(t, lea); len(titles) != 1 {
		t.Errorf("school calendar changed: %v", titles)
	}
	for _, dc := range s.agendaDAVCalendars("dad") {
		if dc.ID == cal && !dc.ReadOnly {
			t.Error("school calendar writable over CalDAV")
		}
	}
}
