package familytree

import (
	"bytes"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/unicode"
)

var nowFixed = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

const sample = "\ufeff0 HEAD\r\n" +
	"1 SOUR Heredis\r\n" +
	"1 CHAR UTF-8\r\n" +
	"0 @I1@ INDI\r\n" +
	"1 NAME Jean Pierre /Martin/\r\n" +
	"1 SEX M\r\n" +
	"1 BIRT\r\n" +
	"2 DATE ABT 12 MAR 1850\r\n" +
	"2 PLAC Lyon, Rhône, France\r\n" +
	"1 DEAT\r\n" +
	"2 DATE BET 1910 AND 1912\r\n" +
	"1 NOTE Fermier à Lyon, puis \r\n" +
	"2 CONC boulanger.\r\n" +
	"2 CONT Deuxième ligne avec un @@ arobase.\r\n" +
	"1 NOTE @N1@\r\n" +
	"1 OBJE\r\n" +
	"2 FILE C:\\photos\\jean.jpg\r\n" +
	"1 FAMS @F1@\r\n" +
	"0 @I2@ INDI\r\n" +
	"1 NAME Marie /Durand/\r\n" +
	"1 SEX F\r\n" +
	"1 CHR\r\n" +
	"2 DATE 3 APR 1852\r\n" +
	"1 BURI\r\n" +
	"1 FAMS @F1@\r\n" +
	"0 @I3@ INDI\r\n" +
	"1 NAME <img src=x onerror=alert(1)> /Martin/\r\n" +
	"1 BIRT\r\n" +
	"2 DATE @#DHEBREW@ 1 TSH 5600\r\n" +
	"1 FAMC @F1@\r\n" +
	"0 @I4@ INDI\r\n" +
	"1 NAME /Martin/\r\n" +
	"1 BIRT\r\n" +
	"2 DATE 1999\r\n" +
	"1 FAMC @F1@\r\n" +
	"5 DEEP line skipped\r\n" +
	"0 @F1@ FAM\r\n" +
	"1 HUSB @I1@\r\n" +
	"1 WIFE @I2@\r\n" +
	"1 CHIL @I3@\r\n" +
	"1 CHIL @I404@\r\n" +
	"1 MARR\r\n" +
	"2 DATE 1875\r\n" +
	"2 PLAC Lyon\r\n" +
	"0 @N1@ NOTE Une note partagée\r\n" +
	"0 @S1@ SOUR\r\n" +
	"1 TITL Registre\r\n" +
	"0 TRLR\r\n"

func TestParseSample(t *testing.T) {
	tr, rep, err := Parse([]byte(sample), "Martin")
	if err != nil {
		t.Fatal(err)
	}
	if rep.People != 4 || rep.Families != 1 || rep.Media != 1 || rep.Skipped < 2 {
		t.Fatalf("report: %+v", rep)
	}
	jean := tr.People[0]
	if jean.Given != "Jean Pierre" || jean.Surname != "Martin" || jean.Sex != "M" {
		t.Fatalf("name: %+v", jean)
	}
	if jean.Birth.Date != (Date{Q: "about", Y: 1850, M: 3, D: 12}) || jean.Birth.Place != "Lyon, Rhône, France" {
		t.Fatalf("birth: %+v", jean.Birth)
	}
	if jean.Death.Date != (Date{Q: "about", Y: 1910}) || !jean.Dead {
		t.Fatalf("death: %+v", jean.Death)
	}
	want := "Fermier à Lyon, puis boulanger.\nDeuxième ligne avec un @ arobase.\n\nUne note partagée"
	if jean.Notes != want {
		t.Fatalf("notes: %q", jean.Notes)
	}
	marie := tr.People[1]
	if marie.Birth.Date != (Date{Q: "before", Y: 1852, M: 4, D: 3}) || !marie.Dead {
		t.Fatalf("marie: %+v", marie)
	}
	if tr.People[2].Given != "<img src=x onerror=alert(1)>" || tr.People[2].Birth.Date.Text == "" {
		t.Fatalf("person 3: %+v", tr.People[2])
	}
	if tr.People[3].Given != "" || tr.People[3].Surname != "Martin" {
		t.Fatalf("person 4: %+v", tr.People[3])
	}
	f := tr.Families[0]
	// I4 is a child only through its FAMC line; I404 does not exist.
	if len(f.Partners) != 2 || len(f.Children) != 2 || f.Married.Date.Y != 1875 {
		t.Fatalf("family: %+v", f)
	}
	if tr.Root != tr.People[0].ID {
		t.Fatal("root")
	}
	tr.ID, tr.Owner = "0123456789abcdef", "alice"
	if err := tr.Valid(); err != nil {
		t.Fatalf("imported tree invalid: %v", err)
	}
}

func TestParseDates(t *testing.T) {
	cases := map[string]Date{
		"1850":                {Y: 1850},
		"MAR 1850":            {Y: 1850, M: 3},
		"12 mar 1850":         {Y: 1850, M: 3, D: 12},
		"BEF 1900":            {Q: "before", Y: 1900},
		"AFT 2 JAN 1800":      {Q: "after", Y: 1800, M: 1, D: 2},
		"EST 1700":            {Q: "about", Y: 1700},
		"FROM 1850 TO 1860":   {Q: "about", Y: 1850},
		"TO 1860":             {Q: "before", Y: 1860},
		"1750/51":             {Y: 1750},
		"@#DJULIAN@ 1600":     {Y: 1600},
		"INT 1850 (vers)":     {Q: "about", Y: 1850},
		"(Pâques 1850)":       {Text: "Pâques 1850"},
		"31 FEB 1850":         {Text: "31 FEB 1850"},
		"@#DFRENCH R@ 1 VEND": {Text: "@#DFRENCH R@ 1 VEND"},
		"":                    {},
	}
	for in, want := range cases {
		if got := ParseDate(in); got != want {
			t.Errorf("%q: %+v, want %+v", in, got, want)
		}
	}
	for _, d := range []Date{{Y: 1850}, {Q: "about", Y: 1850, M: 3}, {Q: "after", Y: 2001, M: 12, D: 31}, {Text: "Pâques (1850)"}} {
		got := ParseDate(FormatDate(d))
		if d.Text != "" {
			d.Text = "Pâques [1850]"
		}
		if got != d {
			t.Errorf("round trip %+v: %+v", d, got)
		}
	}
}

func TestEncodings(t *testing.T) {
	// ANSEL: e + acute, written acute first.
	an := []byte("0 HEAD\n1 CHAR ANSEL\n0 @I1@ INDI\n1 NAME Ren\xe2e /M\xe8uller/\n0 TRLR\n")
	tr, _, err := Parse(an, "x")
	if err != nil || tr.People[0].Given != "René" || tr.People[0].Surname != "Müller" {
		t.Fatalf("ansel: %v %+v", err, tr)
	}
	// Windows-1252.
	w := []byte("0 HEAD\n1 CHAR ANSI\n0 @I1@ INDI\n1 NAME Ren\xe9e /Dupr\xe9/\n0 TRLR\n")
	tr, _, err = Parse(w, "x")
	if err != nil || tr.People[0].Given != "Renée" {
		t.Fatalf("cp1252: %v %+v", err, tr)
	}
	// UTF-16 with its mark.
	u16, _ := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte("0 HEAD\n0 @I1@ INDI\n1 NAME Zoé /Ñúñez/\n0 TRLR\n"))
	tr, _, err = Parse(u16, "x")
	if err != nil || tr.People[0].Given != "Zoé" || tr.People[0].Surname != "Ñúñez" {
		t.Fatalf("utf16: %v %+v", err, tr)
	}
}

func TestParseRefuses(t *testing.T) {
	for name, in := range map[string]string{
		"empty":      "",
		"not gedcom": "<html><body>hello</body></html>",
		"no head":    "0 @I1@ INDI\n1 NAME A /B/\n",
		"binary":     "\x00\x01\x02\x03",
	} {
		if _, _, err := Parse([]byte(in), "x"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, _, err := Parse(make([]byte, MaxImport+1), "x"); err == nil {
		t.Error("too big accepted")
	}
	var b strings.Builder
	b.WriteString("0 HEAD\n")
	for i := range MaxPeople + 1 {
		b.WriteString("0 @I")
		b.WriteString(strings.Repeat("1", 1) + string(rune('a'+i%26)))
		b.WriteString(itoa(i))
		b.WriteString("@ INDI\n")
	}
	if _, _, err := Parse([]byte(b.String()), "x"); err == nil {
		t.Error("too many people accepted")
	}
	// Long lines and many lines in a record are cut, not kept.
	long := "0 HEAD\n0 @I1@ INDI\n1 NAME A /B/\n1 NOTE " + strings.Repeat("x", MaxLine+1) + "\n" + strings.Repeat("1 NOTE y\n", MaxRecordLines+10) + "0 TRLR\n"
	tr, rep, err := Parse([]byte(long), "x")
	if err != nil || rep.Skipped == 0 || len(tr.People[0].Notes) > MaxNotes {
		t.Fatalf("long: %v %+v %d", err, rep, len(tr.People[0].Notes))
	}
}

func itoa(i int) string {
	var b []byte
	for {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
		if i == 0 {
			return string(b)
		}
	}
}

func TestExportRoundTrip(t *testing.T) {
	tr, _, err := Parse([]byte(sample), "Martin")
	if err != nil {
		t.Fatal(err)
	}
	tr.Owner = "alice"
	tr.People[0].Notes = CleanNotes(tr.People[0].Notes + "\n" + strings.Repeat("très long texte avec @ et des espaces ", 30))
	out := Export(tr, ExportOptions{Now: nowFixed, Source: "StrataOS", Version: "0.19.1"})
	for _, ln := range strings.Split(string(out), "\n") {
		if len(ln) > 255 {
			t.Fatalf("line too long: %d", len(ln))
		}
	}
	if !bytes.HasPrefix(out, []byte("0 HEAD\n")) || !bytes.HasSuffix(out, []byte("0 TRLR\n")) || !bytes.Contains(out, []byte("1 CHAR UTF-8")) {
		t.Fatalf("export:\n%s", out)
	}
	back, rep, err := Parse(out, "again")
	if err != nil || rep.People != 4 || rep.Families != 1 {
		t.Fatalf("re-import: %v %+v", err, rep)
	}
	for i := range tr.People {
		a, b := tr.People[i], back.People[i]
		if a.Given != b.Given || a.Surname != b.Surname || a.Notes != b.Notes || a.Birth != b.Birth || a.Death != b.Death || a.Sex != b.Sex || a.Deceased() != b.Deceased() {
			t.Fatalf("person %d:\n%+v\n%+v", i, a, b)
		}
	}
	if back.Families[0].Married != tr.Families[0].Married || len(back.Families[0].Children) != 2 {
		t.Fatalf("family: %+v", back.Families[0])
	}
	// Living people hidden: the one born in 1999.
	hidden := Export(tr, ExportOptions{Now: nowFixed, HideLiving: true})
	if bytes.Contains(hidden, []byte("1999")) || !bytes.Contains(hidden, []byte("Living /Martin/")) || !bytes.Contains(hidden, []byte("Jean Pierre")) {
		t.Fatalf("hide living:\n%s", hidden)
	}
}

// FuzzParse: a file from outside never makes the reader panic, loop or keep
// more than the limits, and what it keeps exports and reads back the same.
func FuzzParse(f *testing.F) {
	f.Add([]byte(sample))
	f.Add([]byte("0 HEAD\n0 @I1@ INDI\n1 NAME A /B/\n1 FAMC @F1@\n1 FAMS @F1@\n0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I1@\n0 TRLR\n"))
	f.Add([]byte("0 HEAD\n1 CHAR ANSEL\n0 @I1@ INDI\n1 NAME \xe2\xe2\xe2\xe2\xe2e /\xff/\n"))
	f.Add([]byte("0 HEAD\n0 @I1@ INDI\n1 NOTE @N1@\n0 @N1@ NOTE a\n1 CONC b\n1 CONT c\n0 TRLR"))
	f.Add([]byte("0 HEAD\r0 @X@ INDI\r1 BIRT\r2 DATE BET ABT 1 JAN 1 AND\r"))
	f.Fuzz(func(t *testing.T, data []byte) {
		tr, rep, err := Parse(data, "fuzz")
		if err != nil {
			return
		}
		if len(tr.People) > MaxPeople || len(tr.Families) > MaxFamilies || rep.People != len(tr.People) {
			t.Fatalf("limits: %+v", rep)
		}
		tr.ID, tr.Owner = "0123456789abcdef", "alice"
		for _, p := range tr.People {
			if !utf8.ValidString(p.Given+p.Surname+p.Notes+p.Birth.Place+p.Birth.Date.Text) || len(p.Notes) > MaxNotes {
				t.Fatalf("person: %+v", p)
			}
		}
		c := tr.clone()
		if err := c.Valid(); err != nil {
			t.Fatalf("parsed tree invalid: %v", err)
		}
		out := Export(tr, ExportOptions{Now: nowFixed})
		back, rep2, err := Parse(out, "again")
		if err != nil {
			t.Fatalf("export unreadable: %v\n%s", err, out)
		}
		if rep2.People != rep.People || rep2.Families != rep.Families {
			t.Fatalf("round trip: %+v %+v", rep, rep2)
		}
		for i := range tr.People {
			a, b := tr.People[i], back.People[i]
			if gedName(a.Given) != b.Given || gedName(a.Surname) != b.Surname || a.Notes != b.Notes || a.Sex != b.Sex {
				t.Fatalf("round trip person %d:\n%+v\n%+v", i, a, b)
			}
		}
	})
}
