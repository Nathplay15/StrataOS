package budget

import (
	"bytes"
	"encoding/csv"
	"errors"
	"html"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

// Bank statements: CSV (the formats of the French banks: semicolons,
// decimal commas, day/month/year, a few lines about the account before the
// columns, separate debit and credit columns…), OFX (1.x SGML or 2.x XML)
// and QIF. The file is untrusted: its size and number of lines are bounded,
// texts are cleaned to one plain line, amounts and dates are checked, and
// nothing in it is ever run or shown as HTML.

const (
	// MaxImportBytes: the largest statement file (years of a household
	// account fit in a few hundred KB).
	MaxImportBytes = 2 << 20
	// MaxImportRows: transactions read from one file.
	MaxImportRows = 20000
)

// Row is a transaction read from a statement.
type Row struct {
	Date   string `json:"date"`
	Amount int64  `json:"amount"`
	Label  string `json:"label"`
	FitID  string `json:"fitId,omitempty"`
}

// Mapping says which CSV columns hold what (-1: none). Header is the line
// of the column names (-1: none).
type Mapping struct {
	Header   int  `json:"header"`
	Date     int  `json:"date"`
	Label    int  `json:"label"`
	Amount   int  `json:"amount"`
	Debit    int  `json:"debit"`
	Credit   int  `json:"credit"`
	DayFirst bool `json:"dayFirst"`
}

// Parsed is a statement as read.
type Parsed struct {
	// Format: "csv", "ofx" or "qif".
	Format string `json:"format"`
	Rows   []Row  `json:"-"`
	// Columns: the CSV column names (or "1", "2"… without header line).
	Columns []string `json:"columns,omitempty"`
	// Mapping: the CSV columns used (found, or the one given).
	Mapping *Mapping `json:"mapping,omitempty"`
	// Ignored: lines that are not transactions (account details, totals…).
	Ignored int `json:"ignored"`
	// Lines: the first CSV lines after the column names, to choose them.
	Lines [][]string `json:"lines,omitempty"`
}

var (
	ErrEmptyFile  = errors.New("the file holds no transaction this page can read")
	ErrFileSize   = errors.New("the file is too large (2 MB at most)")
	ErrNoColumns  = errors.New("the date and amount columns were not found: choose them")
	ErrManyRows   = errors.New("the file has too many lines (20000 at most)")
	errNotParsed  = errors.New("not parsed")
	ofxTrnRe      = regexp.MustCompile(`(?i)<STMTTRN>`)
	ofxEndRe      = regexp.MustCompile(`(?i)</STMTTRN>|</BANKTRANLIST>|</CCSTMTRS>|</STMTRS>`)
	ofxTagRe      = regexp.MustCompile(`(?i)<([A-Z0-9.]+)>([^<]*)`)
	dateNumRe     = regexp.MustCompile(`^(\d{1,4})[/.\-](\d{1,2})[/.\-](\d{1,4})$`)
	isoCompactRe  = regexp.MustCompile(`^(\d{4})(\d{2})(\d{2})`)
	amountCleanRe = regexp.MustCompile(`^[0-9.,']+$`)
)

// decodeText turns the bytes of a statement into text: UTF-8 (with or
// without BOM), UTF-16 with BOM, or Windows-1252 (the usual encoding of the
// French banks' CSV).
func decodeText(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		data = data[3:]
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}), bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		if out, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(data); err == nil {
			return string(out)
		}
	}
	if utf8.Valid(data) {
		return string(data)
	}
	out, err := charmap.Windows1252.NewDecoder().Bytes(data)
	if err != nil {
		return strings.ToValidUTF8(string(data), " ")
	}
	return string(out)
}

// Parse reads a statement. m forces the CSV columns (nil: found from the file).
func Parse(data []byte, m *Mapping) (*Parsed, error) {
	if len(data) > MaxImportBytes {
		return nil, ErrFileSize
	}
	text := decodeText(data)
	head := strings.TrimSpace(text)
	if len(head) > 2048 {
		head = head[:2048]
	}
	up := strings.ToUpper(head)
	var p *Parsed
	var err error
	switch {
	case strings.HasPrefix(up, "OFXHEADER") || strings.Contains(up, "<OFX>") || (strings.HasPrefix(up, "<?XML") && strings.Contains(up, "OFX")):
		p, err = parseOFX(text)
	case strings.HasPrefix(up, "!TYPE") || strings.HasPrefix(up, "!ACCOUNT") || strings.HasPrefix(up, "!OPTION"):
		p, err = parseQIF(text)
	default:
		p, err = parseCSV(text, m)
	}
	if err != nil {
		return p, err
	}
	if len(p.Rows) == 0 {
		return p, ErrEmptyFile
	}
	return p, nil
}

/* ---------- amounts and dates ---------- */

// ParseAmount reads an amount as banks write it ("-1 234,56", "1,234.56",
// "12,50 €", "(12.50)", "12.50-") into cents.
func ParseAmount(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	s = strings.NewReplacer(" ", "", " ", "", " ", "", "€", "", "−", "-", "EUR", "", "eur", "").Replace(s)
	if s == "" {
		return 0, false
	}
	neg := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		neg, s = true, s[1:len(s)-1]
	}
	if strings.HasPrefix(s, "-") {
		neg, s = !neg, s[1:]
	} else if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	if strings.HasSuffix(s, "-") {
		neg, s = !neg, s[:len(s)-1]
	}
	if s == "" || !amountCleanRe.MatchString(s) || strings.IndexFunc(s, func(r rune) bool { return r >= '0' && r <= '9' }) < 0 {
		return 0, false
	}
	s = strings.ReplaceAll(s, "'", "")
	comma, dot := strings.LastIndex(s, ","), strings.LastIndex(s, ".")
	var intPart, frac string
	switch {
	case comma >= 0 && dot >= 0:
		dec := max(comma, dot)
		intPart, frac = s[:dec], s[dec+1:]
		intPart = strings.NewReplacer(",", "", ".", "").Replace(intPart)
	case comma >= 0 && strings.Count(s, ",") == 1:
		intPart, frac = s[:comma], s[comma+1:]
	case dot >= 0 && strings.Count(s, ".") == 1:
		intPart, frac = s[:dot], s[dot+1:]
	default:
		intPart = strings.NewReplacer(",", "", ".", "").Replace(s)
	}
	if strings.ContainsAny(frac, ".,") {
		return 0, false
	}
	if intPart == "" {
		intPart = "0"
	}
	if len(intPart) > 13 {
		return 0, false
	}
	units, err := strconv.ParseInt(intPart, 10, 64)
	if err != nil {
		return 0, false
	}
	frac += "000"
	cents, _ := strconv.ParseInt(frac[:2], 10, 64)
	if frac[2] >= '5' {
		cents++
	}
	v := units*100 + cents
	if neg {
		v = -v
	}
	return v, true
}

func validYMD(y, m, d int) (string, bool) {
	if y < 100 {
		y += 2000
		if y > time.Now().Year()+20 {
			y -= 100
		}
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if t.Year() != y || int(t.Month()) != m || t.Day() != d || y < 1970 || y > 2200 {
		return "", false
	}
	return t.Format("2006-01-02"), true
}

// ParseDate reads a date: 31/12/2026, 31.12.26, 2026-12-31, 20261231…
// dayFirst chooses between 03/04 = 3 April (French) and 4 March.
func ParseDate(s string, dayFirst bool) (string, bool) {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, " T"); i > 0 {
		s = s[:i]
	}
	if m := isoCompactRe.FindStringSubmatch(s); m != nil && len(s) >= 8 && !strings.ContainsAny(s[:8], "/.-") {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		return validYMD(y, mo, d)
	}
	m := dateNumRe.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	c, _ := strconv.Atoi(m[3])
	if len(m[1]) == 4 {
		return validYMD(a, b, c)
	}
	if len(m[3]) == 3 {
		return "", false
	}
	if dayFirst {
		return validYMD(c, b, a)
	}
	return validYMD(c, a, b)
}

// guessDayFirst looks at dates written a/b/c: a part above 12 tells the
// order; French (day first) otherwise.
func guessDayFirst(dates []string) bool {
	for _, s := range dates {
		s = strings.TrimSpace(s)
		if i := strings.IndexAny(s, " T"); i > 0 {
			s = s[:i]
		}
		m := dateNumRe.FindStringSubmatch(s)
		if m == nil || len(m[1]) == 4 {
			continue
		}
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[2])
		if a > 12 && b <= 12 {
			return true
		}
		if b > 12 && a <= 12 {
			return false
		}
	}
	return true
}

func cleanLabel(s string) string {
	l := cleanLine(s, MaxLabel)
	if l == "" {
		return "?"
	}
	return l
}

/* ---------- CSV ---------- */

func readCSV(text string, sep rune, limit int) [][]string {
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = sep
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	r.ReuseRecord = false
	var out [][]string
	for len(out) < limit {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		var pe *csv.ParseError
		if err != nil && !errors.As(err, &pe) {
			break
		}
		if err != nil {
			continue
		}
		empty := true
		for i := range rec {
			rec[i] = strings.TrimSpace(rec[i])
			if rec[i] != "" {
				empty = false
			}
		}
		if !empty {
			out = append(out, rec)
		}
	}
	return out
}

// guessSeparator picks the separator that splits most of the first lines
// into the same number (2 or more) of columns.
func guessSeparator(text string) rune {
	best, bestScore := ';', -1
	for _, sep := range []rune{';', ',', '\t', '|'} {
		recs := readCSV(text, sep, 60)
		counts := map[int]int{}
		for _, r := range recs {
			if len(r) >= 2 {
				counts[len(r)]++
			}
		}
		score := 0
		for n, c := range counts {
			if n >= 3 {
				c = c*2 + 1
			}
			score = max(score, c)
		}
		if score > bestScore {
			best, bestScore = sep, score
		}
	}
	return best
}

func findCol(cells []string, used map[int]bool, want ...func(string) bool) int {
	for _, w := range want {
		for i, c := range cells {
			if !used[i] && w(c) {
				return i
			}
		}
	}
	return -1
}

func has(words ...string) func(string) bool {
	return func(c string) bool {
		for _, w := range words {
			if !strings.Contains(c, w) {
				return false
			}
		}
		return true
	}
}

// headerMapping reads the column names of a header line (folded).
func headerMapping(cells []string) (Mapping, bool) {
	f := make([]string, len(cells))
	for i, c := range cells {
		f[i] = Fold(c)
	}
	m := Mapping{Date: -1, Label: -1, Amount: -1, Debit: -1, Credit: -1}
	used := map[int]bool{}
	notValue := func(c string) bool {
		return strings.Contains(c, "date") && !strings.Contains(c, "valeur") && !strings.Contains(c, "value")
	}
	m.Date = findCol(f, used, has("date", "oper"), func(c string) bool { return c == "date" || c == "dateop" || c == "date op" }, notValue, has("date"), has("datum"))
	if m.Date < 0 {
		return m, false
	}
	used[m.Date] = true
	m.Debit = findCol(f, used, has("debit"))
	if m.Debit >= 0 {
		used[m.Debit] = true
	}
	m.Credit = findCol(f, used, has("credit"))
	if m.Credit >= 0 {
		used[m.Credit] = true
	}
	m.Amount = findCol(f, used, func(c string) bool {
		return (strings.Contains(c, "montant") || strings.Contains(c, "amount") || strings.Contains(c, "somme") || strings.Contains(c, "betrag")) && !strings.Contains(c, "devise")
	})
	if m.Amount >= 0 {
		used[m.Amount] = true
	}
	if m.Amount < 0 && m.Debit < 0 && m.Credit < 0 {
		return m, false
	}
	m.Label = findCol(f, used, has("libelle", "operation"), has("libelle"), has("label"), has("description"), has("intitule"),
		has("detail"), has("nature"), has("beneficiaire"), has("payee"), has("memo"), has("operation"))
	return m, true
}

// guessColumns finds the columns of a file without header line from its
// values: the dates, the first amounts, the longest texts.
func guessColumns(recs [][]string) (Mapping, bool) {
	m := Mapping{Header: -1, Date: -1, Label: -1, Amount: -1, Debit: -1, Credit: -1}
	n := 0
	for _, r := range recs {
		n = max(n, len(r))
	}
	sample := recs[:min(len(recs), 40)]
	dates, amounts, length := make([]int, n), make([]int, n), make([]int, n)
	for _, r := range sample {
		for i, c := range r {
			if _, ok := ParseDate(c, true); ok {
				dates[i]++
			} else if _, ok := ParseDate(c, false); ok {
				dates[i]++
			} else if _, ok := ParseAmount(c); ok {
				amounts[i]++
			} else {
				length[i] += utf8.RuneCountInString(c)
			}
		}
	}
	need := max(1, len(sample)*6/10)
	for i := range n {
		if dates[i] >= need && (m.Date < 0 || dates[i] > dates[m.Date]) {
			m.Date = i
		}
	}
	for i := range n {
		if i != m.Date && amounts[i] >= need && m.Amount < 0 {
			m.Amount = i
		}
	}
	for i := range n {
		if i != m.Date && i != m.Amount && length[i] > 0 && (m.Label < 0 || length[i] > length[m.Label]) {
			m.Label = i
		}
	}
	return m, m.Date >= 0 && m.Amount >= 0
}

func cell(r []string, i int) string {
	if i < 0 || i >= len(r) {
		return ""
	}
	return r[i]
}

func parseCSV(text string, given *Mapping) (*Parsed, error) {
	sep := guessSeparator(text)
	recs := readCSV(text, sep, MaxImportRows+200)
	if len(recs) > MaxImportRows+100 {
		return nil, ErrManyRows
	}
	p := &Parsed{Format: "csv"}
	var m Mapping
	found := false
	if given != nil {
		m, found = *given, true
		if m.Header < -1 || m.Header >= len(recs) {
			m.Header = -1
		}
		for _, c := range []*int{&m.Date, &m.Label, &m.Amount, &m.Debit, &m.Credit} {
			if *c < -1 || *c > 200 {
				*c = -1
			}
		}
	} else {
		for i, r := range recs[:min(len(recs), 40)] {
			if hm, ok := headerMapping(r); ok {
				m, found = hm, true
				m.Header = i
				break
			}
		}
		if !found {
			m, found = guessColumns(recs)
		}
	}
	width := 0
	for _, r := range recs[:min(len(recs), 60)] {
		width = max(width, len(r))
	}
	if m.Header >= 0 && m.Header < len(recs) {
		for i := range width {
			name := cleanLine(cell(recs[m.Header], i), 40)
			if name == "" {
				name = strconv.Itoa(i + 1)
			}
			p.Columns = append(p.Columns, name)
		}
	} else {
		for i := range width {
			p.Columns = append(p.Columns, strconv.Itoa(i+1))
		}
	}
	p.Mapping = &m
	for _, r := range recs[max(m.Header+1, 0):min(len(recs), max(m.Header+1, 0)+6)] {
		line := make([]string, len(r))
		for i, c := range r {
			line[i] = cleanLine(c, 60)
		}
		p.Lines = append(p.Lines, line)
	}
	if !found || m.Date < 0 || (m.Amount < 0 && m.Debit < 0 && m.Credit < 0) {
		return p, ErrNoColumns
	}
	if given == nil {
		var ds []string
		for _, r := range recs[m.Header+1:] {
			ds = append(ds, cell(r, m.Date))
		}
		m.DayFirst = guessDayFirst(ds)
	}
	for _, r := range recs[m.Header+1:] {
		d, ok := ParseDate(cell(r, m.Date), m.DayFirst)
		if !ok {
			p.Ignored++
			continue
		}
		var amount int64
		if m.Amount >= 0 {
			a, ok := ParseAmount(cell(r, m.Amount))
			if !ok {
				p.Ignored++
				continue
			}
			amount = a
		} else {
			deb, okD := ParseAmount(cell(r, m.Debit))
			cred, okC := ParseAmount(cell(r, m.Credit))
			if !okD && !okC {
				p.Ignored++
				continue
			}
			amount = abs(cred) - abs(deb)
		}
		if amount > MaxAmount || amount < -MaxAmount {
			p.Ignored++
			continue
		}
		p.Rows = append(p.Rows, Row{Date: d, Amount: amount, Label: cleanLabel(cell(r, m.Label))})
	}
	return p, nil
}

func abs(a int64) int64 {
	if a < 0 {
		return -a
	}
	return a
}

/* ---------- OFX ---------- */

func parseOFX(text string) (*Parsed, error) {
	p := &Parsed{Format: "ofx"}
	locs := ofxTrnRe.FindAllStringIndex(text, MaxImportRows+2)
	if len(locs) > MaxImportRows {
		return nil, ErrManyRows
	}
	for i, l := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		seg := text[l[1]:end]
		if e := ofxEndRe.FindStringIndex(seg); e != nil {
			seg = seg[:e[0]]
		}
		tags := map[string]string{}
		for _, t := range ofxTagRe.FindAllStringSubmatch(seg, 64) {
			k := strings.ToUpper(t[1])
			if _, dup := tags[k]; !dup {
				tags[k] = strings.TrimSpace(html.UnescapeString(t[2]))
			}
		}
		d, ok := ParseDate(tags["DTPOSTED"], true)
		if !ok {
			d, ok = ParseDate(tags["DTUSER"], true)
		}
		a, okA := ParseAmount(tags["TRNAMT"])
		if !ok || !okA || a > MaxAmount || a < -MaxAmount {
			p.Ignored++
			continue
		}
		label := cleanLine(tags["NAME"], MaxLabel)
		if memo := cleanLine(tags["MEMO"], MaxLabel); memo != "" && !strings.Contains(Fold(label), Fold(memo)) {
			if label == "" || strings.Contains(Fold(memo), Fold(label)) {
				label = memo
			} else {
				label = cleanLine(label+" "+memo, MaxLabel)
			}
		}
		p.Rows = append(p.Rows, Row{Date: d, Amount: a, Label: cleanLabel(label), FitID: cleanLine(tags["FITID"], 64)})
	}
	return p, nil
}

/* ---------- QIF ---------- */

func parseQIF(text string) (*Parsed, error) {
	p := &Parsed{Format: "qif"}
	type rec struct{ date, amount, payee, memo string }
	var recs []rec
	cur := rec{}
	flush := func() {
		if cur != (rec{}) {
			recs = append(recs, cur)
		}
		cur = rec{}
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "!") {
			continue
		}
		if line[0] == '^' {
			flush()
			if len(recs) > MaxImportRows {
				return nil, ErrManyRows
			}
			continue
		}
		v := line[1:]
		switch line[0] {
		case 'D':
			// 31/12'26, 12/31' 6: the apostrophe separates a short year.
			cur.date = strings.ReplaceAll(strings.ReplaceAll(v, "'", "/"), " ", "")
		case 'T', 'U':
			cur.amount = v
		case 'P':
			cur.payee = v
		case 'M':
			cur.memo = v
		}
	}
	flush()
	var ds []string
	for _, r := range recs {
		ds = append(ds, r.date)
	}
	dayFirst := guessDayFirst(ds)
	for _, r := range recs {
		d, ok := ParseDate(r.date, dayFirst)
		a, okA := ParseAmount(r.amount)
		if !ok || !okA || a > MaxAmount || a < -MaxAmount {
			p.Ignored++
			continue
		}
		label := r.payee
		if label == "" {
			label = r.memo
		}
		p.Rows = append(p.Rows, Row{Date: d, Amount: a, Label: cleanLabel(label)})
	}
	return p, nil
}

/* ---------- into the budget ---------- */

func txKey(date string, amount int64, label string) string {
	return date + "|" + strconv.FormatInt(amount, 10) + "|" + Fold(label)
}

// Fresh splits the rows of a statement into those not in the account yet
// and the number already there: by the bank's id when it gives one, else by
// date, amount and label — two identical coffees on the same day in the
// file stay two, but importing the same file again adds nothing.
func (b *Book) Fresh(account string, rows []Row) ([]Row, int) {
	have := map[string]int{}
	fit := map[string]bool{}
	for i := range b.Tx {
		t := &b.Tx[i]
		if t.Account != account {
			continue
		}
		have[txKey(t.Date, t.Amount, t.Label)]++
		if t.FitID != "" {
			fit[t.FitID] = true
		}
	}
	seen := map[string]int{}
	var out []Row
	dup := 0
	for _, r := range rows {
		if r.FitID != "" && fit[r.FitID] {
			dup++
			continue
		}
		k := txKey(r.Date, r.Amount, r.Label)
		seen[k]++
		if seen[k] <= have[k] {
			dup++
			continue
		}
		if r.FitID != "" {
			fit[r.FitID] = true
		}
		out = append(out, r)
	}
	return out, dup
}

// AddRows adds the new rows of a statement to an account, classified by the
// rules, as one import that can be undone.
func (b *Book) AddRows(account, name, format, by string, at time.Time, rows []Row) (Import, int, error) {
	if b.Account(account) == nil {
		return Import{}, 0, invalid("unknown account")
	}
	fresh, dup := b.Fresh(account, rows)
	if len(b.Tx)+len(fresh) > MaxTx {
		return Import{}, 0, invalid("too many transactions in this budget (%d at most)", MaxTx)
	}
	im := Import{ID: newID(10), Account: account, Name: cleanLine(name, 120), Format: format, At: at, By: by, Added: len(fresh), Skipped: dup}
	if im.Name == "" {
		im.Name = "statement"
	}
	classified := 0
	for _, r := range fresh {
		t := Tx{ID: newID(12), Account: account, Date: r.Date, Amount: r.Amount, Label: r.Label, FitID: r.FitID, Import: im.ID}
		if c := b.Classify(t.Label, t.Amount); c != "" {
			t.Category, t.Auto = c, true
			classified++
		}
		b.Tx = append(b.Tx, t)
	}
	if len(fresh) > 0 {
		b.Imports = append(b.Imports, im)
		if len(b.Imports) > MaxImports {
			b.Imports = b.Imports[len(b.Imports)-MaxImports:]
		}
	}
	return im, classified, nil
}
