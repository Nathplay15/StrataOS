package photos

import "testing"

func TestSearchPlaces(t *testing.T) {
	got := SearchPlaces("lyon", 5)
	if len(got) == 0 || got[0].City != "Lyon" || got[0].Country != "FR" {
		t.Fatalf("lyon: %+v", got)
	}
	if got := SearchPlaces("saint-etienne", 3); len(got) == 0 || got[0].Country != "FR" {
		t.Fatalf("accents: %+v", got)
	}
	if got := SearchPlaces("  ", 5); len(got) != 0 {
		t.Fatalf("empty: %+v", got)
	}
	if got := SearchPlaces("a", 4); len(got) != 4 {
		t.Fatalf("limit: %d", len(got))
	}
}
