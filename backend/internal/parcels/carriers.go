package parcels

import (
	"net/url"
	"regexp"
	"strings"
)

// Carrier is a delivery company the app knows.
type Carrier struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Auto: the status is fetched by the NAS (a public tracking service
	// that needs no account). Otherwise the app keeps a manual status and
	// a link to the carrier's own tracking page.
	Auto bool `json:"auto"`
	// page is the public tracking page, %s the number (escaped).
	page string
}

// Other is the carrier id of a parcel whose carrier the app does not know:
// a manual status and, optionally, a link given by the user.
const Other = "other"

// Carriers lists the known carriers. Only Chronopost is fetched: its
// tracking web service (trackSkybillV2, published WSDL) asks for the number
// and a language only. La Poste/Colissimo, DHL, UPS and the others offer
// tracking APIs only to registered accounts (an API key), and their web
// pages are not meant to be read by programs: for them the app shows a link
// to their page and a status the user sets.
var Carriers = []Carrier{
	{ID: "laposte", Name: "La Poste / Colissimo", page: "https://www.laposte.fr/outils/suivre-vos-envois?code=%s"},
	{ID: "chronopost", Name: "Chronopost", Auto: true, page: "https://www.chronopost.fr/tracking-no-cms/suivi-page?listeNumerosLT=%s"},
	{ID: "dhl", Name: "DHL", page: "https://www.dhl.com/fr-fr/home/suivi.html?tracking-id=%s"},
	{ID: "ups", Name: "UPS", page: "https://www.ups.com/track?tracknum=%s"},
	{ID: "dpd", Name: "DPD", page: "https://trace.dpd.fr/fr/trace/%s"},
	{ID: "gls", Name: "GLS", page: "https://gls-group.com/FR/fr/suivi-colis/?match=%s"},
	{ID: "mondialrelay", Name: "Mondial Relay", page: "https://www.mondialrelay.fr/suivi-de-colis/?numeroExpedition=%s"},
	{ID: "colisprive", Name: "Colis Privé", page: "https://www.colisprive.com/moncolis/pages/detailColis.aspx?numColis=%s"},
	{ID: "fedex", Name: "FedEx", page: "https://www.fedex.com/fedextrack/?trknbr=%s"},
	{ID: "usps", Name: "USPS", page: "https://tools.usps.com/go/TrackConfirmAction?tLabels=%s"},
	{ID: "amazon", Name: "Amazon", page: "https://www.amazon.fr/gp/your-account/order-history"},
	{ID: Other, Name: "Other"},
}

// CarrierByID returns a known carrier.
func CarrierByID(id string) (Carrier, bool) {
	for _, c := range Carriers {
		if c.ID == id {
			return c, true
		}
	}
	return Carrier{}, false
}

// Link is the public tracking page of a number at a carrier ("" when unknown).
func Link(carrier, number string) string {
	c, ok := CarrierByID(carrier)
	if !ok || c.page == "" {
		return ""
	}
	if !strings.Contains(c.page, "%s") {
		return c.page
	}
	return strings.Replace(c.page, "%s", url.QueryEscape(number), 1)
}

var (
	spaceRe = regexp.MustCompile(`[\s\-.]+`)
	numRe   = regexp.MustCompile(`^[A-Z0-9]{6,40}$`)
	s10Re   = regexp.MustCompile(`^[A-Z]{2}(\d{8})(\d)[A-Z]{2}$`)
	digits  = regexp.MustCompile(`^\d+$`)
	// Colissimo / La Poste: a digit and a letter, then 11 digits (6A…, 8R…, 1K…).
	colissimoRe = regexp.MustCompile(`^\d[A-Z]\d{11}$`)
	upsRe       = regexp.MustCompile(`^1Z[0-9A-Z]{16}$`)
	amazonRe    = regexp.MustCompile(`^TBA\d{12}$`)
	dhlJJDRe    = regexp.MustCompile(`^(JJD|JVGL)\d{10,20}$`)
)

// Normalize takes the spaces, dashes and dots out of a pasted number and
// puts it in capitals; ok is false when it does not look like a number.
func Normalize(s string) (string, bool) {
	n := strings.ToUpper(spaceRe.ReplaceAllString(strings.TrimSpace(s), ""))
	return n, numRe.MatchString(n)
}

// S10Valid checks the check digit of a UPU S10 number (two letters, eight
// digits, a check digit, two letters: registered letters, Colissimo
// international, EMS…).
func S10Valid(n string) bool {
	m := s10Re.FindStringSubmatch(n)
	if m == nil {
		return false
	}
	w := []int{8, 6, 4, 2, 3, 5, 9, 7}
	sum := 0
	for i, r := range m[1] {
		sum += int(r-'0') * w[i]
	}
	c := 11 - sum%11
	switch c {
	case 10:
		c = 0
	case 11:
		c = 5
	}
	return int(m[2][0]-'0') == c
}

// Detect guesses the carrier of a normalized number: the best guess first,
// then the other likely ones. Nothing found: the user picks it.
func Detect(n string) []string {
	switch {
	case upsRe.MatchString(n):
		return []string{"ups"}
	case amazonRe.MatchString(n):
		return []string{"amazon"}
	case dhlJJDRe.MatchString(n):
		return []string{"dhl"}
	case colissimoRe.MatchString(n):
		return []string{"laposte"}
	case s10Re.MatchString(n) && strings.HasSuffix(n, "FR"):
		// French S10 numbers: Chronopost uses the X… series and EMS (E…),
		// La Poste the others (Colissimo international, registered letters).
		if n[0] == 'X' || n[0] == 'E' {
			return []string{"chronopost", "laposte"}
		}
		return []string{"laposte", "chronopost"}
	case s10Re.MatchString(n):
		// A foreign post office's number: once in France, La Poste carries it.
		return []string{"laposte"}
	case digits.MatchString(n):
		switch len(n) {
		case 8:
			return []string{"mondialrelay"}
		case 10:
			return []string{"dhl", "colisprive"}
		case 11:
			return []string{"gls", "dhl"}
		case 12:
			return []string{"fedex", "dhl", "mondialrelay"}
		case 14:
			return []string{"dpd", "gls"}
		case 15:
			return []string{"fedex", "chronopost"}
		case 20, 22:
			if n[0] == '9' {
				return []string{"usps"}
			}
			return []string{"dhl"}
		}
		if len(n) > 12 && len(n) <= 20 {
			return []string{"dhl"}
		}
	}
	return []string{}
}
