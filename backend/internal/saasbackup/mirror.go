package saasbackup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Layout of an account's folder:
//
//	<Folder>/<user>/Mail/<mail folder>/<date> <subject> [<id>].eml
//	<Folder>/<user>/Contacts/<address book>.vcf
//	<Folder>/<user>/Calendars/<calendar>.ics
//	<Folder>/<user>/Files/<the drive's folders and files>
//	<Folder>/.versions/<date>/<user>/…   previous versions (no datastore)
//	<Folder>/.strata-saas/<user>.json    what was copied (incremental runs)
const (
	VersionsDir = ".versions"
	stateDir    = ".strata-saas"
	stampLayout = "2006-01-02_150405"
)

// Stats counts what a run did.
type Stats struct {
	Users   int      `json:"users"`
	New     int      `json:"new"`
	Changed int      `json:"changed"`
	Deleted int      `json:"deleted"`
	Bytes   int64    `json:"bytes"`
	Errors  int      `json:"errors"`
	First   []string `json:"first,omitempty"` // the first errors
}

func (s *Stats) fail(format string, a ...any) {
	s.Errors++
	if len(s.First) < 10 {
		s.First = append(s.First, fmt.Sprintf(format, a...))
	}
}

// Summary is one line for the history.
func (s Stats) Summary() string {
	msg := fmt.Sprintf("%d account(s): %d new, %d changed, %d deleted item(s), %s downloaded", s.Users, s.New, s.Changed, s.Deleted, human(s.Bytes))
	if s.Errors > 0 {
		msg += fmt.Sprintf("; %d error(s)", s.Errors)
	}
	return msg
}

func human(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	d, e := int64(u), 0
	for m := n / u; m >= u; m /= u {
		d *= u
		e++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(d), "KMGTPE"[e])
}

// mirror writes the copy of one user inside the account's folder.
type mirror struct {
	root  *os.Root // the account's folder
	user  string   // folder of the user (sanitized email)
	stamp string   // versions folder of this run ("" with a datastore: restic keeps the versions)
	stats *Stats
}

// Clean makes one safe path component of a name from a provider.
func Clean(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 32 || r == 127:
			b.WriteRune('_')
		case strings.ContainsRune(`/\:*?"<>|`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s := strings.Trim(strings.TrimSpace(b.String()), ".")
	s = strings.TrimSpace(s)
	for len(s) > 150 {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	if s == "" {
		return "_"
	}
	return s
}

// shortID is a short stable tag of a provider id (unique names).
func shortID(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:4])
}

// withID inserts " [tag]" before the extension of a file name.
func withID(name, id string) string {
	ext := path.Ext(name)
	if len(ext) > 10 || ext == name {
		ext = ""
	}
	return strings.TrimSuffix(name, ext) + " [" + shortID(id) + "]" + ext
}

func (m *mirror) abs(rel string) string { return path.Join(m.user, rel) }

// keepOld moves the current version of rel into the versions folder.
func (m *mirror) keepOld(rel string) error {
	if m.stamp == "" {
		return m.root.RemoveAll(m.abs(rel))
	}
	dst := path.Join(VersionsDir, m.stamp, m.user, rel)
	if err := m.root.MkdirAll(path.Dir(dst), 0o755); err != nil {
		return err
	}
	if _, err := m.root.Lstat(dst); err == nil {
		_ = m.root.RemoveAll(dst)
	}
	return m.root.Rename(m.abs(rel), dst)
}

func (m *mirror) exists(rel string) bool {
	_, err := m.root.Lstat(m.abs(rel))
	return err == nil
}

// write stores r at rel (the previous content becomes a version).
func (m *mirror) write(rel string, r io.Reader, mod time.Time) (int64, error) {
	p := m.abs(rel)
	if err := m.root.MkdirAll(path.Dir(p), 0o755); err != nil {
		return 0, err
	}
	tmp := path.Join(path.Dir(p), ".strata-part-"+path.Base(p))
	if len(path.Base(tmp)) > 250 {
		tmp = path.Join(path.Dir(p), ".strata-part-"+shortID(p))
	}
	f, err := m.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = m.root.Remove(tmp)
		return n, err
	}
	if !mod.IsZero() {
		_ = m.root.Chtimes(tmp, mod, mod)
	}
	if m.exists(rel) {
		if err := m.keepOld(rel); err != nil {
			_ = m.root.Remove(tmp)
			return n, err
		}
	}
	if err := m.root.Rename(tmp, p); err != nil {
		_ = m.root.Remove(tmp)
		return n, err
	}
	m.stats.Bytes += n
	return n, nil
}

// writeIfChanged writes small generated content (address books,
// calendars) when it differs from the copy.
func (m *mirror) writeIfChanged(rel string, data []byte) error {
	if old, err := m.root.ReadFile(m.abs(rel)); err == nil {
		if bytes.Equal(old, data) {
			return nil
		}
		m.stats.Changed++
	} else {
		m.stats.New++
	}
	_, err := m.write(rel, bytes.NewReader(data), time.Time{})
	return err
}

// remove deletes rel (kept as a version).
func (m *mirror) remove(rel string) error {
	if !m.exists(rel) {
		return nil
	}
	m.stats.Deleted++
	return m.keepOld(rel)
}

// move renames a copied item (renamed or moved at the source).
func (m *mirror) move(from, to string) error {
	if from == to || !m.exists(from) {
		return fs.ErrNotExist
	}
	if m.exists(to) {
		if err := m.keepOld(to); err != nil {
			return err
		}
	}
	if err := m.root.MkdirAll(path.Dir(m.abs(to)), 0o755); err != nil {
		return err
	}
	return m.root.Rename(m.abs(from), m.abs(to))
}

// removeStale deletes the generated files of a folder (address books,
// calendars) that no longer exist at the source.
func (m *mirror) removeStale(dir string, keep map[string]bool) {
	ents, err := fs.ReadDir(m.root.FS(), m.abs(dir))
	if err != nil {
		return
	}
	for _, e := range ents {
		rel := path.Join(dir, e.Name())
		if !e.IsDir() && !keep[rel] && !strings.HasPrefix(e.Name(), ".") {
			_ = m.remove(rel)
		}
	}
}

// ---- What was copied (for the next run) ----

// Manifest is the state of one user's copy.
type Manifest struct {
	// Mail: "<folder id>/<message id>" (Graph) or message id (Gmail) → path.
	Mail map[string]string `json:"mail,omitempty"`
	// MailDelta: Graph delta link of each mail folder.
	MailDelta map[string]string `json:"mailDelta,omitempty"`
	// GmailHistory: the history id the next Gmail run starts from.
	GmailHistory string `json:"gmailHistory,omitempty"`
	// Files: drive item id → its copy.
	Files map[string]FileRec `json:"files,omitempty"`
	// DriveDelta and Tree: the OneDrive delta link and the folders and
	// files it described (to rebuild paths).
	DriveDelta string          `json:"driveDelta,omitempty"`
	Tree       map[string]Node `json:"tree,omitempty"`
	DriveRoot  string          `json:"driveRoot,omitempty"`
}

// FileRec is a copied file.
type FileRec struct {
	Path string    `json:"path"`
	Hash string    `json:"hash,omitempty"`
	Size int64     `json:"size,omitempty"`
	Mod  time.Time `json:"mod,omitzero"`
}

// Node is an item of a drive.
type Node struct {
	Name   string    `json:"n"`
	Parent string    `json:"p,omitempty"`
	Dir    bool      `json:"d,omitempty"`
	Hash   string    `json:"h,omitempty"`
	Size   int64     `json:"s,omitempty"`
	Mod    time.Time `json:"m,omitzero"`
}

func manifestPath(user string) string { return path.Join(stateDir, user+".json") }

func loadManifest(root *os.Root, user string) *Manifest {
	m := &Manifest{}
	if b, err := root.ReadFile(manifestPath(user)); err == nil {
		_ = json.Unmarshal(b, m)
	}
	if m.Mail == nil {
		m.Mail = map[string]string{}
	}
	if m.MailDelta == nil {
		m.MailDelta = map[string]string{}
	}
	if m.Files == nil {
		m.Files = map[string]FileRec{}
	}
	if m.Tree == nil {
		m.Tree = map[string]Node{}
	}
	return m
}

func saveManifest(root *os.Root, user string, m *Manifest) error {
	if err := root.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := manifestPath(user) + ".tmp"
	if err := root.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return root.Rename(tmp, manifestPath(user))
}

// PruneVersions deletes the versions folders older than days.
func PruneVersions(folder string, days int, now time.Time) int {
	if days <= 0 {
		return 0
	}
	ents, err := os.ReadDir(filepath.Join(folder, VersionsDir))
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range ents {
		t, err := time.ParseInLocation(stampLayout, e.Name(), time.Local)
		if err != nil || now.Sub(t) < time.Duration(days)*24*time.Hour {
			continue
		}
		if os.RemoveAll(filepath.Join(folder, VersionsDir, e.Name())) == nil {
			n++
		}
	}
	return n
}

// Versions lists the versions folders, newest first.
func Versions(folder string) []time.Time {
	ents, _ := os.ReadDir(filepath.Join(folder, VersionsDir))
	var out []time.Time
	for _, e := range ents {
		if t, err := time.ParseInLocation(stampLayout, e.Name(), time.Local); err == nil && e.IsDir() {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].After(out[j]) })
	return out
}

// VersionDir is the folder of a version.
func VersionDir(folder string, t time.Time) string {
	return filepath.Join(folder, VersionsDir, t.In(time.Local).Format(stampLayout))
}

var errStop = errors.New("stopped")
