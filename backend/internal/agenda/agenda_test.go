package agenda

import (
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-vcard"
)

var paris, _ = time.LoadLocation("Europe/Paris")
var now = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

func TestApplyNewAndParse(t *testing.T) {
	ev := Event{Title: "Dentist <b>", Location: "Lyon", Notes: "line 1\nline 2", Start: "2026-12-01T10:00:00+01:00", End: "2026-12-01T11:00:00+01:00", Reminders: []int{15, 60}}
	b, err := Apply(nil, ev, paris, now)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"BEGIN:VTIMEZONE", "TZID:Europe/Paris", "DTSTART;TZID=Europe/Paris:20261201T100000", "DTEND;TZID=Europe/Paris:20261201T110000", "TRIGGER:-PT15M", "BEGIN:DAYLIGHT", "RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU", "DTSTART:20260329T020000"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	got, err := Parse(b, paris)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Dentist <b>" || got.Location != "Lyon" || got.Notes != "line 1\nline 2" || got.Start != "2026-12-01T10:00:00+01:00" || got.End != "2026-12-01T11:00:00+01:00" || len(got.Reminders) != 2 || got.UID == "" {
		t.Errorf("parsed %+v", got)
	}
}

func TestApplyRefusesBadInput(t *testing.T) {
	for _, ev := range []Event{
		{Title: " ", Start: "2026-12-01T10:00:00Z"},
		{Title: "x", Start: "yesterday"},
		{Title: "x", Start: "2026-12-01T10:00:00Z", End: "2026-12-01T09:00:00Z"},
		{Title: "x", Start: "2026-12-01T10:00:00Z", Repeat: &Repeat{Freq: "SECONDLY"}},
		{Title: "x", Start: "2026-12-01T10:00:00Z", Repeat: &Repeat{Freq: "DAILY", ByDay: []string{"MO"}}},
		{Title: "x", Start: "2026-12-01T10:00:00Z", Reminders: []int{-5}},
		{Title: "x", Start: "2026-12-01T10:00:00Z", Repeat: &Repeat{Freq: "DAILY", Rule: "FREQ=SECONDLY", Custom: true}},
	} {
		if _, err := Apply(nil, ev, paris, now); err == nil {
			t.Errorf("accepted %+v", ev)
		}
	}
}

// An event written by a phone keeps what the form does not show.
func TestApplyKeepsUnknownProperties(t *testing.T) {
	old := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Apple//iOS//EN\r\nBEGIN:VEVENT\r\nUID:phone-1\r\nDTSTAMP:20261120T100000Z\r\n" +
		"DTSTART;TZID=America/New_York:20261201T100000\r\nDTEND;TZID=America/New_York:20261201T110000\r\nSUMMARY:Call\r\n" +
		"ATTENDEE;CN=Bob:mailto:bob@example.com\r\nX-APPLE-TRAVEL-ADVISORY-BEHAVIOR:AUTOMATIC\r\nSEQUENCE:3\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	ev, err := Parse([]byte(old), paris)
	if err != nil {
		t.Fatal(err)
	}
	ev.Title = "Call Bob"
	b, err := Apply([]byte(old), ev, paris, now)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"UID:phone-1", "ATTENDEE;CN=Bob:mailto:bob@example.com", "X-APPLE-TRAVEL-ADVISORY-BEHAVIOR:AUTOMATIC", "SUMMARY:Call Bob", "SEQUENCE:4", "DTSTART;TZID=America/New_York:20261201T100000", "TZID:America/New_York"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
}

func TestAllDay(t *testing.T) {
	b, err := Apply(nil, Event{Title: "Holidays", AllDay: true, Start: "2026-12-24", End: "2026-12-26"}, paris, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "DTSTART;VALUE=DATE:20261224") || !strings.Contains(string(b), "DTEND;VALUE=DATE:20261227") {
		t.Fatalf("all-day dates:\n%s", b)
	}
	ev, _ := Parse(b, paris)
	if ev.Start != "2026-12-24" || ev.End != "2026-12-26" || !ev.AllDay {
		t.Errorf("parsed %+v", ev)
	}
	occ, _ := Expand(b, time.Date(2026, 12, 25, 0, 0, 0, 0, paris), time.Date(2026, 12, 26, 0, 0, 0, 0, paris), paris)
	if len(occ) != 1 || !occ[0].AllDay {
		t.Errorf("occurrences %+v", occ)
	}
}

// A weekly event at 10:00 in Paris stays at 10:00 across the change to
// summer time, skips its excluded week and shows its moved one.
func TestExpandWeeklyAcrossDST(t *testing.T) {
	b, err := Apply(nil, Event{Title: "Choir", Start: "2027-03-15T10:00:00+01:00", End: "2027-03-15T11:00:00+01:00",
		Repeat: &Repeat{Freq: "WEEKLY", Count: 4}, Reminders: []int{30}}, paris, now)
	if err != nil {
		t.Fatal(err)
	}
	from, to := time.Date(2027, 3, 1, 0, 0, 0, 0, paris), time.Date(2027, 5, 1, 0, 0, 0, 0, paris)
	occ, _ := Expand(b, from, to, paris)
	if len(occ) != 4 {
		t.Fatalf("%d occurrences: %+v", len(occ), occ)
	}
	if occ[2].Start != "2027-03-29T10:00:00+02:00" || !occ[2].Recurring || occ[2].Reminders[0] != 30 {
		t.Errorf("after the change: %+v", occ[2])
	}
	b, err = Exclude(b, occ[1].At, paris, now)
	if err != nil {
		t.Fatal(err)
	}
	if occ, _ := Expand(b, from, to, paris); len(occ) != 3 {
		t.Errorf("after exclusion: %+v", occ)
	}
	// An exception written by a client moves one time.
	s := strings.Replace(string(b), "END:VCALENDAR", "BEGIN:VEVENT\r\nUID:"+uidOf(t, b)+"\r\nDTSTAMP:20261120T100000Z\r\nRECURRENCE-ID;TZID=Europe/Paris:20270405T100000\r\nDTSTART;TZID=Europe/Paris:20270406T180000\r\nDTEND;TZID=Europe/Paris:20270406T190000\r\nSUMMARY:Choir (moved)\r\nEND:VEVENT\r\nEND:VCALENDAR", 1)
	occ, err = Expand([]byte(s), from, to, paris)
	if err != nil || len(occ) != 3 {
		t.Fatalf("with exception: %+v %v", occ, err)
	}
	Sort(occ)
	if occ[2].Title != "Choir (moved)" || occ[2].Start != "2027-04-06T18:00:00+02:00" {
		t.Errorf("moved time: %+v", occ[2])
	}
}

func uidOf(t *testing.T, b []byte) string {
	ev, err := Parse(b, paris)
	if err != nil {
		t.Fatal(err)
	}
	return ev.UID
}

func TestExpandBounded(t *testing.T) {
	ev := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:a\r\nDTSTAMP:20261120T100000Z\r\nDTSTART:19700101T000000Z\r\nRRULE:FREQ=HOURLY\r\nSUMMARY:x\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:b\r\nDTSTAMP:20261120T100000Z\r\nDTSTART:19700101T000000Z\r\nRRULE:FREQ=SECONDLY\r\nSUMMARY:y\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	start := time.Now()
	occ, err := Expand([]byte(ev), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), paris)
	if err != nil || time.Since(start) > 10*time.Second || len(occ) > MaxOccurrences {
		t.Errorf("%d occurrences in %v, %v", len(occ), time.Since(start), err)
	}
}

func TestRepeatForm(t *testing.T) {
	r, err := ruleOf(&Repeat{Freq: "WEEKLY", Interval: 2, ByDay: []string{"MO", "TH", "MO"}, Until: "2027-06-30"}, paris)
	if err != nil || r != "FREQ=WEEKLY;INTERVAL=2;UNTIL=20270630T215959Z;BYDAY=MO,TH" {
		t.Fatalf("%q %v", r, err)
	}
	back := repeatOf(r, paris)
	if back.Freq != "WEEKLY" || back.Interval != 2 || back.Until != "2027-06-30" || len(back.ByDay) != 2 || back.Custom {
		t.Errorf("%+v", back)
	}
	if c := repeatOf("FREQ=MONTHLY;BYDAY=2TU", paris); !c.Custom {
		t.Error("a rule the form cannot show is not marked custom")
	}
	// A custom rule sent back unchanged is kept.
	old := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:a\r\nDTSTAMP:20261120T100000Z\r\nDTSTART:20270101T100000Z\r\nRRULE:FREQ=MONTHLY;BYDAY=2TU\r\nSUMMARY:x\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	ev, _ := Parse([]byte(old), paris)
	ev.Title = "y"
	b, err := Apply([]byte(old), ev, paris, now)
	if err != nil || !strings.Contains(string(b), "RRULE:FREQ=MONTHLY;BYDAY=2TU") {
		t.Errorf("custom rule: %v\n%s", err, b)
	}
}

func TestTimezoneWithoutDST(t *testing.T) {
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	tz := Timezone("Asia/Tokyo", tokyo, 2026)
	if len(tz.Children) != 1 || tz.Children[0].Props.Get("TZOFFSETTO").Value != "+0900" {
		t.Errorf("%+v", tz.Children)
	}
}

func TestSplitAndMerge(t *testing.T) {
	file := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\n" +
		"BEGIN:VTIMEZONE\r\nTZID:Europe/Paris\r\nBEGIN:STANDARD\r\nDTSTART:19701025T030000\r\nTZOFFSETFROM:+0200\r\nTZOFFSETTO:+0100\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\n" +
		"BEGIN:VEVENT\r\nUID:one\r\nDTSTAMP:20261120T100000Z\r\nDTSTART;TZID=Europe/Paris:20261201T100000\r\nSUMMARY:A\r\nRRULE:FREQ=DAILY;COUNT=3\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:one\r\nDTSTAMP:20261120T100000Z\r\nRECURRENCE-ID;TZID=Europe/Paris:20261202T100000\r\nDTSTART;TZID=Europe/Paris:20261202T120000\r\nSUMMARY:A moved\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nDTSTART:20261203T100000Z\r\nSUMMARY:No UID\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	items, err := SplitICS([]byte(file), 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("%d items, %v", len(items), err)
	}
	if !strings.Contains(string(items[0].Data), "BEGIN:VTIMEZONE") || strings.Count(string(items[0].Data), "BEGIN:VEVENT") != 2 {
		t.Errorf("first object:\n%s", items[0].Data)
	}
	if items[1].UID == "" || !strings.Contains(string(items[1].Data), "DTSTAMP:") {
		t.Errorf("second object:\n%s", items[1].Data)
	}
	if _, err := SplitICS([]byte(file), 1); err == nil {
		t.Error("too many objects accepted")
	}
	out, err := MergeICS([][]byte{items[0].Data, items[1].Data}, "Family")
	if err != nil || strings.Count(string(out), "BEGIN:VTIMEZONE") != 1 || strings.Count(string(out), "BEGIN:VEVENT") != 3 || !strings.Contains(string(out), "X-WR-CALNAME:Family") {
		t.Errorf("merged %v:\n%s", err, out)
	}
	if empty, err := MergeICS(nil, ""); err != nil || !strings.Contains(string(empty), "BEGIN:VCALENDAR") {
		t.Errorf("empty export: %v", err)
	}
}

func TestBirthdays(t *testing.T) {
	for in, want := range map[string]string{"1985-04-12": "1985-04-12", "19850412": "1985-04-12", "--0412": "--04-12", "--04-12": "--04-12", "1604-04-12": "--04-12", "1985-04-12T00:00:00Z": "1985-04-12"} {
		if b, ok := ParseBirthday(in); !ok || b.String() != want {
			t.Errorf("%q: %v %v", in, b, ok)
		}
	}
	for _, bad := range []string{"", "1985-02-30", "--1301", "abc"} {
		if _, ok := ParseBirthday(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	b, _ := ParseBirthday("2000-02-29")
	occ := Birthdays("c.vcf", "Léa", b, time.Date(2027, 1, 1, 0, 0, 0, 0, paris), time.Date(2028, 12, 31, 0, 0, 0, 0, paris), paris)
	if len(occ) != 2 || occ[0].Start != "2027-02-28" || occ[0].Age != 27 || occ[1].Start != "2028-02-29" {
		t.Errorf("%+v", occ)
	}
}

func TestContactKeepsPhoto(t *testing.T) {
	old := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:c1\r\nFN:Ada Lovelace\r\nN:Lovelace;Ada;;;\r\nTEL;TYPE=CELL:+33 6 00 00 00 00\r\nPHOTO;ENCODING=b;TYPE=JPEG:AAAA\r\nX-SOCIAL:foo\r\nEND:VCARD\r\n"
	c, err := DecodeCard([]byte(old))
	if err != nil {
		t.Fatal(err)
	}
	ct := ParseContact(c)
	if ct.Name != "Ada Lovelace" || ct.First != "Ada" || len(ct.Phones) != 1 || ct.Phones[0].Type != "cell" {
		t.Fatalf("%+v", ct)
	}
	ct.Birthday = "--12-10"
	ct.Emails = []Value{{Type: "home", Value: "ada@example.com"}}
	c2, err := ApplyContact(c, ct, now)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := EncodeCard(c2)
	s := string(b)
	for _, want := range []string{"PHOTO", "X-SOCIAL:foo", "BDAY:1604-12-10", "EMAIL;TYPE=home:ada@example.com", "UID:c1"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if back := ParseContact(c2); back.Birthday != "--12-10" {
		t.Errorf("birthday read back %q", back.Birthday)
	}
	if _, err := ApplyContact(nil, Contact{}, now); err == nil {
		t.Error("contact without a name accepted")
	}
	nc, err := ApplyContact(nil, Contact{First: "Léa", Birthday: "2015-06-01"}, now)
	if err != nil || nc.PreferredValue(vcard.FieldFormattedName) != "Léa" || nc.Value(vcard.FieldUID) == "" {
		t.Errorf("new contact %v %v", nc, err)
	}
}

func TestSplitVCF(t *testing.T) {
	cards, err := SplitVCF([]byte("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:A\r\nEND:VCARD\r\nBEGIN:VCARD\r\nVERSION:3.0\r\nN:B;Bob;;;\r\nEND:VCARD\r\n"), 10)
	if err != nil || len(cards) != 2 || cards[1].PreferredValue(vcard.FieldFormattedName) != "Bob B" || cards[0].Value(vcard.FieldUID) == "" {
		t.Errorf("%v %v", cards, err)
	}
}
