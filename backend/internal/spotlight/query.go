// Package spotlight answers the Spotlight searches of macOS on the SMB
// shares. Samba's Spotlight server (rpcd_mdssvc) translates the Finder's
// query into an Elasticsearch "query_string" and sends it to the backend set
// by "spotlight backend = elasticsearch"; this package is that backend: a
// minimal Elasticsearch _search endpoint, on the loopback interface only,
// answering from the NAS's own full-text index and file names. Samba checks
// every path returned against the permissions of the connected user before
// the Mac sees it.
//
// Only the subset of the Lucene query syntax Samba generates is understood
// (source3/rpc_server/mdssvc/es_parser.y): terms with * wildcards and
// backslash escapes, field:value, field:(a b c), ranges field:[a TO b] and
// field:{a TO *}, AND, OR, NOT and parentheses.
package spotlight

import (
	"errors"
	"mime"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// star stands for an unescaped * (a wildcard) inside a parsed value; an
// escaped one (\*) is a plain character.
const star = '\x00'

// Node is a parsed query.
type Node interface{ isNode() }

type (
	andNode   struct{ l, r Node }
	orNode    struct{ kids []Node }
	notNode   struct{ x Node }
	termNode  struct{ field, value string }
	rangeNode struct {
		field        string
		lo, hi       string // "" (from *) is open
		incLo, incHi bool
	}
	// allNode matches everything (a lone *).
	allNode struct{}
)

func (andNode) isNode()   {}
func (orNode) isNode()    {}
func (notNode) isNode()   {}
func (termNode) isNode()  {}
func (rangeNode) isNode() {}
func (allNode) isNode()   {}

// ErrSyntax is returned for a query outside the understood subset.
var ErrSyntax = errors.New("query syntax not understood")

type token struct {
	kind byte // 'w' word, '(' ')' '[' ']' '{' '}' ':'
	text string
}

// lex splits a query string. Inside a word a backslash keeps the next
// character as it is; an unescaped * becomes star.
func lex(q string) ([]token, error) {
	var out []token
	rs := []rune(q)
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case unicode.IsSpace(r):
			i++
		case strings.ContainsRune("()[]{}", r):
			out = append(out, token{kind: byte(r)})
			i++
		case r == ':':
			out = append(out, token{kind: ':'})
			i++
		case r == '"':
			// A quoted phrase: kept as one word.
			var b strings.Builder
			i++
			for i < len(rs) && rs[i] != '"' {
				if rs[i] == '\\' && i+1 < len(rs) {
					i++
				}
				b.WriteRune(rs[i])
				i++
			}
			if i >= len(rs) {
				return nil, ErrSyntax
			}
			i++
			out = append(out, token{kind: 'w', text: b.String()})
		default:
			var b strings.Builder
			for i < len(rs) {
				r := rs[i]
				if r == '\\' {
					if i+1 >= len(rs) {
						return nil, ErrSyntax
					}
					b.WriteRune(rs[i+1])
					i += 2
					continue
				}
				if unicode.IsSpace(r) || strings.ContainsRune("()[]{}:\"", r) {
					break
				}
				if r == '*' {
					r = star
				}
				b.WriteRune(r)
				i++
			}
			out = append(out, token{kind: 'w', text: b.String()})
		}
	}
	return out, nil
}

type parser struct {
	toks []token
	pos  int
}

// Parse reads a query string as Samba writes it.
func Parse(q string) (Node, error) {
	if len(q) > 4096 {
		return nil, ErrSyntax
	}
	toks, err := lex(q)
	if err != nil {
		return nil, err
	}
	if len(toks) == 0 {
		return nil, ErrSyntax
	}
	p := &parser{toks: toks}
	n, err := p.or(0)
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.toks) {
		return nil, ErrSyntax
	}
	return n, nil
}

func (p *parser) peek() *token {
	if p.pos < len(p.toks) {
		return &p.toks[p.pos]
	}
	return nil
}

func (p *parser) word(w string) bool {
	t := p.peek()
	return t != nil && t.kind == 'w' && t.text == w
}

// or: and-expressions joined by OR, or simply side by side (the default
// operator of query_string is OR).
func (p *parser) or(depth int) (Node, error) {
	if depth > 64 {
		return nil, ErrSyntax
	}
	var kids []Node
	for {
		n, err := p.and(depth)
		if err != nil {
			return nil, err
		}
		kids = append(kids, n)
		if p.word("OR") {
			p.pos++
			continue
		}
		if t := p.peek(); t != nil && (t.kind == 'w' || t.kind == '(') {
			continue
		}
		break
	}
	if len(kids) == 1 {
		return kids[0], nil
	}
	return orNode{kids}, nil
}

func (p *parser) and(depth int) (Node, error) {
	l, err := p.unary(depth)
	if err != nil {
		return nil, err
	}
	for p.word("AND") {
		p.pos++
		r, err := p.unary(depth)
		if err != nil {
			return nil, err
		}
		l = andNode{l, r}
	}
	return l, nil
}

func (p *parser) unary(depth int) (Node, error) {
	if p.word("NOT") {
		p.pos++
		x, err := p.unary(depth + 1)
		if err != nil {
			return nil, err
		}
		return notNode{x}, nil
	}
	return p.primary(depth)
}

func (p *parser) primary(depth int) (Node, error) {
	t := p.peek()
	if t == nil {
		return nil, ErrSyntax
	}
	if t.kind == '(' {
		p.pos++
		n, err := p.or(depth + 1)
		if err != nil {
			return nil, err
		}
		if t := p.peek(); t == nil || t.kind != ')' {
			return nil, ErrSyntax
		}
		p.pos++
		return n, nil
	}
	if t.kind != 'w' || t.text == "AND" || t.text == "OR" {
		return nil, ErrSyntax
	}
	p.pos++
	field := ""
	if n := p.peek(); n != nil && n.kind == ':' {
		field = t.text
		p.pos++
		return p.value(field, depth)
	}
	if t.text == string(star) {
		return allNode{}, nil
	}
	return termNode{"", t.text}, nil
}

// value reads what follows "field:".
func (p *parser) value(field string, depth int) (Node, error) {
	t := p.peek()
	if t == nil {
		return nil, ErrSyntax
	}
	switch t.kind {
	case 'w':
		p.pos++
		return termNode{field, t.text}, nil
	case '(':
		// field:(a b c): any of the values.
		p.pos++
		var kids []Node
		for {
			t := p.peek()
			if t == nil {
				return nil, ErrSyntax
			}
			if t.kind == ')' {
				p.pos++
				break
			}
			if t.kind != 'w' {
				return nil, ErrSyntax
			}
			if t.text != "OR" {
				kids = append(kids, termNode{field, t.text})
			}
			p.pos++
		}
		if len(kids) == 0 {
			return nil, ErrSyntax
		}
		if len(kids) == 1 {
			return kids[0], nil
		}
		return orNode{kids}, nil
	case '[', '{':
		p.pos++
		incLo := t.kind == '['
		toks := p.toks[p.pos:]
		if len(toks) < 4 || toks[0].kind != 'w' || toks[1].kind != 'w' || toks[1].text != "TO" || toks[2].kind != 'w' || (toks[3].kind != ']' && toks[3].kind != '}') {
			return nil, ErrSyntax
		}
		p.pos += 4
		open := func(s string) string {
			if s == string(star) {
				return ""
			}
			return s
		}
		return rangeNode{field: field, lo: open(toks[0].text), hi: open(toks[2].text), incLo: incLo, incHi: toks[3].kind == ']'}, nil
	}
	return nil, ErrSyntax
}

// Item is a file or folder judged against a query.
type Item struct {
	Path  string
	Name  string
	Size  int64
	Mtime time.Time
	Dir   bool
}

// Content tells whether the indexed text of a file holds a term (lower
// case, without wildcard) compared exactly, as a prefix or as a substring.
type Content interface {
	Has(path, term string, mode Mode) bool
}

// Mode is how a term is compared with the words of a text.
type Mode int

const (
	Exact Mode = iota
	Prefix
	Substring
)

// Match tells whether it matches the query.
func Match(n Node, it Item, c Content) bool {
	switch n := n.(type) {
	case allNode:
		return true
	case andNode:
		return Match(n.l, it, c) && Match(n.r, it, c)
	case orNode:
		for _, k := range n.kids {
			if Match(k, it, c) {
				return true
			}
		}
		return false
	case notNode:
		return !Match(n.x, it, c)
	case termNode:
		return matchTerm(n, it, c)
	case rangeNode:
		return matchRange(n, it)
	}
	return false
}

// NeedsContent tells whether the query can only match through file contents
// (every way to match it goes through the "content" field): files outside
// the index need not be listed.
func NeedsContent(n Node) bool {
	switch n := n.(type) {
	case andNode:
		return NeedsContent(n.l) || NeedsContent(n.r)
	case orNode:
		for _, k := range n.kids {
			if !NeedsContent(k) {
				return false
			}
		}
		return true
	case termNode:
		return n.field == "content"
	}
	return false
}

func matchTerm(n termNode, it Item, c Content) bool {
	v := strings.ToLower(n.value)
	switch n.field {
	case "", "*", "_all":
		return nameMatches(it.Name, v) || contentMatches(it, v, c)
	case "file.filename":
		return nameMatches(it.Name, v)
	case "content":
		return contentMatches(it, v, c)
	case "path.real":
		return glob(strings.ToLower(it.Path), v) || !strings.ContainsRune(v, star) && strings.HasPrefix(strings.ToLower(it.Path), strings.TrimSuffix(v, "/")+"/")
	case "file.content_type":
		return glob(contentType(it), v)
	case "file.filesize":
		x, err := strconv.ParseInt(n.value, 10, 64)
		return err == nil && !it.Dir && it.Size == x
	case "file.last_modified", "file.created":
		t, err := time.Parse(time.RFC3339, n.value)
		return err == nil && it.Mtime.Unix() == t.Unix()
	}
	// Metadata the NAS does not index (authors, pixels, album…).
	return false
}

func matchRange(n rangeNode, it Item) bool {
	var x, lo, hi int64
	var err error
	parse := func(s string) (int64, error) { return strconv.ParseInt(s, 10, 64) }
	switch n.field {
	case "file.filesize":
		if it.Dir {
			return false
		}
		x = it.Size
	case "file.last_modified", "file.created":
		x = it.Mtime.Unix()
		parse = func(s string) (int64, error) {
			t, err := time.Parse(time.RFC3339, s)
			return t.Unix(), err
		}
	default:
		return false
	}
	if n.lo != "" {
		if lo, err = parse(n.lo); err != nil || x < lo || (!n.incLo && x == lo) {
			return false
		}
	}
	if n.hi != "" {
		if hi, err = parse(n.hi); err != nil || x > hi || (!n.incHi && x == hi) {
			return false
		}
	}
	return true
}

// words splits a name or a value into lower-case words of letters and
// digits, keeping the wildcards.
func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return r != star && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// nameMatches compares a file name with a value (lower case): with
// wildcards, the whole name or one of its words must fit the pattern;
// without, every word of the value must be a word of the name, as for an
// analysed text field ("invoice" finds "Invoice 2024.pdf").
func nameMatches(name, v string) bool {
	name = strings.ToLower(name)
	if strings.ContainsRune(v, star) {
		if glob(name, v) {
			return true
		}
		if strings.ContainsFunc(v, func(r rune) bool { return r != star && !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			return false // a pattern with spaces or dots is for the whole name
		}
		for _, w := range words(name) {
			if glob(w, v) {
				return true
			}
		}
		return false
	}
	vw := words(v)
	if len(vw) == 0 {
		return name == v
	}
	nw := words(name)
	for _, w := range vw {
		found := false
		for _, x := range nw {
			if x == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// contentMatches looks the words of v up in the index: each must be there.
// "abc*" is a prefix, "*abc" or "*abc*" a substring.
func contentMatches(it Item, v string, c Content) bool {
	if c == nil || it.Dir {
		return false
	}
	ws := words(v)
	if len(ws) == 0 {
		return false
	}
	for _, w := range ws {
		mode := Exact
		switch {
		case strings.HasPrefix(w, string(star)):
			mode = Substring
		case strings.HasSuffix(w, string(star)):
			mode = Prefix
		}
		t := strings.ReplaceAll(w, string(star), "")
		if strings.ContainsRune(strings.Trim(w, string(star)), star) {
			mode = Substring // a*b: approximated by its longest piece
			t = longestPiece(w)
		}
		if len([]rune(t)) < 2 || !c.Has(it.Path, t, mode) {
			return false
		}
	}
	return true
}

func longestPiece(w string) string {
	best := ""
	for _, p := range strings.Split(w, string(star)) {
		if len(p) > len(best) {
			best = p
		}
	}
	return best
}

// glob matches s against a pattern where star stands for any run of
// characters (nothing else is special).
func glob(s, pattern string) bool {
	parts := strings.Split(pattern, string(star))
	if len(parts) == 1 {
		return s == pattern
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return strings.HasSuffix(s, last)
}

// extraTypes completes mime.TypeByExtension, which depends on the files
// installed on the NAS.
var extraTypes = map[string]string{
	".txt": "text/plain", ".md": "text/markdown", ".csv": "text/csv", ".html": "text/html", ".htm": "text/html",
	".xml": "text/xml", ".rtf": "text/rtf", ".pdf": "application/pdf", ".eml": "message/rfc822", ".vcf": "text/x-vcard",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif", ".bmp": "image/bmp",
	".tif": "image/tiff", ".tiff": "image/tiff", ".heic": "image/heic", ".webp": "image/webp",
	".mp3": "audio/mpeg", ".m4a": "audio/x-aac", ".aac": "audio/x-aac", ".flac": "audio/flac", ".wav": "audio/wav", ".ogg": "audio/ogg",
	".mp4": "video/mp4", ".mkv": "video/x-matroska", ".mov": "video/quicktime", ".avi": "video/x-msvideo", ".webm": "video/webm",
	".odt": "application/vnd.oasis.opendocument.text", ".ods": "application/vnd.oasis.opendocument.spreadsheet",
	".odp":  "application/vnd.oasis.opendocument.presentation",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".zip":  "application/zip", ".tar": "application/x-tar", ".bz2": "application/x-bzip2", ".7z": "application/x-7z-compressed",
}

// contentType is the MIME type of an item, from its extension.
func contentType(it Item) string {
	if it.Dir {
		return "inode/directory"
	}
	ext := strings.ToLower(filepath.Ext(it.Name))
	if t, ok := extraTypes[ext]; ok {
		return t
	}
	if t := mime.TypeByExtension(ext); t != "" {
		t, _, _ = strings.Cut(t, ";")
		return strings.ToLower(t)
	}
	return "application/octet-stream"
}
