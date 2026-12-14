package api

import (
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Accents are the 20 accent colours the web interface offers.
var Accents = []string{
	"mead", "fjord", "red", "rose", "pink", "fuchsia", "purple", "violet", "indigo", "blue",
	"sky", "cyan", "teal", "emerald", "green", "lime", "yellow", "orange", "brown", "slate",
}

func validAccent(a string) bool {
	for _, x := range Accents {
		if x == a {
			return true
		}
	}
	return false
}

func validTheme(t string) bool { return t == "system" || t == "light" || t == "dark" }

var slugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

func validSlug(s string) bool { return slugRE.MatchString(s) }

// normEmail lower-cases and checks an email address; "" if invalid.
func normEmail(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 3 || len(s) > 254 {
		return ""
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s {
		return ""
	}
	return s
}

// cleanName trims a display name and checks its length; ok=false if invalid.
func cleanName(s string, required bool) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if (required && n == 0) || n > 200 || !utf8.ValidString(s) || strings.ContainsAny(s, "\x00\r\n") {
		return "", false
	}
	return s, true
}
