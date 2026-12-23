// Package papers keeps the family papers of the "My papers" app: scans and
// files (bills, taxes, identity papers, insurance…) owned by an account,
// private by default, shared per paper or per category with people or
// groups (read only), with the text found by OCR, a category, and the dates
// that matter (end of validity, payment due) for reminders.
//
// Every paper lives in its own folder under the papers folder:
//
//	<dir>/<id>/doc.json     what the app knows of it
//	<dir>/<id>/file.<ext>   the paper itself (.pdf, .jpg or .png)
//	<dir>/<id>/text.txt     its text (OCR or the PDF's own text)
//	<dir>/<id>/thumb.jpg    a small preview, when there is one
//	<dir>/owners.json       the category sharing and words of each account
//
// The folders are readable by root only: papers are reached through the
// API, which checks who may read or change each one.
package papers

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits.
const (
	MaxTitle    = 200  // characters
	MaxNote     = 4000 // characters
	MaxShare    = 100  // accounts and groups a paper or a category is shared with
	MaxDocs     = 5000 // papers per account
	MaxKeywords = 50   // own words per category
	MaxKeyword  = 40   // characters
	MaxText     = 512 << 10
	MaxRemind   = 365 // days before a date
)

// OCR states of a paper.
const (
	OCRPending = "pending" // waiting for its turn
	OCRDone    = "done"
	OCRNone    = "none"   // no text found, or text recognition not installed
	OCRFailed  = "failed" // the file could not be read
)

var (
	ErrNotFound = errors.New("paper not found")
	ErrReadOnly = errors.New("this paper is shared with you read only")
	ErrQuota    = errors.New("no more space for papers on this account")
	ErrTooMany  = errors.New("too many papers on this account")
)

// ValidationError is a refused value (its message is shown to the user).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

// Share lists who may read a paper, or every paper of a category.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
}

// Empty tells whether nobody is in the share.
func (s Share) Empty() bool { return len(s.Users)+len(s.Groups) == 0 }

func (s Share) reaches(w Who) bool {
	if slices.Contains(s.Users, w.User) {
		return true
	}
	for _, g := range s.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Doc is one paper.
type Doc struct {
	ID       string `json:"id"`
	Owner    string `json:"owner"`
	Title    string `json:"title"`
	Category string `json:"category"`
	// CategorySet: the owner chose the category (OCR no longer changes it).
	CategorySet bool   `json:"categorySet,omitempty"`
	Note        string `json:"note,omitempty"`
	// FileName: the name of the file as added ("" for a scan).
	FileName string `json:"fileName,omitempty"`
	// Type: application/pdf, image/jpeg or image/png.
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	Pages int    `json:"pages,omitempty"`
	Thumb bool   `json:"thumb,omitempty"`
	// Scan: made with the app's scanner.
	Scan    bool      `json:"scan,omitempty"`
	Added   time.Time `json:"added"`
	Updated time.Time `json:"updated"`
	// The dates that matter (YYYY-MM-DD, "" when unknown): end of
	// validity, day to pay or answer by, and the paper's own date.
	Expiry string `json:"expiry,omitempty"`
	Due    string `json:"due,omitempty"`
	Issued string `json:"issued,omitempty"`
	// DatesSet: the owner set the dates (OCR no longer changes them).
	DatesSet bool `json:"datesSet,omitempty"`
	// RemindDays: how long before the end of validity the owner is told
	// (0: the default of the category, -1: never).
	RemindDays int `json:"remindDays,omitempty"`
	// Reminded: the reminders already sent ("expiry|2027-03-01|90").
	Reminded []string `json:"reminded,omitempty"`
	OCR      string   `json:"ocr"`
	Words    int      `json:"words,omitempty"`
	Share    Share    `json:"share"`
}

// FileExt is the extension of the stored file.
func (d *Doc) FileExt() string {
	switch d.Type {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	}
	return ".pdf"
}

func (d *Doc) clone() Doc {
	c := *d
	c.Reminded = slices.Clone(d.Reminded)
	c.Share.Users, c.Share.Groups = slices.Clone(d.Share.Users), slices.Clone(d.Share.Groups)
	return c
}

// Owner holds what an account set for its categories.
type Owner struct {
	// Shares: the categories shared as a whole (every paper in them).
	Shares map[string]Share `json:"shares,omitempty"`
	// Keywords: the account's own words that put a paper in a category.
	Keywords map[string][]string `json:"keywords,omitempty"`
}

// Store holds every paper of the NAS.
type Store struct {
	mu     sync.Mutex
	dir    string
	docs   map[string]*Doc
	search map[string]string // id → folded title, name, note and text
	owners map[string]*Owner
}

var idRe = regexp.MustCompile(`^[a-z0-9]{16}$`)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open loads the papers of dir (created when missing, readable by root only).
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, docs: map[string]*Doc{}, search: map[string]string{}, owners: map[string]*Owner{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() || !idRe.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "doc.json"))
		if err != nil {
			continue
		}
		var d Doc
		if json.Unmarshal(b, &d) != nil || d.ID != e.Name() {
			continue
		}
		s.docs[d.ID] = &d
		text, _ := os.ReadFile(filepath.Join(dir, d.ID, "text.txt"))
		s.index(&d, string(text))
	}
	if b, err := os.ReadFile(filepath.Join(dir, "owners.json")); err == nil {
		_ = json.Unmarshal(b, &s.owners)
		if s.owners == nil {
			s.owners = map[string]*Owner{}
		}
	}
	// Leftovers of an upload cut short.
	_ = os.RemoveAll(filepath.Join(dir, ".tmp"))
	return s, nil
}

// Dir is the papers folder.
func (s *Store) Dir() string { return s.dir }

func (s *Store) index(d *Doc, text string) {
	s.search[d.ID] = Fold(d.Title + "\n" + d.FileName + "\n" + d.Note + "\n" + text)
}

func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) save(d *Doc) error {
	b, err := json.MarshalIndent(d, "", " ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, d.ID, "doc.json"), b)
}

func (s *Store) saveOwners() error {
	b, err := json.MarshalIndent(s.owners, "", " ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, "owners.json"), b)
}

// TempFile is where an upload is written before it becomes a paper (in the
// papers folder: the rename that follows stays on the same disk).
func (s *Store) TempFile() (*os.File, error) {
	tmp := filepath.Join(s.dir, ".tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, err
	}
	return os.CreateTemp(tmp, "up-")
}

// FilePath is where the file of a paper is (no access check: callers check).
func (s *Store) FilePath(d *Doc) string { return filepath.Join(s.dir, d.ID, "file"+d.FileExt()) }

func (s *Store) thumbPath(id string) string { return filepath.Join(s.dir, id, "thumb.jpg") }

// cleanLine trims a one-line value and drops control characters.
func cleanLine(v string, max int) (string, error) {
	v = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, v))
	if utf8.RuneCountInString(v) > max {
		return "", invalid("text too long (%d characters at most)", max)
	}
	return v, nil
}

// cleanText keeps line breaks but no other control characters.
func cleanText(v string, max int) (string, error) {
	v = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ReplaceAll(v, "\r\n", "\n")))
	if utf8.RuneCountInString(v) > max {
		return "", invalid("text too long (%d characters at most)", max)
	}
	return v, nil
}

var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func cleanDate(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if !dateRe.MatchString(v) {
		return "", invalid("invalid date: %s", v)
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return "", invalid("invalid date: %s", v)
	}
	return v, nil
}

// New describes a paper being added.
type New struct {
	Title    string
	FileName string
	Type     string
	Pages    int
	Scan     bool
}

// Add makes a paper of an uploaded file (tmp, moved into the papers folder)
// with an optional preview. quota checks that add more bytes fit next to
// the used ones of the account.
func (s *Store) Add(w Who, in New, tmp string, thumb []byte, quota func(used, add int64) error) (Doc, error) {
	info, err := os.Stat(tmp)
	if err != nil {
		return Doc{}, err
	}
	switch in.Type {
	case "application/pdf", "image/jpeg", "image/png":
	default:
		return Doc{}, invalid("unsupported file type: PDF, JPEG or PNG only")
	}
	title, err := cleanLine(in.Title, MaxTitle)
	if err != nil {
		return Doc{}, err
	}
	name, err := cleanLine(in.FileName, MaxTitle)
	if err != nil {
		return Doc{}, err
	}
	name = strings.NewReplacer("/", "_", "\\", "_").Replace(name)
	if title == "" {
		title = strings.TrimSuffix(name, filepath.Ext(name))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	var used int64
	for _, d := range s.docs {
		if d.Owner == w.User {
			n++
			used += d.Size
		}
	}
	if n >= MaxDocs {
		return Doc{}, ErrTooMany
	}
	size := info.Size() + int64(len(thumb))
	if quota != nil {
		if err := quota(used, size); err != nil {
			return Doc{}, err
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	d := &Doc{ID: newID(), Owner: w.User, Title: title, FileName: name, Type: in.Type, Size: size, Pages: in.Pages,
		Scan: in.Scan, Added: now, Updated: now, OCR: OCRPending, Share: Share{Users: []string{}, Groups: []string{}}}
	d.Category = Classify(title+"\n"+name, "", s.keywordsLocked(w.User))
	if err := os.Mkdir(filepath.Join(s.dir, d.ID), 0o700); err != nil {
		return Doc{}, err
	}
	if err := os.Rename(tmp, s.FilePath(d)); err != nil {
		_ = os.RemoveAll(filepath.Join(s.dir, d.ID))
		return Doc{}, err
	}
	_ = os.Chmod(s.FilePath(d), 0o600)
	if len(thumb) > 0 && os.WriteFile(s.thumbPath(d.ID), thumb, 0o600) == nil {
		d.Thumb = true
	}
	if err := s.save(d); err != nil {
		_ = os.RemoveAll(filepath.Join(s.dir, d.ID))
		return Doc{}, err
	}
	s.docs[d.ID] = d
	s.index(d, "")
	return d.clone(), nil
}

// canRead: the owner, the people and groups the paper or its category is
// shared with.
func (s *Store) canRead(d *Doc, w Who) bool {
	if d.Owner == w.User {
		return true
	}
	if d.Share.reaches(w) {
		return true
	}
	if o := s.owners[d.Owner]; o != nil {
		if sh, ok := o.Shares[d.Category]; ok && sh.reaches(w) {
			return true
		}
	}
	return false
}

// SharedVia says how a reader reaches a paper of someone else: "paper",
// "category" or "" (the owner, or no access).
func (s *Store) SharedVia(d *Doc, w Who) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.Owner == w.User {
		return ""
	}
	if d.Share.reaches(w) {
		return "paper"
	}
	if o := s.owners[d.Owner]; o != nil {
		if sh, ok := o.Shares[d.Category]; ok && sh.reaches(w) {
			return "category"
		}
	}
	return ""
}

// get returns a paper the caller may read (locked).
func (s *Store) get(w Who, id string) (*Doc, error) {
	d := s.docs[id]
	if d == nil || !s.canRead(d, w) {
		return nil, ErrNotFound
	}
	return d, nil
}

// own returns a paper the caller owns: a reader gets ErrReadOnly, anyone
// else ErrNotFound (locked).
func (s *Store) own(w Who, id string) (*Doc, error) {
	d, err := s.get(w, id)
	if err != nil {
		return nil, err
	}
	if d.Owner != w.User {
		return nil, ErrReadOnly
	}
	return d, nil
}

// Get returns a paper the caller may read.
func (s *Store) Get(w Who, id string) (Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.get(w, id)
	if err != nil {
		return Doc{}, err
	}
	return d.clone(), nil
}

// Text returns the text of a paper the caller may read.
func (s *Store) Text(w Who, id string) (string, error) {
	s.mu.Lock()
	_, err := s.get(w, id)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(s.dir, id, "text.txt"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

// OpenFile opens the file of a paper the caller may read.
func (s *Store) OpenFile(w Who, id string) (*os.File, Doc, error) {
	d, err := s.Get(w, id)
	if err != nil {
		return nil, Doc{}, err
	}
	f, err := os.Open(s.FilePath(&d))
	if err != nil {
		return nil, Doc{}, ErrNotFound
	}
	return f, d, nil
}

// OpenThumb opens the preview of a paper the caller may read.
func (s *Store) OpenThumb(w Who, id string) (*os.File, Doc, error) {
	d, err := s.Get(w, id)
	if err != nil {
		return nil, Doc{}, err
	}
	if !d.Thumb {
		return nil, Doc{}, ErrNotFound
	}
	f, err := os.Open(s.thumbPath(id))
	if err != nil {
		return nil, Doc{}, ErrNotFound
	}
	return f, d, nil
}

// Hit is a paper found by a search, with the words around the match.
type Hit struct {
	Doc
	Snippet string
}

// Search lists the papers the caller may read, newest first, with only
// those that hold every word of q (in their title, name, note or text) when
// q is not empty, and only those of category when it is not empty.
func (s *Store) Search(w Who, q, category string) []Hit {
	terms := strings.Fields(Fold(q))
	if len(terms) > 20 {
		terms = terms[:20]
	}
	s.mu.Lock()
	var out []Hit
	for id, d := range s.docs {
		if !s.canRead(d, w) || (category != "" && d.Category != category) {
			continue
		}
		txt := s.search[id]
		ok := true
		for _, t := range terms {
			if !strings.Contains(txt, t) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, Hit{Doc: d.clone()})
		}
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Added.Equal(out[j].Added) {
			return out[i].Added.After(out[j].Added)
		}
		return out[i].ID < out[j].ID
	})
	if len(terms) > 0 {
		for i := range out {
			if i >= 200 {
				break
			}
			if b, err := os.ReadFile(filepath.Join(s.dir, out[i].ID, "text.txt")); err == nil {
				out[i].Snippet = Snippet(string(b), terms[0])
			}
		}
	}
	return out
}

// Snippet is the text around the first place where term (folded) is found.
func Snippet(text, term string) string {
	if term == "" {
		return ""
	}
	// Fold rune by rune to keep the original's positions.
	rs := []rune(text)
	if len(rs) > MaxText {
		rs = rs[:MaxText]
	}
	var folded strings.Builder
	pos := make([]int, 0, len(rs)) // byte offset in folded → rune index
	for i, r := range rs {
		f := Fold(string(r))
		folded.WriteString(f)
		for range len(f) {
			pos = append(pos, i)
		}
	}
	at := strings.Index(folded.String(), term)
	if at < 0 {
		return ""
	}
	start, end := max(0, pos[at]-60), min(len(rs), pos[at]+len([]rune(term))+80)
	sn := strings.Join(strings.Fields(string(rs[start:end])), " ")
	if start > 0 {
		sn = "…" + sn
	}
	if end < len(rs) {
		sn += "…"
	}
	return sn
}

// Input is a change of a paper by its owner (nil: unchanged).
type Input struct {
	Title      *string `json:"title"`
	Category   *string `json:"category"`
	Note       *string `json:"note"`
	Expiry     *string `json:"expiry"`
	Due        *string `json:"due"`
	Issued     *string `json:"issued"`
	RemindDays *int    `json:"remindDays"`
}

// Update changes a paper of the caller.
func (s *Store) Update(w Who, id string, in Input) (Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.own(w, id)
	if err != nil {
		return Doc{}, err
	}
	n := d.clone()
	if in.Title != nil {
		if n.Title, err = cleanLine(*in.Title, MaxTitle); err != nil {
			return Doc{}, err
		}
	}
	if in.Category != nil {
		if !ValidCategory(*in.Category) {
			return Doc{}, invalid("unknown category: %s", *in.Category)
		}
		n.Category, n.CategorySet = *in.Category, true
	}
	if in.Note != nil {
		if n.Note, err = cleanText(*in.Note, MaxNote); err != nil {
			return Doc{}, err
		}
	}
	for _, f := range []struct {
		in  *string
		out *string
	}{{in.Expiry, &n.Expiry}, {in.Due, &n.Due}, {in.Issued, &n.Issued}} {
		if f.in == nil {
			continue
		}
		v, err := cleanDate(*f.in)
		if err != nil {
			return Doc{}, err
		}
		if v != *f.out {
			*f.out = v
			n.DatesSet = true
		}
	}
	if in.RemindDays != nil {
		if *in.RemindDays < -1 || *in.RemindDays > MaxRemind {
			return Doc{}, invalid("invalid reminder")
		}
		n.RemindDays = *in.RemindDays
	}
	n.Updated = time.Now().UTC().Truncate(time.Second)
	if err := s.save(&n); err != nil {
		return Doc{}, err
	}
	*d = n
	text, _ := os.ReadFile(filepath.Join(s.dir, id, "text.txt"))
	s.index(d, string(text))
	return d.clone(), nil
}

// dedupe trims, drops empty values and duplicates.
func dedupe(in []string) []string {
	out := []string{}
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func cleanShare(sh Share, owner string) (Share, error) {
	sh.Users, sh.Groups = dedupe(sh.Users), dedupe(sh.Groups)
	sh.Users = slices.DeleteFunc(sh.Users, func(u string) bool { return u == owner })
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return Share{}, invalid("shared with too many people")
	}
	return sh, nil
}

// SetShare sets who may read a paper of the caller (empty: private).
func (s *Store) SetShare(w Who, id string, sh Share) (Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.own(w, id)
	if err != nil {
		return Doc{}, err
	}
	if sh, err = cleanShare(sh, w.User); err != nil {
		return Doc{}, err
	}
	n := d.clone()
	n.Share = sh
	if err := s.save(&n); err != nil {
		return Doc{}, err
	}
	*d = n
	return d.clone(), nil
}

// Delete removes a paper of the caller and its files.
func (s *Store) Delete(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.own(w, id); err != nil {
		return err
	}
	delete(s.docs, id)
	delete(s.search, id)
	return os.RemoveAll(filepath.Join(s.dir, id))
}

func (s *Store) owner(user string) *Owner {
	o := s.owners[user]
	if o == nil {
		o = &Owner{}
		s.owners[user] = o
	}
	if o.Shares == nil {
		o.Shares = map[string]Share{}
	}
	if o.Keywords == nil {
		o.Keywords = map[string][]string{}
	}
	return o
}

func (s *Store) keywordsLocked(user string) map[string][]string {
	if o := s.owners[user]; o != nil {
		return o.Keywords
	}
	return nil
}

// OwnerOf returns what an account set for its categories.
func (s *Store) OwnerOf(user string) Owner {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Owner{Shares: map[string]Share{}, Keywords: map[string][]string{}}
	if o := s.owners[user]; o != nil {
		for k, v := range o.Shares {
			out.Shares[k] = Share{Users: slices.Clone(v.Users), Groups: slices.Clone(v.Groups)}
		}
		for k, v := range o.Keywords {
			out.Keywords[k] = slices.Clone(v)
		}
	}
	return out
}

// SetCategory sets who may read every paper of a category of the caller,
// and the caller's own words for it.
func (s *Store) SetCategory(w Who, category string, sh Share, words []string) error {
	if !ValidCategory(category) {
		return invalid("unknown category: %s", category)
	}
	sh, err := cleanShare(sh, w.User)
	if err != nil {
		return err
	}
	var kw []string
	for _, x := range dedupe(words) {
		x, err := cleanLine(x, MaxKeyword)
		if err != nil {
			return err
		}
		if x != "" && !slices.ContainsFunc(kw, func(y string) bool { return Fold(y) == Fold(x) }) {
			kw = append(kw, x)
		}
	}
	if len(kw) > MaxKeywords {
		return invalid("too many words (%d at most)", MaxKeywords)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.owner(w.User)
	if sh.Empty() {
		delete(o.Shares, category)
	} else {
		o.Shares[category] = sh
	}
	if len(kw) == 0 {
		delete(o.Keywords, category)
	} else {
		o.Keywords[category] = kw
	}
	return s.saveOwners()
}

// Pending lists the papers waiting for their text, oldest first.
func (s *Store) Pending() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id, d := range s.docs {
		if d.OCR == OCRPending {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return s.docs[a].Added.Compare(s.docs[b].Added) })
	return out
}

// Path returns the file of a paper for the text reader (no access check).
func (s *Store) Path(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.docs[id]
	if d == nil {
		return "", false
	}
	return s.FilePath(d), true
}

// SetText records the text read in a paper, then, unless its owner chose
// them, its category and its dates. now: today, for the dates.
func (s *Store) SetText(id, text, state string, now time.Time) (Doc, error) {
	if len(text) > MaxText {
		text = text[:MaxText]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	text = strings.ToValidUTF8(text, "")
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.docs[id]
	if d == nil {
		return Doc{}, ErrNotFound
	}
	if err := writeAtomic(filepath.Join(s.dir, id, "text.txt"), []byte(text)); err != nil {
		return Doc{}, err
	}
	n := d.clone()
	n.OCR = state
	n.Words = len(strings.Fields(text))
	if state == OCRDone && n.Words == 0 {
		n.OCR = OCRNone
	}
	if !n.CategorySet {
		n.Category = Classify(n.Title+"\n"+n.FileName, text, s.keywordsLocked(n.Owner))
	}
	if !n.DatesSet {
		exp, due, iss := Suggest(n.Category, ExtractDates(text), now)
		n.Expiry, n.Due, n.Issued = exp, due, iss
	}
	if err := s.save(&n); err != nil {
		return Doc{}, err
	}
	*d = n
	s.index(d, text)
	return d.clone(), nil
}

// Requeue puts a paper of the caller back in line for its text (after the
// text recognition was installed, or to read it again).
func (s *Store) Requeue(w Who, id string) (Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.own(w, id)
	if err != nil {
		return Doc{}, err
	}
	n := d.clone()
	n.OCR = OCRPending
	if err := s.save(&n); err != nil {
		return Doc{}, err
	}
	*d = n
	return d.clone(), nil
}

// MarkReminded records the reminders sent for a paper.
func (s *Store) MarkReminded(id string, keys []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.docs[id]
	if d == nil {
		return ErrNotFound
	}
	n := d.clone()
	for _, k := range keys {
		if !slices.Contains(n.Reminded, k) {
			n.Reminded = append(n.Reminded, k)
		}
	}
	if len(n.Reminded) > 20 {
		n.Reminded = n.Reminded[len(n.Reminded)-20:]
	}
	if err := s.save(&n); err != nil {
		return err
	}
	*d = n
	return nil
}

// All returns every paper (for the reminders and the administrator's count).
func (s *Store) All() []Doc {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Doc, 0, len(s.docs))
	for _, d := range s.docs {
		out = append(out, d.clone())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Count is the number of papers on the NAS.
func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.docs)
}

// Usage is the space the papers of an account take.
func (s *Store) Usage(user string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, d := range s.docs {
		if d.Owner == user {
			n += d.Size
		}
	}
	return n
}

// ForgetUser deletes the papers of a deleted account and takes it out of
// every share.
func (s *Store) ForgetUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, d := range s.docs {
		if d.Owner == user {
			delete(s.docs, id)
			delete(s.search, id)
			_ = os.RemoveAll(filepath.Join(s.dir, id))
			continue
		}
		if slices.Contains(d.Share.Users, user) {
			n := d.clone()
			n.Share.Users = slices.DeleteFunc(n.Share.Users, func(u string) bool { return u == user })
			if s.save(&n) == nil {
				*d = n
			}
		}
	}
	changed := false
	if _, ok := s.owners[user]; ok {
		delete(s.owners, user)
		changed = true
	}
	for _, o := range s.owners {
		for c, sh := range o.Shares {
			if slices.Contains(sh.Users, user) {
				sh.Users = slices.DeleteFunc(slices.Clone(sh.Users), func(u string) bool { return u == user })
				if sh.Empty() {
					delete(o.Shares, c)
				} else {
					o.Shares[c] = sh
				}
				changed = true
			}
		}
	}
	if changed {
		_ = s.saveOwners()
	}
}
