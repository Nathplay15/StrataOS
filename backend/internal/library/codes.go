package library

import "strings"

// NormalizeCode reads a barcode or an ISBN as typed or scanned ("978-2-07-
// 061275-8", "2070612759", "3 760052 140003") and returns it as digits:
// an ISBN-10 becomes its ISBN-13, a UPC-A its EAN-13. It accepts EAN-13,
// EAN-8, UPC-A and ISBN-10 with a right check digit.
func NormalizeCode(s string) (string, bool) {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == 'X' || r == 'x':
			b.WriteRune('X')
		case r == '-' || r == ' ' || r == '.':
		default:
			return "", false
		}
		if b.Len() > 13 {
			return "", false
		}
	}
	c := b.String()
	if i := strings.IndexByte(c, 'X'); i >= 0 && (len(c) != 10 || i != 9) {
		return "", false
	}
	switch len(c) {
	case 10:
		if !validISBN10(c) {
			return "", false
		}
		return ISBN13(c), true
	case 12: // UPC-A
		c = "0" + c
		if !validEAN(c) {
			return "", false
		}
		return c, true
	case 8, 13:
		if !validEAN(c) {
			return "", false
		}
		return c, true
	}
	return "", false
}

// validEAN checks the check digit of an EAN-13 or EAN-8.
func validEAN(c string) bool {
	if len(c) != 13 && len(c) != 8 {
		return false
	}
	return eanCheck(c[:len(c)-1]) == int(c[len(c)-1]-'0')
}

// eanCheck is the check digit of the digits of an EAN without it.
func eanCheck(d string) int {
	sum := 0
	for i := range len(d) {
		n := int(d[len(d)-1-i] - '0')
		if i%2 == 0 {
			sum += 3 * n
		} else {
			sum += n
		}
	}
	return (10 - sum%10) % 10
}

func validISBN10(c string) bool {
	if len(c) != 10 {
		return false
	}
	sum := 0
	for i := range 10 {
		var n int
		switch {
		case c[i] == 'X' && i == 9:
			n = 10
		case c[i] >= '0' && c[i] <= '9':
			n = int(c[i] - '0')
		default:
			return false
		}
		sum += (10 - i) * n
	}
	return sum%11 == 0
}

// ISBN13 turns a valid ISBN-10 into its ISBN-13.
func ISBN13(isbn10 string) string {
	d := "978" + isbn10[:9]
	return d + string(rune('0'+eanCheck(d)))
}

// ISBN10 is the ISBN-10 of an ISBN-13 starting with 978 ("" otherwise).
func ISBN10(isbn13 string) string {
	if len(isbn13) != 13 || !strings.HasPrefix(isbn13, "978") {
		return ""
	}
	d := isbn13[3:12]
	sum := 0
	for i := range 9 {
		sum += (10 - i) * int(d[i]-'0')
	}
	c := (11 - sum%11) % 11
	if c == 10 {
		return d + "X"
	}
	return d + string(rune('0'+c))
}

// IsISBN reports whether a normalized code is a book's (EAN-13 in the
// "Bookland" ranges 978 and 979).
func IsISBN(code string) bool {
	return len(code) == 13 && (strings.HasPrefix(code, "978") || strings.HasPrefix(code, "979"))
}
