package saasbackup

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// ---- Contacts → vCard 3.0 (imported by Outlook, Google, phones) ----

type typed struct{ Type, Value string }

type address struct{ Type, Street, City, Region, Postal, Country string }

type contact struct {
	UID, Name, Given, Family, Org, Title, Note, Birthday string
	Emails, Phones                                       []typed
	Addrs                                                []address
}

// vEscape escapes a vCard/iCalendar text value.
func vEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`)
	return r.Replace(s)
}

// fold writes a content line folded at 75 octets (RFC 5545 §3.1, RFC 6350 §3.2).
func fold(w *bytes.Buffer, line string) {
	for len(line) > 75 {
		cut := 75
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		w.WriteString(line[:cut])
		w.WriteString("\r\n ")
		line = line[cut:]
	}
	w.WriteString(line)
	w.WriteString("\r\n")
}

func vcards(list []contact) []byte {
	sort.SliceStable(list, func(i, j int) bool { return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name) })
	var b bytes.Buffer
	for _, c := range list {
		fold(&b, "BEGIN:VCARD")
		fold(&b, "VERSION:3.0")
		if c.UID != "" {
			fold(&b, "UID:"+vEscape(c.UID))
		}
		name := c.Name
		if name == "" {
			name = strings.TrimSpace(c.Given + " " + c.Family)
		}
		if name == "" && len(c.Emails) > 0 {
			name = c.Emails[0].Value
		}
		fold(&b, "FN:"+vEscape(name))
		fold(&b, "N:"+vEscape(c.Family)+";"+vEscape(c.Given)+";;;")
		for _, e := range c.Emails {
			fold(&b, "EMAIL"+typeParam(e.Type)+":"+vEscape(e.Value))
		}
		for _, p := range c.Phones {
			fold(&b, "TEL"+typeParam(p.Type)+":"+vEscape(p.Value))
		}
		for _, a := range c.Addrs {
			fold(&b, "ADR"+typeParam(a.Type)+":;;"+vEscape(a.Street)+";"+vEscape(a.City)+";"+vEscape(a.Region)+";"+vEscape(a.Postal)+";"+vEscape(a.Country))
		}
		if c.Org != "" {
			fold(&b, "ORG:"+vEscape(c.Org))
		}
		if c.Title != "" {
			fold(&b, "TITLE:"+vEscape(c.Title))
		}
		if c.Birthday != "" {
			fold(&b, "BDAY:"+c.Birthday)
		}
		if c.Note != "" {
			fold(&b, "NOTE:"+vEscape(c.Note))
		}
		fold(&b, "END:VCARD")
	}
	return b.Bytes()
}

func typeParam(t string) string {
	t = strings.ToUpper(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' {
			return r
		}
		return -1
	}, t))
	if t == "" {
		return ""
	}
	return ";TYPE=" + t
}

// ---- Events → iCalendar ----

type event struct {
	UID, Summary, Description, Location, Status string
	Start, End                                  time.Time
	AllDay                                      bool
	RRule                                       []string // RRULE:, EXDATE:… lines as given
	Updated                                     time.Time
}

func icalendar(name string, list []event, now time.Time) []byte {
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].Start.Equal(list[j].Start) {
			return list[i].Start.Before(list[j].Start)
		}
		return list[i].UID < list[j].UID
	})
	var b bytes.Buffer
	fold(&b, "BEGIN:VCALENDAR")
	fold(&b, "VERSION:2.0")
	fold(&b, "PRODID:-//StrataOS//SaaS backup//EN")
	fold(&b, "CALSCALE:GREGORIAN")
	if name != "" {
		fold(&b, "X-WR-CALNAME:"+vEscape(name))
	}
	for _, e := range list {
		fold(&b, "BEGIN:VEVENT")
		fold(&b, "UID:"+vEscape(e.UID))
		stamp := e.Updated
		if stamp.IsZero() {
			stamp = now
		}
		fold(&b, "DTSTAMP:"+stamp.UTC().Format("20060102T150405Z"))
		if e.AllDay {
			fold(&b, "DTSTART;VALUE=DATE:"+e.Start.Format("20060102"))
			if !e.End.IsZero() {
				fold(&b, "DTEND;VALUE=DATE:"+e.End.Format("20060102"))
			}
		} else {
			fold(&b, "DTSTART:"+e.Start.UTC().Format("20060102T150405Z"))
			if !e.End.IsZero() {
				fold(&b, "DTEND:"+e.End.UTC().Format("20060102T150405Z"))
			}
		}
		fold(&b, "SUMMARY:"+vEscape(e.Summary))
		if e.Location != "" {
			fold(&b, "LOCATION:"+vEscape(e.Location))
		}
		if e.Description != "" {
			fold(&b, "DESCRIPTION:"+vEscape(e.Description))
		}
		if e.Status != "" {
			fold(&b, "STATUS:"+strings.ToUpper(e.Status))
		}
		for _, r := range e.RRule {
			if strings.HasPrefix(r, "RRULE:") || strings.HasPrefix(r, "EXDATE") || strings.HasPrefix(r, "RDATE") || strings.HasPrefix(r, "EXRULE:") {
				fold(&b, r)
			}
		}
		fold(&b, "END:VEVENT")
	}
	fold(&b, "END:VCALENDAR")
	return b.Bytes()
}

// ---- Mail ----

// mailName names a message file: "2026-01-02 1030 Subject [id].eml".
func mailName(at time.Time, subject, id string) string {
	s := strings.Join(strings.Fields(subject), " ")
	if utf8.RuneCountInString(s) > 60 {
		s = string([]rune(s)[:60])
	}
	if s == "" {
		s = "(no subject)"
	}
	stamp := "0000-00-00 0000"
	if !at.IsZero() {
		stamp = at.UTC().Format("2006-01-02 1504")
	}
	return Clean(stamp+" "+s) + " [" + shortID(id) + "].eml"
}

var wordDec = &mime.WordDecoder{CharsetReader: func(charset string, in io.Reader) (io.Reader, error) {
	// Only UTF-8 and the charsets mime knows (us-ascii, iso-8859-1) are
	// decoded; others keep the raw encoded words.
	return nil, fmt.Errorf("charset %s", charset)
}}

// mailHeader reads the subject and date of a raw message.
func mailHeader(raw []byte) (subject string, at time.Time) {
	m, err := mail.ReadMessage(bufio.NewReader(bytes.NewReader(raw)))
	if err != nil {
		return "", time.Time{}
	}
	subject = m.Header.Get("Subject")
	if d, err := wordDec.DecodeHeader(subject); err == nil {
		subject = d
	}
	at, _ = m.Header.Date()
	return subject, at
}

// WriteMbox appends one message to an mbox (mboxrd: "From " lines of the
// body are quoted, line ends become LF).
func WriteMbox(w io.Writer, raw io.Reader, at time.Time) error {
	if at.IsZero() {
		at = time.Unix(0, 0)
	}
	bw := bufio.NewWriter(w)
	fmt.Fprintf(bw, "From MAILER-DAEMON %s\n", at.UTC().Format(time.ANSIC))
	sc := bufio.NewReader(raw)
	for {
		line, err := sc.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			t := strings.TrimLeft(line, ">")
			if strings.HasPrefix(t, "From ") {
				line = ">" + line
			}
			bw.WriteString(line)
			bw.WriteByte('\n')
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	bw.WriteByte('\n')
	return bw.Flush()
}

// MailDate reads the date of a message file (for the mbox "From " line).
func MailDate(r io.Reader) time.Time {
	m, err := mail.ReadMessage(bufio.NewReader(io.LimitReader(r, 256<<10)))
	if err != nil {
		return time.Time{}
	}
	t, _ := m.Header.Date()
	return t
}
