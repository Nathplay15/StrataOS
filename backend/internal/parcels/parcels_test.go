package parcels

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	alice = Who{User: "alice", Groups: []string{"famille"}}
	bob   = Who{User: "bob", Groups: []string{"famille"}}
	eve   = Who{User: "eve"}
)

func TestNormalizeDetect(t *testing.T) {
	n, ok := Normalize(" xs 1234-5678.5fr ")
	if !ok || n != "XS123456785FR" {
		t.Fatalf("normalize: %q %v", n, ok)
	}
	if _, ok := Normalize("<script>"); ok {
		t.Fatal("markup accepted")
	}
	if _, ok := Normalize("12345"); ok {
		t.Fatal("too short accepted")
	}
	if !S10Valid("XS123456785FR") || S10Valid("XS123456784FR") {
		t.Fatal("S10 check digit")
	}
	cases := map[string]string{
		"XS123456785FR":      "chronopost",
		"CB123456785FR":      "laposte",
		"6A12345678901":      "laposte",
		"1Z999AA10123456784": "ups",
		"TBA123456789012":    "amazon",
		"JJD000390007727766": "dhl",
		"12345678":           "mondialrelay",
		"12345678901234":     "dpd",
		"RR123456785DE":      "laposte",
	}
	for in, want := range cases {
		if got := Detect(in); len(got) == 0 || got[0] != want {
			t.Errorf("Detect(%s) = %v, want %s first", in, got, want)
		}
	}
	if got := Detect("ABCDEFGH"); len(got) != 0 {
		t.Errorf("Detect(letters) = %v", got)
	}
	for _, c := range Carriers {
		if c.Auto != (Fetchers[c.ID] != nil) {
			t.Errorf("carrier %s: auto %v without fetcher", c.ID, c.Auto)
		}
	}
}

func TestLinks(t *testing.T) {
	if l := Link("laposte", "6A12345678901"); l != "https://www.laposte.fr/outils/suivre-vos-envois?code=6A12345678901" {
		t.Fatal(l)
	}
	if Link(Other, "X") != "" || Link("nope", "X") != "" {
		t.Fatal("unknown carrier link")
	}
	for _, bad := range []string{"javascript:alert(1)", "http://example.com/x", "https://user:pw@example.com/", "https:///x", "https://example.com/\"onclick"} {
		if _, err := CleanLink(bad); err == nil {
			t.Errorf("link %q accepted", bad)
		}
	}
	if l, err := CleanLink(" https://suivi.example.com/?n=1 "); err != nil || l != "https://suivi.example.com/?n=1" {
		t.Fatalf("good link: %q %v", l, err)
	}
	in := Input{Number: "ABC123456", Carrier: "laposte", Link: "https://example.com/"}
	if err := in.Clean(); err != nil || in.Link != "" {
		t.Fatalf("link kept for a known carrier: %+v %v", in, err)
	}
}

func TestStoreAccess(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	in := Input{Number: "xs 123456785 fr", Label: "Chaussures‮\x07 de Léa"}
	if err := in.Clean(); err != nil {
		t.Fatal(err)
	}
	if in.Carrier != "chronopost" || in.Label != "Chaussures de Léa" {
		t.Fatalf("clean: %+v", in)
	}
	p, err := s.Create(alice, in, Share{Users: []string{"bob", "alice", "bob"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Share.Users, []string{"bob"}) || p.Check.Next.IsZero() {
		t.Fatalf("create: %+v", p)
	}
	if _, err := s.Create(alice, in, Share{}, now); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate: %v", err)
	}
	// bob reads it, cannot change it; eve does not see it.
	if _, err := s.Get(bob, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetStatus(bob, p.ID, Delivered, "", now); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob changes: %v", err)
	}
	if _, err := s.Get(eve, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("eve reads: %v", err)
	}
	if err := s.Delete(eve, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("eve deletes: %v", err)
	}
	if len(s.List(eve)) != 0 || len(s.List(bob)) != 1 {
		t.Fatal("lists")
	}
	// Group sharing.
	p, _ = s.SetShare(alice, p.ID, Share{Groups: []string{"famille"}})
	if _, err := s.Get(bob, p.ID); err != nil {
		t.Fatal("group share")
	}
	// Manual status stops the checks when done.
	p, err = s.SetStatus(alice, p.ID, Delivered, "dans la boîte", now)
	if err != nil || p.Status != Delivered || !p.Manual || !p.Check.Next.IsZero() || p.DeliveredAt.IsZero() {
		t.Fatalf("manual: %+v %v", p, err)
	}
	if _, err := s.SetStatus(alice, p.ID, "lost", "", now); err == nil {
		t.Fatal("unknown status accepted")
	}
	// Files are private to root and reloaded.
	fi, err := os.Stat(filepath.Join(dir, p.ID+".json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", fi, err)
	}
	s2, _ := Open(dir)
	if q, err := s2.Get(alice, p.ID); err != nil || q.Status != Delivered {
		t.Fatalf("reload: %+v %v", q, err)
	}
	// A deleted account: its parcels go, it leaves the others' sharing.
	in2 := Input{Number: "6A12345678901"}
	_ = in2.Clean()
	q, _ := s.Create(bob, in2, Share{Users: []string{"alice"}}, now)
	s.ForgetUser("alice")
	if s.Has(p.ID) {
		t.Fatal("alice's parcel kept")
	}
	if q, _ = s.Get(bob, q.ID); len(q.Share.Users) != 0 {
		t.Fatal("alice still in the share")
	}
}

func TestChronopostParse(t *testing.T) {
	b, err := os.ReadFile("testdata/chronopost.xml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := parseChronopost(b)
	if err != nil || !r.Found || len(r.Events) != 4 {
		t.Fatalf("parse: %+v %v", r, err)
	}
	want := []Status{Announced, Transit, Out, Delivered}
	for i, e := range r.Events {
		if e.Status != want[i] {
			t.Errorf("event %d: %s, want %s", i, e.Status, want[i])
		}
	}
	if r.Events[3].Place != "PARIS BD NEY CHRONOPOST (75018)" || r.Events[3].Label != "Livraison effectuée <b>" {
		t.Fatalf("event: %+v", r.Events[3])
	}
	if _, err := parseChronopost([]byte("<html>nope")); err == nil {
		t.Fatal("garbage accepted")
	}
	if _, err := parseChronopost([]byte(`<Envelope><Body><Fault><faultstring>x</faultstring></Fault></Body></Envelope>`)); err == nil {
		t.Fatal("fault accepted")
	}
	r, err = parseChronopost([]byte(`<Envelope><Body><trackSkybillV2Response><return><errorCode>0</errorCode></return></trackSkybillV2Response></Body></Envelope>`))
	if err != nil || r.Found {
		t.Fatalf("empty: %+v %v", r, err)
	}
	for label, want := range map[string]Status{
		"Colis disponible en Relais Pickup": Pickup, "Delivered": Delivered, "Avis de passage, destinataire absent": Problem,
		"Retour à l'expéditeur": Returned, "Colis en transit": Transit,
	} {
		if got := statusFromLabel(label); got != want {
			t.Errorf("%q: %s, want %s", label, got, want)
		}
	}
}

// The fetcher talks SOAP, keeps to the size limit and reads 429.
func TestChronopostFetch(t *testing.T) {
	fixture, _ := os.ReadFile("testdata/chronopost.xml")
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 4096)
		n, _ := r.Body.Read(b)
		got = string(b[:n])
		switch {
		case strings.Contains(got, "BUSY"):
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		case strings.Contains(got, "HUGE"):
			_, _ = w.Write([]byte(strings.Repeat("x", maxAnswer+10)))
		default:
			_, _ = w.Write(fixture)
		}
	}))
	defer srv.Close()
	oldURL, oldClient := ChronopostURL, HTTPClient
	ChronopostURL, HTTPClient = srv.URL, srv.Client()
	defer func() { ChronopostURL, HTTPClient = oldURL, oldClient }()

	r, err := fetchChronopost(context.Background(), "XS123456785FR", "fr")
	if err != nil || len(r.Events) != 4 || !strings.Contains(got, "<skybillNumber>XS123456785FR</skybillNumber>") || !strings.Contains(got, "fr_FR") {
		t.Fatalf("fetch: %v %v %s", r, err, got)
	}
	_, err = fetchChronopost(context.Background(), "BUSY12345", "en")
	var rl *RateLimitError
	if !errors.As(err, &rl) || rl.After != 2*time.Minute {
		t.Fatalf("429: %v", err)
	}
	if _, err := fetchChronopost(context.Background(), "HUGE12345", "en"); err == nil {
		t.Fatal("huge answer accepted")
	}
}

func TestApplyAndBackoff(t *testing.T) {
	s, _ := Open(t.TempDir())
	now := time.Now()
	in := Input{Number: "XS123456785FR"}
	_ = in.Clean()
	p, _ := s.Create(alice, in, Share{}, now)
	if d := s.Due(now); len(d) != 1 {
		t.Fatalf("due: %d", len(d))
	}
	// Failures wait longer each time, at most a day.
	for i, want := range []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour} {
		c, _ := s.Apply(p.ID, p.Number, p.Carrier, Result{}, errors.New("down"), now)
		if c.Parcel.Check.Fails != i+1 || !c.Parcel.Check.Next.Equal(now.UTC().Truncate(time.Second).Add(want)) {
			t.Fatalf("fail %d: %+v", i, c.Parcel.Check)
		}
	}
	if Backoff(20) != 24*time.Hour {
		t.Fatal("backoff cap")
	}
	c, _ := s.Apply(p.ID, p.Number, p.Carrier, Result{}, &RateLimitError{After: 5 * time.Hour}, now)
	if c.Parcel.Check.Next.Sub(now) < 5*time.Hour-time.Second {
		t.Fatalf("retry-after: %v", c.Parcel.Check.Next.Sub(now))
	}
	if len(s.Due(now)) != 0 {
		t.Fatal("due while waiting")
	}
	// Events: out for delivery, then delivered (notified, no more checks).
	ev := []Event{{Time: now.Add(-2 * time.Hour), Label: "Pris en charge", Status: Transit}, {Time: now.Add(-time.Hour), Label: "En cours de livraison", Status: Out}}
	c, changed := s.Apply(p.ID, p.Number, p.Carrier, Result{Found: true, Events: ev}, nil, now)
	if !changed || c.Parcel.Status != Out || c.Notify() || c.Parcel.Check.Fails != 0 || c.Parcel.Check.Next.Sub(now) > 31*time.Minute {
		t.Fatalf("out: %+v", c)
	}
	ev = append(ev, Event{Time: now, Label: "Livré", Status: Delivered})
	c, changed = s.Apply(p.ID, p.Number, p.Carrier, Result{Found: true, Events: ev}, nil, now)
	if !changed || !c.Notify() || c.Parcel.Status != Delivered || !c.Parcel.Check.Next.IsZero() || c.Parcel.DeliveredAt.IsZero() {
		t.Fatalf("delivered: %+v", c)
	}
	if c, changed = s.Apply(p.ID, p.Number, p.Carrier, Result{Found: true, Events: ev}, nil, now); changed || c.Notify() {
		t.Fatal("told twice")
	}
	// A check for an old number does not touch the parcel.
	if _, changed := s.Apply(p.ID, "OTHER1234", p.Carrier, Result{}, nil, now); changed {
		t.Fatal("stale check applied")
	}
	// Too old: no more checks.
	in2 := Input{Number: "XA123456785FR"}
	_ = in2.Clean()
	q, _ := s.Create(alice, in2, Share{}, now.Add(-StopAfter-time.Hour))
	if slices.ContainsFunc(s.Due(now), func(x Parcel) bool { return x.ID == q.ID }) {
		t.Fatal("old parcel checked")
	}
}

func TestPacer(t *testing.T) {
	p := NewPacer()
	now := time.Now()
	if p.Wait("c", now) != 0 || p.Wait("c", now) != CarrierGap || p.Wait("other", now) != 0 {
		t.Fatal("gap")
	}
	p.Pause("c", time.Second, now)
	if until, ok := p.Paused("c", now); !ok || until.Sub(now) != minPause {
		t.Fatal("pause floor")
	}
	if _, ok := p.Paused("c", now.Add(minPause+time.Second)); ok {
		t.Fatal("pause end")
	}
}

func TestImport(t *testing.T) {
	s, _ := Open(t.TempDir())
	p := Parcel{ID: "0123456789abcdef", Owner: "alice", Number: "6a 1234567890 1", Carrier: "laposte", Label: "Livre", Status: "bogus",
		Events: []Event{{Time: time.Now(), Label: "x‮", Status: "weird"}}, Share: Share{Users: []string{"alice", "bob"}}}
	if err := s.Import(p); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(alice, p.ID)
	if got.Number != "6A12345678901" || got.Status != Unknown || got.Events[0].Status != Transit || got.Events[0].Label != "x" || !slices.Equal(got.Share.Users, []string{"bob"}) {
		t.Fatalf("import: %+v", got)
	}
	if err := s.Import(Parcel{ID: "../x", Owner: "a", Number: "ABCDEF"}); err == nil {
		t.Fatal("bad id imported")
	}
}
