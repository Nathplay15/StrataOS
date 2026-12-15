package api

import (
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"strataos/internal/store"
)

// Quotas counted while the bytes flow (web upload, copy, editor save, drop
// link upload). quotaRoom alone reads the last measured usage of a share
// (every 30 minutes) and the kernel usage of the account, so an upload of
// any size used to pass, and two uploads at once each saw the full room.
// A quotaBudget reserves every byte written against every constraint that
// holds the destination — each blocking share quota above it (a nested
// share still fills its parent) and the account quota of the volume — and
// the reservations of all the budgets in flight add up. When the operation
// ends, the net change is folded into the measured usage of the shares, so
// the next operation starts from a fresh number instead of the last scan.
// Administrators stay exempt, like quotaRoom: a full share still turns
// read-only for them once the scan flips it (readOnlyReason).

var errQuotaExceeded = &Error{Status: http.StatusInsufficientStorage, Msg: "quota exceeded"}

// quotaConstraint is one limit holding a destination: room is how many more
// bytes it accepted when the budget opened. share names the shared folder
// for a share quota (its measured usage is updated at the end), "" for the
// account quota of a volume (the kernel recounts it once files are chowned).
type quotaConstraint struct {
	key   string // reservations of concurrent budgets add up per key
	room  int64
	share string
	path  string // share path, or the mount point of the account quota
}

// quotaConstraints lists the limits holding abs for user.
func (s *Server) quotaConstraints(user string, admin bool, abs string) []quotaConstraint {
	if admin {
		return nil
	}
	var out []quotaConstraint
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			if sh.QuotaGB > 0 && sh.QuotaBlock && (abs == sh.Path || strings.HasPrefix(abs, sh.Path+"/")) {
				out = append(out, quotaConstraint{
					key: "share:" + sh.Path, room: int64(sh.QuotaGB*1e9) - sh.Used,
					share: sh.Name, path: sh.Path,
				})
			}
		}
	})
	best := ""
	var q struct{ used, limit int64 }
	for _, uq := range s.userQuotas(user) {
		mp := filepath.Clean(uq.MountPoint)
		if uq.Limit > 0 && (abs == mp || strings.HasPrefix(abs, mp+"/")) && len(mp) > len(best) {
			best, q.used, q.limit = mp, uq.Used, uq.Limit
		}
	}
	if best != "" {
		out = append(out, quotaConstraint{key: "user:" + user + "@" + best, room: q.limit - q.used, path: best})
	}
	return out
}

// quotaInflight: bytes written by the budgets still running, per constraint.
var quotaInflight = struct {
	sync.Mutex
	m map[string]int64
}{m: map[string]int64{}}

// quotaBudget counts one operation's writes against its constraints.
// credit is what the operation frees at the same place (the file an upload
// or a save replaces): only the net growth must fit.
type quotaBudget struct {
	s       *Server
	cons    []quotaConstraint
	credit  int64
	written int64
	done    bool
}

func (s *Server) newQuotaBudget(user string, admin bool, abs string, credit int64) *quotaBudget {
	return &quotaBudget{s: s, cons: s.quotaConstraints(user, admin, abs), credit: credit}
}

// remaining is how many more bytes may still be written (-1: no limit),
// counting the other budgets in flight.
func (b *quotaBudget) remaining() int64 {
	if b == nil || len(b.cons) == 0 {
		return -1
	}
	quotaInflight.Lock()
	defer quotaInflight.Unlock()
	room := int64(-1)
	for _, c := range b.cons {
		if r := c.room + b.credit - quotaInflight.m[c.key]; room < 0 || r < room {
			room = r
		}
	}
	if room < 0 {
		room = 0
	}
	return room
}

// writer wraps w so writes stop at the quota: the part that fits is
// written, then errQuotaExceeded. A nil or unlimited budget writes through.
func (b *quotaBudget) writer(w io.Writer) io.Writer {
	if b == nil || len(b.cons) == 0 {
		return w
	}
	return &quotaWriter{b: b, w: w}
}

type quotaWriter struct {
	b *quotaBudget
	w io.Writer
}

func (q *quotaWriter) Write(p []byte) (int, error) {
	b := q.b
	// Reserve before writing: two flows racing for the last bytes must not
	// both pass the check and overshoot together.
	quotaInflight.Lock()
	allowed := int64(len(p))
	for _, c := range b.cons {
		if r := c.room + b.credit - quotaInflight.m[c.key]; r < allowed {
			allowed = r
		}
	}
	if allowed > 0 {
		for _, c := range b.cons {
			quotaInflight.m[c.key] += allowed
		}
	}
	quotaInflight.Unlock()
	if allowed <= 0 {
		return 0, errQuotaExceeded
	}
	n, err := q.w.Write(p[:allowed])
	if int64(n) < allowed {
		quotaInflight.Lock()
		for _, c := range b.cons {
			quotaInflight.m[c.key] -= allowed - int64(n)
		}
		quotaInflight.Unlock()
	}
	b.written += int64(n)
	if err == nil && int64(n) < int64(len(p)) {
		err = errQuotaExceeded
	}
	return n, err
}

// finish ends the budget: the reservations are released and delta, the net
// change of the destination (bytes kept minus bytes freed there), is folded
// into the measured usage of the shares. A share pushed over its quota by
// this operation is re-measured at once, so it turns read-only without
// waiting for the periodic scan. Safe to call once; later calls do nothing.
func (b *quotaBudget) finish(delta int64) {
	if b == nil || b.done {
		return
	}
	b.done = true
	quotaInflight.Lock()
	for _, c := range b.cons {
		if quotaInflight.m[c.key] -= b.written; quotaInflight.m[c.key] <= 0 {
			delete(quotaInflight.m, c.key)
		}
	}
	quotaInflight.Unlock()
	if delta != 0 {
		b.s.shareUsedDelta(b.cons, delta)
	}
}

// shareUsedDelta folds delta into the measured usage of the shares of cons
// and re-measures at once a share this pushes over its quota.
func (s *Server) shareUsedDelta(cons []quotaConstraint, delta int64) {
	crossed := false
	for _, c := range cons {
		if c.share == "" {
			continue
		}
		_ = s.store.Update(func(st *store.State) error {
			if sh := st.Share(c.share); sh != nil {
				was := float64(sh.Used) >= sh.QuotaGB*1e9
				sh.Used = max(sh.Used+delta, 0)
				if !was && sh.QuotaBlock && sh.QuotaGB > 0 && float64(sh.Used) >= sh.QuotaGB*1e9 {
					crossed = true
				}
			}
			return nil
		})
	}
	if crossed {
		s.bg.Add(1)
		go func() {
			defer s.bg.Done()
			s.checkShareQuotas()
		}()
	}
}

// shareUsedDeltaAt folds delta into every blocking share quota holding abs
// (the source of a move: its shares lose the bytes the destination gained).
func (s *Server) shareUsedDeltaAt(abs string, delta int64) {
	var cons []quotaConstraint
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			if sh.QuotaGB > 0 && sh.QuotaBlock && (abs == sh.Path || strings.HasPrefix(abs, sh.Path+"/")) {
				cons = append(cons, quotaConstraint{share: sh.Name, path: sh.Path})
			}
		}
	})
	s.shareUsedDelta(cons, delta)
}

// renameQuota checks a rename (or a same-root move) of size bytes from
// fromAbs to toAbs: entering a quota share the source is not already in
// must fit its room, counting the budgets in flight. It returns the
// constraints to fold the move into once it happened (delta +size at the
// destination shares, -size at the source shares).
func (s *Server) renameQuota(user string, admin bool, fromAbs, toAbs string, size int64) (dst, src []quotaConstraint, err error) {
	for _, c := range s.quotaConstraints(user, admin, toAbs) {
		if fromAbs == c.path || strings.HasPrefix(fromAbs, c.path+"/") {
			continue // already counted there
		}
		dst = append(dst, c)
	}
	if len(dst) > 0 {
		b := &quotaBudget{s: s, cons: dst}
		if room := b.remaining(); room >= 0 && size > room {
			return nil, nil, errQuotaExceeded
		}
	}
	for _, c := range s.quotaConstraints(user, admin, fromAbs) {
		if toAbs == c.path || strings.HasPrefix(toAbs, c.path+"/") {
			continue
		}
		src = append(src, c)
	}
	return dst, src, nil
}

// treeSize is the total size of the regular files of rel in rt (symlinks
// and special files count for nothing, like the quota scan's du of a tree
// moved as a whole, near enough for a room check).
func treeSize(rt *os.Root, rel string) int64 {
	var size int64
	_ = fs.WalkDir(rt.FS(), rel, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return size
}
