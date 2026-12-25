// Package passpolicy holds the password rules of the NAS (Control Panel ›
// Users and groups › Advanced): a minimum length, a mix of kinds of
// characters, no password made of the login name, no common password, and
// an optional expiry. The zero Policy is the rule StrataOS always had
// (8 characters at least), so an upgraded NAS refuses nothing new until an
// administrator asks for it. Rules apply when a password is set; a password
// already in use is never invalidated by a rule (only by the expiry).
//
// The package is pure: the API (internal/api/passpolicy.go) stores the
// policy in the settings and calls Check everywhere a password is set.
package passpolicy

import (
	"bufio"
	_ "embed"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Bounds of the settings.
const (
	BaseLength      = 8   // the minimum StrataOS always required
	MaxLength       = 64  // the highest minimum an administrator may ask for
	MaxPassword     = 512 // longer passwords are refused (bcrypt, chpasswd)
	MaxExpiryDays   = 3650
	MinExpiryDays   = 7
	DefaultWarnDays = 14
	MaxWarnDays     = 60
)

// Policy is what an administrator chose. The zero value is the old rule.
type Policy struct {
	// MinLength: 0 = BaseLength.
	MinLength int `json:"minLength,omitempty"`
	// Mixed: at least three kinds of characters among lowercase letters,
	// capital letters, digits and symbols.
	Mixed bool `json:"mixed,omitempty"`
	// NoName: the password may not contain the login name (nor the login
	// name backwards), whatever the case.
	NoName bool `json:"noName,omitempty"`
	// NoCommon: the passwords people pick most often are refused (a short
	// embedded list), and so are passwords made of one repeated character.
	NoCommon bool `json:"noCommon,omitempty"`
	// ExpiryDays: a password must be changed after this many days (0 = never).
	ExpiryDays int `json:"expiryDays,omitempty"`
	// WarnDays: the person is told this many days before (0 = DefaultWarnDays).
	WarnDays int `json:"warnDays,omitempty"`
	// ExpirySince: when the expiry was turned on. A password is never
	// counted older than that, so turning the expiry on gives everyone a
	// full period before the first forced change.
	ExpirySince time.Time `json:"expirySince,omitzero"`
}

// Min is the minimum length that applies.
func (p Policy) Min() int {
	if p.MinLength < BaseLength {
		return BaseLength
	}
	return p.MinLength
}

// Warn is the warning period that applies (days).
func (p Policy) Warn() int {
	if p.WarnDays <= 0 {
		return DefaultWarnDays
	}
	return p.WarnDays
}

// Normalize checks the settings an administrator sends and fills the
// derived fields; prev is the policy in force (ExpirySince is kept while
// the expiry stays on, set to now when it is turned on).
func Normalize(p *Policy, prev Policy, now time.Time) error {
	if p.MinLength != 0 && (p.MinLength < BaseLength || p.MinLength > MaxLength) {
		return fmt.Errorf("the minimum length must be between %d and %d characters", BaseLength, MaxLength)
	}
	if p.MinLength == BaseLength {
		p.MinLength = 0
	}
	if p.ExpiryDays != 0 && (p.ExpiryDays < MinExpiryDays || p.ExpiryDays > MaxExpiryDays) {
		return fmt.Errorf("the password validity must be between %d and %d days", MinExpiryDays, MaxExpiryDays)
	}
	if p.WarnDays < 0 || p.WarnDays > MaxWarnDays {
		return fmt.Errorf("the warning must come between 0 and %d days before", MaxWarnDays)
	}
	if p.ExpiryDays > 0 && p.WarnDays >= p.ExpiryDays {
		p.WarnDays = p.ExpiryDays / 2
		if p.WarnDays == 0 {
			p.WarnDays = 1
		}
	}
	switch {
	case p.ExpiryDays == 0:
		p.ExpirySince, p.WarnDays = time.Time{}, 0
	case prev.ExpiryDays > 0 && !prev.ExpirySince.IsZero():
		p.ExpirySince = prev.ExpirySince
	default:
		p.ExpirySince = now.UTC().Truncate(time.Second)
	}
	return nil
}

//go:embed common.txt
var commonTxt string

var common = func() map[string]bool {
	m := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(commonTxt))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l != "" && !strings.HasPrefix(l, "#") {
			m[strings.ToLower(l)] = true
		}
	}
	return m
}()

// Common reports whether a password is one of the common ones (case ignored).
func Common(pw string) bool { return common[strings.ToLower(pw)] }

// Kinds counts the kinds of characters of a password: lowercase letters,
// capital letters, digits, other characters (symbols, spaces).
func Kinds(pw string) int {
	var lo, up, di, ot bool
	for _, r := range pw {
		switch {
		case unicode.IsLower(r):
			lo = true
		case unicode.IsUpper(r):
			up = true
		case unicode.IsDigit(r):
			di = true
		default:
			ot = true
		}
	}
	n := 0
	for _, b := range []bool{lo, up, di, ot} {
		if b {
			n++
		}
	}
	return n
}

func repeated(pw string) bool {
	first, _ := utf8.DecodeRuneInString(pw)
	for _, r := range pw {
		if r != first {
			return false
		}
	}
	return true
}

func reverse(s string) string {
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}

// Check tells why a new password is refused for the account name (nil: it
// is accepted). The messages are plain sentences (translated by the API).
func Check(p Policy, name, pw string) error {
	n := utf8.RuneCountInString(pw)
	if n < p.Min() {
		if p.Min() == BaseLength {
			return fmt.Errorf("password must be at least 8 characters")
		}
		return fmt.Errorf("password must be at least %d characters", p.Min())
	}
	if len(pw) > MaxPassword {
		return fmt.Errorf("password is too long")
	}
	if strings.ContainsAny(pw, "\n\r:\x00") {
		return fmt.Errorf("password contains forbidden characters")
	}
	if p.Mixed && Kinds(pw) < 3 {
		return fmt.Errorf("password must mix at least three kinds of characters: lowercase letters, capital letters, digits, symbols")
	}
	if p.NoName && name != "" {
		low, nm := strings.ToLower(pw), strings.ToLower(name)
		if strings.Contains(low, nm) || strings.Contains(low, reverse(nm)) {
			return fmt.Errorf("password may not contain the login name")
		}
	}
	if p.NoCommon && (Common(pw) || repeated(pw)) {
		return fmt.Errorf("this password is too common: choose another one")
	}
	return nil
}

// Expiry is when a password set at changed expires under p (zero: never).
// A password older than the expiry setting counts from ExpirySince.
func Expiry(p Policy, changed time.Time) time.Time {
	if p.ExpiryDays <= 0 {
		return time.Time{}
	}
	from := changed
	if from.Before(p.ExpirySince) {
		from = p.ExpirySince
	}
	if from.IsZero() {
		return time.Time{}
	}
	return from.Add(time.Duration(p.ExpiryDays) * 24 * time.Hour)
}

// State of a password at now: "expired", "soon" (within the warning
// period) or "" (fine or no expiry), and when it expires.
func State(p Policy, changed, now time.Time) (string, time.Time) {
	end := Expiry(p, changed)
	switch {
	case end.IsZero():
		return "", end
	case !now.Before(end):
		return "expired", end
	case now.Add(time.Duration(p.Warn()) * 24 * time.Hour).After(end):
		return "soon", end
	}
	return "", end
}
