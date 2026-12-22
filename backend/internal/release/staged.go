package release

// Staged rollout (0.19.1): a NAS in the "early" group installs a new
// StrataOS automatically as soon as it is published; the others wait some
// days (7 by default) after its release, so that a problem found by the
// early ones is fixed first. A release flagged as a security fix is
// installed at once everywhere. Nothing is sent anywhere: each NAS decides
// from the metadata of the packages (packaging/build-deb.sh writes them)
// or, without them, from when it first saw a version.

import (
	"slices"
	"strings"
	"time"
)

// DefaultWaitDays is how long a NAS outside the early group waits.
const DefaultWaitDays = 7

// Fields of the package's control file written by build-deb.sh.
const (
	FieldReleased = "Strata-Released" // RFC 3339 time the package was built for release
	FieldSecurity = "Strata-Security" // "yes" for a release that fixes a security problem
)

// Meta is what the repository says about a version of the package.
type Meta struct {
	Released time.Time
	Security bool
}

// ParseShow reads the records of `apt-cache show strataos` (one per
// version) into their metadata.
func ParseShow(out string) map[string]Meta {
	res := map[string]Meta{}
	for _, rec := range strings.Split(out, "\n\n") {
		var v string
		var m Meta
		for _, l := range strings.Split(rec, "\n") {
			k, val, ok := strings.Cut(l, ":")
			if !ok || strings.HasPrefix(l, " ") {
				continue
			}
			val = strings.TrimSpace(val)
			switch k {
			case "Version":
				v = val
			case FieldReleased:
				if t, err := time.Parse(time.RFC3339, val); err == nil {
					m.Released = t
				}
			case FieldSecurity:
				m.Security = strings.EqualFold(val, "yes")
			}
		}
		if v == "" {
			continue
		}
		// The installed record and the repository's may both be listed:
		// keep what one of them knows.
		if old, ok := res[v]; ok {
			if m.Released.IsZero() {
				m.Released = old.Released
			}
			m.Security = m.Security || old.Security
		}
		res[v] = m
	}
	return res
}

// Offer is a newer version the NAS may install.
type Offer struct {
	Version  string    `json:"version"`
	Released time.Time `json:"released"` // the package's date, else when this NAS first saw it
	Security bool      `json:"security,omitempty"`
}

// ReadyAt is when a NAS outside the early group installs it.
func (o Offer) ReadyAt(wait time.Duration) time.Time {
	if o.Security {
		return o.Released
	}
	return o.Released.Add(wait)
}

// StagedPick chooses the version an automatic update installs now: the
// newest offer that is a security fix, or older than wait, or any newest one
// for an early NAS ("" when none is ready). held is the newest offer when
// it waits (zero Version when nothing waits).
func StagedPick(offers []Offer, installed string, early bool, wait time.Duration, now time.Time) (pick string, held Offer) {
	var newer []Offer
	for _, o := range offers {
		if installed == "" || Compare(o.Version, installed) > 0 {
			newer = append(newer, o)
		}
	}
	slices.SortFunc(newer, func(a, b Offer) int { return Compare(b.Version, a.Version) })
	for i, o := range newer {
		if early || !now.Before(o.ReadyAt(wait)) {
			pick = o.Version
			if i > 0 {
				held = newer[0]
			}
			return pick, held
		}
	}
	if len(newer) > 0 {
		held = newer[0]
	}
	return "", held
}
