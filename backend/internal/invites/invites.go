// Package invites holds the invitation links of Users and groups (Add ›
// Invite): an administrator makes a link valid a number of days and uses,
// with groups and a quota chosen in advance; the person who opens it picks
// a login name and a password, and the account is either created at once
// or waits in the applications list for an administrator's approval.
//
// A link is a bearer token: 32 random bytes (256 bits), shown once to the
// administrator and stored only as its SHA-256, so the state file (and a
// copy of it) never lets anyone rebuild a link. A token is single-purpose
// (it only opens the invitation page), always expires, has a use limit and
// can be revoked. The password of an application waiting for approval is
// kept sealed (AES-256-GCM under a random key of this NAS, outside the
// state file and the configuration backup) until it is approved or
// refused, then wiped.
//
// The package is pure apart from the seal key; the API
// (internal/api/h_invites.go) stores invitations and applications in the
// state and serves them.
package invites

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits.
const (
	MaxDays         = 30
	DefaultDays     = 7
	MaxUses         = 50
	MaxNote         = 200
	MaxGroups       = 20
	MaxQuotaGB      = 100000
	MaxActive       = 50 // usable invitations at once
	MaxApplications = 100
	MaxFullName     = 80
	MaxEmail        = 120
	// ApplicationDays: an application nobody answered is dropped (with its
	// sealed password) after this many days.
	ApplicationDays = 30
	// Keep: expired, revoked and used-up invitations stay listed this long.
	Keep = 7 * 24 * time.Hour
)

// Invite is one invitation link (its token is never stored).
type Invite struct {
	ID        string    `json:"id"`
	TokenHash string    `json:"tokenHash"`
	Note      string    `json:"note,omitempty"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"createdBy"`
	Expires   time.Time `json:"expires"`
	MaxUses   int       `json:"maxUses"`
	Uses      int       `json:"uses"`
	Groups    []string  `json:"groups,omitempty"`
	// QuotaGB: disk quota of the new account on every volume with quotas on (0 = none).
	QuotaGB float64 `json:"quotaGb,omitempty"`
	// Approval: accounts wait in the applications list for an administrator.
	Approval  bool      `json:"approval,omitempty"`
	Revoked   time.Time `json:"revoked,omitzero"`
	RevokedBy string    `json:"revokedBy,omitempty"`
}

// Application is an account waiting for approval.
type Application struct {
	ID       string    `json:"id"`
	InviteID string    `json:"inviteId"`
	Username string    `json:"username"`
	FullName string    `json:"fullName,omitempty"`
	Email    string    `json:"email,omitempty"`
	At       time.Time `json:"at"`
	IP       string    `json:"ip,omitempty"`
	// Groups, QuotaGB: copied from the invitation when the person applied
	// (a revoked invitation does not change what was offered).
	Groups  []string `json:"groups,omitempty"`
	QuotaGB float64  `json:"quotaGb,omitempty"`
	// Sealed: the password, sealed (Seal); wiped when answered.
	Sealed string `json:"sealed"`
}

// States of an invitation.
const (
	Active  = "active"
	Expired = "expired"
	Revoked = "revoked"
	UsedUp  = "used"
)

// State of an invitation at now.
func (v *Invite) State(now time.Time) string {
	switch {
	case !v.Revoked.IsZero():
		return Revoked
	case !now.Before(v.Expires):
		return Expired
	case v.MaxUses > 0 && v.Uses >= v.MaxUses:
		return UsedUp
	}
	return Active
}

// Stale reports an invitation that can be forgotten (no longer usable for Keep).
func (v *Invite) Stale(now time.Time) bool {
	switch v.State(now) {
	case Active:
		return false
	case Revoked:
		return now.Sub(v.Revoked) > Keep
	case Expired:
		return now.Sub(v.Expires) > Keep
	}
	// Used up: kept until it expires, then for Keep.
	return now.Sub(v.Expires) > Keep
}

// NewToken returns a fresh link token (43 URL-safe characters) and its hash.
func NewToken() (token, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, Hash(token), nil
}

// NewID returns a short random identifier (not secret).
func NewID() string {
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

var tokenRe = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// ValidToken reports whether s has the shape of a token.
func ValidToken(s string) bool { return tokenRe.MatchString(s) }

// Hash is the stored form of a token (SHA-256, hex): the token has 256
// random bits, so a plain hash cannot be reversed.
func Hash(token string) string {
	h := sha256.Sum256([]byte("strataos-invite/1/" + token))
	return hex.EncodeToString(h[:])
}

// Matches compares a token with a stored hash in constant time.
func Matches(hash, token string) bool {
	return subtle.ConstantTimeCompare([]byte(hash), []byte(Hash(token))) == 1
}

// Find returns the invitation of a token among list (every one compared,
// in constant time), or nil.
func Find(list []*Invite, token string) *Invite {
	if !ValidToken(token) {
		return nil
	}
	want := Hash(token)
	var found *Invite
	for _, v := range list {
		if subtle.ConstantTimeCompare([]byte(v.TokenHash), []byte(want)) == 1 {
			found = v
		}
	}
	return found
}

// Request is what an administrator sends to make an invitation.
type Request struct {
	Note     string   `json:"note"`
	Days     int      `json:"days"`
	Uses     int      `json:"uses"`
	Groups   []string `json:"groups"`
	QuotaGB  float64  `json:"quotaGb"`
	Approval bool     `json:"approval"`
}

func cleanText(s string, max int) (string, error) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", fmt.Errorf("invalid characters")
	}
	if utf8.RuneCountInString(s) > max {
		return "", fmt.Errorf("text too long (%d characters at most)", max)
	}
	return s, nil
}

// Make checks a request and builds the invitation (without its token hash).
func Make(r Request, by string, now time.Time) (*Invite, error) {
	note, err := cleanText(r.Note, MaxNote)
	if err != nil {
		return nil, err
	}
	if r.Days == 0 {
		r.Days = DefaultDays
	}
	if r.Days < 1 || r.Days > MaxDays {
		return nil, fmt.Errorf("an invitation is valid between 1 and %d days", MaxDays)
	}
	if r.Uses < 1 || r.Uses > MaxUses {
		return nil, fmt.Errorf("an invitation can be used between 1 and %d times", MaxUses)
	}
	if len(r.Groups) > MaxGroups {
		return nil, fmt.Errorf("too many groups")
	}
	if r.QuotaGB < 0 || r.QuotaGB > MaxQuotaGB {
		return nil, fmt.Errorf("invalid quota")
	}
	seen := map[string]bool{}
	groups := []string{}
	for _, g := range r.Groups {
		if !seen[g] {
			seen[g] = true
			groups = append(groups, g)
		}
	}
	return &Invite{
		ID: NewID(), Note: note, Created: now.UTC(), CreatedBy: by,
		Expires: now.UTC().Add(time.Duration(r.Days) * 24 * time.Hour), MaxUses: r.Uses,
		Groups: groups, QuotaGB: r.QuotaGB, Approval: r.Approval,
	}, nil
}

// CleanApplicant checks the optional fields a person types.
func CleanApplicant(fullName, email string) (string, string, error) {
	fn, err := cleanText(fullName, MaxFullName)
	if err != nil {
		return "", "", err
	}
	em, err := cleanText(email, MaxEmail)
	if err != nil {
		return "", "", err
	}
	if em != "" && (!strings.Contains(em, "@") || strings.ContainsAny(em, " <>,;\"")) {
		return "", "", fmt.Errorf("invalid e-mail address")
	}
	return fn, em, nil
}
