package budget

import (
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Fold is a text as the rules compare it: lower case, without accents,
// words separated by one space ("Prlv SEPA EDF-Clients" → "prlv sepa edf clients").
func Fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		out = s
	}
	out = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, out)
	return strings.Join(strings.Fields(out), " ")
}

// matchFolded: the folded label holds the folded text at the start of a
// word ("edf" finds "prlv edf clients", "mcdo" finds "mcdonalds", but
// "sfr" does not find "transfrontalier").
func matchFolded(label, text string) bool {
	if text == "" {
		return false
	}
	return strings.Contains(" "+label, " "+text)
}

// Matches: the rule applies to a transaction of this label and amount.
func (r *Rule) Matches(label string, amount int64) bool {
	if (r.Sign < 0 && amount >= 0) || (r.Sign > 0 && amount <= 0) {
		return false
	}
	return matchFolded(Fold(label), Fold(r.Match))
}

// Classify returns the category the first matching rule gives ("" when none).
func (b *Book) Classify(label string, amount int64) string {
	f := Fold(label)
	for i := range b.Rules {
		r := &b.Rules[i]
		if (r.Sign < 0 && amount >= 0) || (r.Sign > 0 && amount <= 0) {
			continue
		}
		if matchFolded(f, Fold(r.Match)) && b.Category(r.Category) != nil {
			return r.Category
		}
	}
	return ""
}

// ApplyRules classifies the transactions not classified yet, and those the
// rules classified (all: their category may change); categories chosen by
// someone stay. It returns the number of transactions changed.
func (b *Book) ApplyRules() int {
	n := 0
	for i := range b.Tx {
		t := &b.Tx[i]
		if t.Category != "" && !t.Auto {
			continue
		}
		c := b.Classify(t.Label, t.Amount)
		if c == t.Category {
			continue
		}
		if c == "" && t.Category != "" {
			// A rule removed: the transaction is to classify again.
			t.Category, t.Auto = "", false
			n++
			continue
		}
		t.Category, t.Auto = c, c != ""
		n++
	}
	return n
}

// defaultCategory is a usual category with the bank label words of French
// statements that recognise it.
type defaultCategory struct {
	key, name, color string
	income           bool
	sign             int
	match            []string
}

var defaults = []defaultCategory{
	{"groceries", "Groceries", "#16a34a", false, -1, []string{"carrefour", "leclerc", "auchan", "lidl", "intermarche", "super u", "hyper u", "magasins u", "monoprix", "franprix", "aldi", "casino", "netto", "biocoop", "grand frais", "picard", "boulangerie", "cora"}},
	{"housing", "Housing", "#7c3aed", false, -1, []string{"loyer", "foncia", "nexity", "syndic", "echeance pret", "credit immo"}},
	{"energy", "Energy and water", "#f59e0b", false, -1, []string{"edf", "engie", "totalenergies electricite", "ekwateur", "enercoop", "veolia", "suez", "saur", "eau de"}},
	{"telecom", "Phone and internet", "#0ea5e9", false, -1, []string{"free mobile", "free telecom", "freebox", "orange", "sosh", "sfr", "red by sfr", "bouygues telecom", "b and you"}},
	{"transport", "Transport and car", "#2563eb", false, -1, []string{"sncf", "ratp", "navigo", "total", "esso", "shell", "avia", "station", "carburant", "peage", "autoroute", "aprr", "sanef", "vinci autoroutes", "blablacar", "uber", "parking", "indigo"}},
	{"health", "Health", "#e11d48", false, 0, []string{"pharmacie", "pharma", "docteur", "medecin", "doctolib", "dentiste", "kine", "opticien", "laboratoire", "mutuelle", "cpam", "ameli", "hopital", "clinique"}},
	{"restaurants", "Restaurants and takeaway", "#ea580c", false, -1, []string{"restaurant", "resto", "brasserie", "cafe", "mcdo", "mc donald", "burger king", "kfc", "quick", "deliveroo", "uber eats", "just eat", "pizza", "sushi"}},
	{"leisure", "Leisure and subscriptions", "#db2777", false, -1, []string{"netflix", "spotify", "deezer", "disney", "canal", "prime video", "apple com", "google", "steam", "playstation", "cinema", "pathe", "ugc", "theatre", "musee"}},
	{"shopping", "Shopping and home", "#9333ea", false, -1, []string{"amazon", "amzn", "fnac", "darty", "boulanger", "decathlon", "ikea", "leroy merlin", "castorama", "brico", "zara", "h m", "kiabi", "cdiscount", "gifi"}},
	{"insurance", "Insurance and bank fees", "#475569", false, -1, []string{"assurance", "maif", "macif", "matmut", "maaf", "axa", "gmf", "allianz", "groupama", "cotisation", "frais", "agios", "commission", "abonnement carte"}},
	{"children", "Children and school", "#14b8a6", false, -1, []string{"cantine", "creche", "ecole", "college", "lycee", "periscolaire", "centre de loisirs", "pajemploi", "nounou"}},
	{"taxes", "Taxes", "#b45309", false, -1, []string{"dgfip", "impot", "tresor public", "taxe", "amendes"}},
	{"cash", "Cash withdrawals", "#64748b", false, -1, []string{"retrait dab", "retrait", "dab", "withdrawal"}},
	{"savings", "Savings", "#0d9488", false, 0, []string{"livret", "ldds", "epargne", "assurance vie"}},
	{"income", "Salary and income", "#059669", true, 1, []string{"salaire", "paie", "remuneration", "france travail", "pole emploi", "caf", "allocation", "pension", "retraite", "carsat", "agirc", "remboursement"}},
	{"other", "Other", "#94a3b8", false, 0, nil},
}

// DefaultKeys lists the keys of the usual categories (their names are
// translated by the interface).
func DefaultKeys() []string {
	out := make([]string, len(defaults))
	for i, d := range defaults {
		out[i] = d.key
	}
	return out
}

// DefaultCategories returns the usual categories (named from names, by
// key; English otherwise) and the rules that recognise them in French bank
// labels. The longest texts come first: "uber eats" before "uber".
func DefaultCategories(names map[string]string) ([]Category, []Rule) {
	cats := []Category{}
	rules := []Rule{}
	for _, d := range defaults {
		n := cleanLine(names[d.key], MaxName)
		if n == "" {
			n = d.name
		}
		c := Category{ID: newID(10), Name: n, Color: d.color, Income: d.income, Key: d.key}
		cats = append(cats, c)
		for _, m := range d.match {
			rules = append(rules, Rule{ID: newID(10), Match: m, Category: c.ID, Sign: d.sign, Default: true})
		}
	}
	sort.SliceStable(rules, func(i, j int) bool { return len(Fold(rules[i].Match)) > len(Fold(rules[j].Match)) })
	return cats, rules
}
