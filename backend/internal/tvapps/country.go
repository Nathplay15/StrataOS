package tvapps

// The store shows first what fits the NAS: the services of its country
// (from its time zone), then those offered everywhere; the services of
// other countries come last, under "Other countries".

import (
	"bufio"
	"io"
	"os"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// ZoneTab is the time zone table of tzdata (country code, coordinates,
// zone name).
var ZoneTab = "/usr/share/zoneinfo/zone.tab"

// CountryOfTimezone returns the country of a time zone ("" if unknown:
// UTC, Etc/…).
func CountryOfTimezone(tz string, tab io.Reader) string {
	if tz == "" || tab == nil {
		return ""
	}
	sc := bufio.NewScanner(tab)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) >= 3 && !strings.HasPrefix(f[0], "#") && f[2] == tz && countryR.MatchString(f[0]) {
			return f[0]
		}
	}
	return ""
}

// Country is the country of the NAS from its time zone.
func Country(tz string) string {
	f, err := os.Open(ZoneTab)
	if err != nil {
		return ""
	}
	defer f.Close()
	return CountryOfTimezone(tz, f)
}

// langCountries: the countries of each interface language, used when the
// time zone says nothing.
var langCountries = map[string][]string{
	"fr": {"FR", "BE", "CH", "LU", "MC", "CA"},
	"en": {"GB", "US", "IE", "CA", "AU", "NZ"},
	"es": {"ES", "MX", "AR", "CO", "CL", "PE"},
	"de": {"DE", "AT", "CH", "LU"},
	"it": {"IT", "CH"},
	"pt": {"PT", "BR"},
	"nl": {"NL", "BE"},
	"zh": {"CN", "TW", "HK"},
}

// Preferred returns the countries whose services fit the NAS: its own
// country when known, else those of its language.
func Preferred(country, lang string) []string {
	if country != "" {
		return []string{country}
	}
	return langCountries[lang]
}

// Rank orders an app for these countries: 0 a service of one of them, 1
// a service offered everywhere, 2 a service of other countries.
func Rank(a *App, preferred []string) int {
	if len(a.Countries) == 0 {
		return 1
	}
	for _, c := range preferred {
		if slices.Contains(a.Countries, c) {
			return 0
		}
	}
	return 2
}

// Placed is an app in the store's order.
type Placed struct {
	App *App
	// Other: a service of other countries (shown under "Other countries").
	Other bool
}

// Sorted is the store's order: group by group, the services of the
// preferred countries first, then those offered everywhere, each in
// catalog order; then the services of other countries, group by group.
func Sorted(c *Catalog, preferred []string) []Placed {
	var out, other []Placed
	for _, g := range Groups {
		for rank := 0; rank <= 2; rank++ {
			for i := range c.Apps {
				a := &c.Apps[i]
				if a.Group != g || Rank(a, preferred) != rank {
					continue
				}
				if rank == 2 {
					other = append(other, Placed{App: a, Other: true})
				} else {
					out = append(out, Placed{App: a})
				}
			}
		}
	}
	return append(out, other...)
}

// Matches: the name holds the search, accents and case ignored ("equipe"
// finds L'Équipe), as the TV's store searches.
func Matches(name, q string) bool {
	q = fold(strings.TrimSpace(q))
	return q == "" || strings.Contains(fold(name), q)
}

func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}
