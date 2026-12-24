package console

import (
	"bufio"
	"os"
	"strings"

	"strataos/internal/i18n"
)

// LocaleFile holds the system locale the installer set (LANG=fr_FR.UTF-8).
var LocaleFile = "/etc/default/locale"

// systemLang is the language of the NAS's system locale, when the screen
// can show it: the Linux console has no Chinese characters (its fonts hold
// 512 at most), so Chinese stays in English there, like /etc/issue.
func systemLang(path string) string {
	if l := localeLang(path); l != "zh" {
		return l
	}
	return ""
}

// InstallLang is the language chosen in the installer's boot menu (the
// system locale), Chinese included, for the first web setup; "" for
// English, the default, which says nothing about the person (the browser's
// language is used then).
func InstallLang() string { return localeLang(LocaleFile) }

// localeLang is the interface language of the locale file, "" for English,
// C/POSIX or a language the interface does not have.
func localeLang(path string) string {
	vars := map[string]string{}
	if f, err := os.Open(path); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
			if ok && !strings.HasPrefix(k, "#") {
				vars[k] = strings.Trim(v, `"'`)
			}
		}
		f.Close()
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		v := vars[k]
		if v == "" {
			v = os.Getenv(k)
		}
		if v == "" {
			continue
		}
		l := strings.ToLower(v)
		if len(l) >= 2 {
			l = l[:2]
		}
		if l == "en" || !i18n.Valid(l) {
			return ""
		}
		return l
	}
	return ""
}
