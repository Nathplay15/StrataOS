package photos

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// SearchPlaces finds towns of the offline list by the start of their name
// (accents and case ignored), the most populated first. Nothing leaves the NAS.
func SearchPlaces(q string, n int) []Place {
	q = foldPlace(strings.TrimSpace(q))
	if q == "" || n <= 0 {
		return []Place{}
	}
	places.once.Do(loadPlaces)
	var prefix, inside []Place
	for _, p := range places.list {
		name := foldPlace(p.City)
		switch {
		case strings.HasPrefix(name, q):
			prefix = append(prefix, p)
		case len(q) >= 3 && strings.Contains(name, q):
			inside = append(inside, p)
		}
	}
	byPop := func(a, b Place) int {
		switch {
		case a.pop > b.pop:
			return -1
		case a.pop < b.pop:
			return 1
		}
		return a.ID - b.ID
	}
	slices.SortFunc(prefix, byPop)
	slices.SortFunc(inside, byPop)
	out := append(prefix, inside...)
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func foldPlace(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	r, _, err := transform.String(t, s)
	if err != nil {
		r = s
	}
	return strings.ToLower(r)
}
