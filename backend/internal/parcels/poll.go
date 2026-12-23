package parcels

import (
	"slices"
	"sync"
	"time"
)

// Checking rules: how often the NAS asks a carrier, gently.
const (
	// StopAfter: a parcel still not delivered this long after it was added
	// is no longer checked (the user can still check it by hand).
	StopAfter = 60 * 24 * time.Hour
	// RefreshEvery: the "check now" button works once per parcel in this time.
	RefreshEvery = 2 * time.Minute
	// CarrierGap: time between two requests to the same carrier.
	CarrierGap = 3 * time.Second
	// minPause, maxPause: a carrier that asks to wait (429/503) is left
	// alone at least / at most this long.
	minPause = 15 * time.Minute
	maxPause = 24 * time.Hour
	// maxBackoff: the longest wait after failures.
	maxBackoff = 24 * time.Hour
)

// interval is the time to the next check after a successful one.
func interval(p *Parcel, now time.Time) time.Duration {
	switch p.Status {
	case Out:
		return 30 * time.Minute
	case Pickup:
		return 6 * time.Hour
	case Unknown:
		if now.Sub(p.Created) > 7*24*time.Hour {
			return 12 * time.Hour
		}
		return 3 * time.Hour
	}
	return 2 * time.Hour
}

// Backoff is the wait after fails failed checks in a row: 30 minutes,
// doubled each time, at most a day.
func Backoff(fails int) time.Duration {
	if fails < 1 {
		fails = 1
	}
	d := 30 * time.Minute
	for i := 1; i < fails && d < maxBackoff; i++ {
		d *= 2
	}
	return min(d, maxBackoff)
}

// Due returns the parcels to check at now: automatic, not done, not
// archived, not too old, their next check passed; oldest due first.
func (s *Store) Due(now time.Time) []Parcel {
	s.mu.RLock()
	out := []Parcel{}
	for _, p := range s.parcels {
		if p.Auto() && !p.Status.Done() && !p.Archived && !p.Check.Next.IsZero() && !p.Check.Next.After(now) && now.Sub(p.Created) < StopAfter {
			out = append(out, p.clone())
		}
	}
	s.mu.RUnlock()
	slices.SortFunc(out, func(a, b Parcel) int { return a.Check.Next.Compare(b.Check.Next) })
	return out
}

// Change is what a check changed: the status before and after.
type Change struct {
	Parcel Parcel
	From   Status
}

// Notify: the change is worth telling the people of the parcel (it was
// delivered, or waits to be collected, or something went wrong).
func (c Change) Notify() bool {
	to := c.Parcel.Status
	return to != c.From && (to == Delivered || to == Pickup || to == Problem)
}

// Apply records the result of a check of parcel id made at now. It returns
// the change, and whether the status changed. A parcel deleted or changed
// (new number or carrier) meanwhile is left alone.
func (s *Store) Apply(id, number, carrier string, res Result, err error, now time.Time) (Change, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.parcels[id]
	if !ok || p.Number != number || p.Carrier != carrier {
		return Change{}, false
	}
	n := p.clone()
	now = now.UTC().Truncate(time.Second)
	n.Check.Last = now
	from := n.Status
	if err != nil {
		n.Check.Fails++
		n.Check.Err = err.Error()
		n.Check.Next = now.Add(Backoff(n.Check.Fails))
		if rl, ok := err.(*RateLimitError); ok && rl.After > 0 {
			n.Check.Next = now.Add(max(Backoff(n.Check.Fails), min(rl.After, maxPause)))
		}
	} else {
		n.Check.Fails, n.Check.Err, n.Check.Found = 0, "", res.Found
		evs := cleanEvents(res.Events)
		if len(evs) > 0 && !slices.Equal(evs, n.Events) {
			n.Events = evs
			last := evs[len(evs)-1]
			// A status the owner set stays until the carrier says something new.
			n.Status, n.Manual, n.Note = last.Status, false, ""
			n.Updated = now
			if n.Status == Delivered {
				n.DeliveredAt = last.Time
			} else {
				n.DeliveredAt = time.Time{}
			}
		}
		n.Check.Next = now.Add(interval(&n, now))
	}
	if n.Status.Done() {
		n.Check.Next = time.Time{}
	}
	if s.save(&n) != nil {
		return Change{}, false
	}
	*p = n
	return Change{Parcel: n.clone(), From: from}, n.Status != from
}

// CanRefresh: the owner may ask for a check now (not more than once per
// RefreshEvery).
func (p *Parcel) CanRefresh(now time.Time) bool {
	return p.Auto() && now.Sub(p.Check.Last) >= RefreshEvery
}

// Pacer spaces the requests made to each carrier and keeps away from a
// carrier that asked to wait.
type Pacer struct {
	mu     sync.Mutex
	last   map[string]time.Time
	paused map[string]time.Time
}

// NewPacer makes an empty pacer.
func NewPacer() *Pacer {
	return &Pacer{last: map[string]time.Time{}, paused: map[string]time.Time{}}
}

// Paused: the carrier asked to wait until the returned time.
func (p *Pacer) Paused(carrier string, now time.Time) (time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t, ok := p.paused[carrier]
	return t, ok && now.Before(t)
}

// Pause keeps away from a carrier for d (between minPause and maxPause).
func (p *Pacer) Pause(carrier string, d time.Duration, now time.Time) {
	d = min(max(d, minPause), maxPause)
	p.mu.Lock()
	p.paused[carrier] = now.Add(d)
	p.mu.Unlock()
}

// Wait returns how long to wait before the next request to a carrier, and
// books that slot.
func (p *Pacer) Wait(carrier string, now time.Time) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := p.last[carrier].Add(CarrierGap)
	if next.Before(now) {
		next = now
	}
	p.last[carrier] = next
	return next.Sub(now)
}
