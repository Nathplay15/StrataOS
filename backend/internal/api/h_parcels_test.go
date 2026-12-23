package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/parcels"
	"strataos/internal/store"
)

func parcelsServer(t *testing.T) (*Server, map[string]*jarClient) {
	s := newTestServer(t)
	s.parcelsRoutes()
	groups := map[string][]string{"alice": {"famille"}, "bob": {"famille"}, "eve": {}}
	oldOf, oldAll, oldF, oldPacer := parcelsGroupsOf, parcelsGroups, parcels.Fetchers, parcelPacer
	parcelsGroupsOf = func(u string) []string { return groups[u] }
	parcelsGroups = func() []string { return []string{"famille", "voisins"} }
	// No request ever leaves the tests.
	parcels.Fetchers = map[string]parcels.Fetcher{"chronopost": func(context.Context, string, string) (parcels.Result, error) {
		return parcels.Result{}, errors.New("offline")
	}}
	t.Cleanup(func() { parcelsGroupsOf, parcelsGroups, parcels.Fetchers, parcelPacer = oldOf, oldAll, oldF, oldPacer })
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range []string{"alice", "bob", "eve"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		st.Users = append(st.Users, &store.User{Username: "olga", Role: "admin"})
		return nil
	})
	c := map[string]*jarClient{}
	for _, u := range []string{"alice", "bob", "eve"} {
		c[u] = albumClient(t, s, u, "user")
	}
	c["olga"] = albumClient(t, s, "olga", "admin")
	return s, c
}

func listParcels(t *testing.T, c *jarClient) []any {
	t.Helper()
	code, out := c.do("GET", "/api/parcels", nil)
	if code != http.StatusOK {
		t.Fatalf("list: %d %v", code, out)
	}
	l, _ := out["parcels"].([]any)
	return l
}

func TestParcelsAccess(t *testing.T) {
	_, c := parcelsServer(t)
	alice, bob, eve := c["alice"], c["bob"], c["eve"]

	if code, out := alice.do("GET", "/api/parcels/detect?number=xs+1234+5678+5fr", nil); code != http.StatusOK || out["number"] != "XS123456785FR" || out["carriers"].([]any)[0] != "chronopost" {
		t.Fatalf("detect: %d %v", code, out)
	}
	// Bad input is refused.
	for _, body := range []map[string]any{
		{"number": "<b>x</b>"},
		{"number": "6A12345678901", "carrier": "nope"},
		{"number": "6A12345678901", "carrier": "other", "link": "javascript:alert(1)"},
		{"number": "6A12345678901", "share": map[string]any{"users": []string{"bobb"}}},
		{"number": "6A12345678901", "share": map[string]any{"groups": []string{"nope"}}},
	} {
		if code, out := alice.do("POST", "/api/parcels", body); code != http.StatusBadRequest {
			t.Fatalf("bad input %v: %d %v", body, code, out)
		}
	}
	code, out := alice.do("POST", "/api/parcels", map[string]any{"number": "6A12345678901", "label": "Livre <script>", "share": map[string]any{"users": []string{"bob"}}})
	if code != http.StatusOK || out["carrier"] != "laposte" || out["auto"] != false || out["mine"] != true || out["link"] != "https://www.laposte.fr/outils/suivre-vos-envois?code=6A12345678901" {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)
	if code, _ := alice.do("POST", "/api/parcels", map[string]any{"number": "6a 12345678901"}); code != http.StatusConflict {
		t.Fatalf("duplicate: %d", code)
	}
	priv, out := alice.do("POST", "/api/parcels", map[string]any{"number": "1Z999AA10123456784"})
	if priv != http.StatusOK {
		t.Fatalf("private: %v", out)
	}
	privID := out["id"].(string)

	if code, out := alice.do("GET", "/api/parcels/people", nil); code != http.StatusOK || len(out["users"].([]any)) != 3 || len(out["groups"].([]any)) != 2 {
		t.Fatalf("people: %d %v", code, out)
	}
	// bob reads the shared one only, without the sharing details; eve sees nothing.
	if l := listParcels(t, bob); len(l) != 1 || l[0].(map[string]any)["id"] != id || l[0].(map[string]any)["share"] != nil {
		t.Fatalf("bob list: %v", l)
	}
	if l := listParcels(t, eve); len(l) != 0 {
		t.Fatalf("eve list: %v", l)
	}
	for _, try := range []struct {
		who          *jarClient
		method, path string
		body         any
		want         int
	}{
		{eve, "GET", "/api/parcels/" + id, nil, http.StatusNotFound},
		{bob, "GET", "/api/parcels/" + privID, nil, http.StatusNotFound},
		{eve, "DELETE", "/api/parcels/" + id, nil, http.StatusNotFound},
		{bob, "DELETE", "/api/parcels/" + id, nil, http.StatusForbidden},
		{bob, "PUT", "/api/parcels/" + id + "/status", map[string]any{"status": "delivered"}, http.StatusForbidden},
		{bob, "PUT", "/api/parcels/" + id, map[string]any{"number": "6A12345678901", "carrier": "laposte", "label": "x"}, http.StatusForbidden},
		{eve, "PUT", "/api/parcels/" + privID + "/status", map[string]any{"status": "delivered"}, http.StatusNotFound},
		{bob, "POST", "/api/parcels/" + id + "/refresh", nil, http.StatusForbidden},
		{alice, "POST", "/api/parcels/" + id + "/refresh", nil, http.StatusBadRequest}, // La Poste: not checked
		{alice, "PUT", "/api/parcels/" + id + "/status", map[string]any{"status": "lost"}, http.StatusBadRequest},
	} {
		if code, out := try.who.do(try.method, try.path, try.body); code != try.want {
			t.Fatalf("%s %s: %d %v, want %d", try.method, try.path, code, out, try.want)
		}
	}
	// The owner sets the status by hand; bob sees it.
	if code, out := alice.do("PUT", "/api/parcels/"+id+"/status", map[string]any{"status": "pickup", "note": "Bureau de poste"}); code != http.StatusOK || out["status"] != "pickup" || out["manual"] != true {
		t.Fatalf("manual: %d %v", code, out)
	}
	if code, out := bob.do("GET", "/api/parcels/"+id, nil); code != http.StatusOK || out["note"] != "Bureau de poste" {
		t.Fatalf("bob reads: %d %v", code, out)
	}
	// Archive, then unshare.
	if code, out := alice.do("PUT", "/api/parcels/"+id, map[string]any{"number": "6A12345678901", "carrier": "laposte", "label": "Livre", "archived": true, "share": map[string]any{"users": []string{}}}); code != http.StatusOK || out["archived"] != true {
		t.Fatalf("archive: %d %v", code, out)
	}
	if code, out := alice.do("GET", "/api/parcels?archived=1", nil); code != http.StatusOK || len(out["parcels"].([]any)) != 1 {
		t.Fatalf("archived list: %v", out)
	}
	if code, _ := bob.do("GET", "/api/parcels/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("unshared: %d", code)
	}
	if code, _ := alice.do("DELETE", "/api/parcels/"+id, nil); code != http.StatusOK {
		t.Fatal("delete")
	}
}

func TestParcelsCheckAndNotify(t *testing.T) {
	s, c := parcelsServer(t)
	alice := c["alice"]
	type sent struct{ user, key, arg string }
	var got []sent
	oldSend := parcelsSendTo
	parcelsSendTo = func(_ *Server, u store.User, key string, args []string) {
		got = append(got, sent{u.Username, key, args[0]})
	}
	t.Cleanup(func() { parcelsSendTo = oldSend })
	status := parcels.Transit
	calls := 0
	parcels.Fetchers = map[string]parcels.Fetcher{"chronopost": func(_ context.Context, n, _ string) (parcels.Result, error) {
		calls++
		return parcels.Result{Found: true, Events: []parcels.Event{{Time: time.Now().Add(-time.Duration(4-calls) * time.Hour), Label: "step " + string(status), Status: status}}}, nil
	}}

	code, out := alice.do("POST", "/api/parcels", map[string]any{"number": "XS123456785FR", "label": "Cadeau", "share": map[string]any{"groups": []string{"famille"}}})
	if code != http.StatusOK || out["auto"] != true {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)
	s.bg.Wait() // the first check, in the background
	db, _ := s.parcelsDB()
	p, _ := db.Get(parcels.Who{User: "alice"}, id)
	if calls != 1 || p.Status != parcels.Transit || len(got) != 0 {
		t.Fatalf("first check: %d %+v %v", calls, p, got)
	}
	// "Check now" waits a little between two.
	if code, _ := alice.do("POST", "/api/parcels/"+id+"/refresh", nil); code != http.StatusTooManyRequests {
		t.Fatalf("refresh too soon: %d", code)
	}
	// Not due yet: the loop leaves it.
	parcelPacer = parcels.NewPacer()
	if n := s.parcelsPoll(context.Background(), time.Now(), 10); n != 0 {
		t.Fatalf("polled early: %d", n)
	}
	// Delivered: alice and bob (group famille) are told once; eve is not.
	status = parcels.Delivered
	parcelPacer = parcels.NewPacer()
	if n := s.parcelsPoll(context.Background(), time.Now().Add(3*time.Hour), 10); n != 1 {
		t.Fatalf("poll: %d", n)
	}
	slices.SortFunc(got, func(a, b sent) int {
		if a.user < b.user {
			return -1
		}
		return 1
	})
	if len(got) != 2 || got[0] != (sent{"alice", parcelsKeyDone, "Cadeau"}) || got[1].user != "bob" {
		t.Fatalf("notified: %v", got)
	}
	parcelPacer = parcels.NewPacer()
	if n := s.parcelsPoll(context.Background(), time.Now().Add(48*time.Hour), 10); n != 0 || len(got) != 2 {
		t.Fatalf("checked after delivery: %d %v", n, got)
	}

	// The administrator stops the requests to the carriers: nothing is asked.
	olga := c["olga"]
	if code, _ := alice.do("PUT", "/api/parcels/settings", map[string]any{"noFetch": true}); code != http.StatusForbidden {
		t.Fatalf("user changes settings: %d", code)
	}
	if code, out := olga.do("PUT", "/api/parcels/settings", map[string]any{"noFetch": true}); code != http.StatusOK || out["noFetch"] != true || out["count"] != float64(1) {
		t.Fatalf("noFetch: %d %v", code, out)
	}
	code, out = alice.do("POST", "/api/parcels", map[string]any{"number": "XA123456785FR"})
	if code != http.StatusOK || out["auto"] != false {
		t.Fatalf("create without checks: %d %v", code, out)
	}
	s.bg.Wait()
	parcelPacer = parcels.NewPacer()
	before := calls
	if n := s.parcelsPoll(context.Background(), time.Now().Add(time.Hour), 10); n != 0 || calls != before {
		t.Fatal("asked a carrier while checks are off")
	}
}

func TestParcelsOffAndBackup(t *testing.T) {
	s, c := parcelsServer(t)
	alice, olga := c["alice"], c["olga"]
	if code, out := alice.do("POST", "/api/parcels", map[string]any{"number": "6A12345678901", "label": "Livre"}); code != http.StatusOK {
		t.Fatalf("create: %v", out)
	}
	// Configuration backup: in the encrypted part, added back when missing.
	list := s.parcelsBackup()
	if len(list) != 1 || list[0].Owner != "alice" {
		t.Fatalf("backup: %v", list)
	}
	sec := s.parcelsPlan(list, nil)
	if len(sec.Items) != 1 || sec.Items[0].Action != confbackup.Same {
		t.Fatalf("plan: %+v", sec)
	}
	list[0].ID, list[0].Owner = "00000000000000aa", "ghost"
	if sec := s.parcelsPlan(list, nil); sec.Items[0].Action != confbackup.Skip {
		t.Fatalf("unknown owner: %+v", sec)
	}

	if code, _ := olga.do("PUT", "/api/parcels/settings", map[string]any{"off": true}); code != http.StatusOK {
		t.Fatal("turn off")
	}
	if code, _ := alice.do("GET", "/api/parcels", nil); code != http.StatusForbidden {
		t.Fatalf("off: %d", code)
	}
	if ui := s.uiInfo(false); !slices.Contains(ui.AppsOff, "parcels") {
		t.Fatalf("appsOff: %v", ui.AppsOff)
	}
	if code, out := olga.do("PUT", "/api/parcels/settings", map[string]any{"off": false}); code != http.StatusOK || out["off"] != false {
		t.Fatal("turn on")
	}
	// A deleted account takes its parcels with it.
	s.parcelsUserGone("alice")
	if l := listParcels(t, alice); len(l) != 0 {
		t.Fatalf("parcels of a deleted account: %v", l)
	}
}
