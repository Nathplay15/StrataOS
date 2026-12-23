package familytree

// GEDCOM, the file format every genealogy program reads and writes (5.5.1;
// the 5.5 and 7.0 files read the same way for what is kept here): people
// (INDI: name, sex, birth, death, notes) and families (FAM: partners,
// children, marriage, divorce). Everything else (sources, places'
// coordinates, media files, events other than these) is left out and
// counted.
//
// A GEDCOM file comes from outside: it is read with limits on its size, its
// lines, its records and what is kept, line by line (one record in memory
// at a time), and nothing in it is ever run or opened (paths of media
// files are not followed).

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/unicode/norm"
)

// Limits of a GEDCOM file.
const (
	MaxImport      = 16 << 20 // bytes of a file
	MaxLine        = 32 << 10 // bytes of a line
	MaxRecordLines = 20000    // lines of one record (a person, a family, a note)
	MaxLevel       = 40       // depth of a line
	MaxNoteRecords = 50000    // NOTE records kept to resolve pointers
)

// ErrNotGEDCOM: the file does not look like a GEDCOM file.
var ErrNotGEDCOM = &ValidationError{Msg: "This file is not a GEDCOM file (.ged)."}

// Report tells what an import kept and what it left out.
type Report struct {
	People   int `json:"people"`
	Families int `json:"families"`
	// Skipped: records and lines not kept (sources, media, unknown
	// events, lines that could not be read).
	Skipped int `json:"skipped"`
	// Media: links to photos or documents (not imported: they point to
	// files of the computer the tree was made on).
	Media int `json:"media"`
}

// node is a line of a record with the lines under it.
type node struct {
	tag, xref, value string
	kids             []*node
}

func (n *node) first(tag string) *node {
	for _, k := range n.kids {
		if k.tag == tag {
			return k
		}
	}
	return nil
}

// text is the value of a line with its CONT (new line) and CONC (same
// line) continuations, at most max bytes.
func (n *node) text(max int) string {
	var b strings.Builder
	add := func(s string) {
		if b.Len()+len(s) > max {
			s = s[:max-b.Len()]
			for len(s) > 0 && !utf8.ValidString(s) {
				s = s[:len(s)-1]
			}
		}
		b.WriteString(s)
	}
	add(unescape(n.value))
	for _, k := range n.kids {
		if b.Len() >= max {
			break
		}
		switch k.tag {
		case "CONT":
			add("\n")
			add(unescape(k.value))
		case "CONC":
			add(unescape(k.value))
		}
	}
	return b.String()
}

// unescape: "@@" in a value is one "@".
func unescape(v string) string { return strings.ReplaceAll(v, "@@", "@") }

// decode turns the bytes of a file into UTF-8 text: UTF-8 (with or without
// its mark), UTF-16 with its mark, ANSEL (old genealogy programs), else
// Windows-1252.
func decode(data []byte) (string, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}):
		data = data[3:]
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}), bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		b, err := unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Bytes(data)
		if err != nil {
			return "", ErrNotGEDCOM
		}
		return string(b), nil
	}
	if utf8.Valid(data) {
		return string(data), nil
	}
	head := data[:min(len(data), 8192)]
	if bytes.Contains(bytes.ToUpper(head), []byte("CHAR ANSEL")) {
		return ansel(data), nil
	}
	b, err := charmap.Windows1252.NewDecoder().Bytes(data)
	if err != nil {
		return "", ErrNotGEDCOM
	}
	return string(b), nil
}

// ANSEL (Z39.47): the characters above 0x7f; combining marks come before
// the letter they go on.
var anselChars = map[byte]rune{
	0xa1: 'Ł', 0xa2: 'Ø', 0xa3: 'Đ', 0xa4: 'Þ', 0xa5: 'Æ', 0xa6: 'Œ', 0xa7: 'ʹ', 0xa8: '·', 0xa9: '♭', 0xaa: '®', 0xab: '±',
	0xac: 'Ơ', 0xad: 'Ư', 0xae: 'ʼ', 0xb0: 'ʻ', 0xb1: 'ł', 0xb2: 'ø', 0xb3: 'đ', 0xb4: 'þ', 0xb5: 'æ', 0xb6: 'œ', 0xb7: 'ʺ',
	0xb8: 'ı', 0xb9: '£', 0xba: 'ð', 0xbc: 'ơ', 0xbd: 'ư', 0xc0: '°', 0xc1: 'ℓ', 0xc2: '℗', 0xc3: '©', 0xc4: '♯', 0xc5: '¿',
	0xc6: '¡', 0xc7: 'ß', 0xc8: '€', 0xcf: 'ß',
}

var anselMarks = map[byte]rune{
	0xe0: '̉', 0xe1: '̀', 0xe2: '́', 0xe3: '̂', 0xe4: '̃', 0xe5: '̄', 0xe6: '̆', 0xe7: '̇',
	0xe8: '̈', 0xe9: '̌', 0xea: '̊', 0xeb: '︠', 0xec: '︡', 0xed: '̕', 0xee: '̋', 0xef: '̐',
	0xf0: '̧', 0xf1: '̨', 0xf2: '̣', 0xf3: '̤', 0xf4: '̥', 0xf5: '̳', 0xf6: '̲', 0xf7: '̦',
	0xf8: '̜', 0xf9: '̮', 0xfa: '︢', 0xfb: '︣', 0xfe: '̓',
}

func ansel(data []byte) string {
	var b strings.Builder
	b.Grow(len(data))
	var marks []rune
	for _, c := range data {
		if m, ok := anselMarks[c]; ok {
			if len(marks) < 4 {
				marks = append(marks, m)
			}
			continue
		}
		switch r, ok := anselChars[c]; {
		case c < 0x80:
			b.WriteByte(c)
		case ok:
			b.WriteRune(r)
		default:
			marks = marks[:0]
			continue
		}
		for _, m := range marks {
			b.WriteRune(m)
		}
		marks = marks[:0]
	}
	return norm.NFC.String(b.String())
}

// parseLine reads "level [@xref@] TAG [value]".
func parseLine(s string) (level int, xref, tag, value string, ok bool) {
	s = strings.TrimLeft(s, " \t")
	i := strings.IndexByte(s, ' ')
	if i < 1 || i > 2 {
		return 0, "", "", "", false
	}
	level, err := strconv.Atoi(s[:i])
	if err != nil || level < 0 {
		return 0, "", "", "", false
	}
	s = strings.TrimLeft(s[i+1:], " ")
	if strings.HasPrefix(s, "@") {
		j := strings.IndexByte(s, ' ')
		if j < 0 {
			j = len(s)
		}
		xref = s[:j]
		if len(xref) < 3 || !strings.HasSuffix(xref, "@") || len(xref) > 64 {
			return 0, "", "", "", false
		}
		s = strings.TrimLeft(s[j:], " ")
	}
	tag, value, _ = strings.Cut(s, " ")
	if tag == "" || len(tag) > 64 {
		return 0, "", "", "", false
	}
	return level, xref, strings.ToUpper(tag), value, true
}

// pointer reads "@X1@" (a value that is not a pointer: "").
func pointer(v string) string {
	if len(v) >= 3 && len(v) <= 64 && v[0] == '@' && v[len(v)-1] == '@' && !strings.ContainsAny(v[1:len(v)-1], "@ #") {
		return v
	}
	return ""
}

var months = map[string]int{"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4, "MAY": 5, "JUN": 6, "JUL": 7, "AUG": 8, "SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12}

// ParseDate reads a GEDCOM date: "12 MAR 1850", "MAR 1850", "1850",
// "ABT 1850", "BEF 1900", "AFT 1800", "BET 1850 AND 1860" (about 1850),
// "FROM 1850 TO 1860", "(a phrase)". A date of another calendar, or that
// cannot be read, is kept as text.
func ParseDate(s string) Date {
	s = CleanLine(s)
	if s == "" {
		return Date{}
	}
	asText := func() Date {
		t := strings.Trim(s, "()")
		if utf8.RuneCountInString(t) > MaxDateText {
			t = string([]rune(t)[:MaxDateText])
		}
		return Date{Text: CleanLine(t)}
	}
	if strings.HasPrefix(s, "(") {
		return asText()
	}
	words := strings.Fields(strings.ToUpper(s))
	q := ""
	if len(words) > 0 && strings.HasPrefix(words[0], "@#D") {
		if words[0] != "@#DGREGORIAN@" && words[0] != "@#DJULIAN@" {
			return asText()
		}
		words = words[1:]
	}
	if len(words) > 0 {
		switch words[0] {
		case "ABT", "EST", "CAL", "ABOUT", "CA", "CA.", "CIRCA", "BET", "FROM", "INT":
			q = "about"
			words = words[1:]
		case "BEF", "BEFORE", "TO":
			q = "before"
			words = words[1:]
		case "AFT", "AFTER":
			q = "after"
			words = words[1:]
		}
	}
	// "BET x AND y", "FROM x TO y", "INT x (phrase)": the first date.
	for i, w := range words {
		if w == "AND" || w == "TO" || strings.HasPrefix(w, "(") {
			words = words[:i]
			break
		}
	}
	if len(words) > 0 && strings.HasPrefix(words[0], "@#D") {
		if words[0] != "@#DGREGORIAN@" && words[0] != "@#DJULIAN@" {
			return asText()
		}
		words = words[1:]
	}
	var d Date
	d.Q = q
	year := func(w string) bool {
		w, _, _ = strings.Cut(w, "/") // "1750/51"
		y, err := strconv.Atoi(w)
		if err != nil || y < 1 || y > 9999 {
			return false
		}
		d.Y = y
		return true
	}
	switch len(words) {
	case 1:
		if !year(words[0]) {
			return asText()
		}
	case 2:
		m, ok := months[words[0]]
		if !ok || !year(words[1]) {
			return asText()
		}
		d.M = m
	case 3:
		day, err := strconv.Atoi(words[0])
		m, ok := months[words[1]]
		if err != nil || !ok || !year(words[2]) {
			return asText()
		}
		d.M, d.D = m, day
	default:
		return asText()
	}
	if d.clean() != nil {
		return asText()
	}
	return d
}

// parseName reads "Given /Surname/ Suffix".
func parseName(v string) (given, surname string) {
	i := strings.IndexByte(v, '/')
	if i < 0 {
		return CleanLine(v), ""
	}
	rest := v[i+1:]
	j := strings.IndexByte(rest, '/')
	if j < 0 {
		return CleanLine(v[:i]), CleanLine(rest)
	}
	return CleanLine(v[:i] + " " + rest[j+1:]), CleanLine(rest[:j])
}

func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n]))
}

type gedFamily struct {
	partners []string // xrefs
	children []string
	married  Event
	divorced bool
}

// importer turns the records of a file into a tree.
type importer struct {
	t       *Tree
	rep     Report
	people  map[string]string // xref → person id
	notes   map[string]string // xref → text
	pnotes  map[string][]string
	famc    map[string][]string // person xref → family xrefs
	fams    map[string][]string
	fams2   []string // family xrefs in file order
	fam     map[string]*gedFamily
	tooMany bool
}

func event(n *node) Event {
	var e Event
	if d := n.first("DATE"); d != nil {
		e.Date = ParseDate(d.text(512))
	}
	if p := n.first("PLAC"); p != nil {
		e.Place = cut(CleanLine(p.text(4*MaxPlace)), MaxPlace)
	}
	return e
}

func (im *importer) record(r *node) {
	switch r.tag {
	case "HEAD", "TRLR", "SUBM", "SUBN":
		return
	case "INDI":
		if r.xref == "" || im.people[r.xref] != "" {
			im.rep.Skipped++
			return
		}
		if len(im.t.People) >= MaxPeople {
			im.tooMany = true
			return
		}
		p := Person{ID: im.t.newID("p")}
		gotBirth, gotDeath := false, false
		for _, k := range r.kids {
			switch k.tag {
			case "NAME":
				if p.Given != "" || p.Surname != "" {
					continue
				}
				p.Given, p.Surname = parseName(k.text(1024))
				if g := k.first("GIVN"); g != nil && p.Given == "" {
					p.Given = CleanLine(g.text(1024))
				}
				if s := k.first("SURN"); s != nil && p.Surname == "" {
					p.Surname = CleanLine(s.text(1024))
				}
			case "SEX":
				switch v := strings.ToUpper(strings.TrimSpace(k.value)); v {
				case "M", "F":
					p.Sex = v
				}
			case "BIRT":
				if !gotBirth {
					p.Birth, gotBirth = event(k), true
				}
			case "CHR", "BAPM":
				if !gotBirth && p.Birth.Date.IsZero() && p.Birth.Place == "" {
					p.Birth = event(k)
					if p.Birth.Date.Y > 0 && p.Birth.Date.Q == "" {
						p.Birth.Date.Q = "before" // born before the baptism
					}
				}
			case "DEAT":
				p.Dead = true
				if !gotDeath {
					p.Death, gotDeath = event(k), true
				}
			case "BURI", "CREM":
				p.Dead = true
			case "NOTE":
				if ptr := pointer(k.value); ptr != "" {
					im.pnotes[p.ID] = append(im.pnotes[p.ID], ptr)
				} else if t := CleanNotes(k.text(MaxNotes)); t != "" {
					p.Notes = joinNotes(p.Notes, t)
				}
			case "FAMC":
				if ptr := pointer(k.value); ptr != "" {
					im.famc[r.xref] = append(im.famc[r.xref], ptr)
				}
			case "FAMS":
				if ptr := pointer(k.value); ptr != "" {
					im.fams[r.xref] = append(im.fams[r.xref], ptr)
				}
			case "OBJE":
				im.rep.Media++
			default:
				im.rep.Skipped++
			}
		}
		p.Given, p.Surname = cut(p.Given, MaxNamePart), cut(p.Surname, MaxNamePart)
		if p.Given == "" && p.Surname == "" {
			p.Given = "?"
		}
		im.people[r.xref] = p.ID
		im.t.People = append(im.t.People, p)
	case "FAM":
		if r.xref == "" || im.fam[r.xref] != nil {
			im.rep.Skipped++
			return
		}
		if len(im.fam) >= MaxFamilies {
			im.tooMany = true
			return
		}
		f := &gedFamily{}
		for _, k := range r.kids {
			switch k.tag {
			case "HUSB", "WIFE":
				if ptr := pointer(k.value); ptr != "" {
					f.partners = append(f.partners, ptr)
				}
			case "CHIL":
				if ptr := pointer(k.value); ptr != "" && len(f.children) < MaxChildren {
					f.children = append(f.children, ptr)
				}
			case "MARR":
				f.married = event(k)
			case "DIV":
				f.divorced = true
			case "OBJE":
				im.rep.Media++
			default:
				im.rep.Skipped++
			}
		}
		im.fam[r.xref] = f
		im.fams2 = append(im.fams2, r.xref)
	case "NOTE":
		if r.xref != "" && len(im.notes) < MaxNoteRecords {
			im.notes[r.xref] = CleanNotes(r.text(MaxNotes))
		}
	case "OBJE":
		im.rep.Media++
	default:
		im.rep.Skipped++
	}
}

func joinNotes(a, b string) string {
	if a == "" {
		return cutBytes(b, MaxNotes)
	}
	return cutBytes(a+"\n\n"+b, MaxNotes)
}

func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// finish resolves the pointers: notes, families, and the links a file
// gives only on the side of the people (FAMC, FAMS).
func (im *importer) finish() {
	t := im.t
	for i := range t.People {
		p := &t.People[i]
		for _, ptr := range im.pnotes[p.ID] {
			if n := im.notes[ptr]; n != "" {
				p.Notes = joinNotes(p.Notes, n)
			}
		}
	}
	for x, fs := range im.famc {
		for _, fx := range fs {
			if f := im.fam[fx]; f != nil && !slices.Contains(f.children, x) && len(f.children) < MaxChildren {
				f.children = append(f.children, x)
			}
		}
	}
	for x, fs := range im.fams {
		for _, fx := range fs {
			if f := im.fam[fx]; f != nil && !slices.Contains(f.partners, x) && len(f.partners) < 2 {
				f.partners = append(f.partners, x)
			}
		}
	}
	for _, fx := range im.fams2 {
		gf := im.fam[fx]
		f := Family{Partners: []string{}, Children: []string{}, Married: gf.married, Divorced: gf.divorced}
		for _, x := range gf.partners {
			if id := im.people[x]; id != "" && !slices.Contains(f.Partners, id) && len(f.Partners) < 2 {
				f.Partners = append(f.Partners, id)
			}
		}
		for _, x := range gf.children {
			if id := im.people[x]; id != "" && !slices.Contains(f.Children, id) && !slices.Contains(f.Partners, id) {
				f.Children = append(f.Children, id)
			}
		}
		if len(f.Partners)+len(f.Children) < 2 {
			continue
		}
		f.ID = t.newID("f")
		t.Families = append(t.Families, f)
	}
	im.rep.People, im.rep.Families = len(t.People), len(t.Families)
	if len(t.People) > 0 {
		t.Root = t.People[0].ID
	}
}

// Parse reads a GEDCOM file into a new tree (not saved: Store.AddTree).
func Parse(data []byte, name string) (*Tree, Report, error) {
	if len(data) > MaxImport {
		return nil, Report{}, invalid("This file is too big (%d MB at most).", MaxImport>>20)
	}
	text, err := decode(data)
	if err != nil {
		return nil, Report{}, err
	}
	t := &Tree{Name: name, People: []Person{}, Families: []Family{}}
	im := &importer{t: t, people: map[string]string{}, notes: map[string]string{}, pnotes: map[string][]string{},
		famc: map[string][]string{}, fams: map[string][]string{}, fam: map[string]*gedFamily{}}
	var (
		rec      *node
		stack    []*node
		lines    int
		sawHead  bool
		recLines int
		skipTo   = -1 // skip the lines under a bad one deeper than this level
	)
	flush := func() {
		if rec != nil {
			im.record(rec)
		}
		rec, stack, recLines = nil, nil, 0
	}
	for len(text) > 0 && !im.tooMany {
		var ln string
		i := strings.IndexAny(text, "\r\n")
		if i < 0 {
			ln, text = text, ""
		} else {
			ln = text[:i]
			if text[i] == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			text = text[i+1:]
		}
		if strings.TrimSpace(ln) == "" {
			continue
		}
		lines++
		if len(ln) > MaxLine {
			im.rep.Skipped++
			continue
		}
		level, xref, tag, value, ok := parseLine(ln)
		if !ok || level > MaxLevel {
			if lines == 1 {
				return nil, Report{}, ErrNotGEDCOM
			}
			im.rep.Skipped++
			continue
		}
		if lines == 1 && (level != 0 || tag != "HEAD") {
			return nil, Report{}, ErrNotGEDCOM
		}
		if skipTo >= 0 {
			if level > skipTo {
				continue
			}
			skipTo = -1
		}
		if level == 0 {
			flush()
			if tag == "HEAD" {
				sawHead = true
			}
			if tag == "TRLR" {
				break
			}
			rec = &node{tag: tag, xref: xref, value: value}
			stack = []*node{rec}
			continue
		}
		if rec == nil || level > len(stack) {
			// A line deeper than the one above it: left out with its lines.
			im.rep.Skipped++
			skipTo = level - 1
			continue
		}
		if recLines++; recLines > MaxRecordLines {
			continue
		}
		n := &node{tag: tag, xref: xref, value: value}
		parent := stack[level-1]
		parent.kids = append(parent.kids, n)
		stack = append(stack[:level], n)
	}
	if !im.tooMany {
		flush()
	}
	if im.tooMany {
		return nil, Report{}, invalid("This tree is too big (%d people or families at most).", MaxPeople)
	}
	if !sawHead {
		return nil, Report{}, ErrNotGEDCOM
	}
	im.finish()
	return t, im.rep, nil
}

/* ---------- Export ---------- */

// ExportOptions: what an export leaves out.
type ExportOptions struct {
	// HideLiving replaces the people who may be alive by "Living" (no
	// dates, places or notes): for a file given to others.
	HideLiving bool
	Now        time.Time
	Source     string // the program, in the header
	Version    string
}

type gedWriter struct{ b bytes.Buffer }

// line writes a line; a value with new lines goes on CONT lines, a long
// one on CONC lines, and "@" is doubled as the format asks.
func (g *gedWriter) line(level int, tag, value string) {
	for i, p := range strings.Split(value, "\n") {
		lv, tg := level, tag
		if i > 0 {
			lv, tg = level+1, "CONT"
		}
		for first := true; first || p != ""; first = false {
			chunk := p
			if len(chunk) > 120 {
				// Never cut a character, nor next to a space (some programs
				// trim the lines).
				n := 120
				for n > 60 && (!utf8.RuneStart(p[n]) || p[n] == ' ' || p[n-1] == ' ') {
					n--
				}
				for n > 1 && !utf8.RuneStart(p[n]) {
					n--
				}
				chunk = p[:n]
			}
			p = p[len(chunk):]
			if !first {
				lv, tg = level+1, "CONC"
			}
			if chunk == "" {
				fmt.Fprintf(&g.b, "%d %s\n", lv, tg)
			} else {
				fmt.Fprintf(&g.b, "%d %s %s\n", lv, tg, strings.ReplaceAll(chunk, "@", "@@"))
			}
		}
	}
}

var monthNames = []string{"", "JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}

// FormatDate writes a date the GEDCOM way.
func FormatDate(d Date) string {
	if d.Y == 0 {
		if d.Text == "" {
			return ""
		}
		return "(" + strings.NewReplacer("(", "[", ")", "]").Replace(d.Text) + ")"
	}
	s := strconv.Itoa(d.Y)
	if d.M > 0 {
		s = monthNames[d.M] + " " + s
		if d.D > 0 {
			s = strconv.Itoa(d.D) + " " + s
		}
	}
	switch d.Q {
	case "about":
		s = "ABT " + s
	case "before":
		s = "BEF " + s
	case "after":
		s = "AFT " + s
	}
	return s
}

func (g *gedWriter) event(tag string, e Event, yes bool) {
	if e.Date.IsZero() && e.Place == "" {
		if yes {
			g.line(1, tag, "Y")
		}
		return
	}
	g.line(1, tag, "")
	if d := FormatDate(e.Date); d != "" {
		g.line(2, "DATE", d)
	}
	if e.Place != "" {
		g.line(2, "PLAC", e.Place)
	}
}

// Export writes a tree as a GEDCOM 5.5.1 file in UTF-8.
func Export(t *Tree, o ExportOptions) []byte {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	g := &gedWriter{}
	g.line(0, "HEAD", "")
	g.line(1, "SOUR", "STRATAOS")
	if o.Source != "" {
		g.line(2, "NAME", o.Source)
	}
	if o.Version != "" {
		g.line(2, "VERS", o.Version)
	}
	g.line(1, "DATE", strings.ToUpper(o.Now.Format("2 Jan 2006")))
	g.line(1, "GEDC", "")
	g.line(2, "VERS", "5.5.1")
	g.line(2, "FORM", "LINEAGE-LINKED")
	g.line(1, "CHAR", "UTF-8")
	g.line(1, "SUBM", "@U1@")
	g.b.WriteString("0 @U1@ SUBM\n")
	g.line(1, "NAME", t.Owner)
	fx := map[string]string{}
	for i, f := range t.Families {
		fx[f.ID] = "@F" + strconv.Itoa(i+1) + "@"
	}
	px := map[string]string{}
	for i, p := range t.People {
		px[p.ID] = "@I" + strconv.Itoa(i+1) + "@"
	}
	sexOf := map[string]string{}
	for _, p := range t.People {
		sexOf[p.ID] = p.Sex
		fmt.Fprintf(&g.b, "0 %s INDI\n", px[p.ID])
		hide := o.HideLiving && p.Living(o.Now)
		if hide {
			g.line(1, "NAME", "Living /"+gedName(p.Surname)+"/")
		} else {
			g.line(1, "NAME", gedName(p.Given)+" /"+gedName(p.Surname)+"/")
			if p.Given != "" {
				g.line(2, "GIVN", p.Given)
			}
			if p.Surname != "" {
				g.line(2, "SURN", p.Surname)
			}
		}
		if p.Sex != "" {
			g.line(1, "SEX", p.Sex)
		}
		if !hide {
			g.event("BIRT", p.Birth, false)
			g.event("DEAT", p.Death, p.Dead)
			if p.Notes != "" {
				g.line(1, "NOTE", p.Notes)
			}
		}
		for _, f := range t.Families {
			if slices.Contains(f.Children, p.ID) {
				g.line(1, "FAMC", fx[f.ID])
			}
		}
		for _, f := range t.Families {
			if slices.Contains(f.Partners, p.ID) {
				g.line(1, "FAMS", fx[f.ID])
			}
		}
	}
	for _, f := range t.Families {
		fmt.Fprintf(&g.b, "0 %s FAM\n", fx[f.ID])
		tags := []string{"HUSB", "WIFE"}
		if len(f.Partners) == 2 && (sexOf[f.Partners[0]] == "F" || sexOf[f.Partners[1]] == "M") && sexOf[f.Partners[0]] != sexOf[f.Partners[1]] {
			tags = []string{"WIFE", "HUSB"}
		} else if len(f.Partners) == 1 && sexOf[f.Partners[0]] == "F" {
			tags = []string{"WIFE"}
		}
		for i, x := range f.Partners {
			g.b.WriteString(fmt.Sprintf("1 %s %s\n", tags[i], px[x]))
		}
		for _, x := range f.Children {
			g.b.WriteString(fmt.Sprintf("1 CHIL %s\n", px[x]))
		}
		hide := false
		if o.HideLiving {
			for _, x := range f.Partners {
				if p := t.Person(x); p != nil && p.Living(o.Now) {
					hide = true
				}
			}
		}
		if !hide {
			g.event("MARR", f.Married, false)
		}
		if f.Divorced {
			g.line(1, "DIV", "Y")
		}
	}
	g.b.WriteString("0 TRLR\n")
	return g.b.Bytes()
}

// gedName: a name part cannot hold the "/" around the surname.
func gedName(s string) string { return strings.ReplaceAll(s, "/", "-") }

// IsValidation reports whether err is a message for the user.
func IsValidation(err error) (string, bool) {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve.Msg, true
	}
	return "", false
}
