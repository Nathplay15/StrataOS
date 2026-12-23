package garden

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

var (
	alice = Who{User: "alice", Groups: []string{"family"}}
	bob   = Who{User: "bob", Groups: []string{"family"}}
	carol = Who{User: "carol"}
)

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.thumbs = nil
	return s
}

func TestCareNext(t *testing.T) {
	now := at("2026-06-10 10:00")
	if got := (Care{}).Next(false, now); got != "" {
		t.Fatalf("not planned: %q", got)
	}
	if got := (Care{Every: 7}).Next(false, now); got != "2026-06-10" {
		t.Fatalf("never done: due today, got %q", got)
	}
	c := Care{Every: 7, Last: "2026-06-05"}
	if got := c.Next(false, now); got != "2026-06-12" {
		t.Fatalf("next: %q", got)
	}
	if c.Due(false, now) || !c.Due(false, at("2026-06-12 08:00")) || !c.Due(false, at("2026-06-20 08:00")) {
		t.Fatal("due")
	}
	r := Care{Every: 1, Last: "2026-01-31"}
	if got := r.Next(true, now); got != "2026-02-28" {
		t.Fatalf("months clamp: %q", got)
	}
	if got := (Care{Every: 12, Last: "2024-02-29"}).Next(true, now); got != "2025-02-28" {
		t.Fatalf("a year: %q", got)
	}
}

func TestCleanTextAndDates(t *testing.T) {
	if got := CleanText(" a\tb\x00c‮<b>\n", false); got != "a bc<b>" {
		t.Fatalf("%q", got)
	}
	if got := CleanText("l1\r\nl2 l3", true); got != "l1\nl2\nl3" {
		t.Fatalf("%q", got)
	}
	now := at("2026-06-10 23:00")
	for _, ok := range []string{"", "2026-06-10", "2026-06-11", "1990-01-01"} {
		if _, err := CheckDate(ok, now); err != nil {
			t.Fatalf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"2026-06-12", "10/06/2026", "1800-01-01", "2026-13-01"} {
		if _, err := CheckDate(bad, now); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestPlantsAccess(t *testing.T) {
	s := open(t)
	now := at("2026-06-10 10:00")
	p, err := s.CreatePlant(alice, PlantInput{Name: ptr("  Monstera "), Place: ptr("Salon"), WaterEvery: ptr(7)}, now)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Monstera" || p.Water.Last != "2026-06-10" || p.Water.Next(false, now) != "2026-06-17" {
		t.Fatalf("created: %+v", p)
	}
	if _, err := s.CreatePlant(alice, PlantInput{Name: ptr("  ")}, now); err == nil {
		t.Fatal("empty name accepted")
	}
	if _, err := s.CreatePlant(alice, PlantInput{Name: ptr("x"), WaterEvery: ptr(400)}, now); err == nil {
		t.Fatal("interval accepted")
	}
	if _, err := s.CreatePlant(alice, PlantInput{Name: ptr(strings.Repeat("é", MaxName+1))}, now); err == nil {
		t.Fatal("long name accepted")
	}
	// Private: bob sees nothing, cannot change, cannot water.
	if _, err := s.Plant(bob, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob reads: %v", err)
	}
	if _, err := s.MarkDone(bob, p.ID, Water, "", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob waters: %v", err)
	}
	if len(s.Plants(bob)) != 0 {
		t.Fatal("bob lists")
	}
	// Shared with the group, to see only.
	if _, err := s.SharePlant(bob, p.ID, Share{Groups: []string{"family"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob shares: %v", err)
	}
	if _, err := s.SharePlant(alice, p.ID, Share{Groups: []string{"family"}, Users: []string{"alice"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Plant(bob, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Plant(carol, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("carol (not in the group) reads")
	}
	if _, err := s.MarkDone(bob, p.ID, Water, "", now); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read only waters: %v", err)
	}
	if _, err := s.SharePlant(bob, p.ID, Share{}); !errors.Is(err, ErrOwner) {
		t.Fatal("bob reshares")
	}
	// Looked after by the group.
	sh, err := s.SharePlant(alice, p.ID, Share{Groups: []string{"family"}, Edit: true})
	if err != nil || len(sh.Share.Users) != 0 || !sh.Share.Edit {
		t.Fatalf("share: %+v %v", sh.Share, err)
	}
	later := at("2026-06-14 09:00")
	w, err := s.MarkDone(bob, p.ID, Water, "", later)
	if err != nil || w.Water.Last != "2026-06-14" || w.Water.LastBy != "bob" || w.Water.History[0] != "2026-06-14" {
		t.Fatalf("watered: %+v %v", w.Water, err)
	}
	if _, err := s.MarkDone(bob, p.ID, "prune", "", later); err == nil {
		t.Fatal("unknown care")
	}
	// An earlier date is history, not the last one.
	w, _ = s.MarkDone(bob, p.ID, Water, "2026-06-12", later)
	if w.Water.Last != "2026-06-14" || len(w.Water.History) != 3 || w.Water.History[1] != "2026-06-12" {
		t.Fatalf("history: %+v", w.Water)
	}
	u, err := s.UndoDone(alice, p.ID, Water, later)
	if err != nil || u.Water.Last != "2026-06-12" {
		t.Fatalf("undo: %+v %v", u.Water, err)
	}
	if err := s.DeletePlant(bob, p.ID); !errors.Is(err, ErrOwner) {
		t.Fatal("bob deletes")
	}
	// Revisions.
	if _, err := s.UpdatePlant(bob, p.ID, 1, PlantInput{Notes: ptr("x")}, later); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale rev: %v", err)
	}
	cur, _ := s.Plant(alice, p.ID)
	if _, err := s.UpdatePlant(bob, p.ID, cur.Rev, PlantInput{Notes: ptr("Likes light")}, later); err != nil {
		t.Fatal(err)
	}
	if got := s.Places(bob); len(got) != 1 || got[0] != "Salon" {
		t.Fatalf("places: %v", got)
	}
	// Reload from disk.
	s2, err := Open(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s2.Plant(bob, p.ID); got.Notes != "Likes light" || !got.Share.Edit {
		t.Fatalf("reloaded: %+v", got)
	}
}

func TestJournal(t *testing.T) {
	s := open(t)
	now := at("2026-06-10 10:00")
	p, _ := s.CreatePlant(alice, PlantInput{Name: ptr("Tomates")}, now)
	if _, err := s.CreateEntry(bob, EntryInput{Text: ptr("x"), Plant: ptr(p.ID)}, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob writes about a private plant: %v", err)
	}
	e1, err := s.CreateEntry(alice, EntryInput{Text: ptr("Premières fleurs"), Plant: ptr(p.ID)}, now)
	if err != nil || e1.Date != "2026-06-10" {
		t.Fatalf("%+v %v", e1, err)
	}
	e2, _ := s.CreateEntry(alice, EntryInput{Text: ptr("Semé les radis"), Date: ptr("2026-06-01")}, now)
	if _, err := s.CreateEntry(alice, EntryInput{Text: ptr("x"), Date: ptr("2027-01-01")}, now); err == nil {
		t.Fatal("future date")
	}
	if len(s.Journal(bob, "")) != 0 {
		t.Fatal("bob reads the journal")
	}
	// The plant's entry follows the plant; the other one its own sharing.
	_, _ = s.SharePlant(alice, p.ID, Share{Users: []string{"bob"}})
	if j := s.Journal(bob, ""); len(j) != 1 || j[0].ID != e1.ID {
		t.Fatalf("bob journal: %+v", j)
	}
	if _, err := s.ShareEntry(bob, e2.ID, Share{}); !errors.Is(err, ErrNotFound) {
		t.Fatal("bob shares another's entry")
	}
	if _, err := s.ShareEntry(alice, e2.ID, Share{Groups: []string{"family"}, Edit: true}); err != nil {
		t.Fatal(err)
	}
	j := s.Journal(bob, "")
	if len(j) != 2 || j[0].ID != e1.ID || j[1].ID != e2.ID || j[1].Share.Edit {
		t.Fatalf("order/share: %+v", j)
	}
	if got := s.Journal(bob, p.ID); len(got) != 1 {
		t.Fatalf("by plant: %+v", got)
	}
	if _, err := s.UpdateEntry(bob, e2.ID, EntryInput{Text: ptr("y")}, now); !errors.Is(err, ErrOwner) {
		t.Fatal("bob changes alice's entry")
	}
	if err := s.DeleteEntry(bob, e2.ID); !errors.Is(err, ErrOwner) {
		t.Fatal("bob deletes alice's entry")
	}
	// Bob writes about the plant (he sees it); its owner may delete it.
	e3, err := s.CreateEntry(bob, EntryInput{Text: ptr("Arrosé"), Plant: ptr(p.ID)}, now)
	if err != nil {
		t.Fatal(err)
	}
	// The plant goes: entries stay with their authors, private.
	if err := s.DeletePlant(alice, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Entry(alice, e3.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("alice still reads bob's entry about the deleted plant")
	}
	if e, err := s.Entry(bob, e3.ID); err != nil || e.Plant != "" {
		t.Fatalf("bob's entry: %+v %v", e, err)
	}
	if err := s.DeleteEntry(alice, e1.ID); err != nil {
		t.Fatal(err)
	}
}

func TestReminders(t *testing.T) {
	s := open(t)
	day1 := at("2026-06-10 09:00")
	p1, _ := s.CreatePlant(alice, PlantInput{Name: ptr("Basilic"), WaterEvery: ptr(2), FeedEvery: ptr(30), FeedLast: ptr("2026-05-01")}, day1)
	p2, _ := s.CreatePlant(alice, PlantInput{Name: ptr("Cactus"), WaterEvery: ptr(30), NoRemind: ptr(true), WaterLast: ptr("2026-01-01")}, day1)
	_, _ = s.CreatePlant(bob, PlantInput{Name: ptr("Ficus"), WaterEvery: ptr(5), WaterLast: ptr("2026-06-09")}, day1)
	groups := func(u string) []string {
		if u == "carol" {
			return nil
		}
		return []string{"family"}
	}
	users := []string{"alice", "bob", "carol"}
	rm := s.Reminders(day1, users, groups)
	// Basilic: fed on 1 May every 30 days → due; watered today → not.
	if len(rm) != 1 || rm[0].User != "alice" || len(rm[0].Items) != 1 || rm[0].Items[0].Plant != p1.ID || len(rm[0].Items[0].Cares) != 1 || rm[0].Items[0].Cares[0] != Feed {
		t.Fatalf("day 1: %+v", rm)
	}
	if again := s.Reminders(day1.Add(time.Hour), users, groups); len(again) != 0 {
		t.Fatalf("twice a day: %+v", again)
	}
	_, _ = s.SharePlant(alice, p1.ID, Share{Groups: []string{"family"}, Edit: true})
	_, _ = s.SharePlant(alice, p2.ID, Share{Users: []string{"carol"}, Edit: true})
	day3 := at("2026-06-12 09:00")
	rm = s.Reminders(day3, users, groups)
	got := map[string]int{}
	for _, r := range rm {
		got[r.User] = len(r.Items)
	}
	// Alice and Bob look after the basil (watering and feeding); the cactus
	// has no reminder; carol has nothing to do.
	if len(rm) != 2 || got["alice"] != 1 || got["bob"] != 1 {
		t.Fatalf("day 3: %+v", rm)
	}
	if _, err := s.SetPrefs("bob", nil, ptr(true)); err != nil {
		t.Fatal(err)
	}
	if rm = s.Reminders(at("2026-06-13 09:00"), users, groups); len(rm) != 1 || rm[0].User != "alice" {
		t.Fatalf("bob turned reminders off: %+v", rm)
	}
}

func TestPrefs(t *testing.T) {
	s := open(t)
	if p := s.GetPrefs("alice"); p.Veggies == nil || len(p.Veggies) != 0 {
		t.Fatalf("%+v", p)
	}
	p, err := s.SetPrefs("alice", ptr([]string{"tomato", "carrot", "tomato"}), nil)
	if err != nil || len(p.Veggies) != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := s.SetPrefs("alice", ptr([]string{"<script>"}), nil); err == nil {
		t.Fatal("bad id accepted")
	}
}

func pngBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{0, uint8(x), 0, 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func TestPhotos(t *testing.T) {
	s := open(t)
	s.thumbs = MakeThumb
	now := at("2026-06-10 10:00")
	p, _ := s.CreatePlant(alice, PlantInput{Name: ptr("Rose")}, now)
	img := pngBytes(1000, 600)
	if _, err := s.AddPhoto(alice, OfPlant, p.ID, "image/svg+xml", bytes.NewReader(img), 1<<20, nil); !errors.Is(err, ErrNotImage) {
		t.Fatal("svg accepted")
	}
	if _, err := s.AddPhoto(bob, OfPlant, p.ID, "image/png", bytes.NewReader(img), 1<<20, nil); !errors.Is(err, ErrNotFound) {
		t.Fatal("bob adds a photo")
	}
	if _, err := s.AddPhoto(alice, OfPlant, p.ID, "image/png", bytes.NewReader(img), 10, nil); err == nil {
		t.Fatal("too large accepted")
	}
	quotaErr := errors.New("quota")
	if _, err := s.AddPhoto(alice, OfPlant, p.ID, "image/png", bytes.NewReader(img), 1<<20, func(int64) error { return quotaErr }); !errors.Is(err, quotaErr) {
		t.Fatal("quota ignored")
	}
	ph, err := s.AddPhoto(alice, OfPlant, p.ID, "image/png", bytes.NewReader(img), 1<<20, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Usage("alice") != int64(len(img)) {
		t.Fatalf("usage %d", s.Usage("alice"))
	}
	f, got, err := s.OpenPhoto(alice, OfPlant, p.ID, ph.ID, true)
	if err != nil || got.Type != "image/jpeg" {
		t.Fatalf("thumb: %+v %v", got, err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width != ThumbSize || cfg.Height != 288 {
		t.Fatalf("thumb size %+v %v", cfg, err)
	}
	if _, _, err := s.OpenPhoto(bob, OfPlant, p.ID, ph.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatal("bob opens")
	}
	ph2, _ := s.AddPhoto(alice, OfPlant, p.ID, "image/png", bytes.NewReader(img), 1<<20, nil)
	if c, err := s.SetCover(alice, p.ID, ph2.ID); err != nil || c.Photos[0].ID != ph2.ID {
		t.Fatalf("cover: %v", err)
	}
	// Entry photos: the author only.
	e, _ := s.CreateEntry(alice, EntryInput{Text: ptr("x"), Plant: ptr(p.ID)}, now)
	_, _ = s.SharePlant(alice, p.ID, Share{Users: []string{"bob"}, Edit: true})
	if _, err := s.AddPhoto(bob, OfEntry, e.ID, "image/png", bytes.NewReader(img), 1<<20, nil); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob adds to alice's entry: %v", err)
	}
	if err := s.RemovePhoto(bob, OfPlant, p.ID, ph.ID); err != nil {
		t.Fatalf("carer removes a photo: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), "photos", ph.ID)); !os.IsNotExist(err) {
		t.Fatal("file left")
	}
	if err := s.DeletePlant(alice, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), "photos", ph2.ID+".t")); !os.IsNotExist(err) {
		t.Fatal("thumb left")
	}
}

func TestForgetUserAndBackup(t *testing.T) {
	s := open(t)
	now := at("2026-06-10 10:00")
	pa, _ := s.CreatePlant(alice, PlantInput{Name: ptr("Olivier"), RepotEvery: ptr(24)}, now)
	pb, _ := s.CreatePlant(bob, PlantInput{Name: ptr("Ficus")}, now)
	_, _ = s.SharePlant(alice, pa.ID, Share{Users: []string{"bob"}, Edit: true})
	eb, _ := s.CreateEntry(bob, EntryInput{Text: ptr("Taillé"), Plant: ptr(pa.ID)}, now)
	_, _ = s.SharePlant(bob, pb.ID, Share{Users: []string{"alice"}})
	ea, err := s.CreateEntry(alice, EntryInput{Text: ptr("Ficus de Bob"), Plant: ptr(pb.ID)}, now)
	if err != nil {
		t.Fatal(err)
	}
	b := s.All()
	if b == nil || len(b.Plants) != 2 || len(b.Entries) != 1+1 {
		t.Fatalf("backup: %+v", b)
	}
	s.ForgetUser("bob")
	if _, err := s.Plant(alice, pb.ID); err == nil {
		t.Fatal("bob's plant left")
	}
	if p, _ := s.Plant(alice, pa.ID); len(p.Share.Users) != 0 || p.Share.Edit {
		t.Fatalf("share left: %+v", p.Share)
	}
	if _, err := s.Entry(alice, eb.ID); err == nil {
		t.Fatal("bob's entry left")
	}
	if e, err := s.Entry(alice, ea.ID); err != nil || e.Plant != "" {
		t.Fatalf("alice's entry about bob's plant: %+v %v", e, err)
	}
	// Import into an empty NAS: everything; again: nothing changes.
	s2 := open(t)
	for _, p := range b.Plants {
		if err := s2.ImportPlant(p, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range b.Entries {
		if err := s2.ImportEntry(e, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s2.ImportPlant(b.Plants[0], now); err != nil {
		t.Fatal(err)
	}
	got, err := s2.Plant(alice, pa.ID)
	if err != nil || got.Repot.Every != 24 || got.Repot.Last != "2026-06-10" || !got.Share.Edit {
		t.Fatalf("imported: %+v %v", got, err)
	}
	if n, m := s2.Count(); n != 2 || m != 2 {
		t.Fatalf("count %d %d", n, m)
	}
	bad := b.Plants[0]
	bad.ID = "../../etc"
	if err := s2.ImportPlant(bad, now); err == nil {
		t.Fatal("bad id imported")
	}
}
