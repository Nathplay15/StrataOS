package familytree

// The chart of many generations: the ancestors of one person above, their
// descendants below, laid out as two tidy trees joined at that person. The
// layout is done here so that the screen, the print view and the tests
// share it, and so that the "to share" view (people who may be alive keep
// only their surname, as in the GEDCOM export) is decided by the server.

import (
	"cmp"
	"slices"
	"strconv"
	"time"
)

// Chart limits.
const (
	MaxChartGenerations = 12   // generations above or below the person
	MaxChartNodes       = 3000 // boxes of one chart (wide families)
)

// ChartOptions choose the chart.
type ChartOptions struct {
	Root       string // the person in the middle ("" or unknown: the tree's own)
	Up, Down   int    // generations of ancestors and of descendants
	HideLiving bool   // "to share": people who may be alive keep only their surname
	Now        time.Time
}

// ChartPartner is a partner of a person of the chart (shown in its box).
type ChartPartner struct {
	ID       string `json:"id"`
	Given    string `json:"given"`
	Surname  string `json:"surname"`
	Sex      string `json:"sex,omitempty"`
	Living   bool   `json:"living,omitempty"`
	Married  Date   `json:"married,omitzero"`
	Divorced bool   `json:"divorced,omitempty"`
}

// ChartNode is a box of the chart. A person met twice (cousins who
// married) has a box each time; the second one is marked Again and is not
// followed further.
type ChartNode struct {
	Key     string `json:"key"` // unique in the chart
	ID      string `json:"id"`  // the person
	Given   string `json:"given"`
	Surname string `json:"surname"`
	Sex     string `json:"sex,omitempty"`
	Birth   Event  `json:"birth,omitzero"`
	Death   Event  `json:"death,omitzero"`
	Dead    bool   `json:"dead,omitempty"`
	// Living: may still be alive and the chart is "to share": only the surname is given.
	Living bool `json:"living,omitempty"`
	// Gen: 0 the person in the middle, -1 the parents, -2 the grandparents…, 1 the children…
	Gen int `json:"gen"`
	// X: the column of the box's centre, in boxes from the left edge (0).
	X float64 `json:"x"`
	// Link: the box it hangs from (the child of an ancestor, the parent of a descendant).
	Link     string         `json:"link,omitempty"`
	Partners []ChartPartner `json:"partners,omitempty"`
	Again    bool           `json:"again,omitempty"`
	// More: relatives beyond the generations shown.
	More bool `json:"more,omitempty"`
}

// Chart is the laid-out chart.
type Chart struct {
	Root  string      `json:"root"`
	Up    int         `json:"up"`    // generations of ancestors found (≤ asked)
	Down  int         `json:"down"`  // generations of descendants found (≤ asked)
	Width float64     `json:"width"` // columns: X goes from 0 to Width-1
	Nodes []ChartNode `json:"nodes"`
	// Hidden: people of the chart who may be alive and were left out ("to share").
	Hidden int `json:"hidden"`
	// Cut: the chart reached MaxChartNodes and stops there.
	Cut bool `json:"cut,omitempty"`
}

type charter struct {
	t      *Tree
	o      ChartOptions
	people map[string]*Person
	nodes  []ChartNode
	hidden map[string]bool
	cut    bool
}

func (c *charter) hide(p *Person) bool {
	if !c.o.HideLiving || !p.Living(c.o.Now) {
		return false
	}
	c.hidden[p.ID] = true
	return true
}

func (c *charter) add(p *Person, gen int, link string) int {
	n := ChartNode{Key: "n" + strconv.Itoa(len(c.nodes)+1), ID: p.ID, Surname: p.Surname, Sex: p.Sex, Gen: gen, Link: link}
	if c.hide(p) {
		n.Living = true
	} else {
		n.Given, n.Birth, n.Death, n.Dead = p.Given, p.Birth, p.Death, p.Deceased()
	}
	c.nodes = append(c.nodes, n)
	return len(c.nodes) - 1
}

func sexRank(s string) int {
	switch s {
	case "M":
		return 0
	case "F":
		return 1
	}
	return 2
}

// parents: the parents of id (every family it is a child of), men first.
func (c *charter) parents(id string) []*Person {
	var out []*Person
	for _, f := range c.t.ParentsOf(id) {
		for _, x := range f.Partners {
			if p := c.people[x]; p != nil && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b *Person) int { return sexRank(a.Sex) - sexRank(b.Sex) })
	return out
}

func birthOrder(a, b *Person) int {
	ka, kb := a.Birth.Date.Sort(), b.Birth.Date.Sort()
	if ka == 0 {
		ka = 1 << 30
	}
	if kb == 0 {
		kb = 1 << 30
	}
	return cmp.Compare(ka, kb)
}

// children: the children of id over all its unions (union by union, each by birth).
func (c *charter) children(id string) []*Person {
	var out []*Person
	for _, f := range c.t.UnionsOf(id) {
		var kids []*Person
		for _, x := range f.Children {
			if p := c.people[x]; p != nil && !slices.Contains(out, p) && !slices.Contains(kids, p) {
				kids = append(kids, p)
			}
		}
		slices.SortStableFunc(kids, birthOrder)
		out = append(out, kids...)
	}
	return out
}

func (c *charter) partners(id string) []ChartPartner {
	var out []ChartPartner
	for _, f := range c.t.UnionsOf(id) {
		for _, x := range f.Partners {
			p := c.people[x]
			if x == id || p == nil {
				continue
			}
			cp := ChartPartner{ID: p.ID, Surname: p.Surname, Sex: p.Sex, Divorced: f.Divorced}
			self := c.people[id]
			if c.hide(p) {
				cp.Living = true
			} else {
				cp.Given = p.Given
				if !(c.o.HideLiving && self != nil && self.Living(c.o.Now)) {
					cp.Married = f.Married.Date
				}
			}
			out = append(out, cp)
		}
	}
	return out
}

// ancestors lays out the ancestors of the node i (gen ≤ 0) as a tidy tree
// growing upwards: leaves take the next free column, a person sits above
// the middle of their parents. Returns the column of i.
func (c *charter) ancestors(i int, seen map[string]bool, next *float64, deep *int) float64 {
	n := c.nodes[i]
	*deep = max(*deep, -n.Gen)
	ps := c.parents(n.ID)
	switch {
	case len(ps) == 0:
	case -n.Gen >= c.o.Up, c.cut:
		c.nodes[i].More = true
		ps = nil
	}
	var xs []float64
	for _, p := range ps {
		if len(c.nodes) >= MaxChartNodes {
			c.cut, c.nodes[i].More = true, true
			break
		}
		j := c.add(p, n.Gen-1, n.Key)
		if seen[p.ID] {
			c.nodes[j].Again = true
			*deep = max(*deep, -n.Gen+1)
			c.nodes[j].X = *next
			*next++
			xs = append(xs, c.nodes[j].X)
			continue
		}
		seen[p.ID] = true
		xs = append(xs, c.ancestors(j, seen, next, deep))
	}
	return c.place(i, xs, next)
}

// descendants does the same downwards: a person sits above the middle of
// their children.
func (c *charter) descendants(i int, seen map[string]bool, next *float64, deep *int) float64 {
	n := c.nodes[i]
	*deep = max(*deep, n.Gen)
	c.nodes[i].Partners = c.partners(n.ID)
	ks := c.children(n.ID)
	switch {
	case len(ks) == 0:
	case n.Gen >= c.o.Down, c.cut:
		c.nodes[i].More = true
		ks = nil
	}
	var xs []float64
	for _, k := range ks {
		if len(c.nodes) >= MaxChartNodes {
			c.cut, c.nodes[i].More = true, true
			break
		}
		j := c.add(k, n.Gen+1, n.Key)
		if seen[k.ID] {
			c.nodes[j].Again = true
			*deep = max(*deep, n.Gen+1)
			c.nodes[j].X = *next
			*next++
			xs = append(xs, c.nodes[j].X)
			continue
		}
		seen[k.ID] = true
		xs = append(xs, c.descendants(j, seen, next, deep))
	}
	return c.place(i, xs, next)
}

// place puts the node i above the middle of the columns xs of its parents
// or children, or in the next free column when it has none shown.
func (c *charter) place(i int, xs []float64, next *float64) float64 {
	var x float64
	if len(xs) == 0 {
		x = *next
		*next++
	} else {
		x = (xs[0] + xs[len(xs)-1]) / 2
	}
	c.nodes[i].X = x
	return x
}

// MakeChart lays out the chart of t around o.Root.
func MakeChart(t *Tree, o ChartOptions) Chart {
	o.Up = min(max(o.Up, 0), MaxChartGenerations)
	o.Down = min(max(o.Down, 0), MaxChartGenerations)
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	c := &charter{t: t, o: o, people: make(map[string]*Person, len(t.People)), hidden: map[string]bool{}}
	for i := range t.People {
		c.people[t.People[i].ID] = &t.People[i]
	}
	root := c.people[o.Root]
	if root == nil {
		root = c.people[t.Root]
	}
	if root == nil && len(t.People) > 0 {
		root = &t.People[0]
	}
	if root == nil {
		return Chart{Nodes: []ChartNode{}}
	}

	// Ancestors first (the root is node 0), then the descendants, laid out
	// on their own and moved under the root.
	c.add(root, 0, "")
	var nextA float64
	up := 0
	rootA := c.ancestors(0, map[string]bool{root.ID: true}, &nextA, &up)
	split := len(c.nodes)
	var nextD float64
	down := 0
	rootD := c.descendants(0, map[string]bool{root.ID: true}, &nextD, &down)
	// descendants() set the root's column in its own layout: put it back.
	c.nodes[0].X = rootA
	shift := rootA - rootD
	for i := split; i < len(c.nodes); i++ {
		c.nodes[i].X += shift
	}
	lo, hi := 0.0, 0.0
	for i, n := range c.nodes {
		if i == 0 || n.X < lo {
			lo = n.X
		}
		if i == 0 || n.X > hi {
			hi = n.X
		}
	}
	for i := range c.nodes {
		c.nodes[i].X -= lo
	}
	return Chart{Root: root.ID, Up: up, Down: down, Width: hi - lo + 1, Nodes: c.nodes, Hidden: len(c.hidden), Cut: c.cut}
}
