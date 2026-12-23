package warranty

import (
	"bytes"
	"encoding/csv"
	"image/jpeg"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ExportOptions says how to write the inventory for the insurance.
type ExportOptions struct {
	Title string
	// Lines under the title (who, when, how many).
	Lines []string
	// T translates a label of the document (identity when nil).
	T func(string) string
	// Lang of the dates and amounts (en, fr…).
	Lang  string
	Today time.Time
	// Cover returns the small copy of the first photo of an item (nil:
	// none).
	Cover func(*Item) []byte
}

func (o *ExportOptions) t(s string) string {
	if o.T == nil {
		return s
	}
	return o.T(s)
}

// FormatDate writes a YYYY-MM-DD day the way lang writes dates.
func FormatDate(day, lang string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	switch lang {
	case "fr", "es", "it", "pt":
		return t.Format("02/01/2006")
	case "de":
		return t.Format("02.01.2006")
	case "nl":
		return t.Format("02-01-2006")
	}
	return day
}

var currencySymbols = map[string]string{"EUR": "€", "USD": "$", "GBP": "£", "JPY": "¥", "CHF": "CHF", "CAD": "CA$", "CNY": "CN¥"}

// FormatMoney writes an amount in cents the way lang writes it.
func FormatMoney(cents int64, cur, lang string) string {
	if cur == "" {
		cur = "EUR"
	}
	units := strconv.FormatInt(cents/100, 10)
	frac := cents % 100
	sep, dec := ",", "."
	switch lang {
	case "fr":
		sep, dec = "\u00a0", ","
	case "de", "es", "it", "pt", "nl":
		sep, dec = ".", ","
	}
	var b strings.Builder
	for i, c := range units {
		if i > 0 && (len(units)-i)%3 == 0 {
			b.WriteString(sep)
		}
		b.WriteRune(c)
	}
	num := b.String() + dec + strconv.FormatInt(100+frac, 10)[1:]
	sym, ok := currencySymbols[cur]
	if !ok {
		sym = cur
	}
	switch lang {
	case "en", "zh", "":
		if len(sym) > 1 && sym == cur {
			return cur + " " + num
		}
		return sym + num
	}
	return num + "\u00a0" + sym
}

// Totals sums the prices of the items by currency.
func Totals(items []Item) map[string]int64 {
	out := map[string]int64{}
	for _, it := range items {
		if it.Price > 0 {
			cur := it.Currency
			if cur == "" {
				cur = "EUR"
			}
			out[cur] += it.Price
		}
	}
	return out
}

// TotalsText writes the totals ("1 234,00 € + 99,00 $").
func TotalsText(items []Item, lang string) string {
	tot := Totals(items)
	curs := make([]string, 0, len(tot))
	for c := range tot {
		curs = append(curs, c)
	}
	sort.Strings(curs)
	parts := make([]string, len(curs))
	for i, c := range curs {
		parts[i] = FormatMoney(tot[c], c, lang)
	}
	return strings.Join(parts, " + ")
}

// WritePDF writes the inventory list: per room, each item with its photo,
// brand and model, serial number, purchase and price, warranty.
func WritePDF(w io.Writer, items []Item, o ExportOptions) error {
	d := &pdfDoc{}
	const (
		margin = 40.0
		rowH   = 84.0
		photo  = 70.0
		textX  = margin + photo + 14
		rightX = pageW - margin
		priceW = 130.0
		footer = 30.0
	)
	textW := rightX - priceW - 12 - textX
	p := d.newPage()
	y := margin + 16
	p.text(margin, y, 18, true, 0, fit(o.Title, pageW-2*margin, 18, true))
	y += 8
	for _, l := range o.Lines {
		y += 14
		p.text(margin, y, 10, false, 0.35, fit(l, pageW-2*margin, 10, false))
	}
	y += 18
	need := func(h float64) {
		if y+h > pageH-margin-footer {
			p = d.newPage()
			y = margin
		}
	}
	room := "\x00"
	for i := range items {
		it := &items[i]
		if it.Room != room {
			room = it.Room
			need(30 + rowH)
			y += 18
			name := room
			if name == "" {
				name = o.t("No room")
			}
			n := 0
			for _, x := range items {
				if x.Room == room {
					n++
				}
			}
			p.text(margin, y, 12.5, true, 0, fit(name, textW, 12.5, true))
			p.text(rightX-textWidth(strconv.Itoa(n), 10, false), y, 10, false, 0.45, strconv.Itoa(n))
			y += 6
			p.line(margin, y, rightX, y, 0.8, 0.2)
			y += 8
		}
		need(rowH)
		top := y
		if img := o.cover(it); img != nil {
			if cfg, err := jpeg.DecodeConfig(bytes.NewReader(img)); err == nil && cfg.Width > 0 {
				p.image(d, d.addImage(img, cfg.Width, cfg.Height), margin, top, photo, photo)
			} else {
				p.box(margin, top, photo, photo, 0.93)
			}
		} else {
			p.box(margin, top, photo, photo, 0.93)
		}
		ty := top + 12
		p.text(textX, ty, 11, true, 0, fit(it.Name, textW, 11, true))
		var lines []string
		if bm := strings.TrimSpace(it.Brand + " " + it.Model); bm != "" {
			lines = append(lines, bm)
		}
		if it.Serial != "" {
			colon := ": "
			if o.Lang == "fr" {
				colon = " : " // French puts a space before the colon
			}
			lines = append(lines, o.t("Serial number")+colon+it.Serial)
		}
		var buy []string
		if it.Purchased != "" {
			buy = append(buy, o.t("Bought on")+" "+FormatDate(it.Purchased, o.Lang))
		}
		if it.Shop != "" {
			buy = append(buy, it.Shop)
		}
		if len(buy) > 0 {
			lines = append(lines, strings.Join(buy, " · "))
		}
		if it.Notes != "" {
			lines = append(lines, wrap(it.Notes, textW, 8.5, false, 1)...)
		}
		for _, l := range lines[:min(len(lines), 4)] {
			ty += 13
			p.text(textX, ty, 9, false, 0.25, fit(l, textW, 9, false))
		}
		price := "—"
		if it.Price > 0 {
			price = FormatMoney(it.Price, it.Currency, o.Lang)
		}
		p.text(rightX-textWidth(price, 11, true), top+12, 11, true, 0, price)
		if it.WarrantyEnd != "" {
			var wl string
			if days, _ := it.DaysLeft(o.Today); days >= 0 {
				wl = o.t("Warranty until") + " " + FormatDate(it.WarrantyEnd, o.Lang)
			} else {
				wl = o.t("Warranty ended on") + " " + FormatDate(it.WarrantyEnd, o.Lang)
			}
			wl = fit(wl, priceW, 8.5, false)
			p.text(rightX-textWidth(wl, 8.5, false), top+26, 8.5, false, 0.35, wl)
		}
		if n := countKind(it, KindInvoice); n > 0 {
			l := o.t("Invoice kept on the NAS")
			l = fit(l, priceW, 8.5, false)
			p.text(rightX-textWidth(l, 8.5, false), top+39, 8.5, false, 0.35, l)
		}
		y = top + rowH
		p.line(margin, y-6, rightX, y-6, 0.4, 0.8)
	}
	if len(items) > 0 {
		need(40)
		y += 14
		label := o.t("Total value") + ": " + TotalsText(items, o.Lang)
		p.text(rightX-textWidth(label, 12, true), y, 12, true, 0, fit(label, pageW-2*margin, 12, true))
	} else {
		y += 14
		p.text(margin, y, 11, false, 0.35, o.t("No items."))
	}
	for i, pg := range d.pages {
		f := strings.NewReplacer("{0}", strconv.Itoa(i+1), "{1}", strconv.Itoa(len(d.pages))).Replace(o.t("Page {0} of {1}"))
		pg.line(margin, pageH-margin-14, rightX, pageH-margin-14, 0.4, 0.8)
		pg.text(margin, pageH-margin, 8, false, 0.45, fit(o.Title, pageW/2, 8, false))
		pg.text(rightX-textWidth(f, 8, false), pageH-margin, 8, false, 0.45, f)
	}
	return d.write(w, o.Title)
}

func (o *ExportOptions) cover(it *Item) []byte {
	if o.Cover == nil {
		return nil
	}
	return o.Cover(it)
}

func countKind(it *Item, kind string) int {
	n := 0
	for _, f := range it.Files {
		if f.Kind == kind {
			n++
		}
	}
	return n
}

// csvCell keeps a spreadsheet from taking a value for a formula.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// WriteCSV writes the items as a spreadsheet (UTF-8 with a byte order
// mark, so that spreadsheet programs read the accents).
func WriteCSV(w io.Writer, items []Item, o ExportOptions) error {
	if _, err := io.WriteString(w, "\ufeff"); err != nil {
		return err
	}
	c := csv.NewWriter(w)
	head := []string{"Name", "Brand", "Model", "Serial number", "Room", "Purchase date", "Price", "Currency", "Shop", "End of the warranty", "Notes", "Owner", "Photos", "Invoices", "Manuals"}
	for i, h := range head {
		head[i] = o.t(h)
	}
	if err := c.Write(head); err != nil {
		return err
	}
	for _, it := range items {
		price := ""
		if it.Price > 0 {
			price = strconv.FormatInt(it.Price/100, 10) + "." + strconv.FormatInt(100+it.Price%100, 10)[1:]
		}
		cur := it.Currency
		if cur == "" && it.Price > 0 {
			cur = "EUR"
		}
		row := []string{it.Name, it.Brand, it.Model, it.Serial, it.Room, it.Purchased, price, cur, it.Shop, it.WarrantyEnd, it.Notes, it.Owner,
			strconv.Itoa(countKind(&it, KindPhoto)), strconv.Itoa(countKind(&it, KindInvoice)), strconv.Itoa(countKind(&it, KindManual))}
		for i := range row {
			row[i] = csvCell(row[i])
		}
		if err := c.Write(row); err != nil {
			return err
		}
	}
	c.Flush()
	return c.Error()
}
