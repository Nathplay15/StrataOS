package tiering

// The index of the files kept in the cloud (SQLite, root-only). The source
// of truth is the extended attribute on each placeholder; the index is what
// makes start-up, reports, "bring everything back" and the clean-up of the
// bucket quick. It also keeps the file handle of each placeholder, so a
// placeholder renamed or moved inside its volume is still found.

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Index is the database of placeholders, objects to delete and events.
type Index struct{ db *sql.DB }

// Stub is one placeholder in the index.
type Stub struct {
	Key    string
	Rule   string
	Path   string
	Size   int64 // size of the file
	Freed  int64 // bytes freed on the NAS
	At     time.Time
	Handle []byte
	HType  int32
	// FSID is the identity of the filesystem holding the placeholder
	// (statfs f_fsid): a placeholder is only forgotten when its own
	// filesystem is mounted and it is not found there.
	FSID string
}

// Event is something the administrator should see (a file that could not
// come back, a program refused, a conflict).
type Event struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"` // recall-failed | refused | conflict | offload-failed
	Path string    `json:"path"`
	Msg  string    `json:"msg"`
	Seq  int64     `json:"seq"`
}

// OpenIndex opens (or creates) the index at file.
func OpenIndex(file string) (*Index, error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+file+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(FULL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS stubs (key TEXT PRIMARY KEY, rule TEXT NOT NULL, path TEXT NOT NULL, size INTEGER NOT NULL, freed INTEGER NOT NULL, at INTEGER NOT NULL, handle BLOB, htype INTEGER NOT NULL DEFAULT 0, fsid TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS stubs_rule ON stubs(rule)`,
		`CREATE INDEX IF NOT EXISTS stubs_path ON stubs(path)`,
		`CREATE TABLE IF NOT EXISTS purge (key TEXT PRIMARY KEY, after INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS events (seq INTEGER PRIMARY KEY AUTOINCREMENT, at INTEGER NOT NULL, kind TEXT NOT NULL, path TEXT NOT NULL, msg TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS runs (rule TEXT PRIMARY KEY, at INTEGER NOT NULL, moved INTEGER NOT NULL, bytes INTEGER NOT NULL, err TEXT NOT NULL)`,
	} {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	// Indexes made before the fsid column (development builds of 0.21).
	if _, err := db.Exec(`ALTER TABLE stubs ADD COLUMN fsid TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		db.Close()
		return nil, err
	}
	_ = os.Chmod(file, 0o600)
	return &Index{db: db}, nil
}

// Close closes the database.
func (x *Index) Close() error { return x.db.Close() }

// Put adds or replaces a placeholder.
func (x *Index) Put(s Stub) error {
	_, err := x.db.Exec(`INSERT OR REPLACE INTO stubs (key, rule, path, size, freed, at, handle, htype, fsid) VALUES (?,?,?,?,?,?,?,?,?)`,
		s.Key, s.Rule, s.Path, s.Size, s.Freed, s.At.Unix(), s.Handle, s.HType, s.FSID)
	return err
}

// SetPath records where a placeholder is now.
func (x *Index) SetPath(key, path string) error {
	_, err := x.db.Exec(`UPDATE stubs SET path = ? WHERE key = ?`, path, key)
	return err
}

// Get answers the placeholder of an object.
func (x *Index) Get(key string) (Stub, bool) {
	var s Stub
	var at int64
	err := x.db.QueryRow(`SELECT key, rule, path, size, freed, at, handle, htype, fsid FROM stubs WHERE key = ?`, key).
		Scan(&s.Key, &s.Rule, &s.Path, &s.Size, &s.Freed, &at, &s.Handle, &s.HType, &s.FSID)
	if err != nil {
		return s, false
	}
	s.At = time.Unix(at, 0)
	return s, true
}

// Remove forgets a placeholder; when purgeAfter is not zero its object is
// deleted from the bucket after that time.
func (x *Index) Remove(key string, purgeAfter time.Time) error {
	tx, err := x.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM stubs WHERE key = ?`, key); err != nil {
		return err
	}
	if !purgeAfter.IsZero() {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO purge (key, after) VALUES (?, ?)`, key, purgeAfter.Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Unpurge cancels the deletion of an object (a placeholder came back, from
// a snapshot for example).
func (x *Index) Unpurge(key string) error {
	_, err := x.db.Exec(`DELETE FROM purge WHERE key = ?`, key)
	return err
}

// Stubs lists the placeholders of a rule ("" = all).
func (x *Index) Stubs(rule string) ([]Stub, error) {
	q := `SELECT key, rule, path, size, freed, at, handle, htype, fsid FROM stubs`
	var args []any
	if rule != "" {
		q += ` WHERE rule = ?`
		args = append(args, rule)
	}
	rows, err := x.db.Query(q+` ORDER BY path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Stub
	for rows.Next() {
		var s Stub
		var at int64
		if err := rows.Scan(&s.Key, &s.Rule, &s.Path, &s.Size, &s.Freed, &at, &s.Handle, &s.HType, &s.FSID); err != nil {
			return nil, err
		}
		s.At = time.Unix(at, 0)
		out = append(out, s)
	}
	return out, rows.Err()
}

// Totals are the counts of a rule.
type Totals struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"` // size of the files in the cloud
	Freed int64 `json:"freed"` // space freed on the NAS
}

// Totals answers the counts per rule.
func (x *Index) Totals() (map[string]Totals, error) {
	rows, err := x.db.Query(`SELECT rule, COUNT(*), COALESCE(SUM(size),0), COALESCE(SUM(freed),0) FROM stubs GROUP BY rule`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Totals{}
	for rows.Next() {
		var r string
		var t Totals
		if err := rows.Scan(&r, &t.Files, &t.Bytes, &t.Freed); err != nil {
			return nil, err
		}
		out[r] = t
	}
	return out, rows.Err()
}

// DuePurges lists the objects whose deletion time has come.
func (x *Index) DuePurges(now time.Time) ([]string, error) {
	rows, err := x.db.Query(`SELECT key FROM purge WHERE after <= ? ORDER BY after LIMIT 1000`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// PendingPurges counts the objects waiting to be deleted.
func (x *Index) PendingPurges() int64 {
	var n int64
	_ = x.db.QueryRow(`SELECT COUNT(*) FROM purge`).Scan(&n)
	return n
}

// Purged forgets an object deleted from the bucket.
func (x *Index) Purged(key string) error {
	_, err := x.db.Exec(`DELETE FROM purge WHERE key = ?`, key)
	return err
}

// AddEvent records an event (the last 500 are kept).
func (x *Index) AddEvent(kind, path, msg string) {
	_, _ = x.db.Exec(`INSERT INTO events (at, kind, path, msg) VALUES (?,?,?,?)`, time.Now().Unix(), kind, path, msg)
	_, _ = x.db.Exec(`DELETE FROM events WHERE seq <= (SELECT MAX(seq) - 500 FROM events)`)
}

// Events lists the events after seq, newest last (at most limit).
func (x *Index) Events(after int64, limit int) ([]Event, error) {
	rows, err := x.db.Query(`SELECT seq, at, kind, path, msg FROM (SELECT * FROM events WHERE seq > ? ORDER BY seq DESC LIMIT ?) ORDER BY seq`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var at int64
		if err := rows.Scan(&e.Seq, &at, &e.Kind, &e.Path, &e.Msg); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Run is the result of the last pass of a rule.
type Run struct {
	At    time.Time `json:"at"`
	Moved int64     `json:"moved"`
	Bytes int64     `json:"bytes"`
	Err   string    `json:"error,omitempty"`
}

// SetRun records the last pass of a rule.
func (x *Index) SetRun(rule string, r Run) error {
	_, err := x.db.Exec(`INSERT OR REPLACE INTO runs (rule, at, moved, bytes, err) VALUES (?,?,?,?,?)`, rule, r.At.Unix(), r.Moved, r.Bytes, r.Err)
	return err
}

// Runs answers the last pass of every rule.
func (x *Index) Runs() map[string]Run {
	out := map[string]Run{}
	rows, err := x.db.Query(`SELECT rule, at, moved, bytes, err FROM runs`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var r Run
		var at int64
		if rows.Scan(&id, &at, &r.Moved, &r.Bytes, &r.Err) == nil {
			r.At = time.Unix(at, 0)
			out[id] = r
		}
	}
	return out
}

// ErrNoIndex is answered when the index is not open.
var ErrNoIndex = errors.New("tiering index not open")

// PlaceholdersUnder lists the placeholders under dir, from the index
// (read-only; none when cloud tiering was never used). Backups use it to
// leave them out.
func PlaceholdersUnder(dir string) ([]string, error) {
	if _, err := os.Stat(IndexFile); err != nil {
		return nil, nil
	}
	db, err := sql.Open("sqlite", "file:"+IndexFile+"?mode=ro&_pragma=busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT path FROM stubs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	dir = filepath.Clean(dir)
	var out []string
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil && strings.HasPrefix(p, dir+"/") {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

// globEscape escapes the wildcards of a path for restic and rsync patterns.
func globEscape(p string) string {
	r := strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)
	return r.Replace(p)
}

// RsyncFilter is an rsync merge file for a copy of src: each placeholder is
// hidden from the sending side (never read) and protected on the receiving
// side (the copy of the file made before it moved to the cloud stays).
func RsyncFilter(src string, paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		rel := strings.TrimPrefix(p, filepath.Clean(src))
		if strings.ContainsAny(rel, "\n\r") {
			continue
		}
		e := rel
		if strings.ContainsAny(rel, `*?[`) {
			e = globEscape(rel)
		}
		b.WriteString("H " + e + "\nP " + e + "\n")
	}
	return b.String()
}

// ResticExcludes is a restic exclude file of the placeholders.
func ResticExcludes(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		if strings.ContainsAny(p, "\n\r") {
			continue
		}
		b.WriteString(globEscape(p) + "\n")
	}
	return b.String()
}
