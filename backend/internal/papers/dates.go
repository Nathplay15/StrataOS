package papers

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Found is a date read in the text of a paper, with what the words before
// it say it is: "expiry" (end of validity), "due" (to pay or answer by),
// "issued" (date of the paper) or "" (no clue).
type Found struct {
	Kind string `json:"kind"`
	Date string `json:"date"` // YYYY-MM-DD
}

var months = map[string]int{
	// French, English, then the other languages of the interface (folded).
	"janvier": 1, "janv": 1, "fevrier": 2, "fevr": 2, "fev": 2, "mars": 3, "avril": 4, "avr": 4, "mai": 5, "juin": 6,
	"juillet": 7, "juil": 7, "aout": 8, "septembre": 9, "sept": 9, "octobre": 10, "novembre": 11, "decembre": 12,
	"january": 1, "jan": 1, "february": 2, "feb": 2, "march": 3, "mar": 3, "april": 4, "apr": 4, "may": 5, "june": 6,
	"jun": 6, "july": 7, "jul": 7, "august": 8, "aug": 8, "september": 9, "sep": 9, "october": 10, "oct": 10,
	"november": 11, "nov": 11, "december": 12, "dec": 12,
	"januar": 1, "februar": 2, "marz": 3, "juni": 6, "juli": 7, "oktober": 10, "dezember": 12,
	"enero": 1, "febrero": 2, "marzo": 3, "abril": 4, "mayo": 5, "junio": 6, "julio": 7, "agosto": 8, "septiembre": 9,
	"octubre": 10, "noviembre": 11, "diciembre": 12,
	"gennaio": 1, "febbraio": 2, "aprile": 4, "maggio": 5, "giugno": 6, "luglio": 7, "settembre": 9, "ottobre": 10,
	"dicembre": 12, "januari": 1, "februari": 2, "maart": 3, "mei": 5, "augustus": 8,
	"janeiro": 1, "fevereiro": 2, "marco": 3, "maio": 5, "junho": 6, "julho": 7, "setembro": 9, "outubro": 10,
	"dezembro": 12,
}

var (
	monthAlt  = monthPattern()
	numDateRe = regexp.MustCompile(`\b(\d{1,2})[/.\-](\d{1,2})[/.\-](\d{4}|\d{2})\b`)
	isoDateRe = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})\b`)
	// "12 mars 2027", "1er avril 2027", "12 MAR 2030", "12 mar/mar 2030" (passports).
	dmyRe = regexp.MustCompile(`\b(\d{1,2})(?:er|st|nd|rd|th)?\.?\s+(` + monthAlt + `)\.?(?:\s*/\s*[a-z]{3,4}\.?)?\s+(\d{4})\b`)
	// "March 12, 2027".
	mdyRe = regexp.MustCompile(`\b(` + monthAlt + `)\.?\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(\d{4})\b`)
)

func monthPattern() string {
	names := make([]string, 0, len(months))
	for m := range months {
		names = append(names, regexp.QuoteMeta(m))
	}
	// Longest first: "septembre" before "sept".
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })
	return strings.Join(names, "|")
}

// The words before a date that say what it is (folded).
var kindWords = []struct {
	kind  string
	words []string
}{
	{"expiry", []string{"expir", "valable jusqu", "valide jusqu", "valid until", "valid thru", "valid to", "date de fin",
		"fin de validite", "date of expiry", "gultig bis", "caducidad", "scadenza", "geldig tot", "valido ate", "valable au",
		"fin de contrat", "fin du contrat", "date d'echeance du contrat", "renouvellement", "renewal", "end date"}},
	{"due", []string{"a payer avant", "a payer le", "a regler avant", "payable avant", "payable le", "date limite",
		"date d'echeance", "echeance", "due date", "due on", "due by", "pay by", "payment due", "zahlbar bis", "faellig",
		"vencimiento", "da pagare entro", "te betalen voor", "avant le", "prelevement le", "preleve le", "sera preleve"}},
	{"issued", []string{"delivre", "date de delivrance", "emis le", "emise le", "date d'emission", "issued", "date of issue",
		"fait le", "fait a", "facture du", "en date du", "invoice of", "date de la facture", "date facture", "invoice date", "date du document", "le :", "date :",
		"ausgestellt", "expedido", "rilasciato", "afgegeven"}},
}

// ExtractDates lists the dates of a text in order, each with its kind.
func ExtractDates(text string) []Found {
	s := Fold(text)
	if len(s) > 256<<10 {
		s = s[:256<<10]
	}
	type hit struct {
		at   int
		date string
	}
	var hits []hit
	add := func(at, y, m, d int) {
		if y < 100 {
			y += 2000
			if y > time.Now().Year()+30 {
				y -= 100
			}
		}
		if y < 1900 || y > 2100 || m < 1 || m > 12 || d < 1 || d > 31 {
			return
		}
		t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
		if t.Day() != d { // 31/02
			return
		}
		hits = append(hits, hit{at, t.Format("2006-01-02")})
	}
	atoi := func(x string) int { n, _ := strconv.Atoi(x); return n }
	for _, m := range isoDateRe.FindAllStringSubmatchIndex(s, 200) {
		add(m[0], atoi(s[m[2]:m[3]]), atoi(s[m[4]:m[5]]), atoi(s[m[6]:m[7]]))
	}
	for _, m := range numDateRe.FindAllStringSubmatchIndex(s, 200) {
		a, b, y := atoi(s[m[2]:m[3]]), atoi(s[m[4]:m[5]]), atoi(s[m[6]:m[7]])
		// Day first (Europe); month first only when the day cannot be one.
		if a <= 12 && b > 12 {
			a, b = b, a
		}
		add(m[0], y, b, a)
	}
	for _, m := range dmyRe.FindAllStringSubmatchIndex(s, 200) {
		add(m[0], atoi(s[m[6]:m[7]]), months[s[m[4]:m[5]]], atoi(s[m[2]:m[3]]))
	}
	for _, m := range mdyRe.FindAllStringSubmatchIndex(s, 200) {
		add(m[0], atoi(s[m[6]:m[7]]), months[s[m[2]:m[3]]], atoi(s[m[4]:m[5]]))
	}
	slices.SortFunc(hits, func(a, b hit) int { return a.at - b.at })
	out := []Found{}
	last := -1
	for _, h := range hits {
		if h.at == last { // two patterns on the same date
			continue
		}
		last = h.at
		out = append(out, Found{Kind: kindBefore(s, h.at), Date: h.date})
		if len(out) >= 100 {
			break
		}
	}
	return out
}

// kindBefore reads the words just before a date (on its line, or the end of
// the line above: labels often sit over their value).
func kindBefore(s string, at int) string {
	start := max(0, at-60)
	ctx := s[start:at]
	if i := strings.LastIndex(ctx, "\n"); i >= 0 && len(strings.TrimSpace(ctx[i+1:])) > 3 {
		ctx = ctx[i+1:]
	}
	best, bestAt := "", -1
	for _, k := range kindWords {
		for _, w := range k.words {
			if i := strings.LastIndex(ctx, w); i > bestAt {
				best, bestAt = k.kind, i
			}
		}
	}
	// "valable du 01/01/2027 au 31/12/2027": the second date ends it.
	if bestAt < 0 || best == "issued" {
		tail := strings.TrimSpace(ctx)
		wide := s[max(0, at-120):at]
		if (strings.HasSuffix(tail, " au") || strings.HasSuffix(tail, " to") || strings.HasSuffix(tail, " until") ||
			strings.HasSuffix(tail, " jusqu'au")) && (strings.Contains(wide, "valab") || strings.Contains(wide, "valid") ||
			strings.Contains(wide, "period") || strings.Contains(wide, "couvert") || strings.Contains(wide, "du ")) {
			return "expiry"
		}
	}
	return best
}

// Suggest picks the dates to keep for a paper of a category: its end of
// validity, the day it must be paid or answered by, and its own date.
func Suggest(category string, found []Found, today time.Time) (expiry, due, issued string) {
	now := today.Format("2006-01-02")
	var plain []string
	for _, f := range found {
		switch f.Kind {
		case "expiry":
			if f.Date > expiry {
				expiry = f.Date
			}
		case "due":
			if due == "" {
				due = f.Date
			}
		case "issued":
			if issued == "" {
				issued = f.Date
			}
		default:
			plain = append(plain, f.Date)
		}
	}
	// An identity paper prints its birth, issue and expiry dates: the
	// latest is the end of validity.
	if expiry == "" && category == "id" {
		for _, d := range plain {
			if d > now && d > expiry {
				expiry = d
			}
		}
	}
	if issued == "" && len(plain) > 0 && category != "id" && plain[0] <= now {
		issued = plain[0]
	}
	// A due date only matters on bills and taxes (a past one is history).
	if category != "bills" && category != "taxes" && category != "other" {
		due = ""
	}
	return expiry, due, issued
}
