package budget

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
)

func TestParseAmount(t *testing.T) {
	for in, want := range map[string]int64{
		"-12,50": -1250, "1 234,56": 123456, "1 234,56 €": 123456, "1.234,56": 123456, "1,234.56": 123456,
		"+3": 300, "(12.50)": -1250, "12.50-": -1250, "0,5": 50, "12.345": 1235, "−7,10": -710, "1'234.50": 123450,
		"-1.234.567,89": -123456789, ",99": 99,
	} {
		got, ok := ParseAmount(in)
		if !ok || got != want {
			t.Errorf("ParseAmount(%q) = %d %v, want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "abc", "12,5,0.1x", "1e5", "--", "12/05/2026", "99999999999999,00"} {
		if v, ok := ParseAmount(in); ok {
			t.Errorf("ParseAmount(%q) = %d, want refused", in, v)
		}
	}
}

func TestParseDate(t *testing.T) {
	for _, c := range []struct {
		in       string
		dayFirst bool
		want     string
	}{
		{"31/12/2026", true, "2026-12-31"}, {"03/04/2026", true, "2026-04-03"}, {"03/04/2026", false, "2026-03-04"},
		{"2026-12-31", true, "2026-12-31"}, {"31.12.26", true, "2026-12-31"}, {"20261231120000[+1:CET]", true, "2026-12-31"},
		{"05-01-2027 10:00", true, "2027-01-05"},
	} {
		if got, ok := ParseDate(c.in, c.dayFirst); !ok || got != c.want {
			t.Errorf("ParseDate(%q) = %q %v, want %q", c.in, got, ok, c.want)
		}
	}
	for _, in := range []string{"31/02/2026", "Solde au 31/12", "", "2026-13-01", "1/1/1800"} {
		if got, ok := ParseDate(in, true); ok {
			t.Errorf("ParseDate(%q) = %q, want refused", in, got)
		}
	}
	if guessDayFirst([]string{"12/25/2026"}) || !guessDayFirst([]string{"25/12/2026"}) || !guessDayFirst(nil) {
		t.Error("guessDayFirst")
	}
}

func parse(t *testing.T, data string) *Parsed {
	t.Helper()
	p, err := Parse([]byte(data), nil)
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, data)
	}
	return p
}

func TestParseCSVBanks(t *testing.T) {
	// Crédit Agricole: lines about the account, debit and credit columns,
	// a label over two lines, in Windows-1252.
	ca := "Compte de Dépôt carte n° ****1234;\n\nSolde au 05/12/2026 1 234,56 €;\n\n" +
		"Date;Libellé;Débit euros;Crédit euros;\n" +
		"04/12/2026;\"PRELEVEMENT EDF CLIENTS\nREF 123\";82,10;;\n" +
		"03/12/2026;VIREMENT SALAIRE ACME;;2 100,00;\n"
	enc, _ := charmap.Windows1252.NewEncoder().String(ca)
	p, err := Parse([]byte(enc), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Rows) != 2 || p.Rows[0].Amount != -8210 || p.Rows[0].Label != "PRELEVEMENT EDF CLIENTS REF 123" || p.Rows[1].Amount != 210000 || p.Rows[1].Date != "2026-12-03" {
		t.Fatalf("CA: %+v", p.Rows)
	}
	if p.Columns[1] != "Libellé" {
		t.Errorf("columns decoded from Windows-1252: %q", p.Columns)
	}

	// La Banque Postale: account lines, then Date;Libellé;Montant(EUROS).
	lbp := "Numéro Compte;0123456X020\nType;CCP\nDate;Libellé;Montant(EUROS)\n02/12/2026;CB CARREFOUR 01/12;-45,30\n01/12/2026;VIREMENT DE M DUPONT;150,00\n"
	p = parse(t, lbp)
	if len(p.Rows) != 2 || p.Rows[0].Amount != -4530 || p.Mapping.Header != 2 {
		t.Fatalf("LBP: %+v %+v", p.Rows, p.Mapping)
	}

	// Société Générale: amount column "Montant de l'opération", currency apart.
	sg := "=\"0123456789\";Compte courant\nDate de l'opération;Libellé;Détail de l'écriture;Montant de l'opération;Devise\n10/12/2026;CARTE X1234 NETFLIX;NETFLIX.COM;-13,49;EUR\n"
	p = parse(t, sg)
	if len(p.Rows) != 1 || p.Rows[0].Amount != -1349 || p.Rows[0].Label != "CARTE X1234 NETFLIX" {
		t.Fatalf("SG: %+v", p.Rows)
	}

	// Boursorama: ISO dates, value date after, quoted amounts.
	bo := "dateOp;dateVal;label;category;categoryParent;supplierFound;amount;comment;accountNum;accountLabel;accountbalance\n" +
		"2026-12-08;2026-12-08;\"CARTE 07/12/26 UBER EATS\";\"Restaurants\";\"Loisirs\";\"uber eats\";\"-23,90\";;0001;BOURSORAMA;1000,00\n"
	p = parse(t, bo)
	if len(p.Rows) != 1 || p.Rows[0].Amount != -2390 || p.Rows[0].Date != "2026-12-08" || !strings.Contains(p.Rows[0].Label, "UBER EATS") {
		t.Fatalf("Boursorama: %+v %+v", p.Rows, p.Mapping)
	}

	// No header line (LCL-like): columns found from the values.
	lcl := "06/12/2026;-25,00;Carte;;CB BOULANGERIE DU COIN;\n05/12/2026;1200,00;Virement;;VIR CAF;\n04/12/2026;-60,00;Prélèvement;;PRLV FREE MOBILE;\n"
	p = parse(t, lcl)
	if len(p.Rows) != 3 || p.Rows[1].Amount != 120000 || p.Rows[2].Label != "PRLV FREE MOBILE" {
		t.Fatalf("headerless: %+v %+v", p.Rows, p.Mapping)
	}

	// Comma separated, US dates, decimal points.
	us := "Date,Description,Amount\n12/25/2026,COFFEE SHOP,-4.50\n12/02/2026,PAYROLL,2500.00\n"
	p = parse(t, us)
	if len(p.Rows) != 2 || p.Rows[0].Date != "2026-12-25" || p.Rows[1].Date != "2026-12-02" || p.Rows[0].Amount != -450 {
		t.Fatalf("US: %+v", p.Rows)
	}

	// Columns chosen by hand.
	m := &Mapping{Header: -1, Date: 0, Label: 4, Amount: 1, Debit: -1, Credit: -1, DayFirst: true}
	p, err = Parse([]byte(lcl), m)
	if err != nil || len(p.Rows) != 3 || p.Rows[0].Label != "CB BOULANGERIE DU COIN" {
		t.Fatalf("mapping: %v %+v", err, p)
	}
	if _, err := Parse([]byte(lcl), &Mapping{Header: 99, Date: 900, Amount: -5, Label: -1, Debit: -1, Credit: -1}); err == nil {
		t.Fatal("an impossible mapping is refused")
	}
}

func TestParseUntrusted(t *testing.T) {
	if _, err := Parse([]byte("bonjour\nau revoir\n"), nil); err == nil {
		t.Error("a text without transactions is refused")
	}
	if _, err := Parse(make([]byte, MaxImportBytes+1), nil); err != ErrFileSize {
		t.Errorf("size: %v", err)
	}
	// HTML and control characters stay plain text on one line.
	p := parse(t, "Date;Libellé;Montant\n01/12/2026;<img src=x onerror=alert(1)>\x07\x1b[31m;-1,00\n")
	if l := p.Rows[0].Label; strings.ContainsAny(l, "\x07\x1b\n") || !strings.HasPrefix(l, "<img") {
		t.Errorf("label: %q", l)
	}
	long := "Date;Libellé;Montant\n01/12/2026;" + strings.Repeat("é", 5000) + ";-1,00\n"
	if p := parse(t, long); len([]rune(p.Rows[0].Label)) != MaxLabel {
		t.Errorf("label length %d", len([]rune(p.Rows[0].Label)))
	}
	var b strings.Builder
	b.WriteString("Date;Libellé;Montant\n")
	for range MaxImportRows + 150 {
		b.WriteString("01/12/2026;x;-1\n")
	}
	if _, err := Parse([]byte(b.String()), nil); err != ErrManyRows {
		t.Errorf("rows: %v", err)
	}
}

func TestParseOFXQIF(t *testing.T) {
	sgml := "OFXHEADER:100\nDATA:OFXSGML\n\n<OFX><BANKMSGSRSV1><STMTTRNRS><STMTRS><BANKTRANLIST>\n" +
		"<STMTTRN>\n<TRNTYPE>DEBIT\n<DTPOSTED>20261203\n<TRNAMT>-45.30\n<FITID>A1\n<NAME>CB CARREFOUR\n<MEMO>MARKET 02/12\n</STMTTRN>\n" +
		"<STMTTRN><TRNTYPE>CREDIT<DTPOSTED>20261201120000<TRNAMT>2100,00<FITID>A2<NAME>VIR SALAIRE &amp; PRIMES</STMTTRN>\n" +
		"</BANKTRANLIST></STMTRS></STMTTRNRS></BANKMSGSRSV1></OFX>\n"
	p := parse(t, sgml)
	if p.Format != "ofx" || len(p.Rows) != 2 || p.Rows[0].Amount != -4530 || p.Rows[0].FitID != "A1" || p.Rows[0].Label != "CB CARREFOUR MARKET 02/12" ||
		p.Rows[1].Amount != 210000 || p.Rows[1].Label != "VIR SALAIRE & PRIMES" || p.Rows[1].Date != "2026-12-01" {
		t.Fatalf("OFX: %+v", p.Rows)
	}
	xml := `<?xml version="1.0"?><?OFX OFXHEADER="200"?><OFX><STMTTRN><DTPOSTED>20261130</DTPOSTED><TRNAMT>-9.99</TRNAMT><FITID>X</FITID><NAME>SPOTIFY</NAME></STMTTRN></OFX>`
	if p := parse(t, xml); len(p.Rows) != 1 || p.Rows[0].Amount != -999 {
		t.Fatalf("OFX 2: %+v", p.Rows)
	}
	qif := "!Type:Bank\nD25/12'26\nT-12,00\nPBOULANGERIE\n^\nD26/12/2026\nT1 000,00\nMREMBOURSEMENT\n^\n"
	p = parse(t, qif)
	if p.Format != "qif" || len(p.Rows) != 2 || p.Rows[0].Date != "2026-12-25" || p.Rows[1].Amount != 100000 || p.Rows[1].Label != "REMBOURSEMENT" {
		t.Fatalf("QIF: %+v", p.Rows)
	}
}

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var alice, bob, carl = Who{User: "alice"}, Who{User: "bob", Groups: []string{"famille"}}, Who{User: "carl"}

func TestRulesAndImport(t *testing.T) {
	s := testStore(t)
	b, err := s.Create(alice, "Maison", "", true, map[string]string{"groceries": "Courses", "account": "Compte joint"})
	if err != nil {
		t.Fatal(err)
	}
	if b.Currency != "EUR" || len(b.Accounts) != 1 || b.Accounts[0].Name != "Compte joint" || len(b.Rules) == 0 {
		t.Fatalf("created: %+v", b)
	}
	key := func(k string) string {
		for _, c := range b.Categories {
			if c.Key == k {
				return c.ID
			}
		}
		t.Fatalf("no %s", k)
		return ""
	}
	if c := b.Category(key("groceries")); c.Name != "Courses" {
		t.Errorf("translated name: %q", c.Name)
	}
	for label, want := range map[string]string{
		"CB UBER EATS 12/12": "restaurants", "UBER TRIP": "transport", "PRLV SEPA EDF-Clients": "energy", "CB Carrefour Market": "groceries",
		"RETRAIT DAB 10/12": "cash", "TRANSFRONTALIER": "", "CB Café de Paris": "restaurants",
	} {
		got := b.Classify(label, -1000)
		if (want == "" && got != "") || (want != "" && got != key(want)) {
			t.Errorf("Classify(%q) = %q, want %s", label, got, want)
		}
	}
	// Signs: "RETRAITE" as income is a pension, never cash.
	if b.Classify("VIR CARSAT RETRAITE", 120000) != key("income") || b.Classify("VIR CAF", -100) == key("income") {
		t.Error("signed rules")
	}

	acc := b.Accounts[0].ID
	rows := []Row{{"2026-12-01", -450, "CAFE", ""}, {"2026-12-01", -450, "CAFE", ""}, {"2026-12-02", -8210, "PRLV EDF", ""}, {"2026-12-03", 1000, "X", "F1"}}
	b, err = s.Change(alice, b.ID, false, func(bk *Book) error {
		im, n, err := bk.AddRows(acc, "releve.csv", "csv", "alice", time.Now(), rows)
		if err != nil || im.Added != 4 || n != 3 {
			t.Fatalf("first import: %+v %d %v", im, n, err)
		}
		// The same file again adds nothing; one more coffee in a longer file is added.
		im, _, _ = bk.AddRows(acc, "releve.csv", "csv", "alice", time.Now(), append(rows, Row{"2026-12-01", -450, "CAFE", ""}))
		if im.Added != 1 || im.Skipped != 4 {
			t.Fatalf("second import: %+v", im)
		}
		return nil
	})
	if err != nil || len(b.Tx) != 5 || len(b.Imports) != 2 || b.Balance(acc) != -450*3-8210+1000 {
		t.Fatalf("after imports: %v %d %d", err, len(b.Tx), b.Balance(acc))
	}
	// A category chosen by someone is kept when the rules run again.
	var edf string
	for _, tx := range b.Tx {
		if tx.Label == "PRLV EDF" {
			edf = tx.ID
		}
	}
	b, _ = s.Change(alice, b.ID, false, func(bk *Book) error {
		other := key("housing")
		if _, err := bk.UpdateTx(edf, TxInput{Category: &other}); err != nil {
			return err
		}
		if _, err := bk.AddRule(RuleInput{Match: "x", Category: key("other"), Sign: 0}); err != nil {
			return err
		}
		if n := bk.ApplyRules(); n != 1 {
			t.Errorf("ApplyRules changed %d", n)
		}
		return nil
	})
	for _, tx := range b.Tx {
		if tx.ID == edf && (tx.Category != key("housing") || tx.Auto) {
			t.Errorf("manual category lost: %+v", tx)
		}
		if tx.Label == "X" && tx.Category != key("other") {
			t.Errorf("new rule not applied: %+v", tx)
		}
	}
	// Undo the second import.
	b, _ = s.Change(alice, b.ID, false, func(bk *Book) error {
		n, err := bk.UndoImport(bk.Imports[1].ID)
		if n != 1 {
			t.Errorf("undo removed %d", n)
		}
		return err
	})
	if len(b.Tx) != 4 || len(b.Imports) != 1 {
		t.Fatalf("after undo: %d", len(b.Tx))
	}
	// Deleting a category leaves its transactions to classify.
	b, _ = s.Change(alice, b.ID, false, func(bk *Book) error { return bk.DeleteCategory(key("housing")) })
	for _, tx := range b.Tx {
		if tx.ID == edf && tx.Category != "" {
			t.Error("category deleted but kept")
		}
	}
	// Saved: a new store reads it back.
	s2, _ := Open(s.dir)
	if g, err := s2.Get(alice, b.ID); err != nil || len(g.Tx) != 4 {
		t.Fatalf("reopen: %v", err)
	}
}

func TestSharing(t *testing.T) {
	s := testStore(t)
	b, _ := s.Create(alice, "Foyer", "EUR", false, nil)
	if _, err := s.Get(bob, b.ID); err != ErrNotFound {
		t.Fatal("private budget read by bob")
	}
	if _, err := s.Change(bob, b.ID, false, func(*Book) error { return nil }); err != ErrNotFound {
		t.Fatal("private budget changed by bob")
	}
	if _, err := s.SetShare(bob, b.ID, Share{Users: []string{"bob"}}); err != ErrNotFound {
		t.Fatal("bob shares himself in")
	}
	b, _ = s.SetShare(alice, b.ID, Share{Groups: []string{"famille"}, Edit: false})
	if _, err := s.Get(bob, b.ID); err != nil {
		t.Fatal("group member reads")
	}
	if _, err := s.Get(carl, b.ID); err != ErrNotFound {
		t.Fatal("carl reads")
	}
	if _, err := s.Change(bob, b.ID, false, func(*Book) error { return nil }); err != ErrReadOnly {
		t.Fatal("read only")
	}
	s.SetShare(alice, b.ID, Share{Users: []string{"carl", "alice", "carl"}, Edit: true})
	if _, err := s.Change(carl, b.ID, false, func(*Book) error { return nil }); err != nil {
		t.Fatal("editor changes")
	}
	if _, err := s.Change(carl, b.ID, true, func(*Book) error { return nil }); err != ErrOwner {
		t.Fatal("owner-only change by an editor")
	}
	if err := s.Delete(carl, b.ID); err != ErrOwner {
		t.Fatal("editor deletes")
	}
	if g, _ := s.Get(alice, b.ID); len(g.Share.Users) != 1 {
		t.Fatalf("share deduped and without the owner: %v", g.Share.Users)
	}
	s.ForgetUser("carl")
	if _, err := s.Get(carl, b.ID); err != ErrNotFound {
		t.Fatal("deleted account keeps the share")
	}
	s.ForgetUser("alice")
	if s.Count() != 0 {
		t.Fatal("budgets of a deleted account")
	}
	if ents, _ := os.ReadDir(s.dir); len(ents) != 0 {
		t.Fatalf("files left: %v", ents)
	}
	if fi, _ := os.Stat(s.dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", fi.Mode())
	}
}

func TestMonthAndRecurring(t *testing.T) {
	s := testStore(t)
	b, _ := s.Create(alice, "Foyer", "EUR", true, nil)
	acc := b.Accounts[0].ID
	b, err := s.Change(alice, b.ID, false, func(bk *Book) error {
		for _, r := range []Row{
			{"2026-10-05", -1399, "PRLV NETFLIX 0510", ""}, {"2026-11-05", -1399, "PRLV NETFLIX 0511", ""}, {"2026-12-05", -1399, "PRLV NETFLIX 0512", ""},
			{"2026-12-02", -6000, "CB CARREFOUR", ""}, {"2026-12-09", -4000, "CB CARREFOUR", ""}, {"2026-11-12", -3000, "CB CARREFOUR", ""},
			{"2026-10-20", -2500, "CB CARREFOUR", ""}, {"2026-10-22", -2500, "CB CARREFOUR", ""},
			{"2026-12-01", 250000, "VIR SALAIRE", ""}, {"2026-12-15", -777, "INCONNU", ""},
		} {
			if _, _, err := bk.AddRows(acc, "x", "csv", "alice", time.Now(), []Row{r}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m := b.Month("2026-12", "")
	if m.Income != 250000 || m.Expense != 1399+6000+4000+777 || len(m.Tx) != 5 || m.ToClassify != 1 || m.Tx[0].Date != "2026-12-15" {
		t.Fatalf("month: %+v", m)
	}
	if m.Categories[0].Total != 250000 || m.Categories[1].Total != -10000 || m.Categories[1].Count != 2 {
		t.Fatalf("categories: %+v", m.Categories)
	}
	h := b.History("2026-12", 3, "")
	if len(h) != 3 || h[0].Month != "2026-10" || h[0].Expense != 1399+5000 || h[2].Income != 250000 {
		t.Fatalf("history: %+v", h)
	}

	sug := b.Suggest("2026-12-20")
	if len(sug) != 1 || sug[0].Match != "netflix" || sug[0].Amount != -1399 || sug[0].Start != "2027-01-05" {
		t.Fatalf("suggestions: %+v", sug)
	}
	b, _ = s.Change(alice, b.ID, false, func(bk *Book) error {
		_, err := bk.AddRecurring(sug[0])
		if err != nil {
			return err
		}
		_, err = bk.AddRecurring(RecurringInput{Label: "Loyer", Amount: -80000, Every: "month", Start: "2026-01-31"})
		return err
	})
	if len(b.Suggest("2026-12-20")) != 0 {
		t.Error("a recurring expense is suggested again")
	}
	m = b.Month("2027-01", "")
	if len(m.Due) != 2 || m.Due[0].Date != "2027-01-05" || m.Due[0].Paid || m.Due[1].Date != "2027-01-31" {
		t.Fatalf("dues: %+v", m.Due)
	}
	b, _ = s.Change(alice, b.ID, false, func(bk *Book) error {
		_, _, err := bk.AddRows(acc, "x", "csv", "alice", time.Now(), []Row{{"2027-01-06", -1399, "PRLV SEPA NETFLIX.COM", ""}})
		return err
	})
	if m = b.Month("2027-01", ""); !m.Due[0].Paid || m.Due[1].Paid {
		t.Fatalf("paid: %+v", m.Due)
	}

	r := Recurring{Every: "month", Start: "2026-01-31"}
	if d := r.Dates("2027-02"); len(d) != 1 || d[0] != "2027-02-28" {
		t.Errorf("31st in February: %v", d)
	}
	r = Recurring{Every: "quarter", Start: "2026-01-15"}
	if len(r.Dates("2026-04")) != 1 || len(r.Dates("2026-05")) != 0 || len(r.Dates("2025-10")) != 0 {
		t.Error("quarterly")
	}
	r = Recurring{Every: "week", Start: "2026-12-01"}
	if d := r.Dates("2026-12"); len(d) != 5 || d[4] != "2026-12-29" {
		t.Errorf("weekly: %v", d)
	}
	if d := r.Dates("2026-11"); len(d) != 0 {
		t.Errorf("before start: %v", d)
	}
}

func TestValidation(t *testing.T) {
	s := testStore(t)
	if _, err := s.Create(alice, "  ", "EUR", false, nil); err == nil {
		t.Error("empty name")
	}
	if _, err := s.Create(alice, "x", "euro", false, nil); err == nil {
		t.Error("currency")
	}
	b, _ := s.Create(alice, "x", "EUR", false, nil)
	_, err := s.Change(alice, b.ID, false, func(bk *Book) error {
		if _, err := bk.AddCategory(CategoryInput{Name: "A", Color: "red;background:url(x)"}); err == nil {
			t.Error("color")
		}
		if _, err := bk.AddRule(RuleInput{Match: " ", Category: "x"}); err == nil {
			t.Error("empty rule")
		}
		if _, err := bk.AddRecurring(RecurringInput{Label: "x", Amount: -1, Every: "day", Start: "2026-01-01"}); err == nil {
			t.Error("frequency")
		}
		big := int64(MaxAmount + 1)
		acc, _ := bk.AddAccount(AccountInput{Name: "C"})
		lbl, d := "x", "2026-02-30"
		if _, err := bk.AddTx(TxInput{Account: &acc.ID, Date: &d, Amount: &big, Label: &lbl}); err == nil {
			t.Error("bad date and amount")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for range MaxBooks - 1 {
		if _, err := s.Create(alice, "b", "EUR", false, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Create(alice, "b", "EUR", false, nil); err != ErrTooMany {
		t.Errorf("too many: %v", err)
	}
	// A file that is not a budget is not read.
	_ = os.WriteFile(filepath.Join(s.dir, "../evil.json"), []byte("{}"), 0o600)
	_ = os.WriteFile(filepath.Join(s.dir, "notanid.json"), []byte(`{"id":"notanid"}`), 0o600)
	s2, _ := Open(s.dir)
	if s2.Count() != MaxBooks {
		t.Errorf("count %d", s2.Count())
	}
}
