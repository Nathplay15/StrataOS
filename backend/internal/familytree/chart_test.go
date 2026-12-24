package familytree

import (
	"slices"
	"strconv"
	"testing"
	"time"
)

var chartNow = time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

// pedigree: a tree of n generations of ancestors above "p1" (a full binary
// pedigree: person i has parents 2i and 2i+1, men first), born 25 years
// apart from 2000 down; p1 has two children with "s" (alive).
func pedigree(n int) *Tree {
	t := &Tree{ID: "t", Root: "p1"}
	gen := func(i int) int {
		g := 0
		for i > 1 {
			i /= 2
			g++
		}
		return g
	}
	last := 1<<n - 1
	for i := 1; i <= last; i++ {
		sex := "M"
		if i%2 == 1 && i > 1 {
			sex = "F"
		}
		t.People = append(t.People, Person{ID: "p" + strconv.Itoa(i), Given: "G" + strconv.Itoa(i), Surname: "S", Sex: sex, Birth: Event{Date: Date{Y: 2000 - 25*gen(i)}, Place: "Lyon"}})
		if 2*i+1 <= last {
			t.Families = append(t.Families, Family{ID: "f" + strconv.Itoa(i), Partners: []string{"p" + strconv.Itoa(2*i+1), "p" + strconv.Itoa(2*i)}, Children: []string{"p" + strconv.Itoa(i)}})
		}
	}
	t.People = append(t.People,
		Person{ID: "s", Given: "Spouse", Surname: "T", Sex: "F", Birth: Event{Date: Date{Y: 2001}}},
		Person{ID: "c2", Given: "Second", Surname: "S", Birth: Event{Date: Date{Y: 2030}}},
		Person{ID: "c1", Given: "First", Surname: "S", Birth: Event{Date: Date{Y: 2025}}},
		Person{ID: "gc", Given: "Grandchild", Surname: "S"},
	)
	t.Families = append(t.Families,
		Family{ID: "u", Partners: []string{"p1", "s"}, Children: []string{"c2", "c1"}, Married: Event{Date: Date{Y: 2024}}},
		Family{ID: "u2", Partners: []string{"c1"}, Children: []string{"gc"}},
	)
	return t
}

func byID(c Chart, id string) []ChartNode {
	var out []ChartNode
	for _, n := range c.Nodes {
		if n.ID == id {
			out = append(out, n)
		}
	}
	return out
}

func TestChartGenerations(t *testing.T) {
	tr := pedigree(6) // p1 and 5 generations above
	c := MakeChart(tr, ChartOptions{Up: 3, Down: 5, Now: chartNow})
	if c.Root != "p1" || c.Up != 3 || c.Down != 2 {
		t.Fatalf("root %q up %d down %d", c.Root, c.Up, c.Down)
	}
	count := map[int]int{}
	for _, n := range c.Nodes {
		count[n.Gen]++
	}
	if count[-1] != 2 || count[-2] != 4 || count[-3] != 8 || count[-4] != 0 || count[1] != 2 || count[2] != 1 {
		t.Fatalf("by generation %v", count)
	}
	// The last generation shown has more above it.
	for _, n := range c.Nodes {
		if n.Gen == -3 && !n.More {
			t.Fatalf("%s: more not marked", n.ID)
		}
		if n.Gen == -2 && n.More {
			t.Fatalf("%s: more marked", n.ID)
		}
	}
	// Fathers on the left, a person in the middle of their parents.
	f, m := byID(c, "p2")[0], byID(c, "p3")[0]
	if f.X >= m.X || byID(c, "p1")[0].X != (f.X+m.X)/2 {
		t.Fatalf("columns %v %v %v", f.X, m.X, byID(c, "p1")[0].X)
	}
	// Eight great-grandparents: eight columns, from 0.
	if c.Width != 8 {
		t.Fatalf("width %v", c.Width)
	}
	// Children by birth, under their parent, linked to it.
	c1, c2 := byID(c, "c1")[0], byID(c, "c2")[0]
	if c1.X >= c2.X || c1.Link != byID(c, "p1")[0].Key || byID(c, "gc")[0].Link != c1.Key {
		t.Fatalf("children %+v %+v", c1, c2)
	}
	// The partner is in the root's box.
	root := c.Nodes[0]
	if len(root.Partners) != 1 || root.Partners[0].Given != "Spouse" || root.Partners[0].Married.Y != 2024 {
		t.Fatalf("partners %+v", root.Partners)
	}
	// Keys are unique.
	keys := map[string]bool{}
	for _, n := range c.Nodes {
		if keys[n.Key] {
			t.Fatalf("key %s twice", n.Key)
		}
		keys[n.Key] = true
	}
	// No overlap: two boxes of a generation are a column apart at least.
	byGen := map[int][]float64{}
	for _, n := range c.Nodes {
		byGen[n.Gen] = append(byGen[n.Gen], n.X)
	}
	for g, xs := range byGen {
		slices.Sort(xs)
		for i := 1; i < len(xs); i++ {
			if xs[i]-xs[i-1] < 1 {
				t.Fatalf("generation %d: boxes at %v", g, xs)
			}
		}
	}
}

func TestChartHideLiving(t *testing.T) {
	tr := pedigree(3)
	c := MakeChart(tr, ChartOptions{Up: 5, Down: 5, HideLiving: true, Now: chartNow})
	// p1 (2000), the spouse, the children and grandchild may be alive; the
	// parents (1975) too; the grandparents (1950) too: born less than 100 years ago.
	for _, n := range c.Nodes {
		if !n.Living || n.Given != "" || !n.Birth.Date.IsZero() || n.Birth.Place != "" {
			t.Fatalf("%s shown: %+v", n.ID, n)
		}
		if n.Surname == "" {
			t.Fatalf("%s: surname left out", n.ID)
		}
	}
	if p := c.Nodes[0].Partners[0]; !p.Living || p.Given != "" || !p.Married.IsZero() {
		t.Fatalf("partner shown: %+v", p)
	}
	if c.Hidden != len(tr.People) {
		t.Fatalf("hidden %d", c.Hidden)
	}
	// A grandparent who died is shown; the marriage of a dead couple too.
	tr.Person("p4").Dead = true
	tr.Person("p4").Death = Event{Date: Date{Y: 2010}}
	c = MakeChart(tr, ChartOptions{Up: 5, HideLiving: true, Now: chartNow})
	if n := byID(c, "p4")[0]; n.Living || n.Given != "G4" || n.Death.Date.Y != 2010 || !n.Dead {
		t.Fatalf("dead hidden: %+v", n)
	}
	// Born more than 100 years ago: shown.
	tr.Person("p5").Birth.Date.Y = 1900
	c = MakeChart(tr, ChartOptions{Up: 5, HideLiving: true, Now: chartNow})
	if byID(c, "p5")[0].Living {
		t.Fatal("old person hidden")
	}
	// The whole chart shows everybody.
	c = MakeChart(tr, ChartOptions{Up: 5, Down: 5, Now: chartNow})
	if c.Hidden != 0 || c.Nodes[0].Given != "G1" || c.Nodes[0].Partners[0].Given != "Spouse" {
		t.Fatalf("whole chart: %+v", c.Nodes[0])
	}
}

func TestChartCollapseAndLimits(t *testing.T) {
	// Cousins who married: their child has the same great-grandparents twice.
	tr := &Tree{ID: "t", People: []Person{
		{ID: "a"}, {ID: "b"}, // great-grandparents
		{ID: "x"}, {ID: "y"}, // their children (brother and sister)
		{ID: "x1"}, {ID: "y1"}, // cousins
		{ID: "k"}, // their child
	}, Families: []Family{
		{ID: "f1", Partners: []string{"a", "b"}, Children: []string{"x", "y"}},
		{ID: "f2", Partners: []string{"x"}, Children: []string{"x1"}},
		{ID: "f3", Partners: []string{"y"}, Children: []string{"y1"}},
		{ID: "f4", Partners: []string{"x1", "y1"}, Children: []string{"k"}},
	}}
	c := MakeChart(tr, ChartOptions{Root: "k", Up: 12, Now: chartNow})
	if n := byID(c, "a"); len(n) != 2 || n[0].Again == n[1].Again {
		t.Fatalf("a: %+v", n)
	}
	// Seen from the great-grandparents, k descends twice.
	c = MakeChart(tr, ChartOptions{Root: "a", Down: 12, Now: chartNow})
	if n := byID(c, "k"); len(n) != 2 || n[0].Again == n[1].Again {
		t.Fatalf("k: %+v", n)
	}
	// An unknown root: the tree's own, then the first person.
	if c := MakeChart(tr, ChartOptions{Root: "nobody"}); c.Root != "a" {
		t.Fatalf("root %q", c.Root)
	}
	if c := MakeChart(&Tree{}, ChartOptions{}); len(c.Nodes) != 0 || c.Nodes == nil {
		t.Fatal("empty tree")
	}
	// Generations are bounded, and so is the number of boxes.
	big := pedigree(14)
	c = MakeChart(big, ChartOptions{Up: 99, Now: chartNow})
	if c.Up > MaxChartGenerations || c.Up < 10 {
		t.Fatalf("up %d", c.Up)
	}
	if len(c.Nodes) > MaxChartNodes || !c.Cut {
		t.Fatalf("%d nodes, cut %v", len(c.Nodes), c.Cut)
	}
	// A wide family.
	wide := &Tree{People: []Person{{ID: "r"}}, Families: []Family{{ID: "f", Partners: []string{"r"}}}}
	for i := range MaxChildren {
		id := "c" + strconv.Itoa(i)
		wide.People = append(wide.People, Person{ID: id})
		wide.Families[0].Children = append(wide.Families[0].Children, id)
	}
	c = MakeChart(wide, ChartOptions{Down: 1})
	if len(c.Nodes) != MaxChildren+1 || c.Width != MaxChildren || c.Nodes[0].X != (MaxChildren-1)/2.0 {
		t.Fatalf("wide: %d nodes, width %v, root at %v", len(c.Nodes), c.Width, c.Nodes[0].X)
	}
}
