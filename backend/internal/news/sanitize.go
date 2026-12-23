package news

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The text of an article comes from a site on the Internet: it is untrusted.
// Sanitize keeps a short list of harmless tags and attributes and writes the
// result itself (never the parsed input), so nothing else can get through:
// no script, no style, no event attribute, no frame, no form, no SVG, no
// address other than http(s) and mailto. Links open in a new tab without
// telling the site where they come from; images go through ImageFunc (the
// NAS's image proxy, or nothing at all).

// MaxContent is the largest sanitized article kept (bytes).
const MaxContent = 128 << 10

// maxDepth: deeper nesting is flattened (a page made to exhaust the reader).
const maxDepth = 40

// allowed tags (anything else is unwrapped: its text is kept).
var allowed = map[atom.Atom]bool{
	atom.P: true, atom.Br: true, atom.Hr: true, atom.A: true, atom.B: true, atom.Strong: true, atom.I: true,
	atom.Em: true, atom.U: true, atom.S: true, atom.Strike: true, atom.Del: true, atom.Ins: true, atom.Sub: true,
	atom.Sup: true, atom.Small: true, atom.Mark: true, atom.Blockquote: true, atom.Q: true, atom.Cite: true,
	atom.Code: true, atom.Pre: true, atom.Kbd: true, atom.Samp: true, atom.Ul: true, atom.Ol: true, atom.Li: true,
	atom.Dl: true, atom.Dt: true, atom.Dd: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true,
	atom.H5: true, atom.H6: true, atom.Table: true, atom.Thead: true, atom.Tbody: true, atom.Tfoot: true,
	atom.Tr: true, atom.Th: true, atom.Td: true, atom.Caption: true, atom.Figure: true, atom.Figcaption: true,
	atom.Img: true, atom.Abbr: true, atom.Div: true, atom.Span: true, atom.Time: true,
}

// dropped tags go with everything inside them.
var dropped = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Iframe: true, atom.Object: true, atom.Embed: true, atom.Noscript: true,
	atom.Template: true, atom.Svg: true, atom.Math: true, atom.Form: true, atom.Input: true, atom.Button: true,
	atom.Select: true, atom.Textarea: true, atom.Head: true, atom.Title: true, atom.Meta: true, atom.Link: true,
	atom.Base: true, atom.Frame: true, atom.Frameset: true, atom.Audio: true, atom.Video: true, atom.Source: true,
	atom.Track: true, atom.Canvas: true, atom.Applet: true, atom.Param: true, atom.Dialog: true, atom.Noembed: true,
	atom.Noframes: true, atom.Xmp: true, atom.Plaintext: true, atom.Map: true, atom.Area: true,
}

var void = map[atom.Atom]bool{atom.Br: true, atom.Hr: true, atom.Img: true}

// ImageFunc gives the address an image is shown from ("" drops the image).
type ImageFunc func(abs string) string

// AbsURL resolves ref against base and keeps it only when it is http(s)
// (mailto too with mail): anything else ("javascript:", "data:", relative
// without a base) gives "".
func AbsURL(base *url.URL, ref string, mail bool) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || len(ref) > 4096 || strings.ContainsAny(ref, "\x00\n\r\t") {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return ""
		}
		u.User = nil
		return u.String()
	case "mailto":
		if mail {
			return u.String()
		}
	}
	return ""
}

// Sanitize cleans the HTML of an article. base resolves relative
// addresses; img chooses where images are shown from (nil: kept as their
// absolute address, which is what is stored). It also returns the first
// image's absolute address.
func Sanitize(src string, base *url.URL, img ImageFunc) (string, string) {
	src = strings.ToValidUTF8(src, "")
	ctx := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(src), ctx)
	if err != nil {
		// Too deeply nested for the parser: its text alone.
		return "<p>" + html.EscapeString(textOf(src, MaxContent/2)) + "</p>", ""
	}
	w := &writer{base: base, img: img}
	for _, n := range nodes {
		w.node(n, 0)
	}
	out := strings.TrimSpace(w.b.String())
	if len(out) > MaxContent {
		// Cut at a tag boundary and drop the rest: the stored HTML is parsed
		// again (by Sanitize) before it is shown, which closes the tags.
		out = out[:MaxContent]
		if i := strings.LastIndexByte(out, '<'); i > 0 {
			out = out[:i]
		}
		out, _ = Sanitize(out, nil, nil)
	}
	return out, w.first
}

type writer struct {
	b     strings.Builder
	base  *url.URL
	img   ImageFunc
	first string
}

func (w *writer) node(n *html.Node, depth int) {
	switch n.Type {
	case html.TextNode:
		w.b.WriteString(html.EscapeString(n.Data))
		return
	case html.ElementNode:
	case html.DocumentNode:
		w.children(n, depth)
		return
	default: // comments, doctype
		return
	}
	if n.Namespace != "" || dropped[n.DataAtom] || n.DataAtom == 0 && isDroppedName(n.Data) {
		return
	}
	if !allowed[n.DataAtom] || depth > maxDepth {
		w.children(n, depth)
		return
	}
	tag := n.DataAtom
	// Headings of an article are smaller than the page's own.
	switch tag {
	case atom.H1, atom.H2:
		tag = atom.H3
	}
	attrs := w.attrs(n)
	if n.DataAtom == atom.Img {
		if attrs == nil {
			return
		}
	}
	if n.DataAtom == atom.A && len(attrs) == 0 {
		// A link to nowhere (javascript:…): its text alone.
		w.children(n, depth)
		return
	}
	w.b.WriteByte('<')
	w.b.WriteString(tag.String())
	for _, a := range attrs {
		w.b.WriteByte(' ')
		w.b.WriteString(a[0])
		w.b.WriteString(`="`)
		w.b.WriteString(html.EscapeString(a[1]))
		w.b.WriteByte('"')
	}
	w.b.WriteByte('>')
	if void[n.DataAtom] {
		return
	}
	w.children(n, depth+1)
	w.b.WriteString("</")
	w.b.WriteString(tag.String())
	w.b.WriteByte('>')
}

func isDroppedName(name string) bool {
	name = strings.ToLower(name)
	return name == "svg" || name == "math" || strings.Contains(name, ":")
}

func (w *writer) children(n *html.Node, depth int) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.node(c, depth)
	}
}

func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

func smallInt(v string) (string, bool) {
	v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "px"))
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 10000 {
		return "", false
	}
	return strconv.Itoa(n), true
}

// attrs returns the attributes kept on n (nil for an image to drop).
func (w *writer) attrs(n *html.Node) [][2]string {
	var out [][2]string
	add := func(k, v string) { out = append(out, [2]string{k, v}) }
	title := func() {
		if v, ok := attr(n, "title"); ok && v != "" {
			add("title", truncate(v, 300))
		}
	}
	switch n.DataAtom {
	case atom.A:
		v, _ := attr(n, "href")
		href := AbsURL(w.base, v, true)
		if href == "" {
			return nil
		}
		add("href", href)
		title()
		add("target", "_blank")
		add("rel", "noopener noreferrer nofollow")
	case atom.Img:
		v, _ := attr(n, "src")
		if v == "" {
			// Lazy-loading sites put the real address elsewhere.
			for _, k := range []string{"data-src", "data-lazy-src", "data-original"} {
				if v, _ = attr(n, k); v != "" {
					break
				}
			}
		}
		src := AbsURL(w.base, v, false)
		if src == "" {
			return nil
		}
		wd, _ := attr(n, "width")
		ht, _ := attr(n, "height")
		wv, wok := smallInt(wd)
		hv, hok := smallInt(ht)
		if (wok && wv == "1" || wok && wv == "0") || (hok && hv == "1" || hok && hv == "0") {
			return nil // a tracking pixel
		}
		if w.first == "" {
			w.first = src
		}
		if w.img != nil {
			if src = w.img(src); src == "" {
				return nil
			}
		}
		add("src", src)
		if v, ok := attr(n, "alt"); ok {
			add("alt", truncate(v, 300))
		}
		title()
		if wok {
			add("width", wv)
		}
		if hok {
			add("height", hv)
		}
		add("loading", "lazy")
		add("referrerpolicy", "no-referrer")
		if out == nil {
			out = [][2]string{}
		}
	case atom.Td, atom.Th:
		for _, k := range []string{"colspan", "rowspan"} {
			if v, ok := attr(n, k); ok {
				if v, ok := smallInt(v); ok {
					add(k, v)
				}
			}
		}
	case atom.Ol:
		if v, ok := attr(n, "start"); ok {
			if v, ok := smallInt(v); ok {
				add("start", v)
			}
		}
	case atom.Abbr:
		title()
	case atom.Time:
		if v, ok := attr(n, "datetime"); ok && len(v) <= 64 {
			add("datetime", v)
		}
	}
	return out
}

func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// PlainText is the text of an HTML fragment, spaces collapsed, cut after
// max characters (with "…").
func PlainText(src string, max int) string {
	src = strings.ToValidUTF8(src, "")
	ctx := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(src), ctx)
	if err != nil {
		return Clip(strings.Join(strings.Fields(textOf(src, max*4)), " "), max)
	}
	var b strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if b.Len() > max*4+64 {
			return
		}
		switch n.Type {
		case html.TextNode:
			b.WriteString(n.Data)
		case html.ElementNode:
			if dropped[n.DataAtom] || n.Namespace != "" {
				return
			}
			switch n.DataAtom {
			case atom.Br, atom.P, atom.Div, atom.Li, atom.Tr, atom.H1, atom.H2, atom.H3, atom.H4, atom.Blockquote:
				b.WriteByte(' ')
			}
		case html.CommentNode, html.DoctypeNode:
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	return Clip(strings.Join(strings.Fields(b.String()), " "), max)
}

// Clip cuts s after max characters, adding "…".
func Clip(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)[:max-1]
	return strings.TrimSpace(string(r)) + "…"
}

// textOf is the text of HTML the parser refuses (read token by token, the
// content of script and style left out), up to max bytes.
func textOf(src string, max int) string {
	z := html.NewTokenizer(strings.NewReader(src))
	var b strings.Builder
	skip := 0
	for b.Len() < max {
		switch z.Next() {
		case html.ErrorToken:
			return strings.ToValidUTF8(b.String(), "")
		case html.StartTagToken:
			if name, _ := z.TagName(); dropped[atom.Lookup(name)] {
				skip++
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if dropped[atom.Lookup(name)] && skip > 0 {
				skip--
			}
		case html.TextToken:
			if skip == 0 {
				b.Write(z.Text())
				b.WriteByte(' ')
			}
		}
	}
	return strings.ToValidUTF8(b.String(), "")
}
