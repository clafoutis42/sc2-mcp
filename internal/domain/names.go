package domain

import (
	"html"
	"regexp"
	"strings"
)

var (
	markupRe     = regexp.MustCompile(`<[^>]*>`)
	bracketTagRe = regexp.MustCompile(`^\s*\[[^\]]*\]\s*`)
)

// NormalizeName reduces a player name to a comparable form: HTML entities are
// unescaped, `<...>` markup (clan tags such as "<CLAN>" and "<sp/>") and a
// leading "[TAG]" are removed, surrounding space is trimmed, and the result is
// lower-cased (unicode-aware).
func NormalizeName(s string) string {
	s = html.UnescapeString(s)
	s = markupRe.ReplaceAllString(s, "")
	s = bracketTagRe.ReplaceAllString(s, "")
	return strings.ToLower(strings.TrimSpace(s))
}

// MatchesAny reports whether name normalizes to one of mine. Empty names
// never match.
func MatchesAny(name string, mine []string) bool {
	n := NormalizeName(name)
	if n == "" {
		return false
	}
	for _, m := range mine {
		if NormalizeName(m) == n {
			return true
		}
	}
	return false
}
