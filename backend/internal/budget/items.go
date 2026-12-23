package budget

import (
	"regexp"
	"slices"
	"time"
)

// The changes of the parts of a budget, made inside Store.Change.

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ValidDate: a real calendar day, YYYY-MM-DD.
func ValidDate(d string) bool {
	t, err := time.Parse("2006-01-02", d)
	return err == nil && t.Year() >= 1970 && t.Year() <= 2200
}

func checkAmount(a int64) error {
	if a > MaxAmount || a < -MaxAmount {
		return invalid("the amount is too large")
	}
	return nil
}

// AccountInput is a new or changed account.
type AccountInput struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Opening int64  `json:"opening"`
}

func (in AccountInput) apply(a *Account) error {
	n, err := checkName("the account needs a name", in.Name)
	if err != nil {
		return err
	}
	switch in.Kind {
	case "":
		in.Kind = "current"
	case "current", "savings", "cash":
	default:
		return invalid("unknown kind of account")
	}
	if err := checkAmount(in.Opening); err != nil {
		return err
	}
	a.Name, a.Kind, a.Opening = n, in.Kind, in.Opening
	return nil
}

// AddAccount adds an account.
func (b *Book) AddAccount(in AccountInput) (Account, error) {
	if len(b.Accounts) >= MaxAccounts {
		return Account{}, invalid("too many accounts (%d at most)", MaxAccounts)
	}
	a := Account{ID: newID(10)}
	if err := in.apply(&a); err != nil {
		return Account{}, err
	}
	b.Accounts = append(b.Accounts, a)
	return a, nil
}

// UpdateAccount changes an account.
func (b *Book) UpdateAccount(id string, in AccountInput) error {
	a := b.Account(id)
	if a == nil {
		return ErrItem
	}
	return in.apply(a)
}

// DeleteAccount removes an account with its transactions and imports.
func (b *Book) DeleteAccount(id string) error {
	if b.Account(id) == nil {
		return ErrItem
	}
	b.Accounts = slices.DeleteFunc(b.Accounts, func(a Account) bool { return a.ID == id })
	b.Tx = slices.DeleteFunc(b.Tx, func(t Tx) bool { return t.Account == id })
	b.Imports = slices.DeleteFunc(b.Imports, func(i Import) bool { return i.Account == id })
	for i := range b.Recurring {
		if b.Recurring[i].Account == id {
			b.Recurring[i].Account = ""
		}
	}
	return nil
}

// CategoryInput is a new or changed category.
type CategoryInput struct {
	Name   string `json:"name"`
	Color  string `json:"color"`
	Income bool   `json:"income"`
	Limit  int64  `json:"limit"`
}

func (in CategoryInput) apply(c *Category) error {
	n, err := checkName("the category needs a name", in.Name)
	if err != nil {
		return err
	}
	if in.Color == "" {
		in.Color = "#64748b"
	}
	if !colorRe.MatchString(in.Color) {
		return invalid("invalid color")
	}
	if in.Limit < 0 || in.Limit > MaxAmount {
		return invalid("the amount is too large")
	}
	c.Name, c.Color, c.Income, c.Limit = n, in.Color, in.Income, in.Limit
	return nil
}

// AddCategory adds a category.
func (b *Book) AddCategory(in CategoryInput) (Category, error) {
	if len(b.Categories) >= MaxCategories {
		return Category{}, invalid("too many categories (%d at most)", MaxCategories)
	}
	c := Category{ID: newID(10)}
	if err := in.apply(&c); err != nil {
		return Category{}, err
	}
	b.Categories = append(b.Categories, c)
	return c, nil
}

// UpdateCategory changes a category.
func (b *Book) UpdateCategory(id string, in CategoryInput) error {
	c := b.Category(id)
	if c == nil {
		return ErrItem
	}
	return in.apply(c)
}

// DeleteCategory removes a category: its transactions become "to classify",
// its rules go.
func (b *Book) DeleteCategory(id string) error {
	if b.Category(id) == nil {
		return ErrItem
	}
	b.Categories = slices.DeleteFunc(b.Categories, func(c Category) bool { return c.ID == id })
	b.Rules = slices.DeleteFunc(b.Rules, func(r Rule) bool { return r.Category == id })
	for i := range b.Tx {
		if b.Tx[i].Category == id {
			b.Tx[i].Category, b.Tx[i].Auto = "", false
		}
	}
	for i := range b.Recurring {
		if b.Recurring[i].Category == id {
			b.Recurring[i].Category = ""
		}
	}
	return nil
}

// RuleInput is a new or changed rule.
type RuleInput struct {
	Match    string `json:"match"`
	Category string `json:"category"`
	Sign     int    `json:"sign"`
}

func (b *Book) applyRule(in RuleInput, r *Rule) error {
	m := cleanLine(in.Match, 1000)
	if Fold(m) == "" {
		return invalid("the rule needs a text to look for")
	}
	if len([]rune(m)) > MaxName {
		return invalid("the text to look for is too long (%d characters at most)", MaxName)
	}
	if b.Category(in.Category) == nil {
		return invalid("unknown category")
	}
	if in.Sign < -1 || in.Sign > 1 {
		return invalid("invalid rule")
	}
	r.Match, r.Category, r.Sign = m, in.Category, in.Sign
	return nil
}

// AddRule adds a rule before the others (the newest rule wins), or changes
// the rule that already looks for the same text.
func (b *Book) AddRule(in RuleInput) (Rule, error) {
	for i := range b.Rules {
		if Fold(b.Rules[i].Match) == Fold(in.Match) && b.Rules[i].Sign == in.Sign {
			r := b.Rules[i]
			if err := b.applyRule(in, &r); err != nil {
				return Rule{}, err
			}
			r.Default = false
			b.Rules = append([]Rule{r}, slices.Delete(b.Rules, i, i+1)...)
			return r, nil
		}
	}
	if len(b.Rules) >= MaxRules {
		return Rule{}, invalid("too many rules (%d at most)", MaxRules)
	}
	r := Rule{ID: newID(10)}
	if err := b.applyRule(in, &r); err != nil {
		return Rule{}, err
	}
	b.Rules = append([]Rule{r}, b.Rules...)
	return r, nil
}

// UpdateRule changes a rule.
func (b *Book) UpdateRule(id string, in RuleInput) error {
	i := slices.IndexFunc(b.Rules, func(r Rule) bool { return r.ID == id })
	if i < 0 {
		return ErrItem
	}
	return b.applyRule(in, &b.Rules[i])
}

// DeleteRule removes a rule (the transactions it classified stay where they are).
func (b *Book) DeleteRule(id string) error {
	n := len(b.Rules)
	b.Rules = slices.DeleteFunc(b.Rules, func(r Rule) bool { return r.ID == id })
	if len(b.Rules) == n {
		return ErrItem
	}
	return nil
}

// RecurringInput is a new or changed recurring expense.
type RecurringInput struct {
	Label    string `json:"label"`
	Amount   int64  `json:"amount"`
	Category string `json:"category"`
	Account  string `json:"account"`
	Every    string `json:"every"`
	Start    string `json:"start"`
	Match    string `json:"match"`
}

func (b *Book) applyRecurring(in RecurringInput, r *Recurring) error {
	l := cleanLine(in.Label, 1000)
	if l == "" {
		return invalid("the recurring expense needs a name")
	}
	if len([]rune(l)) > MaxName {
		return invalid("the name is too long (%d characters at most)", MaxName)
	}
	if in.Amount == 0 {
		return invalid("the amount is missing")
	}
	if err := checkAmount(in.Amount); err != nil {
		return err
	}
	if in.Category != "" && b.Category(in.Category) == nil {
		return invalid("unknown category")
	}
	if in.Account != "" && b.Account(in.Account) == nil {
		return invalid("unknown account")
	}
	if !slices.Contains([]string{"week", "month", "quarter", "year"}, in.Every) {
		return invalid("unknown frequency")
	}
	if !ValidDate(in.Start) {
		return invalid("invalid date")
	}
	m := cleanLine(in.Match, MaxName)
	*r = Recurring{ID: r.ID, Label: l, Amount: in.Amount, Category: in.Category, Account: in.Account, Every: in.Every, Start: in.Start, Match: m}
	return nil
}

// AddRecurring adds a recurring expense.
func (b *Book) AddRecurring(in RecurringInput) (Recurring, error) {
	if len(b.Recurring) >= MaxRecurring {
		return Recurring{}, invalid("too many recurring expenses (%d at most)", MaxRecurring)
	}
	r := Recurring{ID: newID(10)}
	if err := b.applyRecurring(in, &r); err != nil {
		return Recurring{}, err
	}
	b.Recurring = append(b.Recurring, r)
	return r, nil
}

// UpdateRecurring changes a recurring expense.
func (b *Book) UpdateRecurring(id string, in RecurringInput) error {
	i := slices.IndexFunc(b.Recurring, func(r Recurring) bool { return r.ID == id })
	if i < 0 {
		return ErrItem
	}
	return b.applyRecurring(in, &b.Recurring[i])
}

// DeleteRecurring removes a recurring expense.
func (b *Book) DeleteRecurring(id string) error {
	n := len(b.Recurring)
	b.Recurring = slices.DeleteFunc(b.Recurring, func(r Recurring) bool { return r.ID == id })
	if len(b.Recurring) == n {
		return ErrItem
	}
	return nil
}

// TxInput is a transaction typed in, or the changes of one (nil: unchanged).
type TxInput struct {
	Account  *string `json:"account"`
	Date     *string `json:"date"`
	Amount   *int64  `json:"amount"`
	Label    *string `json:"label"`
	Note     *string `json:"note"`
	Category *string `json:"category"`
}

func (b *Book) applyTx(in TxInput, t *Tx) error {
	if in.Account != nil {
		if b.Account(*in.Account) == nil {
			return invalid("unknown account")
		}
		t.Account = *in.Account
	}
	if in.Date != nil {
		if !ValidDate(*in.Date) {
			return invalid("invalid date")
		}
		t.Date = *in.Date
	}
	if in.Amount != nil {
		if err := checkAmount(*in.Amount); err != nil {
			return err
		}
		t.Amount = *in.Amount
	}
	if in.Label != nil {
		l := cleanLine(*in.Label, MaxLabel)
		if l == "" {
			return invalid("the transaction needs a label")
		}
		t.Label = l
	}
	if in.Note != nil {
		t.Note = cleanLine(*in.Note, MaxNote)
	}
	if in.Category != nil {
		if *in.Category != "" && b.Category(*in.Category) == nil {
			return invalid("unknown category")
		}
		// Chosen by someone: the rules leave it.
		t.Category, t.Auto = *in.Category, false
	}
	return nil
}

// AddTx adds a transaction typed in; without a category, the rules choose one.
func (b *Book) AddTx(in TxInput) (Tx, error) {
	if len(b.Tx) >= MaxTx {
		return Tx{}, invalid("too many transactions in this budget (%d at most)", MaxTx)
	}
	if in.Account == nil || in.Date == nil || in.Amount == nil || in.Label == nil {
		return Tx{}, invalid("account, date, amount and label are needed")
	}
	t := Tx{ID: newID(12)}
	if err := b.applyTx(in, &t); err != nil {
		return Tx{}, err
	}
	if t.Category == "" {
		if c := b.Classify(t.Label, t.Amount); c != "" {
			t.Category, t.Auto = c, true
		}
	}
	b.Tx = append(b.Tx, t)
	return t, nil
}

// UpdateTx changes a transaction.
func (b *Book) UpdateTx(id string, in TxInput) (Tx, error) {
	i := slices.IndexFunc(b.Tx, func(t Tx) bool { return t.ID == id })
	if i < 0 {
		return Tx{}, ErrItem
	}
	t := b.Tx[i]
	if err := b.applyTx(in, &t); err != nil {
		return Tx{}, err
	}
	b.Tx[i] = t
	return t, nil
}

// DeleteTx removes a transaction.
func (b *Book) DeleteTx(id string) error {
	n := len(b.Tx)
	b.Tx = slices.DeleteFunc(b.Tx, func(t Tx) bool { return t.ID == id })
	if len(b.Tx) == n {
		return ErrItem
	}
	return nil
}

// UndoImport removes an import and the transactions it added.
func (b *Book) UndoImport(id string) (int, error) {
	i := slices.IndexFunc(b.Imports, func(im Import) bool { return im.ID == id })
	if i < 0 {
		return 0, ErrItem
	}
	n := len(b.Tx)
	b.Tx = slices.DeleteFunc(b.Tx, func(t Tx) bool { return t.Import == id })
	b.Imports = slices.Delete(b.Imports, i, i+1)
	return n - len(b.Tx), nil
}
