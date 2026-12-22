package api

// Staged rollout of StrataOS updates (0.19.1, release/staged.go): the
// automatic update of a NAS outside the early group installs a new version
// only some days after its release, unless it fixes a security problem.

import (
	"regexp"
	"strings"
	"time"

	"strataos/internal/release"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/system"
)

var debVersionRe = regexp.MustCompile(`^[0-9][A-Za-z0-9.+~:-]*$`)

// stagedWait is how long a NAS outside the early group waits.
func stagedWait(c store.AutoUpdates) time.Duration {
	d := c.WaitDays
	if d <= 0 {
		d = release.DefaultWaitDays
	}
	return time.Duration(d) * 24 * time.Hour
}

// stagedEarly: the NAS joined the early group, or follows the beta channel
// (it asked for new versions first).
func stagedEarly(c store.AutoUpdates) bool {
	return c.Early || system.Channel() == "beta"
}

// strataOffers lists the versions of StrataOS newer than installed, up to
// apt's candidate, with their date and security flag. It remembers when
// this NAS first saw each one (the date of a package without one).
func (s *Server) strataOffers(installed, candidate string, now time.Time) []release.Offer {
	if candidate == "" || candidate == "(none)" {
		return nil
	}
	out, _ := sys.Run("apt-cache", "madison", "strataos")
	var versions []string
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(l, "|")
		if len(f) != 3 {
			continue
		}
		v := strings.TrimSpace(f[1])
		if !debVersionRe.MatchString(v) || release.Compare(v, candidate) > 0 || (installed != "" && release.Compare(v, installed) <= 0) {
			continue
		}
		if !strings.Contains(strings.Join(versions, " ")+" ", " "+v+" ") {
			versions = append(versions, v)
		}
	}
	if len(versions) == 0 && debVersionRe.MatchString(candidate) && (installed == "" || release.Compare(candidate, installed) > 0) {
		versions = []string{candidate}
	}
	show, _ := sys.Run("apt-cache", "show", "strataos")
	meta := release.ParseShow(show)
	var old map[string]time.Time
	s.store.Read(func(st *store.State) { old = st.Updates.Seen })
	seen := map[string]time.Time{}
	for _, v := range versions {
		t, ok := old[v]
		if !ok {
			t = now
		}
		seen[v] = t
	}
	if !sameTimes(seen, old) {
		_ = s.store.Update(func(st *store.State) error {
			st.Updates.Seen = seen
			if len(seen) == 0 {
				st.Updates.Seen = nil
			}
			return nil
		})
	}
	offers := make([]release.Offer, 0, len(versions))
	for _, v := range versions {
		o := release.Offer{Version: v, Released: seen[v]}
		if m, ok := meta[v]; ok {
			o.Security = m.Security
			if !m.Released.IsZero() && m.Released.Before(now) {
				o.Released = m.Released
			}
		}
		offers = append(offers, o)
	}
	return offers
}

func sameTimes(a, b map[string]time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || !w.Equal(v) {
			return false
		}
	}
	return true
}
