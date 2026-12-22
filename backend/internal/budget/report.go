package budget

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// The monthly view, the months before it and the recurring expenses.

var monthRe = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// ValidMonth: YYYY-MM.
func ValidMonth(m string) bool { return monthRe.MatchString(m) }

// CatTotal is what a category adds up to in a month.
type CatTotal struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Color  string `json:"color"`
	Income bool   `json:"income"`
	// Total: the sum of its transactions (negative for spending).
	Total int64 `json:"total"`
	Limit int64 `json:"limit"`
	Count int   `json:"count"`
}

// Due is a date a recurring expense is expected in the month.
type Due struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Amount   int64  `json:"amount"`
	Date     string `json:"date"`
	Category string `json:"category,omitempty"`
	// Paid: a transaction of the month matches it (Tx).
	Paid bool   `json:"paid"`
	Tx   string `json:"tx,omitempty"`
}

// MonthView is a month of the budget.
type MonthView struct {
	Month   string `json:"month"`
	Income  int64  `json:"income"`
	Expense int64  `json:"expense"`
	// Categories: the categories used this month or with a planned amount,
	// the largest first.
	Categories []CatTotal `json:"categories"`
	// ToClassify: transactions of the month without a category.
	ToClassify int `json:"toClassify"`
	// Tx: the transactions of the month, newest first.
	Tx  []Tx  `json:"tx"`
	Due []Due `json:"due"`
}

// Month returns a month of the budget (one account, or all when "").
func (b *Book) Month(month, account string) MonthView {
	v := MonthView{Month: month, Categories: []CatTotal{}, Tx: []Tx{}, Due: []Due{}}
	tot := map[string]*CatTotal{}
	for i := range b.Tx {
		t := b.Tx[i]
		if !strings.HasPrefix(t.Date, month+"-") || (account != "" && t.Account != account) {
			continue
		}
		v.Tx = append(v.Tx, t)
		if t.Amount > 0 {
			v.Income += t.Amount
		} else {
			v.Expense += -t.Amount
		}
		c := b.Category(t.Category)
		if c == nil {
			v.ToClassify++
			continue
		}
		ct := tot[c.ID]
		if ct == nil {
			ct = &CatTotal{ID: c.ID, Name: c.Name, Color: c.Color, Income: c.Income, Limit: c.Limit}
			tot[c.ID] = ct
		}
		ct.Total += t.Amount
		ct.Count++
	}
	for _, c := range b.Categories {
		if tot[c.ID] == nil && c.Limit > 0 {
			tot[c.ID] = &CatTotal{ID: c.ID, Name: c.Name, Color: c.Color, Income: c.Income, Limit: c.Limit}
		}
	}
	for _, ct := range tot {
		v.Categories = append(v.Categories, *ct)
	}
	sort.Slice(v.Categories, func(i, j int) bool {
		a, c := abs(v.Categories[i].Total), abs(v.Categories[j].Total)
		if a != c {
			return a > c
		}
		return v.Categories[i].Name < v.Categories[j].Name
	})
	sort.SliceStable(v.Tx, func(i, j int) bool { return v.Tx[i].Date > v.Tx[j].Date })
	v.Due = b.dues(month, account, v.Tx)
	return v
}

// MonthTotal is the money in and out of one month.
type MonthTotal struct {
	Month   string `json:"month"`
	Income  int64  `json:"income"`
	Expense int64  `json:"expense"`
}

// AddMonths moves a YYYY-MM month by n months.
func AddMonths(month string, n int) string {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return month
	}
	return t.AddDate(0, n, 0).Format("2006-01")
}

// History returns the n months up to last (included), oldest first.
func (b *Book) History(last string, n int, account string) []MonthTotal {
	out := make([]MonthTotal, n)
	idx := map[string]int{}
	for i := range n {
		m := AddMonths(last, i-n+1)
		out[i] = MonthTotal{Month: m}
		idx[m] = i
	}
	for i := range b.Tx {
		t := &b.Tx[i]
		if len(t.Date) < 7 || (account != "" && t.Account != account) {
			continue
		}
		k, ok := idx[t.Date[:7]]
		if !ok {
			continue
		}
		if t.Amount > 0 {
			out[k].Income += t.Amount
		} else {
			out[k].Expense += -t.Amount
		}
	}
	return out
}

func daysIn(y int, m time.Month) int { return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day() }

// Dates returns the dates the recurring expense is due in a month.
func (r *Recurring) Dates(month string) []string {
	start, err := time.Parse("2006-01-02", r.Start)
	if err != nil {
		return nil
	}
	first, err := time.Parse("2006-01", month)
	if err != nil {
		return nil
	}
	last := first.AddDate(0, 1, -1)
	var out []string
	if r.Every == "week" {
		k := 0
		if first.After(start) {
			k = int(first.Sub(start).Hours() / 24 / 7)
		}
		for ; ; k++ {
			d := start.AddDate(0, 0, 7*k)
			if d.After(last) {
				break
			}
			if !d.Before(first) {
				out = append(out, d.Format("2006-01-02"))
			}
		}
		return out
	}
	step := map[string]int{"month": 1, "quarter": 3, "year": 12}[r.Every]
	if step == 0 {
		return nil
	}
	diff := (first.Year()-start.Year())*12 + int(first.Month()) - int(start.Month())
	if diff < 0 || diff%step != 0 {
		return nil
	}
	// The 31st of a short month is its last day.
	day := min(start.Day(), daysIn(first.Year(), first.Month()))
	return []string{time.Date(first.Year(), first.Month(), day, 0, 0, 0, 0, time.UTC).Format("2006-01-02")}
}

// dues lists the recurring expenses of the month, with the transaction
// that paid each (its label holds the text to recognise, same sign).
func (b *Book) dues(month, account string, txs []Tx) []Due {
	out := []Due{}
	used := map[string]bool{}
	for i := range b.Recurring {
		r := &b.Recurring[i]
		if account != "" && r.Account != "" && r.Account != account {
			continue
		}
		match := Fold(r.Match)
		if match == "" {
			match = Fold(r.Label)
		}
		for _, d := range r.Dates(month) {
			due := Due{ID: r.ID, Label: r.Label, Amount: r.Amount, Date: d, Category: r.Category}
			for _, t := range txs {
				if used[t.ID] || (r.Account != "" && t.Account != r.Account) || (t.Amount < 0) != (r.Amount < 0) {
					continue
				}
				if matchFolded(Fold(t.Label), match) {
					due.Paid, due.Tx = true, t.ID
					used[t.ID] = true
					break
				}
			}
			out = append(out, due)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

// recurringKey is what stays of a bank label from one month to the next:
// its first words without numbers (dates, references).
func recurringKey(label string) string {
	var words []string
	for _, w := range strings.Fields(Fold(label)) {
		if strings.ContainsAny(w, "0123456789") || len(w) < 2 {
			continue
		}
		switch w {
		case "prlv", "prelevement", "sepa", "cb", "carte", "vir", "virement", "paiement", "par", "de", "du", "le", "la", "des", "fac", "ech":
			continue
		}
		words = append(words, w)
		if len(words) == 3 {
			break
		}
	}
	return strings.Join(words, " ")
}

// Suggest finds expenses that come back every month at about the same
// amount in the last six months (subscriptions, loans…) and are not
// recurring expenses yet.
func (b *Book) Suggest(today string) []RecurringInput {
	if len(today) < 7 {
		return nil
	}
	from := AddMonths(today[:7], -5)
	type group struct {
		months  map[string]bool
		amounts []int64
		last    Tx
	}
	groups := map[string]*group{}
	for _, t := range b.Tx {
		if t.Amount >= 0 || len(t.Date) < 7 || t.Date[:7] < from || t.Date[:7] > today[:7] {
			continue
		}
		k := recurringKey(t.Label)
		if k == "" {
			continue
		}
		g := groups[k]
		if g == nil {
			g = &group{months: map[string]bool{}}
			groups[k] = g
		}
		g.months[t.Date[:7]] = true
		g.amounts = append(g.amounts, t.Amount)
		if t.Date >= g.last.Date {
			g.last = t
		}
	}
	var out []RecurringInput
	for k, g := range groups {
		if len(g.months) < 3 || len(g.amounts) > len(g.months)+1 {
			continue
		}
		s := slices.Clone(g.amounts)
		slices.Sort(s)
		med := s[len(s)/2]
		close := 0
		for _, a := range s {
			if abs(a-med)*100 <= abs(med)*15 {
				close++
			}
		}
		if close*4 < len(s)*3 {
			continue
		}
		known := false
		for i := range b.Recurring {
			m := Fold(b.Recurring[i].Match)
			if m == "" {
				m = Fold(b.Recurring[i].Label)
			}
			if matchFolded(Fold(g.last.Label), m) || matchFolded(k, m) {
				known = true
				break
			}
		}
		if known {
			continue
		}
		next, _ := time.Parse("2006-01-02", g.last.Date)
		label := cleanLine(g.last.Label, MaxName)
		out = append(out, RecurringInput{Label: label, Amount: med, Category: g.last.Category, Account: g.last.Account,
			Every: "month", Start: next.AddDate(0, 1, 0).Format("2006-01-02"), Match: k})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Amount != out[j].Amount {
			return out[i].Amount < out[j].Amount
		}
		return out[i].Match < out[j].Match
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}
