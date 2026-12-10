package tvapps

// The catalog updates itself: a newer one is published with the APT
// repository (https://nathplay15.github.io/StrataOS/tv/catalog.json and its
// detached signature catalog.json.asc, made by the Pages workflow with the
// archive key). The NAS checks it every day and on demand, verifies the
// signature with the archive key the package installed (the one APT
// trusts), validates it like the built-in catalog and keeps it in its data
// folder when it is newer. The built-in catalog stays the fallback: an
// offline NAS, a bad, unsigned or older download change nothing.
//
// An app that leaves the catalog leaves the store, but an app already in
// the TV's row keeps working (its last definition is kept) until it is
// removed from the row.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	// UpdateURL is where the signed catalog is published (its signature is
	// the same address + ".asc").
	UpdateURL = "https://nathplay15.github.io/StrataOS/tv/catalog.json"
	// Keyring is the archive key installed by the package.
	Keyring = "/usr/share/keyrings/strataos-archive.gpg"
)

// MaxDownload bounds the catalog and its signature.
const MaxDownload = 2 << 20

// Files in the data folder.
const (
	savedFile = "tv-catalog.json"     // the newest valid catalog downloaded
	sigFile   = "tv-catalog.json.asc" // its signature
	keptFile  = "tv-catalog-kept.json"
	metaFile  = "tv-catalog-meta.json"
	// Root-only test settings (the end-to-end tests): another address
	// (https, or a server on the NAS itself) and one more trusted key.
	TestURLFile     = "tv-catalog.url"
	TestKeyringFile = "tv-catalog.test-keyring.gpg"
)

// Meta is what the settings show about the updates.
type Meta struct {
	// Version of the catalog in use; Source "builtin" or "downloaded".
	Version int64  `json:"version"`
	Source  string `json:"source"`
	// Updated: when a newer catalog was last accepted.
	Updated time.Time `json:"updated,omitzero"`
	// Checked: the last check, and its error ("" when it went well).
	Checked time.Time `json:"checked,omitzero"`
	Error   string    `json:"error"`
}

// Store keeps the catalog in use.
type Store struct {
	dir     string
	builtin *Catalog

	mu   sync.Mutex
	cur  *Catalog
	kept map[string]App
	meta Meta
}

// NewStore opens the catalog of the data folder dir: the saved download
// when it is still valid, signed and newer than builtin, else builtin.
// inRow lists the ids of the TV's row (their definitions are kept when
// the catalog in use loses them).
func NewStore(dir string, builtin *Catalog, inRow []string) *Store {
	s := &Store{dir: dir, builtin: builtin, cur: builtin, kept: map[string]App{}}
	_ = s.readJSON(keptFile, &s.kept)
	_ = s.readJSON(metaFile, &s.meta)
	s.meta.Version, s.meta.Source = builtin.Version, "builtin"
	data, err1 := os.ReadFile(filepath.Join(dir, savedFile))
	sig, err2 := os.ReadFile(filepath.Join(dir, sigFile))
	if err1 == nil && err2 == nil {
		if c, err := s.verify(data, sig); err == nil {
			if c.Version > builtin.Version {
				s.cur, s.meta.Version, s.meta.Source = c, c.Version, "downloaded"
			} else {
				// A StrataOS update brought a newer catalog: the apps the
				// download had and this one lacks stay in the row.
				s.keep(c, builtin, inRow)
			}
		}
	}
	return s
}

// Current is the catalog in use.
func (s *Store) Current() *Catalog {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur
}

// Meta returns the state of the updates.
func (s *Store) Meta() Meta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta
}

// Find returns an app of the catalog, or the kept definition of an app of
// the row that left it (removed is then true).
func (s *Store) Find(id string) (a *App, removed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.cur.Find(id); a != nil {
		return a, false
	}
	if k, ok := s.kept[id]; ok {
		return &k, true
	}
	return nil, false
}

// Forget drops the kept definitions of apps no longer in the row.
func (s *Store) Forget(inRow []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for id := range s.kept {
		if !slices.Contains(inRow, id) || s.cur.Find(id) != nil {
			delete(s.kept, id)
			changed = true
		}
	}
	if changed {
		_ = s.writeJSON(keptFile, s.kept)
	}
}

// keep records the definitions of the row's apps that next lacks (s.mu
// held, or during NewStore).
func (s *Store) keep(prev, next *Catalog, inRow []string) {
	changed := false
	for _, id := range inRow {
		if next.Find(id) != nil {
			if _, ok := s.kept[id]; ok {
				delete(s.kept, id)
				changed = true
			}
			continue
		}
		if a := prev.Find(id); a != nil {
			s.kept[id] = *a
			changed = true
		}
	}
	if changed {
		_ = s.writeJSON(keptFile, s.kept)
	}
}

// keyrings are the trusted keys: the archive key, and the test key root
// may put in the data folder.
func (s *Store) keyrings() []PubKey {
	var keys []PubKey
	for _, p := range []string{Keyring, filepath.Join(s.dir, TestKeyringFile)} {
		if p != Keyring && !rootOnly(p) {
			continue
		}
		if b, err := os.ReadFile(p); err == nil {
			if k, err := ReadKeyring(b); err == nil {
				keys = append(keys, k...)
			}
		}
	}
	return keys
}

// rootOnly: a regular file of root that nobody else may change.
var rootOnly = func(p string) bool {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o022 != 0 {
		return false
	}
	return fileOwner(fi) == 0
}

func fileOwner(fi os.FileInfo) int {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid)
	}
	return -1
}

// verify checks the signature, then the catalog.
func (s *Store) verify(data, sig []byte) (*Catalog, error) {
	keys := s.keyrings()
	if len(keys) == 0 {
		return nil, errors.New("no archive key to check the app list with (" + Keyring + ")")
	}
	if _, err := Verify(sig, data, keys); err != nil {
		return nil, errors.New("the downloaded app list is not signed by StrataOS: ignored")
	}
	c, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("the downloaded app list is not valid: ignored (%v)", err)
	}
	return c, nil
}

// URL is where the catalog is checked: UpdateURL, or the test address
// root wrote in the data folder.
func (s *Store) URL() string {
	p := filepath.Join(s.dir, TestURLFile)
	if b, err := os.ReadFile(p); err == nil && rootOnly(p) {
		u := strings.TrimSpace(string(b))
		if pu, err := url.Parse(u); err == nil && (pu.Scheme == "https" || (pu.Scheme == "http" && strings.HasPrefix(pu.Host, "127.0.0.1:"))) {
			return u
		}
	}
	return UpdateURL
}

// Result is the outcome of a check.
type Result struct {
	Version int64 `json:"version"`
	Updated bool  `json:"updated"`
	// Added: apps of the new catalog that the previous one did not have.
	Added int `json:"added"`
}

// Check downloads the published catalog and uses it when it is signed,
// valid and newer. inRow: the ids of the TV's row.
func (s *Store) Check(ctx context.Context, client *http.Client, inRow []string) (Result, error) {
	res, err := s.check(ctx, client, inRow)
	s.mu.Lock()
	s.meta.Checked = time.Now().UTC().Truncate(time.Second)
	s.meta.Error = ""
	if err != nil {
		s.meta.Error = err.Error()
	}
	res.Version = s.cur.Version
	_ = s.writeJSON(metaFile, s.meta)
	s.mu.Unlock()
	return res, err
}

func (s *Store) check(ctx context.Context, client *http.Client, inRow []string) (Result, error) {
	u := s.URL()
	data, err := fetch(ctx, client, u)
	if err != nil {
		return Result{}, err
	}
	sig, err := fetch(ctx, client, u+".asc")
	if err != nil {
		return Result{}, errors.New("the app list has no signature: ignored")
	}
	c, err := s.verify(data, sig)
	if err != nil {
		return Result{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.Version <= s.cur.Version {
		return Result{}, nil // the same, or older: never go back
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return Result{}, err
	}
	if err := writeAtomic(filepath.Join(s.dir, sigFile), sig); err != nil {
		return Result{}, err
	}
	if err := writeAtomic(filepath.Join(s.dir, savedFile), data); err != nil {
		return Result{}, err
	}
	added := 0
	for _, a := range c.Apps {
		if s.cur.Find(a.ID) == nil {
			added++
		}
	}
	s.keep(s.cur, c, inRow)
	s.cur = c
	s.meta.Version, s.meta.Source, s.meta.Updated = c.Version, "downloaded", time.Now().UTC().Truncate(time.Second)
	return Result{Updated: true, Added: added}, nil
}

func fetch(ctx context.Context, client *http.Client, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("cannot reach the StrataOS website: is the NAS connected to the Internet?")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the StrataOS website answered %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxDownload+1))
	if err != nil {
		return nil, errors.New("the download of the app list was interrupted")
	}
	if len(b) > MaxDownload {
		return nil, errors.New("the app list is too big: ignored")
	}
	return b, nil
}

func (s *Store) readJSON(name string, v any) error {
	b, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func (s *Store) writeJSON(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, name), b)
}

func writeAtomic(p string, b []byte) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
