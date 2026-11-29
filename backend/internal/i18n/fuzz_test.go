package i18n

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// FuzzT runs the server-text matcher on arbitrary texts in every language:
// no panic, the cache never changes a result, Lines agrees with T on a
// single unmarked line, and Key fills its placeholders.
func FuzzT(f *testing.F) {
	f.Add("Disk sda is failing", "sda")
	f.Add("• Backup finished: 3 files", "3")
	f.Add("📦 Updates\nNo update available", "")
	f.Add("{0} {1} {9}", "x")
	f.Fuzz(func(t *testing.T, text, arg string) {
		for _, lang := range Langs {
			a := T(lang, text)
			tb := load(lang)
			b, _ := tb.t(text, 0)
			if a != b || T(lang, text) != a {
				t.Fatalf("%s: T(%q) not stable: %q / %q", lang, text, a, b)
			}
			if utf8.ValidString(text) && utf8.ValidString(arg) && !utf8.ValidString(a) {
				t.Fatalf("%s: T(%q) = %q is not valid UTF-8", lang, text, a)
			}
			if !strings.Contains(text, "\n") {
				if mark, rest := marker(text); mark == "" {
					if l := Lines(lang, text); l != a {
						t.Fatalf("%s: Lines(%q) = %q, T = %q", lang, text, l, a)
					}
				} else if l := Lines(lang, text); l != mark+T(lang, rest) {
					t.Fatalf("%s: Lines(%q) = %q", lang, text, l)
				}
			} else if got, want := strings.Count(Lines(lang, text), "\n"), strings.Count(text, "\n"); got < want {
				t.Fatalf("%s: Lines dropped lines of %q", lang, text)
			}
			if k := Key(lang, text, arg); outRe.MatchString(k) && !outRe.MatchString(arg) && !outRe.MatchString(text) {
				t.Fatalf("%s: Key(%q, %q) = %q left a placeholder", lang, text, arg, k)
			}
		}
	})
}
