package agenda

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-vcard"
)

// Value is a phone number or an e-mail address with its kind.
type Value struct {
	Type  string `json:"type,omitempty"` // home | work | cell | other
	Value string `json:"value"`
}

// Contact is one contact as the web form edits it.
type Contact struct {
	UID      string  `json:"uid,omitempty"`
	Name     string  `json:"name"` // shown name (FN)
	First    string  `json:"first,omitempty"`
	Last     string  `json:"last,omitempty"`
	Phones   []Value `json:"phones,omitempty"`
	Emails   []Value `json:"emails,omitempty"`
	Birthday string  `json:"birthday,omitempty"` // YYYY-MM-DD, or --MM-DD without the year
	Address  string  `json:"address,omitempty"`
	Org      string  `json:"org,omitempty"`
	Notes    string  `json:"notes,omitempty"`
}

var (
	ErrName     = errors.New("the contact needs a name")
	ErrBirthday = errors.New("invalid birthday")
	ErrTooMuch  = errors.New("too many phone numbers or addresses")
)

// DecodeCard reads one vCard.
func DecodeCard(data []byte) (vcard.Card, error) {
	return vcard.NewDecoder(bytes.NewReader(data)).Decode()
}

// EncodeCard writes one vCard.
func EncodeCard(c vcard.Card) ([]byte, error) {
	var buf bytes.Buffer
	if err := vcard.NewEncoder(&buf).Encode(c); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func kindOf(f *vcard.Field) string {
	for _, t := range f.Params.Types() {
		switch strings.ToLower(t) {
		case "home":
			return "home"
		case "work":
			return "work"
		case "cell", "mobile", "iphone":
			return "cell"
		}
	}
	return ""
}

// Birth is a birthday: month and day, and the year when known (0).
type Birth struct {
	Year  int
	Month time.Month
	Day   int
}

// ParseBirthday reads BDAY values: 1985-04-12, 19850412, --04-12, --0412,
// with or without a time after them.
func ParseBirthday(v string) (Birth, bool) {
	v = strings.TrimSpace(v)
	if i := strings.IndexByte(v, 'T'); i > 0 {
		v = v[:i]
	}
	year := 0
	switch {
	case strings.HasPrefix(v, "--"):
		v = strings.ReplaceAll(v[2:], "-", "")
		if len(v) != 4 {
			return Birth{}, false
		}
	default:
		v = strings.ReplaceAll(v, "-", "")
		if len(v) != 8 {
			return Birth{}, false
		}
		y, err := strconv.Atoi(v[:4])
		if err != nil {
			return Birth{}, false
		}
		year, v = y, v[4:]
		// Apple writes 1604 for "year unknown".
		if year <= 1604 {
			year = 0
		}
	}
	m, err1 := strconv.Atoi(v[:2])
	d, err2 := strconv.Atoi(v[2:])
	if err1 != nil || err2 != nil || m < 1 || m > 12 || d < 1 || d > 31 {
		return Birth{}, false
	}
	if t := time.Date(2000, time.Month(m), d, 0, 0, 0, 0, time.UTC); t.Day() != d {
		return Birth{}, false
	}
	return Birth{Year: year, Month: time.Month(m), Day: d}, true
}

func (b Birth) String() string {
	if b.Year == 0 {
		return fmt.Sprintf("--%02d-%02d", b.Month, b.Day)
	}
	return fmt.Sprintf("%04d-%02d-%02d", b.Year, b.Month, b.Day)
}

func oneLine(addr *vcard.Address) string {
	var parts []string
	for _, p := range []string{addr.PostOfficeBox, addr.ExtendedAddress, addr.StreetAddress, strings.TrimSpace(addr.PostalCode + " " + addr.Locality), addr.Region, addr.Country} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ", ")
}

// ParseContact reads a vCard for the form.
func ParseContact(c vcard.Card) Contact {
	ct := Contact{UID: c.Value(vcard.FieldUID), Name: c.PreferredValue(vcard.FieldFormattedName), Notes: c.Value(vcard.FieldNote)}
	if n := c.Name(); n != nil {
		ct.First, ct.Last = n.GivenName, n.FamilyName
	}
	if ct.Name == "" {
		ct.Name = strings.TrimSpace(ct.First + " " + ct.Last)
	}
	if org := c.Value(vcard.FieldOrganization); org != "" {
		ct.Org = strings.TrimRight(strings.ReplaceAll(org, ";", " "), " ")
	}
	for _, f := range c[vcard.FieldTelephone] {
		ct.Phones = append(ct.Phones, Value{Type: kindOf(f), Value: strings.TrimPrefix(f.Value, "tel:")})
	}
	for _, f := range c[vcard.FieldEmail] {
		ct.Emails = append(ct.Emails, Value{Type: kindOf(f), Value: f.Value})
	}
	if b, ok := ParseBirthday(c.Value(vcard.FieldBirthday)); ok {
		ct.Birthday = b.String()
	}
	if a := c.Address(); a != nil {
		ct.Address = oneLine(a)
	}
	return ct
}

func typed(v Value, version4 bool) *vcard.Field {
	f := &vcard.Field{Value: v.Value, Params: vcard.Params{}}
	switch v.Type {
	case "home", "work", "cell":
		f.Params.Set(vcard.ParamType, v.Type)
	}
	return f
}

// ApplyContact writes the form's contact into a vCard: a new one (old nil)
// or the existing one, with only the fields of the form replaced.
func ApplyContact(old vcard.Card, ct Contact, now time.Time) (vcard.Card, error) {
	ct.Name = clean(ct.Name, 200, false)
	ct.First = clean(ct.First, 100, false)
	ct.Last = clean(ct.Last, 100, false)
	ct.Org = clean(ct.Org, 200, false)
	ct.Address = clean(ct.Address, 400, false)
	ct.Notes = clean(ct.Notes, MaxNotes, true)
	if ct.Name == "" {
		ct.Name = strings.TrimSpace(ct.First + " " + ct.Last)
	}
	if ct.Name == "" {
		return nil, ErrName
	}
	if len(ct.Phones) > 20 || len(ct.Emails) > 20 {
		return nil, ErrTooMuch
	}
	var birth Birth
	if ct.Birthday != "" {
		b, ok := ParseBirthday(ct.Birthday)
		if !ok {
			return nil, ErrBirthday
		}
		birth = b
	}
	c := old
	if c == nil {
		c = vcard.Card{}
		c.SetValue(vcard.FieldVersion, "3.0")
		uid := ct.UID
		if uid == "" {
			uid = NewUID()
		}
		c.SetValue(vcard.FieldUID, clean(uid, 200, false))
	}
	v4 := c.Value(vcard.FieldVersion) == "4.0"
	c.SetValue(vcard.FieldFormattedName, ct.Name)
	n := c.Name()
	if n == nil {
		n = &vcard.Name{}
	}
	n.GivenName, n.FamilyName = ct.First, ct.Last
	if n.GivenName == "" && n.FamilyName == "" {
		n.GivenName = ct.Name
	}
	c.SetName(n)
	delete(c, vcard.FieldTelephone)
	for _, p := range ct.Phones {
		if p.Value = clean(p.Value, 60, false); p.Value != "" {
			c.Add(vcard.FieldTelephone, typed(p, v4))
		}
	}
	delete(c, vcard.FieldEmail)
	for _, e := range ct.Emails {
		if e.Value = clean(e.Value, 200, false); e.Value != "" {
			c.Add(vcard.FieldEmail, typed(e, v4))
		}
	}
	if ct.Birthday == "" {
		delete(c, vcard.FieldBirthday)
	} else if birth.Year == 0 {
		if v4 {
			c.SetValue(vcard.FieldBirthday, fmt.Sprintf("--%02d%02d", birth.Month, birth.Day))
		} else {
			// vCard 3 has no year-less date: Apple's convention.
			c.SetValue(vcard.FieldBirthday, fmt.Sprintf("1604-%02d-%02d", birth.Month, birth.Day))
		}
	} else {
		c.SetValue(vcard.FieldBirthday, birth.String())
	}
	if ct.Org == "" {
		delete(c, vcard.FieldOrganization)
	} else {
		c.SetValue(vcard.FieldOrganization, ct.Org)
	}
	if ct.Notes == "" {
		delete(c, vcard.FieldNote)
	} else {
		c.SetValue(vcard.FieldNote, ct.Notes)
	}
	cur := ""
	if a := c.Address(); a != nil {
		cur = oneLine(a)
	}
	if ct.Address != cur {
		// A changed address is kept as one street line (the form has one field).
		if ct.Address == "" {
			delete(c, vcard.FieldAddress)
		} else {
			c.SetAddress(&vcard.Address{Field: &vcard.Field{Params: vcard.Params{}}, StreetAddress: ct.Address})
		}
	}
	c.SetRevision(now.UTC())
	return c, nil
}

// SplitVCF cuts a .vcf file into its cards (max at most).
func SplitVCF(data []byte, max int) ([]vcard.Card, error) {
	dec := vcard.NewDecoder(bytes.NewReader(data))
	var out []vcard.Card
	for {
		c, err := dec.Decode()
		if err == io.EOF {
			break
		}
		if err != nil {
			if len(out) > 0 {
				break
			}
			return nil, err
		}
		if len(out) >= max {
			return nil, fmt.Errorf("too many contacts in the file (at most %d)", max)
		}
		if c.Value(vcard.FieldVersion) == "" {
			c.SetValue(vcard.FieldVersion, "3.0")
		}
		if c.Value(vcard.FieldUID) == "" {
			c.SetValue(vcard.FieldUID, NewUID())
		}
		if c.Value(vcard.FieldFormattedName) == "" {
			name := ""
			if n := c.Name(); n != nil {
				name = strings.TrimSpace(n.GivenName + " " + n.FamilyName)
			}
			if name == "" {
				continue
			}
			c.SetValue(vcard.FieldFormattedName, name)
		}
		out = append(out, c)
	}
	return out, nil
}

// Birthdays lists the birthdays of contacts in [from, to) as all-day
// occurrences (29 February on the 28th in other years).
func Birthdays(id, name string, b Birth, from, to time.Time, loc *time.Location) []Occurrence {
	var out []Occurrence
	for y := from.In(loc).Year(); y <= to.In(loc).Year(); y++ {
		d := time.Date(y, b.Month, b.Day, 0, 0, 0, 0, loc)
		if d.Month() != b.Month {
			d = time.Date(y, b.Month+1, 0, 0, 0, 0, 0, loc)
		}
		e := d.AddDate(0, 0, 1)
		if !overlaps(d, e, from, to) {
			continue
		}
		o := Occurrence{Calendar: "birthdays", ID: id, Title: name, Start: d.Format(dayFmt), End: d.Format(dayFmt), AllDay: true, Birthday: true, At: d, Until: e}
		if b.Year > 0 && y > b.Year {
			o.Age = y - b.Year
		}
		out = append(out, o)
	}
	return out
}
