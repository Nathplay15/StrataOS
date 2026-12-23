package news

import (
	"bytes"
	"encoding/xml"
	"errors"
	"strings"
	"time"

	"golang.org/x/net/html/charset"
)

// OPML is the file format news readers exchange their feeds in.

// MaxOPML is the largest OPML file read.
const MaxOPML = 2 << 20

// OPMLFeed is a feed of an OPML file.
type OPMLFeed struct {
	URL    string `json:"url"`
	Title  string `json:"title"`
	Folder string `json:"folder"`
}

type outline struct {
	Text     string    `xml:"text,attr"`
	Title    string    `xml:"title,attr"`
	Type     string    `xml:"type,attr,omitempty"`
	XMLURL   string    `xml:"xmlUrl,attr,omitempty"`
	HTMLURL  string    `xml:"htmlUrl,attr,omitempty"`
	Outlines []outline `xml:"outline"`
}

type opmlDoc struct {
	XMLName xml.Name `xml:"opml"`
	Version string   `xml:"version,attr"`
	Head    struct {
		Title   string `xml:"title"`
		Created string `xml:"dateCreated,omitempty"`
	} `xml:"head"`
	Body struct {
		Outlines []outline `xml:"outline"`
	} `xml:"body"`
}

// ErrNotOPML: the file is not an OPML list of feeds.
var ErrNotOPML = errors.New("this file is not an OPML list of feeds")

// ParseOPML reads the feeds of an OPML file (at most max), each with the
// folder it is in (the outline around it). Addresses that are not http(s)
// are left out.
func ParseOPML(data []byte, max int) ([]OPMLFeed, error) {
	if len(data) > MaxOPML {
		return nil, errors.New("the file is too large")
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = charset.NewReaderLabel
	var doc opmlDoc
	if err := d.Decode(&doc); err != nil {
		return nil, ErrNotOPML
	}
	out := []OPMLFeed{}
	seen := map[string]bool{}
	var walk func(list []outline, folder string, depth int)
	walk = func(list []outline, folder string, depth int) {
		for _, o := range list {
			if len(out) >= max || depth > 8 {
				return
			}
			name := Clip(clean(firstNonEmpty(o.Title, o.Text)), 200)
			if o.XMLURL != "" {
				u := AbsURL(nil, o.XMLURL, false)
				if u != "" && !seen[u] {
					seen[u] = true
					out = append(out, OPMLFeed{URL: u, Title: name, Folder: folder})
				}
				continue
			}
			sub := folder
			if sub == "" {
				sub = Clip(name, MaxFolder)
			}
			walk(o.Outlines, sub, depth+1)
		}
	}
	walk(doc.Body.Outlines, "", 0)
	return out, nil
}

// WriteOPML writes feeds as an OPML file, grouped by folder.
func WriteOPML(title string, feeds []OPMLFeed, now time.Time) []byte {
	var doc opmlDoc
	doc.Version = "2.0"
	doc.Head.Title = title
	doc.Head.Created = now.UTC().Format(time.RFC1123Z)
	folders := map[string]int{}
	for _, f := range feeds {
		o := outline{Text: f.Title, Title: f.Title, Type: "rss", XMLURL: f.URL}
		if f.Folder == "" {
			doc.Body.Outlines = append(doc.Body.Outlines, o)
			continue
		}
		i, ok := folders[f.Folder]
		if !ok {
			i = len(doc.Body.Outlines)
			folders[f.Folder] = i
			doc.Body.Outlines = append(doc.Body.Outlines, outline{Text: f.Folder, Title: f.Folder})
		}
		doc.Body.Outlines[i].Outlines = append(doc.Body.Outlines[i].Outlines, o)
	}
	b, _ := xml.MarshalIndent(doc, "", "  ")
	return append([]byte(xml.Header), append(b, '\n')...)
}

// SafeFileName keeps letters, digits and dashes of a name for a download.
func SafeFileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s)
	return strings.Trim(s, "-")
}
