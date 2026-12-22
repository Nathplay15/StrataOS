package guests

import (
	"strings"
	"testing"
	"time"
)

func TestToken(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		tok := NewToken()
		if !ValidToken(tok) || seen[tok] {
			t.Fatalf("token %q: valid %v, repeated %v", tok, ValidToken(tok), seen[tok])
		}
		seen[tok] = true
	}
	for _, bad := range []string{"", "short", strings.Repeat("a", 31), strings.Repeat("a", 33), strings.Repeat("a", 31) + "/", "../" + strings.Repeat("a", 29)} {
		if ValidToken(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	a := NewToken()
	if !SameToken(a, a) || SameToken(a, NewToken()) || SameToken(a, a[:31]) {
		t.Fatal("SameToken")
	}
}

func TestNormalize(t *testing.T) {
	h := Home{Owner: "alice", Title: "  Chez nous\x07 ", Instructions: "Coucher à 20 h\r\nPas d'écran‮",
		Contacts: []Contact{{Name: "Maman", Phone: "+33 6 12 34 56 78"}, {}, {Name: "Médecin", Phone: "01.23.45.67.89", Note: "Dr Martin"}},
		WiFi:     WiFi{Mode: WiFiManual, SSID: "Maison", Password: "motdepasse"},
		Users:    []string{"bob", "alice", "bob", " "}, Groups: []string{"famille"}}
	if err := Normalize(&h, false); err != nil {
		t.Fatal(err)
	}
	if h.Title != "Chez nous" || h.Instructions != "Coucher à 20 h\nPas d'écran" || len(h.Contacts) != 2 || h.WiFi.Security != "WPA" {
		t.Fatalf("normalized: %+v", h)
	}
	if len(h.Users) != 1 || h.Users[0] != "bob" {
		t.Fatalf("users: %v (owner and duplicates dropped)", h.Users)
	}

	bad := []Home{
		{WiFi: WiFi{Mode: WiFiHotspot}},
		{WiFi: WiFi{Mode: "router"}},
		{WiFi: WiFi{Mode: WiFiManual, SSID: "x", Password: "short"}},
		{WiFi: WiFi{Mode: WiFiManual, Password: "longenough"}},
		{WiFi: WiFi{Mode: WiFiManual, SSID: strings.Repeat("s", 33), Password: "longenough"}},
		{WiFi: WiFi{Mode: WiFiManual, SSID: "x", Password: "longenough", Security: "WPA9"}},
		{Contacts: []Contact{{Phone: "0612"}}},
		{Contacts: []Contact{{Name: "x", Phone: "<script>"}}},
		{Contacts: make([]Contact, MaxContacts+1)},
		{Instructions: strings.Repeat("é", MaxInstructions+1)},
		{Title: strings.Repeat("t", MaxTitle+1)},
	}
	bad[8].Contacts[0] = Contact{Name: "x"}
	for i, b := range bad {
		b.Owner = "alice"
		if err := Normalize(&b, false); err == nil {
			t.Errorf("case %d accepted: %+v", i, b)
		}
	}
	// An administrator may give the NAS's hotspot: nothing of it is kept in
	// the book (it is read live).
	h = Home{Owner: "admin", WiFi: WiFi{Mode: WiFiHotspot, SSID: "x", Password: "secret"}}
	if err := Normalize(&h, true); err != nil || h.WiFi != (WiFi{Mode: WiFiHotspot}) {
		t.Fatalf("hotspot: %v %+v", err, h.WiFi)
	}
	// An open network has no password.
	h = Home{Owner: "a", WiFi: WiFi{Mode: WiFiManual, SSID: "Café", Security: "nopass", Password: "x"}}
	if err := Normalize(&h, false); err != nil || h.WiFi.Password != "" {
		t.Fatalf("nopass: %v %+v", err, h.WiFi)
	}
	h = Home{Owner: "a", WiFi: WiFi{Mode: WiFiNone, SSID: "left", Password: "over"}}
	if err := Normalize(&h, false); err != nil || h.WiFi != (WiFi{}) {
		t.Fatalf("none: %v %+v", err, h.WiFi)
	}
}

func TestCanEdit(t *testing.T) {
	h := Home{Owner: "alice", Users: []string{"bob"}, Groups: []string{"famille"}}
	for _, c := range []struct {
		u    string
		g    []string
		want bool
	}{{"alice", nil, true}, {"bob", nil, true}, {"carl", []string{"famille"}, true}, {"carl", []string{"amis"}, false}, {"", []string{"famille"}, false}} {
		if h.CanEdit(c.u, c.g) != c.want {
			t.Errorf("%s %v: want %v", c.u, c.g, c.want)
		}
	}
}

func TestCheckPass(t *testing.T) {
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	ok := PassInput{Name: " Julie ", WiFi: true, Expires: now.Add(5 * time.Hour)}
	if err := CheckPass(&ok, now, 0); err != nil || ok.Name != "Julie" {
		t.Fatalf("%v %+v", err, ok)
	}
	for i, in := range []PassInput{
		{WiFi: true, Expires: now.Add(time.Hour)},                      // no name
		{Name: "x", Expires: now.Add(time.Hour)},                       // nothing shown
		{Name: "x", WiFi: true},                                        // no end
		{Name: "x", WiFi: true, Expires: now.Add(time.Minute)},         // too short
		{Name: "x", WiFi: true, Expires: now.Add(-time.Hour)},          // in the past
		{Name: "x", WiFi: true, Expires: now.Add(31 * 24 * time.Hour)}, // longer than the default 30 days
		{Name: strings.Repeat("n", MaxPassName+1), WiFi: true, Expires: now.Add(time.Hour)},
	} {
		if err := CheckPass(&in, now, 0); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	long := PassInput{Name: "x", Contacts: true, Expires: now.Add(60 * 24 * time.Hour)}
	if err := CheckPass(&long, now, 90); err != nil {
		t.Fatalf("90 days allowed: %v", err)
	}
	if err := CheckPass(&PassInput{Name: "x", Note: "Bonne soirée", Expires: now.Add(time.Hour)}, now, 1); err != nil {
		t.Fatalf("a note alone is something to show: %v", err)
	}
}

func TestStatesAndPrune(t *testing.T) {
	now := time.Now()
	active := &Pass{ID: "a", Home: "alice", Expires: now.Add(time.Hour)}
	expired := &Pass{ID: "e", Home: "alice", Expires: now.Add(-time.Hour)}
	revoked := &Pass{ID: "r", Home: "alice", Expires: now.Add(time.Hour), Revoked: now.Add(-time.Minute)}
	old := &Pass{ID: "o", Home: "alice", Expires: now.Add(-KeepEnded - time.Hour)}
	if active.State(now) != Active || expired.State(now) != Expired || revoked.State(now) != Revoked {
		t.Fatal("states")
	}
	if ActiveCount([]*Pass{active, expired, revoked}, "alice", now) != 1 || ActiveCount([]*Pass{active}, "bob", now) != 0 {
		t.Fatal("active count")
	}
	left := Prune([]*Pass{active, expired, revoked, old}, now)
	if len(left) != 3 {
		t.Fatalf("prune: %d left", len(left))
	}
	for i := 0; i < MaxVisits+5; i++ {
		active.AddVisit(Visit{Time: now, IP: "192.0.2.1"})
	}
	if active.Opens != MaxVisits+5 || len(active.Visits) != MaxVisits {
		t.Fatalf("visits: %d %d", active.Opens, len(active.Visits))
	}
}

func TestWiFiQR(t *testing.T) {
	got := WiFiQR(WiFi{SSID: `Mai;son:"1"`, Password: `p\a,ss`, Hidden: true})
	want := `WIFI:T:WPA;S:Mai\;son\:\"1\";P:p\\a\,ss;H:true;;`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	if got := WiFiQR(WiFi{SSID: "Café", Security: "nopass"}); got != "WIFI:T:nopass;S:Café;;" {
		t.Fatal(got)
	}
}

func TestView(t *testing.T) {
	h := &Home{Owner: "alice", Title: "Chez nous", Instructions: "Coucher 20 h", Contacts: []Contact{{Name: "Maman", Phone: "06"}},
		WiFi: WiFi{Mode: WiFiManual, SSID: "Maison", Password: "motdepasse", Security: "WPA"}}
	p := &Pass{Name: "Julie", Contacts: true, Expires: time.Now().Add(time.Hour)}
	v := View(p, h, &h.WiFi)
	if v.WiFi != nil || v.Instructions != "" || len(v.Contacts) != 1 || v.Title != "Chez nous" {
		t.Fatalf("only the contacts: %+v", v)
	}
	p.WiFi, p.Instructions, p.Contacts = true, true, false
	v = View(p, h, &h.WiFi)
	if v.WiFi == nil || v.WiFi.Password != "motdepasse" || !strings.HasPrefix(v.WiFi.QR, "WIFI:") || v.Instructions == "" || v.Contacts != nil {
		t.Fatalf("wifi and instructions: %+v", v)
	}
	if v := View(p, h, nil); v.WiFi != nil {
		t.Fatal("no network: no Wi-Fi section")
	}
}
