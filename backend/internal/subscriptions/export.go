package subscriptions

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"time"
)

// FormatDate writes a YYYY-MM-DD day the way lang writes dates.
func FormatDate(day, lang string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	switch lang {
	case "fr", "es", "it", "pt":
		return t.Format("02/01/2006")
	case "de":
		return t.Format("02.01.2006")
	case "nl":
		return t.Format("02-01-2006")
	}
	return day
}

var currencySymbols = map[string]string{"EUR": "€", "USD": "$", "GBP": "£", "JPY": "¥", "CHF": "CHF", "CAD": "CA$", "CNY": "CN¥"}

// FormatMoney writes an amount in cents the way lang writes it.
func FormatMoney(cents int64, cur, lang string) string {
	if cur == "" {
		cur = "EUR"
	}
	neg := cents < 0
	if neg {
		cents = -cents
	}
	units := strconv.FormatInt(cents/100, 10)
	frac := cents % 100
	sep, dec := ",", "."
	switch lang {
	case "fr":
		sep, dec = " ", ","
	case "de", "es", "it", "pt", "nl":
		sep, dec = ".", ","
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i, c := range units {
		if i > 0 && (len(units)-i)%3 == 0 {
			b.WriteString(sep)
		}
		b.WriteRune(c)
	}
	num := b.String() + dec + strconv.FormatInt(100+frac, 10)[1:]
	sym, ok := currencySymbols[cur]
	if !ok {
		sym = cur
	}
	switch lang {
	case "en", "zh", "":
		if len(sym) > 1 && sym == cur {
			return cur + " " + num
		}
		return sym + num
	}
	return num + " " + sym
}

// decimal writes cents as a plain number with a dot (for spreadsheets).
func decimal(cents int64) string {
	return strconv.FormatInt(cents/100, 10) + "." + strconv.FormatInt(100+cents%100, 10)[1:]
}

// cell keeps a spreadsheet from reading a text as a formula.
func cell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

// PeriodLabels and CategoryLabels are the English names of the periods and
// categories (server texts: the export translates them).
var PeriodLabels = map[string]string{Week: "Every week", Month: "Every month", Quarter: "Every three months", Half: "Every six months", Year: "Every year"}

var CategoryLabels = map[string]string{
	"video": "Video streaming", "music": "Music", "phone": "Mobile phone", "internet": "Internet and TV", "energy": "Energy and water",
	"insurance": "Insurance", "bank": "Bank", "news": "News and magazines", "software": "Software and cloud", "games": "Games",
	"sport": "Sport and leisure", "transport": "Transport", "other": "Other",
}

// WriteCSV writes the subscriptions as a spreadsheet (UTF-8 with a BOM for
// the spreadsheet programs); t translates the labels.
func WriteCSV(w io.Writer, list []Sub, today time.Time, t func(string) string) error {
	if t == nil {
		t = func(s string) string { return s }
	}
	if _, err := io.WriteString(w, "\ufeff"); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	head := []string{"Name", "Category", "Price", "Currency", "Paid", "Per month", "Per year", "Next renewal", "End of the commitment", "Cancelled, ends on", "Paid with", "Owner", "Web address", "Notes"}
	for i, h := range head {
		head[i] = t(h)
	}
	if err := cw.Write(head); err != nil {
		return err
	}
	for i := range list {
		s := &list[i]
		cat := ""
		if l, ok := CategoryLabels[s.Category]; ok {
			cat = t(l)
		}
		cur := s.Currency
		if cur == "" {
			cur = "EUR"
		}
		row := []string{s.Name, cat, decimal(s.Price), cur, t(PeriodLabels[s.Period]), decimal(s.Monthly()), decimal(s.Yearly()),
			s.NextRenewal(today), s.CommitmentEnd, s.Ends, s.PaidWith, s.Owner, s.URL, s.Notes}
		for j, v := range row {
			row[j] = cell(v)
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
