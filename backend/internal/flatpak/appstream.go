package flatpak

import (
	"compress/gzip"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Info is what Flathub's AppStream data says of an app.
type Info struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Summary string `json:"summary"`
	License string `json:"license"`
}

// ParseAppstream reads AppStream XML (gzip-compressed or not): the
// desktop applications, their English name and summary, and license.
func ParseAppstream(r io.Reader) (map[string]Info, error) {
	br := &peekReader{r: r}
	if br.isGzip() {
		zr, err := gzip.NewReader(br)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		r = zr
	} else {
		r = br
	}
	dec := xml.NewDecoder(io.LimitReader(r, 512<<20))
	out := map[string]Info{}
	var cur *Info
	var desktop bool
	var field string
	var depth int
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local == "component" && depth == 2 {
				cur, field = &Info{}, ""
				typ := attr(t, "type")
				desktop = typ == "desktop-application" || typ == "desktop"
				continue
			}
			if cur != nil && depth == 3 && attr(t, "lang") == "" {
				switch t.Name.Local {
				case "id", "name", "summary", "project_license":
					field = t.Name.Local
					text.Reset()
				}
			}
		case xml.CharData:
			if field != "" && text.Len() < 4096 {
				text.Write(t)
			}
		case xml.EndElement:
			if cur != nil && depth == 3 && field == t.Name.Local {
				v := clean(text.String(), 200)
				switch field {
				case "id":
					cur.ID = strings.TrimSuffix(v, ".desktop")
				case "name":
					if cur.Name == "" {
						cur.Name = clean(v, 60)
					}
				case "summary":
					if cur.Summary == "" {
						cur.Summary = v
					}
				case "project_license":
					cur.License = clean(v, 200)
				}
				field = ""
			}
			if t.Name.Local == "component" && depth == 2 && cur != nil {
				if desktop && ValidID(cur.ID) && cur.Name != "" {
					out[cur.ID] = *cur
				}
				cur = nil
			}
			depth--
		}
	}
	return out, nil
}

func attr(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// peekReader lets ParseAppstream look at the first bytes.
type peekReader struct {
	r    io.Reader
	head []byte
}

func (p *peekReader) isGzip() bool {
	b := make([]byte, 2)
	n, _ := io.ReadFull(p.r, b)
	p.head = b[:n]
	return n == 2 && b[0] == 0x1f && b[1] == 0x8b
}

func (p *peekReader) Read(b []byte) (int, error) {
	if len(p.head) > 0 {
		n := copy(b, p.head)
		p.head = p.head[n:]
		return n, nil
	}
	return p.r.Read(b)
}

// Catalog is Flathub's AppStream data of this NAS's architecture, read
// once and again when Flatpak refreshes it.
type Catalog struct {
	mu    sync.Mutex
	mtime time.Time
	path  string
	apps  map[string]Info
}

// TheCatalog is the AppStream data of the system's Flathub remote.
var TheCatalog = &Catalog{}

// file is the AppStream file Flatpak keeps for the remote ("" if none).
func (c *Catalog) file() string {
	dir := filepath.Join(AppstreamDir, Arch(), "active")
	for _, n := range []string{"appstream.xml.gz", "appstream.xml"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return filepath.Join(dir, n)
		}
	}
	return ""
}

// Apps returns the apps of the AppStream data (empty before the first
// refresh). Updated reports when the data was refreshed.
func (c *Catalog) Apps() (apps map[string]Info, updated time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.file()
	if p == "" {
		return map[string]Info{}, time.Time{}
	}
	fi, err := os.Stat(p)
	if err != nil {
		return map[string]Info{}, time.Time{}
	}
	// The data's own file keeps a 1970 date: the folder's tells when it came.
	mt := fi.ModTime()
	if di, err := os.Stat(filepath.Dir(p)); err == nil {
		mt = di.ModTime()
	}
	if c.apps != nil && c.path == p && c.mtime.Equal(mt) {
		return c.apps, mt
	}
	f, err := os.Open(p)
	if err != nil {
		return map[string]Info{}, time.Time{}
	}
	defer f.Close()
	m, err := ParseAppstream(f)
	if err != nil && len(m) == 0 {
		return map[string]Info{}, time.Time{}
	}
	c.apps, c.path, c.mtime = m, p, mt
	return m, mt
}

// Find returns one app of the AppStream data.
func (c *Catalog) Find(id string) (Info, bool) {
	apps, _ := c.Apps()
	i, ok := apps[id]
	return i, ok
}

// fold lowers a text and removes its accents, for searching.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Search finds apps by name, id or summary: names that start with the
// words first, then names that contain them, then the others; at most
// limit.
func Search(apps map[string]Info, q string, limit int) []Info {
	words := strings.Fields(fold(q))
	if len(words) == 0 {
		return []Info{}
	}
	type hit struct {
		Info
		rank int
	}
	var hits []hit
	for _, a := range apps {
		name, all := fold(a.Name), fold(a.Name+" "+a.ID+" "+a.Summary)
		ok := true
		for _, w := range words {
			if !strings.Contains(all, w) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		rank := 2
		if strings.HasPrefix(name, words[0]) {
			rank = 0
		} else if strings.Contains(name, words[0]) {
			rank = 1
		}
		hits = append(hits, hit{a, rank})
	}
	slices.SortFunc(hits, func(a, b hit) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		return strings.Compare(fold(a.Name), fold(b.Name))
	})
	out := []Info{}
	for i := 0; i < len(hits) && i < limit; i++ {
		out = append(out, hits[i].Info)
	}
	return out
}
