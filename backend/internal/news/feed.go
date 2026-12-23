package news

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
)

// Feed is a parsed feed (RSS 2.0, RSS 1.0, Atom or JSON Feed), still
// untrusted: Entry.Content is the raw HTML of the site.
type Feed struct {
	Title string
	Site  string // the site's home page
	Items []Entry
}

// Entry is an article of a feed.
type Entry struct {
	GUID      string
	Title     string
	Link      string
	Author    string
	Published time.Time
	Content   string // raw HTML (sanitized before it is kept)
	Image     string // a picture of the article (thumbnail, enclosure)
}

// ErrNotFeed: the document is neither a feed nor a page pointing to one.
var ErrNotFeed = errors.New("this address is not a news feed")

// MaxEntries read from one feed (the newest come first in feeds).
const MaxEntries = 300

type xText struct {
	Type  string `xml:"type,attr"`
	Inner string `xml:",innerxml"`
	Text  string `xml:",chardata"`
}

type xLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

type xMedia struct {
	XMLName xml.Name
	URL     string `xml:"url,attr"`
	Type    string `xml:"type,attr"`
	Medium  string `xml:"medium,attr"`
}

type rssItem struct {
	Title       string   `xml:"title"`
	Links       []xLink  `xml:"link"`
	GUID        string   `xml:"guid"`
	About       string   `xml:"about,attr"`
	PubDate     string   `xml:"pubDate"`
	Dates       []string `xml:"date"`
	Description string   `xml:"description"`
	Encoded     string   `xml:"encoded"`
	Author      string   `xml:"author"`
	Creator     string   `xml:"creator"`
	Enclosures  []xMedia `xml:"enclosure"`
	Thumbnails  []xMedia `xml:"thumbnail"`
	Media       []xMedia `xml:"content"`
	Groups      []struct {
		Thumbnails []xMedia `xml:"thumbnail"`
		Media      []xMedia `xml:"content"`
	} `xml:"group"`
}

type rssChannel struct {
	Title string    `xml:"title"`
	Links []xLink   `xml:"link"`
	Items []rssItem `xml:"item"`
}

type rssDoc struct {
	Channel rssChannel `xml:"channel"`
	Items   []rssItem  `xml:"item"` // RSS 1.0: the items are beside the channel
}

type atomEntry struct {
	Title     xText   `xml:"title"`
	ID        string  `xml:"id"`
	Links     []xLink `xml:"link"`
	Published string  `xml:"published"`
	Updated   string  `xml:"updated"`
	Issued    string  `xml:"issued"`
	Content   []struct {
		XMLName xml.Name
		xText
		URL    string `xml:"url,attr"`
		Medium string `xml:"medium,attr"`
	} `xml:"content"`
	Summary xText `xml:"summary"`
	Authors []struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Thumbnails []xMedia `xml:"thumbnail"`
	Groups     []struct {
		Thumbnails []xMedia `xml:"thumbnail"`
	} `xml:"group"`
}

type atomDoc struct {
	Title   xText       `xml:"title"`
	Links   []xLink     `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

// Parse reads a feed. base is its address (relative links are resolved
// against it).
func Parse(data []byte, base *url.URL) (*Feed, error) {
	trim := bytes.TrimLeft(data, " \t\r\n\ufeff")
	trim = bytes.TrimPrefix(trim, []byte("\xef\xbb\xbf"))
	if len(trim) > 0 && trim[0] == '{' {
		return parseJSON(trim, base)
	}
	d := xml.NewDecoder(bytes.NewReader(trim))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = charset.NewReaderLabel
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, ErrNotFeed
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		var f *Feed
		switch strings.ToLower(se.Name.Local) {
		case "rss", "rdf":
			var doc rssDoc
			if err := d.DecodeElement(&doc, &se); err != nil {
				return nil, ErrNotFeed
			}
			f = fromRSS(&doc, base)
		case "feed":
			var doc atomDoc
			if err := d.DecodeElement(&doc, &se); err != nil {
				return nil, ErrNotFeed
			}
			f = fromAtom(&doc, base)
		default:
			return nil, ErrNotFeed
		}
		return f, nil
	}
}

func clean(s string) string {
	return strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
}

// titleText: a title may hold HTML entities or tags: plain text only.
func titleText(s string) string {
	if strings.ContainsAny(s, "<&") {
		s = PlainText(s, 500)
	}
	return Clip(clean(s), 300)
}

func firstLink(links []xLink, base *url.URL) string {
	for _, l := range links {
		if (l.Rel == "" || l.Rel == "alternate") && (l.Type == "" || strings.Contains(l.Type, "html")) {
			if u := AbsURL(base, firstNonEmpty(l.Href, l.Text), false); u != "" {
				return u
			}
		}
	}
	for _, l := range links {
		if l.Rel == "" || l.Rel == "alternate" {
			if u := AbsURL(base, firstNonEmpty(l.Href, l.Text), false); u != "" {
				return u
			}
		}
	}
	return ""
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

func image(base *url.URL, lists ...[]xMedia) string {
	for _, l := range lists {
		for _, m := range l {
			if m.URL == "" {
				continue
			}
			isImg := m.XMLName.Local == "thumbnail" || strings.HasPrefix(m.Type, "image/") || m.Medium == "image"
			if isImg {
				if u := AbsURL(base, m.URL, false); u != "" {
					return u
				}
			}
		}
	}
	return ""
}

func fromRSS(doc *rssDoc, base *url.URL) *Feed {
	f := &Feed{Title: titleText(doc.Channel.Title), Site: firstLink(doc.Channel.Links, base)}
	items := doc.Channel.Items
	if len(items) == 0 {
		items = doc.Items
	}
	for i, it := range items {
		if i == MaxEntries {
			break
		}
		link := firstLink(it.Links, base)
		if link == "" && strings.HasPrefix(it.GUID, "http") {
			link = AbsURL(base, it.GUID, false)
		}
		e := Entry{
			GUID: firstNonEmpty(it.GUID, it.About, link), Title: titleText(it.Title), Link: link,
			Author:  Clip(clean(firstNonEmpty(it.Creator, it.Author)), 100),
			Content: firstNonEmpty(it.Encoded, it.Description),
		}
		e.Published = ParseDate(it.PubDate)
		for _, d := range it.Dates {
			if e.Published.IsZero() {
				e.Published = ParseDate(d)
			}
		}
		lists := [][]xMedia{it.Thumbnails, it.Media, it.Enclosures}
		for _, g := range it.Groups {
			lists = append(lists, g.Thumbnails, g.Media)
		}
		e.Image = image(itemBase(base, link), lists...)
		if e.GUID == "" {
			e.GUID = e.Title + "|" + it.PubDate
		}
		f.Items = append(f.Items, e)
	}
	return f
}

func itemBase(base *url.URL, link string) *url.URL {
	if u, err := url.Parse(link); err == nil && link != "" {
		return u
	}
	return base
}

func atomText(t xText) string {
	switch strings.ToLower(t.Type) {
	case "xhtml":
		return t.Inner
	case "html", "text/html":
		return t.Text
	case "", "text", "text/plain":
		return html.EscapeString(strings.TrimSpace(t.Text))
	}
	return t.Text
}

func fromAtom(doc *atomDoc, base *url.URL) *Feed {
	f := &Feed{Title: titleText(atomText(doc.Title)), Site: firstLink(doc.Links, base)}
	for i, en := range doc.Entries {
		if i == MaxEntries {
			break
		}
		link := firstLink(en.Links, base)
		e := Entry{GUID: firstNonEmpty(en.ID, link), Title: titleText(atomText(en.Title)), Link: link}
		for _, a := range en.Authors {
			if e.Author == "" {
				e.Author = Clip(clean(a.Name), 100)
			}
		}
		for _, d := range []string{en.Published, en.Issued, en.Updated} {
			if e.Published.IsZero() {
				e.Published = ParseDate(d)
			}
		}
		lists := [][]xMedia{en.Thumbnails}
		for _, g := range en.Groups {
			lists = append(lists, g.Thumbnails)
		}
		for _, c := range en.Content {
			if c.XMLName.Space == "" || c.XMLName.Space == "http://www.w3.org/2005/Atom" {
				if e.Content == "" {
					e.Content = atomText(c.xText)
				}
			} else if c.URL != "" {
				lists = append(lists, []xMedia{{XMLName: c.XMLName, URL: c.URL, Type: c.Type, Medium: c.Medium}})
			}
		}
		if strings.TrimSpace(e.Content) == "" {
			e.Content = atomText(en.Summary)
		}
		e.Image = image(itemBase(base, link), lists...)
		if e.GUID == "" {
			e.GUID = e.Title + "|" + en.Updated
		}
		f.Items = append(f.Items, e)
	}
	return f
}

type jsonFeed struct {
	Version string `json:"version"`
	Title   string `json:"title"`
	Home    string `json:"home_page_url"`
	Items   []struct {
		ID          any    `json:"id"`
		URL         string `json:"url"`
		Title       string `json:"title"`
		ContentHTML string `json:"content_html"`
		ContentText string `json:"content_text"`
		Summary     string `json:"summary"`
		Image       string `json:"image"`
		Banner      string `json:"banner_image"`
		Published   string `json:"date_published"`
		Modified    string `json:"date_modified"`
		Author      *struct {
			Name string `json:"name"`
		} `json:"author"`
		Authors []struct {
			Name string `json:"name"`
		} `json:"authors"`
	} `json:"items"`
}

func parseJSON(data []byte, base *url.URL) (*Feed, error) {
	var doc jsonFeed
	if err := json.Unmarshal(data, &doc); err != nil || !strings.Contains(doc.Version, "jsonfeed.org") {
		return nil, ErrNotFeed
	}
	f := &Feed{Title: titleText(html.EscapeString(doc.Title)), Site: AbsURL(base, doc.Home, false)}
	for i, it := range doc.Items {
		if i == MaxEntries {
			break
		}
		link := AbsURL(base, it.URL, false)
		id := ""
		switch v := it.ID.(type) {
		case string:
			id = v
		case float64:
			id = strconv.FormatFloat(v, 'f', -1, 64)
		}
		e := Entry{GUID: firstNonEmpty(id, link), Title: titleText(html.EscapeString(it.Title)), Link: link}
		e.Content = it.ContentHTML
		if e.Content == "" {
			e.Content = html.EscapeString(firstNonEmpty(it.ContentText, it.Summary))
		}
		if it.Author != nil {
			e.Author = Clip(clean(it.Author.Name), 100)
		}
		for _, a := range it.Authors {
			if e.Author == "" {
				e.Author = Clip(clean(a.Name), 100)
			}
		}
		e.Published = ParseDate(firstNonEmpty(it.Published, it.Modified))
		e.Image = AbsURL(itemBase(base, link), firstNonEmpty(it.Image, it.Banner), false)
		if e.GUID == "" {
			e.GUID = e.Title
		}
		f.Items = append(f.Items, e)
	}
	return f, nil
}

var dateLayouts = []string{
	time.RFC1123Z, time.RFC1123, time.RFC3339Nano, time.RFC3339, time.RFC822Z, time.RFC822, time.RFC850,
	"Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "Mon, 2 Jan 2006 15:04 -0700",
	"Mon, 2 Jan 2006 15:04 MST", "2 Jan 2006 15:04:05 -0700", "2 Jan 2006 15:04:05 MST",
	"Mon, 02 Jan 06 15:04:05 -0700", "Mon, 2 January 2006 15:04:05 -0700", "Mon, 2 Jan 2006",
	"2006-01-02T15:04:05", "2006-01-02T15:04:05-0700", "2006-01-02T15:04:05Z0700", "2006-01-02 15:04:05 -0700",
	"2006-01-02 15:04:05", "2006-01-02T15:04Z07:00", "2006-01-02", "Monday, 2 January 2006 15:04:05 -0700",
}

// ParseDate reads the many ways feeds write a date (zero when none works).
func ParseDate(s string) time.Time {
	s = clean(s)
	if s == "" {
		return time.Time{}
	}
	s = strings.Replace(s, " UT", " UTC", 1)
	if strings.HasSuffix(s, " Z") {
		s = strings.TrimSuffix(s, " Z") + " +0000"
	}
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// Discover lists the feeds a web page announces (<link rel="alternate"
// type="application/rss+xml" …>), absolute.
func Discover(page []byte, base *url.URL) []string {
	z := html.NewTokenizer(io.LimitReader(bytes.NewReader(page), 2<<20))
	var out []string
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return out
		case html.StartTagToken, html.SelfClosingTagToken:
			name, has := z.TagName()
			a := atom.Lookup(name)
			if a == atom.Body {
				return out
			}
			if a != atom.Link || !has {
				continue
			}
			var rel, typ, href string
			for {
				k, v, more := z.TagAttr()
				switch strings.ToLower(string(k)) {
				case "rel":
					rel = strings.ToLower(string(v))
				case "type":
					typ = strings.ToLower(string(v))
				case "href":
					href = string(v)
				}
				if !more {
					break
				}
			}
			if !strings.Contains(rel, "alternate") {
				continue
			}
			switch typ {
			case "application/rss+xml", "application/atom+xml", "application/feed+json", "application/json", "application/rdf+xml", "text/xml", "application/xml":
				if u := AbsURL(base, href, false); u != "" && len(out) < 10 {
					out = append(out, u)
				}
			}
		}
	}
}

// LooksLikeHTML tells a web page from a feed.
func LooksLikeHTML(data []byte) bool {
	head := bytes.ToLower(bytes.TrimSpace(data[:min(len(data), 1024)]))
	return bytes.HasPrefix(head, []byte("<!doctype html")) || bytes.HasPrefix(head, []byte("<html")) ||
		(bytes.Contains(head, []byte("<html")) && !bytes.Contains(head, []byte("<rss")) && !bytes.Contains(head, []byte("<feed")))
}
