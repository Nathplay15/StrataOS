package emergency

import (
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Notice is something to tell an account after a change (a request made,
// an access opened…); the API sends it to that account's phones and e-mail.
type Notice struct {
	Owner string // whose vault
	To    string // who is told
	What  string // requested, withdrawn, denied, approved, opened, closed, viewed, removed
	By    string // the trusted person concerned
	When  time.Time
}

// Store holds the vaults of a data folder.
type Store struct {
	mu     sync.Mutex
	dir    string
	key    []byte
	vaults map[string]*Vault
	// Broken: vault files that could not be read (kept as they are).
	Broken int
}

// Open opens (creating it) the folder of the vaults and reads them all.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	key, err := loadKey(dir)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, key: key, vaults: map[string]*Vault{}}
	files, _ := filepath.Glob(filepath.Join(dir, "*.vault"))
	for _, f := range files {
		owner, err := hex.DecodeString(strings.TrimSuffix(filepath.Base(f), ".vault"))
		if err != nil || len(owner) == 0 {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			s.Broken++
			continue
		}
		var v Vault
		if err := unseal(key, string(owner), b, &v); err != nil || v.Owner != string(owner) {
			slog.Warn("emergency vault not readable", "file", f, "err", err)
			s.Broken++
			continue
		}
		s.vaults[v.Owner] = &v
	}
	return s, nil
}

func (s *Store) file(owner string) string {
	return filepath.Join(s.dir, hex.EncodeToString([]byte(owner))+".vault")
}

// save writes v (atomically: a new file renamed over the old one).
func (s *Store) save(v *Vault) error {
	b, err := seal(s.key, v.Owner, v)
	if err != nil {
		return err
	}
	p := s.file(v.Owner)
	tmp := p + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, p)
}

// update changes the vault of owner (made when missing) and saves it; the
// delays that ran out are applied first. Nothing changes when fn fails.
func (s *Store) update(owner string, now time.Time, fn func(v *Vault) ([]Notice, error)) ([]Notice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var v *Vault
	if old := s.vaults[owner]; old != nil {
		v = old.clone()
	} else {
		v = &Vault{Owner: owner}
	}
	out := v.tick(now)
	more, err := fn(v)
	if err != nil {
		return nil, err
	}
	v.prune()
	if err := s.save(v); err != nil {
		return nil, err
	}
	s.vaults[owner] = v
	return append(out, more...), nil
}

// tick opens the requests whose delay ran out and closes the accesses
// that reached their end.
func (v *Vault) tick(now time.Time) []Notice {
	var out []Notice
	for i := range v.Requests {
		r := &v.Requests[i]
		if r.State == StateWaiting && !now.Before(r.ReadyAt) {
			r.State, r.Opened, r.Until = StateOpen, now, now.Add(OpenFor)
			v.log(now, "", "opened", r.By)
			out = append(out, Notice{Owner: v.Owner, To: r.By, What: "opened", By: r.By, When: r.Until},
				Notice{Owner: v.Owner, To: v.Owner, What: "opened", By: r.By, When: r.Until})
		}
		if r.State == StateOpen && !now.Before(r.Until) {
			r.State, r.Ended = Expired, now
			v.log(now, "", "expired", r.By)
		}
	}
	return out
}

func (v *Vault) due(now time.Time) bool {
	for _, r := range v.Requests {
		if (r.State == StateWaiting && !now.Before(r.ReadyAt)) || (r.State == StateOpen && !now.Before(r.Until)) {
			return true
		}
	}
	return false
}

// Tick applies the delays that ran out in every vault.
func (s *Store) Tick(now time.Time) []Notice {
	s.mu.Lock()
	var owners []string
	for o, v := range s.vaults {
		if v.due(now) {
			owners = append(owners, o)
		}
	}
	s.mu.Unlock()
	var out []Notice
	for _, o := range owners {
		n, err := s.update(o, now, func(*Vault) ([]Notice, error) { return nil, nil })
		if err != nil {
			slog.Warn("emergency vault not saved", "owner", o, "err", err)
			continue
		}
		out = append(out, n...)
	}
	return out
}

// Get returns a copy of the vault of owner (empty when it has none). The
// delays that ran out are shown applied (Tick saves them).
func (s *Store) Get(owner string, now time.Time) Vault {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.vaults[owner]; v != nil {
		c := v.clone()
		c.tick(now)
		return *c
	}
	return Vault{Owner: owner, Entries: []Entry{}, Trusted: []Trusted{}, Requests: []Request{}, Journal: []Event{}}
}

// Has reports whether owner has a vault.
func (s *Store) Has(owner string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vaults[owner] != nil
}

// Count is the number of vaults with something in them.
func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, v := range s.vaults {
		if !v.Empty() {
			n++
		}
	}
	return n
}

// PutEntry adds (no ID) or changes an entry of owner's vault.
func (s *Store) PutEntry(owner string, e Entry, now time.Time) (Entry, error) {
	if err := e.Valid(); err != nil {
		return Entry{}, err
	}
	e.Updated = now
	_, err := s.update(owner, now, func(v *Vault) ([]Notice, error) {
		if e.ID == "" {
			if len(v.Entries) >= MaxEntries {
				return nil, invalid("too many entries (%d at most)", MaxEntries)
			}
			e.ID = newID()
			v.Entries = append(v.Entries, e)
			v.log(now, owner, "added", e.Title)
		} else {
			old := v.Entry(e.ID)
			if old == nil {
				return nil, ErrNotFound
			}
			*old = e
			v.log(now, owner, "changed", e.Title)
		}
		v.Updated = now
		return nil, nil
	})
	return e, err
}

// DeleteEntry deletes an entry of owner's vault.
func (s *Store) DeleteEntry(owner, id string, now time.Time) error {
	_, err := s.update(owner, now, func(v *Vault) ([]Notice, error) {
		i := slices.IndexFunc(v.Entries, func(e Entry) bool { return e.ID == id })
		if i < 0 {
			return nil, ErrNotFound
		}
		v.log(now, owner, "deleted", v.Entries[i].Title)
		v.Entries = slices.Delete(v.Entries, i, i+1)
		v.Updated = now
		return nil, nil
	})
	return err
}

// SetTrusted trusts user (or changes their delay). A waiting request keeps
// the end of delay it was given.
func (s *Store) SetTrusted(owner, user string, hours int, now time.Time) error {
	d := time.Duration(hours) * time.Hour
	if d < MinDelay || d > MaxDelay {
		return invalid("the waiting delay must be between %d hours and %d days", int(MinDelay.Hours()), int(MaxDelay.Hours()/24))
	}
	if user == "" || user == owner {
		return invalid("choose another account than yours")
	}
	_, err := s.update(owner, now, func(v *Vault) ([]Notice, error) {
		if t := v.TrustedOf(user); t != nil {
			if t.DelayHours != hours {
				t.DelayHours = hours
				v.log(now, owner, "delay", user)
			}
			return nil, nil
		}
		if len(v.Trusted) >= MaxTrusted {
			return nil, invalid("too many trusted people (%d at most)", MaxTrusted)
		}
		v.Trusted = append(v.Trusted, Trusted{User: user, DelayHours: hours, Added: now})
		v.log(now, owner, "trusted", user)
		return nil, nil
	})
	return err
}

// endOf ends the active request of user (state Removed or the given one).
func (v *Vault) endOf(user, state string, now time.Time) *Request {
	if r := v.Last(user); r != nil && r.Active() {
		r.State, r.Ended = state, now
		return r
	}
	return nil
}

// RemoveTrusted takes user out of the trusted people: their request ends.
func (s *Store) RemoveTrusted(owner, user string, now time.Time) ([]Notice, error) {
	return s.update(owner, now, func(v *Vault) ([]Notice, error) {
		i := slices.IndexFunc(v.Trusted, func(t Trusted) bool { return t.User == user })
		if i < 0 {
			return nil, ErrNotFound
		}
		v.Trusted = slices.Delete(v.Trusted, i, i+1)
		v.log(now, owner, "untrusted", user)
		if v.endOf(user, Removed, now) != nil {
			return []Notice{{Owner: owner, To: user, What: "removed", By: user, When: now}}, nil
		}
		return nil, nil
	})
}

// Ask makes a request of by for owner's vault.
func (s *Store) Ask(owner, by, reason string, now time.Time) (Request, []Notice, error) {
	reason = clean(reason, true)
	if tooLong(reason, MaxReason) {
		return Request{}, nil, invalid("the message is too long (%d characters at most)", MaxReason)
	}
	s.mu.Lock()
	exists := s.vaults[owner] != nil
	s.mu.Unlock()
	if !exists {
		return Request{}, nil, ErrNotTrusted
	}
	var req Request
	n, err := s.update(owner, now, func(v *Vault) ([]Notice, error) {
		t := v.TrustedOf(by)
		if t == nil || by == owner {
			return nil, ErrNotTrusted
		}
		if r := v.Last(by); r != nil {
			if r.Active() {
				return nil, ErrPending
			}
			// The pause after a refusal, unless the owner has trusted the
			// person again since (their own choice).
			if (r.State == Denied || r.State == Withdrawn) && now.Sub(r.Ended) < Cooldown && !t.Added.After(r.Ended) {
				return nil, ErrCooldown
			}
		}
		req = Request{ID: newID(), By: by, Reason: reason, Created: now, ReadyAt: now.Add(t.Delay()), State: StateWaiting}
		v.Requests = append(v.Requests, req)
		v.log(now, by, "requested", by)
		return []Notice{{Owner: owner, To: owner, What: "requested", By: by, When: req.ReadyAt}}, nil
	})
	if err != nil {
		return Request{}, nil, err
	}
	return req, n, nil
}

// Withdraw ends the request of by (waiting: withdrawn; open: closed).
func (s *Store) Withdraw(owner, by string, now time.Time) ([]Notice, error) {
	if !s.Has(owner) {
		return nil, ErrNotTrusted
	}
	return s.update(owner, now, func(v *Vault) ([]Notice, error) {
		r := v.Last(by)
		if r == nil || !r.Active() || by == owner {
			return nil, ErrNotFound
		}
		st := Withdrawn
		if r.State == StateOpen {
			st = Closed
		}
		r.State, r.Ended = st, now
		v.log(now, by, "withdrawn", by)
		return []Notice{{Owner: owner, To: owner, What: "withdrawn", By: by, When: now}}, nil
	})
}

// Deny is the owner refusing a waiting request, or closing an open access.
func (s *Store) Deny(owner, id string, now time.Time) ([]Notice, error) {
	return s.update(owner, now, func(v *Vault) ([]Notice, error) {
		r := v.Request(id)
		if r == nil {
			return nil, ErrNotFound
		}
		switch r.State {
		case StateWaiting:
			r.State = Denied
			v.log(now, owner, "denied", r.By)
		case StateOpen:
			r.State = Closed
			v.log(now, owner, "closed", r.By)
		default:
			return nil, ErrState
		}
		r.Ended = now
		return []Notice{{Owner: owner, To: r.By, What: r.State, By: r.By, When: now}}, nil
	})
}

// Approve is the owner opening a waiting request at once.
func (s *Store) Approve(owner, id string, now time.Time) ([]Notice, error) {
	return s.update(owner, now, func(v *Vault) ([]Notice, error) {
		r := v.Request(id)
		if r == nil {
			return nil, ErrNotFound
		}
		if r.State != StateWaiting {
			return nil, ErrState
		}
		r.State, r.Opened, r.Until = StateOpen, now, now.Add(OpenFor)
		v.log(now, owner, "approved", r.By)
		return []Notice{{Owner: owner, To: r.By, What: "approved", By: r.By, When: r.Until}}, nil
	})
}

// ErrNotOpen or ErrNotTrusted, for by reading owner's vault.
func (s *Store) access(owner, by string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.vaults[owner]
	if v == nil || v.TrustedOf(by) == nil {
		return ErrNotTrusted
	}
	c := v.clone()
	c.tick(now)
	if c.OpenFor(by, now) == nil {
		return ErrNotOpen
	}
	return nil
}

// viewGap: views of the same person closer than this make one line of the
// journal.
const viewGap = time.Hour

// Read returns owner's vault to by, a trusted person whose access is open
// (the owner reads it too). Views are written in the journal; the owner is
// told of the first one.
func (s *Store) Read(owner, by string, now time.Time) (Vault, []Notice, error) {
	if by == owner {
		return s.Get(owner, now), nil, nil
	}
	if err := s.access(owner, by, now); err != nil {
		return Vault{}, nil, err
	}
	var out Vault
	n, err := s.update(owner, now, func(v *Vault) ([]Notice, error) {
		r := v.OpenFor(by, now)
		if r == nil {
			return nil, ErrNotOpen
		}
		var n []Notice
		if !r.Viewed {
			r.Viewed = true
			n = append(n, Notice{Owner: owner, To: owner, What: "viewed", By: by, When: now})
		}
		recent := slices.ContainsFunc(v.Journal, func(e Event) bool { return e.By == by && e.What == "viewed" && now.Sub(e.Time) < viewGap })
		if !recent {
			v.log(now, by, "viewed", by)
		}
		out = *v.clone()
		return n, nil
	})
	if err != nil {
		return Vault{}, nil, err
	}
	return out, n, nil
}

// File returns the document entry id of owner's vault for by (the owner,
// or a trusted person whose access is open; their download is journaled).
func (s *Store) File(owner, by, id string, now time.Time) (Entry, error) {
	if by == owner {
		v := s.Get(owner, now)
		if e := v.Entry(id); e != nil && e.Kind == KindDocument {
			return *e, nil
		}
		return Entry{}, ErrNotFound
	}
	if err := s.access(owner, by, now); err != nil {
		return Entry{}, err
	}
	var out Entry
	_, err := s.update(owner, now, func(v *Vault) ([]Notice, error) {
		if v.OpenFor(by, now) == nil {
			return nil, ErrNotOpen
		}
		e := v.Entry(id)
		if e == nil || e.Kind != KindDocument {
			return nil, ErrNotFound
		}
		v.log(now, by, "file", e.Title)
		out = *e
		return nil, nil
	})
	return out, err
}

// Shared is a vault user is trusted with, as user sees it.
type Shared struct {
	Owner      string   `json:"owner"`
	DelayHours int      `json:"delayHours"`
	Request    *Request `json:"request"`
}

// SharedWith lists the vaults user is trusted with, with their last request.
func (s *Store) SharedWith(user string, now time.Time) []Shared {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Shared{}
	for _, v := range s.vaults {
		t := v.TrustedOf(user)
		if t == nil {
			continue
		}
		c := v.clone()
		c.tick(now)
		sh := Shared{Owner: v.Owner, DelayHours: t.DelayHours}
		if r := c.Last(user); r != nil {
			x := *r
			sh.Request = &x
		}
		out = append(out, sh)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Owner < out[j].Owner })
	return out
}

// ForgetUser deletes the vault of a deleted account and takes it out of
// the others (trust and requests): an account made later with the same
// name gets nothing of it. The journals keep the name.
func (s *Store) ForgetUser(name string, now time.Time) {
	s.mu.Lock()
	if s.vaults[name] != nil {
		delete(s.vaults, name)
	}
	if err := os.Remove(s.file(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("emergency vault not deleted", "owner", name, "err", err)
	}
	var owners []string
	for o, v := range s.vaults {
		if v.TrustedOf(name) != nil || slices.ContainsFunc(v.Requests, func(r Request) bool { return r.By == name && r.Active() }) {
			owners = append(owners, o)
		}
	}
	s.mu.Unlock()
	for _, o := range owners {
		_, err := s.update(o, now, func(v *Vault) ([]Notice, error) {
			v.Trusted = slices.DeleteFunc(v.Trusted, func(t Trusted) bool { return t.User == name })
			for i := range v.Requests {
				if r := &v.Requests[i]; r.By == name && r.Active() {
					r.State, r.Ended = Removed, now
				}
			}
			v.log(now, "", "untrusted", name)
			return nil, nil
		})
		if err != nil {
			slog.Warn("emergency vault not saved", "owner", o, "err", err)
		}
	}
}

// All returns every vault with something in it (configuration backup).
func (s *Store) All() []Vault {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Vault{}
	for _, v := range s.vaults {
		if !v.Empty() {
			out = append(out, *v.clone())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Owner < out[j].Owner })
	return out
}

// Import adds a vault from a configuration backup when owner has none
// (an existing vault is never overwritten). Its entries are checked
// again; requests still running are closed: on another NAS, or after a
// restore, a person asks again.
func (s *Store) Import(v Vault, now time.Time) error {
	if v.Owner == "" {
		return invalid("invalid vault")
	}
	if s.Has(v.Owner) {
		return nil
	}
	entries := []Entry{}
	for _, e := range v.Entries {
		if len(entries) >= MaxEntries {
			break
		}
		if e.Valid() == nil {
			if e.ID == "" {
				e.ID = newID()
			}
			entries = append(entries, e)
		}
	}
	trusted := []Trusted{}
	for _, t := range v.Trusted {
		d := t.Delay()
		if t.User != "" && t.User != v.Owner && d >= MinDelay && d <= MaxDelay && len(trusted) < MaxTrusted {
			trusted = append(trusted, t)
		}
	}
	_, err := s.update(v.Owner, now, func(x *Vault) ([]Notice, error) {
		x.Entries, x.Trusted, x.Journal = entries, trusted, slices.Clone(v.Journal)
		x.Requests = nil
		for _, r := range v.Requests {
			if r.Active() {
				r.State, r.Ended = Closed, now
			}
			x.Requests = append(x.Requests, r)
		}
		if n := len(x.Journal) - MaxJournal; n > 0 {
			x.Journal = x.Journal[n:]
		}
		x.log(now, "", "imported", "")
		x.Updated = v.Updated
		return nil, nil
	})
	return err
}
