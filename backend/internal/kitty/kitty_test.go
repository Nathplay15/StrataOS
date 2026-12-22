package kitty

import (
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

var (
	alice = Who{User: "alice"}
	bob   = Who{User: "bob", Groups: []string{"family"}}
	carol = Who{User: "carol"}
)

func ptr[T any](v T) *T { return &v }

func newGroup(t *testing.T, s *Store, members ...string) Group {
	t.Helper()
	var in []MemberInput
	for _, m := range members {
		in = append(in, MemberInput{Name: m})
	}
	g, err := s.Create(alice, "Alice", Settings{Name: ptr("Trip"), Currency: ptr("eur")}, in)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestAllocate(t *testing.T) {
	cases := []struct {
		total int64
		w     []int64
		want  []int64
	}{
		{1000, []int64{1, 1, 1}, []int64{334, 333, 333}},
		{100, []int64{1, 2}, []int64{33, 67}},
		{1, []int64{1, 1}, []int64{1, 0}},
		{0, []int64{1}, []int64{0}},
		{500, []int64{0, 1}, []int64{0, 500}},
		{MaxAmount, []int64{MaxAmount - 1, 1}, []int64{MaxAmount - 1, 1}},
	}
	for _, c := range cases {
		got := Allocate(c.total, c.w)
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("Allocate(%d, %v) = %v, want %v", c.total, c.w, got, c.want)
				break
			}
		}
	}
	r := rand.New(rand.NewSource(1))
	for range 500 {
		n := 1 + r.Intn(8)
		w := make([]int64, n)
		for i := range w {
			w[i] = 1 + r.Int63n(1000)
		}
		total := r.Int63n(1_000_000)
		var sum int64
		for _, v := range Allocate(total, w) {
			sum += v
		}
		if sum != total {
			t.Fatalf("parts of %d add up to %d", total, sum)
		}
	}
}

func TestExpensesAndBalances(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g := newGroup(t, s, "Bruno", "Chloé")
	if len(g.Members) != 3 || g.Members[0].User != "alice" || g.Currency != "EUR" {
		t.Fatalf("members %+v currency %s", g.Members, g.Currency)
	}
	a, b, c := g.Members[0].ID, g.Members[1].ID, g.Members[2].ID
	all := []Part{{Member: a}, {Member: b}, {Member: c}}
	// Alice pays 90 € for the three of them.
	if _, _, err := s.AddExpense(alice, g.ID, ExpenseInput{Title: "Groceries", Date: "2026-07-01", PaidBy: a, Amount: 9000, For: all}); err != nil {
		t.Fatal(err)
	}
	// Bruno pays 100 USD (1 USD = 0.9 €) split 2 parts for him, 1 for Chloé.
	if _, _, err := s.AddExpense(alice, g.ID, ExpenseInput{Title: "Boat", Date: "2026-07-02", PaidBy: b, Amount: 10000, Currency: "USD", Split: SplitShares,
		For: []Part{{Member: b, Value: 2}, {Member: c, Value: 1}}}); err == nil {
		t.Fatal("a currency without a rate is refused")
	}
	if _, err := s.Update(alice, g.ID, Settings{Rates: &map[string]float64{"usd": 0.9}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddExpense(alice, g.ID, ExpenseInput{Title: "Boat", Date: "2026-07-02", PaidBy: b, Amount: 10000, Currency: "USD", Split: SplitShares,
		For: []Part{{Member: b, Value: 2}, {Member: c, Value: 1}}}); err != nil {
		t.Fatal(err)
	}
	// Chloé pays 30 € : 10 for Alice, 20 for herself.
	if _, _, err := s.AddExpense(alice, g.ID, ExpenseInput{Title: "Museum", Date: "2026-07-03", PaidBy: c, Amount: 3000, Split: SplitAmounts,
		For: []Part{{Member: a, Value: 1000}, {Member: c, Value: 2000}}}); err != nil {
		t.Fatal(err)
	}
	g, _ = s.Get(alice, g.ID)
	sum := g.Sum()
	// Alice paid 90, owes 30+10 = 40 → +50. Bruno paid 90, owes 30+60 = 90 → 0.
	// Chloé paid 30, owes 30+30+20 = 80 → -50.
	want := map[string]int64{a: 5000, b: 0, c: -5000}
	for _, bl := range sum.Balances {
		if bl.Balance != want[bl.Member] {
			t.Errorf("balance of %s = %d, want %d", bl.Member, bl.Balance, want[bl.Member])
		}
	}
	if sum.Total != 9000+9000+3000 {
		t.Errorf("total %d", sum.Total)
	}
	if len(sum.Settle) != 1 || sum.Settle[0] != (Transfer{From: c, To: a, Amount: 5000}) {
		t.Fatalf("settle %+v", sum.Settle)
	}
	// Chloé pays Alice back: everything is settled, the total unchanged.
	if _, _, err := s.AddExpense(alice, g.ID, ExpenseInput{Kind: KindTransfer, Date: "2026-07-04", PaidBy: c, Amount: 5000, For: []Part{{Member: a}}}); err != nil {
		t.Fatal(err)
	}
	g, _ = s.Get(alice, g.ID)
	if sum = g.Sum(); len(sum.Settle) != 0 || sum.Total != 21000 {
		t.Fatalf("after the repayment: %+v", sum)
	}
	// A rate in use stays; the main currency is fixed once there are expenses.
	if _, err := s.Update(alice, g.ID, Settings{Rates: &map[string]float64{}}); err == nil {
		t.Error("removing a rate in use is refused")
	}
	if _, err := s.Update(alice, g.ID, Settings{Currency: ptr("USD")}); err == nil {
		t.Error("changing the main currency with expenses is refused")
	}
	// Someone with expenses cannot leave.
	if _, err := s.RemoveMember(alice, g.ID, c); err == nil {
		t.Error("a participant with expenses is kept")
	}
	// Reopened from disk, the same.
	s2, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	g2, err := s2.Get(alice, g.ID)
	if err != nil || len(g2.Expenses) != 4 || g2.Rates["USD"] != 0.9 {
		t.Fatalf("reopened: %+v %v", g2, err)
	}
}

func TestInvalidExpenses(t *testing.T) {
	s, _ := Open(t.TempDir())
	g := newGroup(t, s, "Bruno")
	a, b := g.Members[0].ID, g.Members[1].ID
	bad := []ExpenseInput{
		{Title: "", Date: "2026-01-01", PaidBy: a, Amount: 100, For: []Part{{Member: a}}},
		{Title: "x", Date: "2026-13-01", PaidBy: a, Amount: 100, For: []Part{{Member: a}}},
		{Title: "x", Date: "2026-01-01", PaidBy: a, Amount: 0, For: []Part{{Member: a}}},
		{Title: "x", Date: "2026-01-01", PaidBy: a, Amount: MaxAmount + 1, For: []Part{{Member: a}}},
		{Title: "x", Date: "2026-01-01", PaidBy: "m99", Amount: 100, For: []Part{{Member: a}}},
		{Title: "x", Date: "2026-01-01", PaidBy: a, Amount: 100, For: nil},
		{Title: "x", Date: "2026-01-01", PaidBy: a, Amount: 100, For: []Part{{Member: "m99"}}},
		{Title: "x", Date: "2026-01-01", PaidBy: a, Amount: 100, Split: SplitAmounts, For: []Part{{Member: a, Value: 40}, {Member: b, Value: 50}}},
		{Title: "x", Date: "2026-01-01", PaidBy: a, Amount: 100, Split: SplitShares, For: []Part{{Member: a, Value: -1}}},
		{Title: "x", Date: "2026-01-01", PaidBy: a, Amount: 100, Split: "magic", For: []Part{{Member: a}}},
		{Kind: KindTransfer, Date: "2026-01-01", PaidBy: a, Amount: 100, For: []Part{{Member: a}}},
		{Kind: "gift", Title: "x", Date: "2026-01-01", PaidBy: a, Amount: 100, For: []Part{{Member: a}}},
		{Title: "x", Date: "2026-01-01", PaidBy: a, Amount: 100, Currency: "euro", For: []Part{{Member: a}}},
	}
	for i, in := range bad {
		if _, _, err := s.AddExpense(alice, g.ID, in); err == nil {
			t.Errorf("case %d accepted", i)
		} else {
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Errorf("case %d: %v is not a validation error", i, err)
			}
		}
	}
	// Control characters are dropped from the description.
	_, e, err := s.AddExpense(alice, g.ID, ExpenseInput{Title: "Pizza\x00\n<b>", Date: "2026-01-01", PaidBy: a, Amount: 100, For: []Part{{Member: a}}})
	if err != nil || e.Title != "Pizza <b>" {
		t.Fatalf("%q %v", e.Title, err)
	}
}

func TestAccess(t *testing.T) {
	s, _ := Open(t.TempDir())
	g := newGroup(t, s, "Bruno")
	// Carol has nothing to do with it: not found, whatever she tries.
	if _, err := s.Get(carol, g.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("carol reads: %v", err)
	}
	if _, _, err := s.AddExpense(carol, g.ID, ExpenseInput{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("carol adds: %v", err)
	}
	if _, err := s.Delete(carol, g.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("carol deletes: %v", err)
	}
	if len(s.List(carol)) != 0 {
		t.Fatal("carol lists the group")
	}
	// Shared with the family group, read only.
	if _, err := s.SetShare(alice, g.ID, Share{Groups: []string{"family"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(bob, g.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddExpense(bob, g.ID, ExpenseInput{Title: "x", Date: "2026-01-01", PaidBy: g.Members[0].ID, Amount: 1, For: []Part{{Member: g.Members[0].ID}}}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read only bob adds: %v", err)
	}
	if _, err := s.SetShare(bob, g.ID, Share{Users: []string{"carol"}}); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob shares: %v", err)
	}
	if _, err := s.Delete(bob, g.ID); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob deletes: %v", err)
	}
	// Linked as a participant, Carol can add expenses.
	g, err := s.AddMember(alice, g.ID, MemberInput{Name: "Carol", User: "carol"})
	if err != nil {
		t.Fatal(err)
	}
	cm := g.MemberOf("carol").ID
	if _, _, err := s.AddExpense(carol, g.ID, ExpenseInput{Title: "Taxi", Date: "2026-01-01", PaidBy: cm, Amount: 1200, For: []Part{{Member: cm}, {Member: g.Members[0].ID}}}); err != nil {
		t.Fatal(err)
	}
	// Closed: read only for everyone until the owner reopens it.
	if _, err := s.SetClosed(alice, g.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddExpense(alice, g.ID, ExpenseInput{Title: "x", Date: "2026-01-01", PaidBy: cm, Amount: 1, For: []Part{{Member: cm}}}); err == nil {
		t.Fatal("a closed group takes no expense")
	}
	if _, err := s.SetClosed(alice, g.ID, false); err != nil {
		t.Fatal(err)
	}
	// The owner stays linked.
	if _, err := s.UpdateMember(carol, g.ID, g.Members[0].ID, MemberInput{Name: "Al"}); err == nil {
		t.Fatal("the owner was unlinked")
	}
	if _, err := s.RemoveMember(carol, g.ID, g.Members[0].ID); err == nil {
		t.Fatal("the owner was removed")
	}
}

func TestForgetUser(t *testing.T) {
	s, _ := Open(t.TempDir())
	g := newGroup(t, s)
	g, _ = s.AddMember(alice, g.ID, MemberInput{Name: "Bob", User: "bob"})
	solo := newGroup(t, s)
	s.ForgetUser("alice")
	if _, err := s.Get(alice, solo.ID); err == nil || s.Has(solo.ID) {
		t.Fatal("alice's group with nobody else is kept")
	}
	if _, err := os.Stat(filepath.Join(s.dir, solo.ID+".json")); !os.IsNotExist(err) {
		t.Fatal("its file is kept")
	}
	got, err := s.Get(bob, g.ID)
	if err != nil || got.Owner != "bob" || got.Members[0].User != "" || got.Members[0].Name != "Alice" {
		t.Fatalf("handed over: %+v %v", got, err)
	}
}

// bruteSettle is the fewest transfers found by trying every plan (small cases).
func TestSettleFewest(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	check := func(bs []Balance, tr []Transfer) {
		t.Helper()
		left := map[string]int64{}
		for _, b := range bs {
			left[b.Member] = b.Balance
		}
		for _, x := range tr {
			if x.Amount <= 0 || x.From == x.To {
				t.Fatalf("bad transfer %+v", x)
			}
			left[x.From] += x.Amount
			left[x.To] -= x.Amount
		}
		for m, v := range left {
			if v != 0 {
				t.Fatalf("%s left at %d after %+v", m, v, tr)
			}
		}
	}
	// Two pairs that cancel out: 2 transfers, not 3.
	bs := []Balance{{Member: "a", Balance: 1000}, {Member: "b", Balance: 700}, {Member: "c", Balance: -1000}, {Member: "d", Balance: -700}}
	tr := Settle(bs)
	check(bs, tr)
	if len(tr) != 2 {
		t.Fatalf("pairs: %+v", tr)
	}
	// The plain greedy plan takes 4 here; the fewest is 3.
	bs = []Balance{{Member: "a", Balance: 600}, {Member: "b", Balance: 500}, {Member: "c", Balance: -300}, {Member: "d", Balance: -300}, {Member: "e", Balance: -500}}
	tr = Settle(bs)
	check(bs, tr)
	if len(tr) != 3 {
		t.Fatalf("fewest: %+v", tr)
	}
	// Random cases: always settled, never more than people-1 transfers.
	for _, n := range []int{1, 2, 5, 9, 16, 17, 30} {
		for range 20 {
			bs := make([]Balance, n)
			var sum int64
			for i := range bs {
				bs[i].Member = string(rune('A' + i))
				if i < n-1 {
					bs[i].Balance = r.Int63n(2001) - 1000
					sum += bs[i].Balance
				}
			}
			bs[n-1].Balance = -sum
			tr := Settle(bs)
			check(bs, tr)
			if len(tr) > max(n-1, 0) {
				t.Fatalf("%d transfers for %d people", len(tr), n)
			}
		}
	}
}

func TestImport(t *testing.T) {
	s, _ := Open(t.TempDir())
	g := newGroup(t, s, "Bruno")
	_, _, _ = s.AddExpense(alice, g.ID, ExpenseInput{Title: "Bread", Date: "2026-01-01", PaidBy: g.Members[1].ID, Amount: 300, For: []Part{{Member: g.Members[0].ID}}})
	all := s.All()
	other, _ := Open(t.TempDir())
	if err := other.Import(all[0]); err != nil {
		t.Fatal(err)
	}
	got, err := other.Get(alice, g.ID)
	if err != nil || len(got.Expenses) != 1 || got.Sum().Balances[1].Balance != 300 {
		t.Fatalf("%+v %v", got, err)
	}
	// New IDs follow the imported ones.
	got, _ = other.AddMember(alice, g.ID, MemberInput{Name: "Zoé"})
	if got.Members[2].ID == got.Members[0].ID || got.Members[2].ID == got.Members[1].ID {
		t.Fatal("an ID is reused")
	}
	// A tampered group is refused.
	bad := all[0]
	bad.Expenses = []Expense{{ID: "e9", Title: "x", Date: "2026-01-01", PaidBy: "m77", Amount: 1, For: []Part{{Member: "m1"}}}}
	bad.ID = "0123456789abcdef"
	if err := other.Import(bad); err == nil {
		t.Fatal("an expense paid by nobody is imported")
	}
}
