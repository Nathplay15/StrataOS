package kitty

import (
	"math"
	"math/big"
	"slices"
	"sort"
)

// Allocate splits total (cents) in proportion to weights, to the cent:
// each gets the floor of its exact part, and the cents left go to the
// largest remainders (the first ones on a tie), so the parts always add up
// to total.
func Allocate(total int64, weights []int64) []int64 {
	out := make([]int64, len(weights))
	var sum int64
	for _, w := range weights {
		if w > 0 {
			sum += w
		}
	}
	if sum == 0 || total == 0 {
		return out
	}
	type rem struct {
		i int
		r *big.Int
	}
	rems := make([]rem, 0, len(weights))
	bt, bs := big.NewInt(total), big.NewInt(sum)
	left := total
	for i, w := range weights {
		if w <= 0 {
			continue
		}
		q, r := new(big.Int).QuoRem(new(big.Int).Mul(bt, big.NewInt(w)), bs, new(big.Int))
		out[i] = q.Int64()
		left -= out[i]
		rems = append(rems, rem{i, r})
	}
	sort.SliceStable(rems, func(a, b int) bool { return rems[a].r.Cmp(rems[b].r) > 0 })
	for k := 0; left > 0 && len(rems) > 0; k = (k + 1) % len(rems) {
		out[rems[k].i]++
		left--
	}
	return out
}

// Base is an amount of the expense converted to the group's currency.
func (g *Group) Base(e *Expense) int64 {
	if e.Currency == g.Currency || e.Currency == "" {
		return e.Amount
	}
	return int64(math.Round(float64(e.Amount) * g.Rates[e.Currency]))
}

// Shares returns what each participant of e owes, in the group's currency
// (the parts add up to the converted amount).
func (g *Group) Shares(e *Expense) []Part {
	w := make([]int64, len(e.For))
	for i, p := range e.For {
		switch e.Split {
		case SplitShares, SplitAmounts:
			w[i] = p.Value
		default:
			w[i] = 1
		}
	}
	a := Allocate(g.Base(e), w)
	out := make([]Part, len(e.For))
	for i, p := range e.For {
		out[i] = Part{Member: p.Member, Value: a[i]}
	}
	return out
}

// Balance is where a participant stands, in the group's currency: what
// they paid (repayments given included), their share of the expenses
// (repayments received included), and the difference (above 0: others owe
// them; below 0: they owe).
type Balance struct {
	Member  string `json:"member"`
	Paid    int64  `json:"paid"`
	Owed    int64  `json:"owed"`
	Balance int64  `json:"balance"`
	// Spent: their share of the real expenses (repayments left out).
	Spent int64 `json:"spent"`
}

// Transfer is a payment that settles balances: From gives Amount to To.
type Transfer struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Amount int64  `json:"amount"`
}

// Balances returns where every participant stands (in the order of the
// participants) and the total of the expenses (repayments left out).
func (g *Group) Balances() ([]Balance, int64) {
	idx := map[string]int{}
	out := make([]Balance, len(g.Members))
	for i, m := range g.Members {
		idx[m.ID] = i
		out[i].Member = m.ID
	}
	var total int64
	for k := range g.Expenses {
		e := &g.Expenses[k]
		i, ok := idx[e.PaidBy]
		if !ok {
			continue
		}
		base := g.Base(e)
		out[i].Paid += base
		if e.Kind != KindTransfer {
			total += base
		}
		for _, p := range g.Shares(e) {
			if j, ok := idx[p.Member]; ok {
				out[j].Owed += p.Value
				if e.Kind != KindTransfer {
					out[j].Spent += p.Value
				}
			}
		}
	}
	for i := range out {
		out[i].Balance = out[i].Paid - out[i].Owed
	}
	return out, total
}

// exactLimit: up to this many people not settled, the plan is the one with
// the fewest transfers (found over every way of grouping them); above it,
// a quick plan (at most one transfer fewer than people).
const exactLimit = 16

// Settle returns the transfers that bring every balance to zero, as few
// as possible: people whose balances cancel out among themselves settle
// together, and within each such set the one who owes most pays the one
// owed most. Balances must add up to zero (Balances does).
func Settle(bs []Balance) []Transfer {
	type acc struct {
		id string
		v  int64
	}
	var open []acc
	for _, b := range bs {
		if b.Balance != 0 {
			open = append(open, acc{b.Member, b.Balance})
		}
	}
	out := []Transfer{}
	if len(open) == 0 {
		return out
	}
	settle := func(set []acc) {
		for {
			hi, lo := -1, -1
			for i, a := range set {
				if a.v > 0 && (hi < 0 || a.v > set[hi].v) {
					hi = i
				}
				if a.v < 0 && (lo < 0 || a.v < set[lo].v) {
					lo = i
				}
			}
			if hi < 0 || lo < 0 {
				return
			}
			amt := min(set[hi].v, -set[lo].v)
			out = append(out, Transfer{From: set[lo].id, To: set[hi].id, Amount: amt})
			set[hi].v -= amt
			set[lo].v += amt
		}
	}
	n := len(open)
	if n > exactLimit {
		settle(open)
		return out
	}
	// best[mask]: the most sets summing to zero that mask can be cut into
	// (each set of k people needs k-1 transfers, so more sets, fewer
	// transfers).
	full := 1<<n - 1
	sum := make([]int64, full+1)
	best := make([]int8, full+1)
	for mask := 1; mask <= full; mask++ {
		low := mask & -mask
		i := 0
		for 1<<i != low {
			i++
		}
		sum[mask] = sum[mask^low] + open[i].v
		var b int8
		for j := 0; j < n; j++ {
			if mask&(1<<j) != 0 && best[mask^(1<<j)] > b {
				b = best[mask^(1<<j)]
			}
		}
		if sum[mask] == 0 {
			b++
		}
		best[mask] = b
	}
	// Walk back: peel people one by one keeping the best count; each time
	// the rest sums to zero, the ones peeled since form a set.
	mask, start := full, full
	for mask != 0 {
		next := -1
		for j := 0; j < n; j++ {
			if mask&(1<<j) == 0 {
				continue
			}
			want := best[mask]
			if sum[mask] == 0 {
				want--
			}
			if best[mask^(1<<j)] == want {
				next = j
				break
			}
		}
		mask ^= 1 << next
		if sum[mask] == 0 {
			var set []acc
			for j := 0; j < n; j++ {
				if (start^mask)&(1<<j) != 0 {
					set = append(set, open[j])
				}
			}
			settle(set)
			start = mask
		}
	}
	return out
}

// Summary is a group with its computed figures.
type Summary struct {
	Total    int64      `json:"total"`
	Balances []Balance  `json:"balances"`
	Settle   []Transfer `json:"settle"`
}

// Sum computes the balances of a group and the transfers to settle it.
func (g *Group) Sum() Summary {
	bs, total := g.Balances()
	tr := Settle(bs)
	// Payers in the order of the participants, for a stable list.
	order := map[string]int{}
	for i, m := range g.Members {
		order[m.ID] = i
	}
	slices.SortStableFunc(tr, func(a, b Transfer) int {
		if order[a.From] != order[b.From] {
			return order[a.From] - order[b.From]
		}
		return order[a.To] - order[b.To]
	})
	return Summary{Total: total, Balances: bs, Settle: tr}
}
