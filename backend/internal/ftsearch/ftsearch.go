// Package ftsearch indexes the text content of the documents stored on the
// NAS (plain text, code, Office and OpenDocument files, PDF, and images or
// scans through OCR when the component is installed) in a persistent inverted
// index, so the interface can search inside file contents. The index covers
// every share; access is filtered at query time by the API layer.
package ftsearch

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"strataos/internal/sys"
)

var (
	// Dir holds index.json (overridable for tests).
	Dir = "/var/lib/strata/fulltext"
)

const (
	// Files bigger than this are not read.
	maxFileBytes = 20 << 20
	// Only this much text is kept per document.
	maxTextBytes = 512 << 10
	// Distinct terms kept per document.
	maxTermsPerDoc = 10000
	// Documents kept in the index.
	maxDocs = 100000
	// Term/document pairs kept in the index: bounds its memory (about 10
	// bytes each since 0.15.5, 100 before) whatever the documents look like.
	maxPostings = 8_000_000
	// Minimum length of a searchable term.
	minTermLen = 2
)

// doc is one indexed file. Its term counts live only in the postings of the
// index (0.15.5: they were held twice, in the document and in the inverted
// index, and the index took ~80 MiB for 1,400 documents).
type doc struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Total int    `json:"total"`
	// Failed: the text could not be extracted (the parser crashed, timed out
	// or rejected the file). The file is skipped until it changes.
	Failed bool `json:"failed,omitempty"`
	// T: the terms of the document on disk, pairs of (term number in the
	// file's term list, count). Empty in memory.
	T []uint32 `json:"t,omitempty"`

	counts map[string]int // between indexText and add only
	id     uint32         // number in Index.byID
	nterms int            // distinct terms (postings of the document)
}

// posting is one term of one document: its number and the term's count.
type posting struct{ doc, n uint32 }

// Hit is a document matching a query.
type Hit struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Score int    `json:"score"`
}

// Index is the in-memory inverted index, saved to disk after a scan that
// changed it. Documents are numbered in the order they are added, so every
// posting list is sorted by document; a removed document leaves its postings
// behind (byID nil) until a compaction, which renumbers.
type Index struct {
	mu     sync.RWMutex
	docs   map[string]*doc   // path -> live document
	byID   []*doc            // number -> document, nil once removed
	terms  map[string]uint32 // term -> term number
	inv    [][]posting       // term number -> postings
	failed map[string]*doc
	// postings counts the live term/document pairs, dead those of removed
	// documents still in inv.
	postings, dead int
	Updated        time.Time
	running        bool
	// dirty: changed since it was loaded or saved (a scan that finds nothing
	// new writes nothing).
	dirty bool
}

func newIndex() *Index {
	return &Index{docs: map[string]*doc{}, terms: map[string]uint32{}, failed: map[string]*doc{}}
}

// Default is the index of the NAS.
var Default = newIndex()

func indexFile() string { return filepath.Join(Dir, "index.json") }

// indexV2 is the file format since 0.15.5: the terms once, and each
// document's terms as numbers in that list. Before, the file was a list of
// documents each holding a term -> count map ("counts"); Load reads both.
type indexV2 struct {
	Version int      `json:"version"`
	Terms   []string `json:"terms"`
	Docs    []*doc   `json:"docs"`
}

// oldDoc is a document of the format before 0.15.5.
type oldDoc struct {
	doc
	Counts map[string]int `json:"counts"`
}

// Load reads the saved index (either format; the old one is written again in
// the new format by the next scan).
func (x *Index) Load() {
	b, err := os.ReadFile(indexFile())
	if err != nil {
		return
	}
	var docs []*doc
	migrated := false
	if t := strings.TrimLeft(string(b[:min(len(b), 64)]), " \t\r\n"); strings.HasPrefix(t, "[") {
		var old []*oldDoc
		if json.Unmarshal(b, &old) != nil {
			return
		}
		b = nil
		for _, o := range old {
			d := o.doc
			d.counts = o.Counts
			docs = append(docs, &d)
		}
		migrated = true
	} else {
		var f indexV2
		if json.Unmarshal(b, &f) != nil || f.Version != 2 {
			return
		}
		b = nil
		for _, d := range f.Docs {
			if len(d.T) > 0 {
				d.counts = make(map[string]int, len(d.T)/2)
				for i := 0; i+1 < len(d.T); i += 2 {
					if int(d.T[i]) < len(f.Terms) {
						d.counts[f.Terms[d.T[i]]] = int(d.T[i+1])
					}
				}
				d.T = nil
			}
			docs = append(docs, d)
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.docs, x.byID, x.terms, x.inv, x.failed, x.postings, x.dead = map[string]*doc{}, nil, map[string]uint32{}, nil, map[string]*doc{}, 0, 0
	for _, d := range docs {
		if d.Path == "" {
			continue
		}
		if d.Failed {
			d.counts = nil
			x.failed[d.Path] = d
			continue
		}
		if len(d.counts) == 0 {
			continue
		}
		x.add(d)
	}
	x.dirty = migrated
}

// save writes the index to disk when it changed (caller holds the lock).
func (x *Index) save() {
	if !x.dirty {
		return
	}
	if err := os.MkdirAll(Dir, 0o750); err != nil {
		return
	}
	// Each live document's terms, renumbered over the terms still used.
	per := make([][]uint32, len(x.byID))
	var terms []string
	for term, tid := range x.terms {
		num := uint32(len(terms))
		used := false
		for _, p := range x.inv[tid] {
			if x.byID[p.doc] == nil {
				continue
			}
			per[p.doc] = append(per[p.doc], num, p.n)
			used = true
		}
		if used {
			terms = append(terms, term)
		}
	}
	f := indexV2{Version: 2, Terms: terms, Docs: make([]*doc, 0, len(x.docs)+len(x.failed))}
	for _, d := range x.byID {
		if d != nil {
			c := *d
			c.T = per[d.id]
			f.Docs = append(f.Docs, &c)
		}
	}
	for _, d := range x.failed {
		f.Docs = append(f.Docs, d)
	}
	b, err := json.Marshal(f)
	if err != nil {
		return
	}
	tmp := indexFile() + ".tmp"
	if os.WriteFile(tmp, b, 0o640) == nil && os.Rename(tmp, indexFile()) == nil {
		x.dirty = false
	}
}

// add inserts d, with its counts, into the index (caller holds the write
// lock). The counts are dropped from d: the postings hold them.
func (x *Index) add(d *doc) {
	x.dirty = true
	d.id = uint32(len(x.byID))
	x.byID = append(x.byID, d)
	x.docs[d.Path] = d
	d.nterms = len(d.counts)
	for term, n := range d.counts {
		tid, ok := x.terms[term]
		if !ok {
			tid = uint32(len(x.inv))
			x.terms[term] = tid
			x.inv = append(x.inv, nil)
		}
		x.inv[tid] = append(x.inv[tid], posting{d.id, uint32(n)})
	}
	x.postings += d.nterms
	d.counts = nil
}

// remove drops a path from the index (caller holds the write lock); its
// postings go at the next compaction.
func (x *Index) remove(p string) {
	d, ok := x.docs[p]
	if !ok {
		return
	}
	delete(x.docs, p)
	x.byID[d.id] = nil
	x.dirty = true
	x.postings -= d.nterms
	x.dead += d.nterms
	if x.dead > 1<<16 && x.dead > x.postings/2 {
		x.compact()
	}
}

// compact drops the postings of removed documents and the terms left
// without any, and renumbers the documents (caller holds the write lock).
func (x *Index) compact() {
	renum := make([]uint32, len(x.byID))
	live := make([]*doc, 0, len(x.docs))
	for i, d := range x.byID {
		if d != nil {
			renum[i] = uint32(len(live))
			d.id = uint32(len(live))
			live = append(live, d)
		}
	}
	terms := make(map[string]uint32, len(x.terms))
	inv := make([][]posting, 0, len(x.inv))
	for term, tid := range x.terms {
		var kept []posting
		for _, p := range x.inv[tid] {
			if x.byID[p.doc] != nil {
				kept = append(kept, posting{renum[p.doc], p.n})
			}
		}
		if len(kept) > 0 {
			terms[term] = uint32(len(inv))
			inv = append(inv, kept)
		}
	}
	x.byID, x.terms, x.inv, x.dead = live, terms, inv, 0
}

// SeedDoc is a document injected into an index for tests.
type SeedDoc struct {
	Name string
	Text string
}

// Seed fills an index with synthetic documents (tests of the API layer).
func Seed(docs map[string]SeedDoc) {
	x := Default
	x.mu.Lock()
	defer x.mu.Unlock()
	for p, sd := range docs {
		x.remove(p)
		if d := indexText(p, sd.Name, sd.Text, int64(len(sd.Text)), time.Now().Unix()); d != nil {
			x.add(d)
			saveText(d, sd.Text)
		}
	}
}

// Reset empties the index in memory (the saved file is left alone). Tests
// use it to start from a clean Default: the NAS itself never calls it.
func (x *Index) Reset() {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.docs, x.byID, x.terms, x.inv, x.failed = map[string]*doc{}, nil, map[string]uint32{}, nil, map[string]*doc{}
	x.postings, x.dead, x.Updated, x.dirty = 0, 0, time.Time{}, false
}

// Running reports whether a scan is in progress.
func (x *Index) Running() bool {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.running
}

// Stats returns the number of documents and the last update.
func (x *Index) Stats() (int, time.Time) {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return len(x.docs), x.Updated
}

// Tokenize splits a query into the lower-case terms the index understands.
func Tokenize(s string) []string { return tokenize(s) }

// tokenize splits s into lower-case terms of letters and digits.
func tokenize(s string) []string {
	var out []string
	var b []byte
	flush := func() {
		if len(b) >= minTermLen {
			out = append(out, string(b))
		}
		b = b[:0]
	}
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			size := utf8.RuneLen(r)
			if len(b)+size > 40 {
				flush()
			}
			b = utf8.AppendRune(b, r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

// indexText turns extracted text into a doc (nil if nothing usable).
func indexText(path, name, text string, size, mtime int64) *doc {
	counts := map[string]int{}
	for _, t := range tokenize(text) {
		if len(counts) >= maxTermsPerDoc {
			break
		}
		counts[t]++
	}
	if len(counts) == 0 {
		return nil
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	return &doc{Path: path, Name: name, Size: size, Mtime: mtime, counts: counts, Total: total}
}

func skipName(name string) bool {
	return strings.HasPrefix(name, ".") || name == "#recycle" || name == "@eaDir"
}

// Scan walks the roots and (re)indexes the supported files whose size or
// modification time changed. It returns the number of documents indexed.
// Documents of folders that are no longer roots (removed shares) are dropped.
// It runs at the lowest CPU and I/O priority (the extraction helpers too).
func (x *Index) Scan(ctx context.Context, roots []string, logf func(string, ...any)) (n int, err error) {
	sys.InBackground(func() { n, err = x.scan(ctx, roots, logf) })
	return n, err
}

func (x *Index) scan(ctx context.Context, roots []string, logf func(string, ...any)) (int, error) {
	x.mu.Lock()
	if x.running {
		x.mu.Unlock()
		return 0, nil
	}
	x.running = true
	if x.failed == nil {
		x.failed = map[string]*doc{}
	}
	x.mu.Unlock()
	defer func() {
		x.mu.Lock()
		x.running = false
		x.Updated = time.Now()
		x.mu.Unlock()
	}()

	if logf == nil {
		logf = func(string, ...any) {}
	}
	seen := map[string]bool{}
	// Roots that could not be opened (an unmounted volume): their documents
	// are kept until the folder comes back.
	unreachable := map[string]bool{}
	indexed := 0
	full := false
	for _, root := range roots {
		rt, err := openRoot(root)
		if err != nil {
			unreachable[root] = true
			continue
		}
		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // unreadable entry: skip it
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.IsDir() {
				if p != root && skipName(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			// A video or voice note is indexed with its transcript (speech
			// to text writes <name>.transcript.txt): the search finds the
			// media itself. Its size and date are the transcript's, so a
			// new transcript is picked up.
			var transcript string
			if mediaExt[ext] {
				transcript = strings.TrimSuffix(d.Name(), filepath.Ext(d.Name())) + transcriptSuffix
			}
			if !supported(ext) && transcript == "" {
				return nil
			}
			if imageExt[ext] && !ocrAvailable() {
				return nil // OCR is optional: images stay out of the index
			}
			info, err := d.Info()
			if transcript != "" {
				rel, rerr := filepath.Rel(root, filepath.Join(filepath.Dir(p), transcript))
				if rerr != nil {
					return nil
				}
				if info, err = rt.Lstat(rel); err != nil || !info.Mode().IsRegular() {
					return nil // no transcript: the media stays out of the index
				}
			}
			if err != nil || info.Size() == 0 || info.Size() > maxFileBytes {
				return nil
			}
			seen[p] = true
			size, mtime := info.Size(), info.ModTime().Unix()
			x.mu.RLock()
			old, known := x.docs[p]
			bad := x.failed[p]
			x.mu.RUnlock()
			if known && old.Size == size && old.Mtime == mtime && hasText(old) {
				return nil // unchanged (indexes made before 0.12.1 lack the saved text once)
			}
			if bad != nil && bad.Size == size && bad.Mtime == mtime {
				return nil // failed before and unchanged since: not again
			}
			if full {
				return nil // keep walking: seen files must not be dropped
			}
			var text string
			if transcript != "" {
				text, err = extractAt(rt, root, filepath.Join(filepath.Dir(p), transcript), ".txt", info)
			} else {
				text, err = extractAt(rt, root, p, ext, info)
			}
			if err != nil {
				logf("skipped", "path", p, "err", err)
				if !errors.Is(err, errChanged) {
					slog.Warn("fulltext: cannot extract text", "path", p, "err", err)
					x.mu.Lock()
					x.remove(p)
					x.failed[p] = &doc{Path: p, Name: d.Name(), Size: size, Mtime: mtime, Failed: true}
					x.dirty = true
					x.mu.Unlock()
				}
				return nil
			}
			nd := indexText(p, d.Name(), text, size, mtime)
			x.mu.Lock()
			x.remove(p)
			if _, ok := x.failed[p]; ok {
				delete(x.failed, p)
				x.dirty = true
			}
			if nd != nil {
				if len(x.docs) >= maxDocs || x.postings+len(nd.counts) > maxPostings {
					x.mu.Unlock()
					if !full {
						slog.Warn("fulltext: index full, some documents are not indexed", "docs", maxDocs, "postings", maxPostings)
					}
					full = true
					return nil
				}
				x.add(nd)
				indexed++
			}
			x.mu.Unlock()
			if nd != nil {
				saveText(nd, text)
			}
			return nil
		})
		rt.Close()
		if err != nil {
			return indexed, err
		}
	}

	// Drop documents whose file disappeared, and those of folders that are
	// no longer indexed (a removed share).
	x.mu.Lock()
	drop := make([]string, 0, 16)
	for p := range x.docs {
		if !seen[p] && !underAny(keys(unreachable), p) {
			drop = append(drop, p)
		}
	}
	for _, p := range drop {
		x.remove(p)
	}
	for p := range x.failed {
		if !seen[p] && !underAny(keys(unreachable), p) {
			delete(x.failed, p)
			x.dirty = true
		}
	}
	x.save()
	live := make(map[string]bool, len(x.docs))
	for _, d := range x.docs {
		live[textKey(d)] = true
	}
	x.mu.Unlock()
	pruneTexts(live)
	if n := len(drop); n > 0 {
		slog.Debug("fulltext scan", "removed", n)
	}
	return indexed, nil
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// errChanged: the file changed between the listing and its opening (it was
// replaced, possibly by a symbolic link). It is looked at again next scan.
var errChanged = errors.New("file changed during the scan")

// openRoot opens a folder to index. A root that is itself a symbolic link is
// refused, as for the file manager.
func openRoot(root string) (*os.Root, error) {
	if real, err := filepath.EvalSymlinks(root); err != nil || real != root {
		return nil, errChanged
	}
	return os.OpenRoot(root)
}

// extractAt opens p inside rt (which stops ".." and symbolic links leading
// out of the root), checks it is still the regular file the walk listed, and
// extracts its text from the open file.
func extractAt(rt *os.Root, root, p, ext string, listed fs.FileInfo) (string, error) {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return "", errChanged
	}
	// O_NONBLOCK: a file swapped for a FIFO must not block the scan.
	f, err := rt.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", errChanged
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, listed) {
		return "", errChanged
	}
	// os.Root resolves a link that stays inside the root even with
	// O_NOFOLLOW, and a file removed since the listing may hand its inode
	// number to another one: the name itself must still be the plain file
	// that was opened.
	if li, err := rt.Lstat(rel); err != nil || !li.Mode().IsRegular() || !os.SameFile(li, info) {
		return "", errChanged
	}
	return extract(f, p, ext, info)
}

func underAny(roots []string, p string) bool {
	for _, r := range roots {
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

// Search returns the documents containing every term, best first. A term
// found in the file name boosts the score. At most limit hits are returned.
func (x *Index) Search(terms []string, limit int) []Hit {
	terms = dedupe(terms)
	if len(terms) == 0 || limit <= 0 {
		return nil
	}
	x.mu.RLock()
	defer x.mu.RUnlock()
	// The score is the count of the first term, as before 0.15.5; the other
	// terms only filter (AND). Posting lists are sorted by document.
	lists := make([][]posting, len(terms))
	for i, t := range terms {
		tid, ok := x.terms[t]
		if !ok {
			return nil // AND: one missing term means no result
		}
		lists[i] = x.inv[tid]
	}
	var cand []posting
	for _, p := range lists[0] {
		if x.byID[p.doc] != nil {
			cand = append(cand, p)
		}
	}
	for _, l := range lists[1:] {
		kept, j := cand[:0], 0
		for _, c := range cand {
			for j < len(l) && l[j].doc < c.doc {
				j++
			}
			if j < len(l) && l[j].doc == c.doc {
				kept = append(kept, c)
			}
		}
		cand = kept
		if len(cand) == 0 {
			return nil
		}
	}
	if len(cand) == 0 {
		return nil
	}
	candidates := make(map[string]int, len(cand))
	for _, c := range cand {
		candidates[x.byID[c.doc].Path] = int(c.n)
	}
	hits := make([]Hit, 0, len(candidates))
	for p := range candidates {
		d := x.docs[p]
		if d == nil {
			continue
		}
		score := candidates[p]
		name := strings.ToLower(d.Name)
		for _, t := range terms {
			if strings.Contains(name, t) {
				score += 1000
			}
		}
		hits = append(hits, Hit{Path: d.Path, Name: d.Name, Size: d.Size, Mtime: d.Mtime, Score: score})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Path < hits[j].Path
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func dedupe(terms []string) []string {
	seen := map[string]bool{}
	out := terms[:0]
	for _, t := range terms {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// Snippet returns an extract of a hit around the first term found, with the
// terms of the query highlighted. It reads the text saved when the document
// was indexed, never the file itself: the search runs no parser and opens
// nothing inside the shares. Empty when the saved text is gone.
func (x *Index) Snippet(h Hit, terms []string) string {
	text := loadText(h.Path, h.Size, h.Mtime)
	if text == "" {
		return ""
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ""
	}
	const width = 160
	lower := strings.ToLower(text)
	best := -1
	for _, t := range dedupe(terms) {
		if i := strings.Index(lower, t); i >= 0 && (best < 0 || i < best) {
			best = i
		}
	}
	if best < 0 {
		if len(text) > width {
			return text[:width] + "…"
		}
		return text
	}
	start := best - width/3
	if start < 0 {
		start = 0
	}
	end := min(start+width, len(text))
	snippet := text[start:end]
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(text) {
		snippet += "…"
	}
	return snippet
}

// DocInfo is an indexed document as the Spotlight bridge sees it: its name,
// size and date, never its text.
type DocInfo struct {
	Path  string
	Name  string
	Size  int64
	Mtime int64
}

// DocsUnder returns at most max documents whose path is below the folder dir.
func (x *Index) DocsUnder(dir string, max int) []DocInfo {
	prefix := strings.TrimSuffix(dir, "/") + "/"
	x.mu.RLock()
	defer x.mu.RUnlock()
	var out []DocInfo
	for p, d := range x.docs {
		if len(out) >= max {
			break
		}
		if strings.HasPrefix(p, prefix) {
			out = append(out, DocInfo{Path: d.Path, Name: d.Name, Size: d.Size, Mtime: d.Mtime})
		}
	}
	return out
}

// TermMode tells how a term of a query is compared with the indexed terms.
type TermMode int

const (
	// TermExact: the indexed term is the query term.
	TermExact TermMode = iota
	// TermPrefix: the indexed term starts with it ("invoi*").
	TermPrefix
	// TermSubstring: the indexed term contains it ("*voic*").
	TermSubstring
)

// maxExpand bounds the indexed terms a prefix or substring term stands for.
const maxExpand = 5000

// Containing returns the paths of the documents holding a term matching t.
// A prefix or substring term stands for at most maxExpand indexed terms.
func (x *Index) Containing(t string, mode TermMode) map[string]bool {
	t = strings.ToLower(t)
	out := map[string]bool{}
	if t == "" {
		return out
	}
	x.mu.RLock()
	defer x.mu.RUnlock()
	collect := func(tid uint32) {
		for _, p := range x.inv[tid] {
			if d := x.byID[p.doc]; d != nil {
				out[d.Path] = true
			}
		}
	}
	if mode == TermExact {
		if tid, ok := x.terms[t]; ok {
			collect(tid)
		}
		return out
	}
	n := 0
	for term, tid := range x.terms {
		if mode == TermPrefix && !strings.HasPrefix(term, t) || mode == TermSubstring && !strings.Contains(term, t) {
			continue
		}
		collect(tid)
		if n++; n >= maxExpand {
			break
		}
	}
	return out
}
