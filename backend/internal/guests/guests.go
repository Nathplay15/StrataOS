// Package guests holds the "Babysitter and guests" app: the house book of an
// account (guest Wi-Fi, house instructions, emergency contacts) and the
// temporary guest passes that show it, without a NAS account, at
// /g/<token>. The package is pure (validation, tokens, states, the view a
// guest gets); the API (internal/api/h_guests.go) stores the books and passes
// in the state and serves them.
//
// A pass is a bearer token: 24 random bytes (192 bits), so it cannot be
// guessed; it always expires (MaxDays at most), can be revoked, and shows only
// the sections chosen when it was given. It opens nothing else of the NAS.
package guests

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits of a house book and of a pass.
const (
	MaxTitle        = 80
	MaxInstructions = 8000
	MaxContacts     = 20
	MaxContactName  = 80
	MaxPhone        = 40
	MaxContactNote  = 200
	MaxPassName     = 80
	MaxPassNote     = 1000
	MaxShare        = 50
	// MaxActive: passes not yet expired nor revoked, per house book.
	MaxActive = 50
	// MaxVisits: the openings kept per pass (newest last).
	MaxVisits = 20
	// KeepEnded: an expired or revoked pass stays listed (its openings
	// with it) this long, then it is forgotten.
	KeepEnded = 30 * 24 * time.Hour
	// MinDuration is the shortest pass.
	MinDuration = 15 * time.Minute
	// DefaultMaxDays: the longest pass unless the administrator changes it;
	// LimitMaxDays is the most the administrator can set.
	DefaultMaxDays = 30
	LimitMaxDays   = 365
)

// Wi-Fi modes of a house book.
const (
	WiFiNone    = ""
	WiFiHotspot = "hotspot" // the access point of the NAS (administrators only)
	WiFiManual  = "manual"  // a network typed by the owner (the home router's)
)

// Contact is an emergency contact.
type Contact struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
	Note  string `json:"note,omitempty"`
}

// WiFi is the network a guest may join.
type WiFi struct {
	Mode string `json:"mode"` // "" (none), "hotspot" or "manual": always sent, the page reads it
	SSID string `json:"ssid,omitempty"`
	// Password of a manual network ("" for an open one).
	Password string `json:"password,omitempty"`
	// Security: "WPA" (WPA/WPA2/WPA3), "WEP" or "nopass".
	Security string `json:"security,omitempty"`
	Hidden   bool   `json:"hidden,omitempty"`
}

// Home is the house book of an account: what its guests may be shown.
type Home struct {
	Owner        string    `json:"owner"`
	Title        string    `json:"title,omitempty"`
	WiFi         WiFi      `json:"wifi"`
	Instructions string    `json:"instructions,omitempty"`
	Contacts     []Contact `json:"contacts"`
	// Users and Groups may also change the book and give passes.
	Users   []string  `json:"users"`
	Groups  []string  `json:"groups"`
	Updated time.Time `json:"updated"`
}

// Visit is one opening of a pass.
type Visit struct {
	Time time.Time `json:"time"`
	IP   string    `json:"ip"`
}

// Pass is a guest pass.
type Pass struct {
	// ID names the pass in the owner's API; Token is the secret in the
	// guest's address. They are different, so the list of passes an
	// administrator sees never needs the tokens.
	ID    string `json:"id"`
	Token string `json:"token"`
	// Home is the owner of the house book shown.
	Home string `json:"home"`
	// Name: who the pass is for ("Julie, babysitter").
	Name string `json:"name"`
	// Note: a message for this guest only.
	Note string `json:"note,omitempty"`
	// The sections shown.
	WiFi         bool      `json:"wifi"`
	Instructions bool      `json:"instructions"`
	Contacts     bool      `json:"contacts"`
	Created      time.Time `json:"created"`
	CreatedBy    string    `json:"createdBy"`
	Expires      time.Time `json:"expires"`
	Revoked      time.Time `json:"revoked,omitzero"`
	RevokedBy    string    `json:"revokedBy,omitempty"`
	Opens        int       `json:"opens"`
	Visits       []Visit   `json:"visits"`
}

// Pass states.
const (
	Active  = "active"
	Expired = "expired"
	Revoked = "revoked"
)

// State of the pass at now.
func (p *Pass) State(now time.Time) string {
	switch {
	case !p.Revoked.IsZero():
		return Revoked
	case !now.Before(p.Expires):
		return Expired
	}
	return Active
}

// Ended returns when the pass stopped working (zero while active).
func (p *Pass) Ended(now time.Time) time.Time {
	switch p.State(now) {
	case Revoked:
		return p.Revoked
	case Expired:
		return p.Expires
	}
	return time.Time{}
}

// ValidationError is a refused input, said to the person.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(msg string) error { return &ValidationError{Msg: msg} }

// NewToken returns a pass token: 24 random bytes, URL-safe (32 characters).
func NewToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// NewID returns the management ID of a pass.
func NewID() string {
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

var tokenRe = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

// ValidToken tells whether s has the shape of a pass token (checked before
// any lookup: anything else is refused at once).
func ValidToken(s string) bool { return tokenRe.MatchString(s) }

// SameToken compares two tokens in constant time.
func SameToken(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// clean drops control characters (keeping line breaks when multiline) and
// trims the text.
func clean(s string, multiline bool) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if r == '\n' && multiline {
			return r
		}
		if r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) || r == ' ' || r == ' ' || r == '‮' || r == '‭' {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

func tooLong(s string, n int) bool { return utf8.RuneCountInString(s) > n }

var phoneRe = regexp.MustCompile(`^\+?[0-9][0-9 ().\-/]*$`)

// Normalize cleans a house book and checks it. hotspotAllowed: the caller
// may choose the NAS's access point.
func Normalize(h *Home, hotspotAllowed bool) error {
	h.Title = clean(h.Title, false)
	if tooLong(h.Title, MaxTitle) {
		return invalid("The name of the house is too long.")
	}
	h.Instructions = strings.ReplaceAll(h.Instructions, "\r\n", "\n")
	h.Instructions = clean(h.Instructions, true)
	if tooLong(h.Instructions, MaxInstructions) {
		return invalid("The house instructions are too long (8000 characters at most).")
	}
	if len(h.Contacts) > MaxContacts {
		return invalid("Too many emergency contacts (20 at most).")
	}
	out := make([]Contact, 0, len(h.Contacts))
	for _, c := range h.Contacts {
		c.Name, c.Phone, c.Note = clean(c.Name, false), clean(c.Phone, false), clean(c.Note, false)
		if c.Name == "" && c.Phone == "" && c.Note == "" {
			continue
		}
		if c.Name == "" {
			return invalid("Each emergency contact needs a name.")
		}
		if tooLong(c.Name, MaxContactName) || tooLong(c.Note, MaxContactNote) {
			return invalid("An emergency contact is too long.")
		}
		if c.Phone != "" && (len(c.Phone) > MaxPhone || !phoneRe.MatchString(c.Phone)) {
			return invalid("A phone number may only have digits, spaces, + ( ) . - and /.")
		}
		out = append(out, c)
	}
	h.Contacts = out
	w := &h.WiFi
	w.SSID = clean(w.SSID, false)
	switch w.Mode {
	case WiFiNone:
		*w = WiFi{}
	case WiFiHotspot:
		if !hotspotAllowed {
			return invalid("Only an administrator can give the Wi-Fi of the NAS.")
		}
		*w = WiFi{Mode: WiFiHotspot} // read live from the access point
	case WiFiManual:
		if w.SSID == "" || len(w.SSID) > 32 {
			return invalid("Enter the name of the Wi-Fi network (32 characters at most).")
		}
		switch w.Security {
		case "", "WPA":
			w.Security = "WPA"
			if n := len(w.Password); n < 8 || n > 63 {
				return invalid("A WPA Wi-Fi password has 8 to 63 characters.")
			}
		case "WEP":
			if w.Password == "" || len(w.Password) > 64 {
				return invalid("Enter the Wi-Fi password.")
			}
		case "nopass":
			w.Password = ""
		default:
			return invalid("Unknown Wi-Fi security.")
		}
		if strings.ContainsFunc(w.Password, unicode.IsControl) {
			return invalid("The Wi-Fi password has characters that cannot be typed.")
		}
	default:
		return invalid("Unknown Wi-Fi choice.")
	}
	if len(h.Users) > MaxShare || len(h.Groups) > MaxShare {
		return invalid("Shared with too many people.")
	}
	h.Users = uniq(h.Users, h.Owner)
	h.Groups = uniq(h.Groups, "")
	return nil
}

func uniq(in []string, drop string) []string {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && s != drop && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

// CanEdit tells whether user (member of groups) may change the book and give
// its passes.
func (h *Home) CanEdit(user string, groups []string) bool {
	if user == "" {
		return false
	}
	if user == h.Owner || slices.Contains(h.Users, user) {
		return true
	}
	for _, g := range groups {
		if slices.Contains(h.Groups, g) {
			return true
		}
	}
	return false
}

// PassInput is what the giver of a pass chooses.
type PassInput struct {
	Name         string    `json:"name"`
	Note         string    `json:"note"`
	WiFi         bool      `json:"wifi"`
	Instructions bool      `json:"instructions"`
	Contacts     bool      `json:"contacts"`
	Expires      time.Time `json:"expires"`
}

// CheckPass cleans and checks a pass input at now, with the longest
// duration allowed.
func CheckPass(in *PassInput, now time.Time, maxDays int) error {
	in.Name = clean(in.Name, false)
	in.Note = clean(strings.ReplaceAll(in.Note, "\r\n", "\n"), true)
	if in.Name == "" {
		return invalid("Say who the pass is for.")
	}
	if tooLong(in.Name, MaxPassName) || tooLong(in.Note, MaxPassNote) {
		return invalid("The name or the message of the pass is too long.")
	}
	if !in.WiFi && !in.Instructions && !in.Contacts && in.Note == "" {
		return invalid("Choose at least one thing to show to the guest.")
	}
	if maxDays <= 0 {
		maxDays = DefaultMaxDays
	}
	if in.Expires.IsZero() {
		return invalid("Choose until when the pass works.")
	}
	if in.Expires.Before(now.Add(MinDuration)) {
		return invalid("The end of the pass must be at least 15 minutes from now.")
	}
	if in.Expires.After(now.Add(time.Duration(maxDays)*24*time.Hour + time.Minute)) {
		return invalid(fmt.Sprintf("A pass lasts %d days at most.", maxDays))
	}
	in.Expires = in.Expires.UTC().Truncate(time.Second)
	return nil
}

// Prune drops the passes ended more than KeepEnded ago.
func Prune(passes []*Pass, now time.Time) []*Pass {
	return slices.DeleteFunc(passes, func(p *Pass) bool {
		e := p.Ended(now)
		return !e.IsZero() && now.Sub(e) > KeepEnded
	})
}

// ActiveCount counts the active passes of a house book.
func ActiveCount(passes []*Pass, home string, now time.Time) int {
	n := 0
	for _, p := range passes {
		if p.Home == home && p.State(now) == Active {
			n++
		}
	}
	return n
}

// AddVisit records an opening (the newest MaxVisits are kept).
func (p *Pass) AddVisit(v Visit) {
	p.Opens++
	p.Visits = append(p.Visits, v)
	if len(p.Visits) > MaxVisits {
		p.Visits = slices.Clone(p.Visits[len(p.Visits)-MaxVisits:])
	}
}

// WiFiQR is the text of a Wi-Fi QR code (the "WIFI:" format phones read
// with their camera).
func WiFiQR(w WiFi) string {
	esc := strings.NewReplacer(`\`, `\\`, `;`, `\;`, `,`, `\,`, `:`, `\:`, `"`, `\"`)
	sec := w.Security
	if sec == "" {
		sec = "WPA"
	}
	var b strings.Builder
	b.WriteString("WIFI:T:" + sec + ";S:" + esc.Replace(w.SSID) + ";")
	if sec != "nopass" {
		b.WriteString("P:" + esc.Replace(w.Password) + ";")
	}
	if w.Hidden {
		b.WriteString("H:true;")
	}
	b.WriteString(";")
	return b.String()
}

// GuestWiFi is the Wi-Fi a guest sees.
type GuestWiFi struct {
	SSID     string `json:"ssid"`
	Password string `json:"password,omitempty"`
	Security string `json:"security"`
	Hidden   bool   `json:"hidden,omitempty"`
	QR       string `json:"qr"`
}

// GuestView is everything a pass shows: only the sections chosen.
type GuestView struct {
	Title        string     `json:"title"`
	Name         string     `json:"name"`
	Note         string     `json:"note,omitempty"`
	Expires      time.Time  `json:"expires"`
	WiFi         *GuestWiFi `json:"wifi,omitempty"`
	Instructions string     `json:"instructions,omitempty"`
	Contacts     []Contact  `json:"contacts,omitempty"`
}

// View builds what the guest of p sees from its house book. wifi is the
// network to show (the hotspot's, resolved by the caller, or the book's
// manual one); nil when there is none.
func View(p *Pass, h *Home, wifi *WiFi) GuestView {
	v := GuestView{Title: h.Title, Name: p.Name, Note: p.Note, Expires: p.Expires}
	if p.WiFi && wifi != nil && wifi.SSID != "" {
		sec := wifi.Security
		if sec == "" {
			sec = "WPA"
		}
		v.WiFi = &GuestWiFi{SSID: wifi.SSID, Password: wifi.Password, Security: sec, Hidden: wifi.Hidden, QR: WiFiQR(*wifi)}
	}
	if p.Instructions {
		v.Instructions = h.Instructions
	}
	if p.Contacts && len(h.Contacts) > 0 {
		v.Contacts = slices.Clone(h.Contacts)
	}
	return v
}
