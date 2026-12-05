package schema

import (
	"regexp"
	"strings"
)

// Databases echo expressions back in their own canonical form (PostgreSQL adds casts and
// parentheses, MySQL adds backticks), so declared and introspected expressions are
// compared after normalization rather than byte for byte.

var (
	// castRe matches PostgreSQL casts such as ::text, ::character varying, ::numeric(10,2).
	castRe = regexp.MustCompile(`::(?:"[^"]+"|[A-Za-z_][A-Za-z0-9_]*)(?:\s+varying|\s+precision|\s+with(?:out)?\s+time\s+zone)?(?:\([0-9, ]*\))?(?:\[\])?`)

	// simpleParenRe matches parentheses around a single identifier or literal, e.g. (email) or (0).
	simpleParenRe = regexp.MustCompile(`\(([A-Za-z_][A-Za-z0-9_]*|-?[0-9]+(?:\.[0-9]+)?|'(?:[^']|'')*')\)`)

	spaceRe = regexp.MustCompile(`\s+`)
)

// NormalizeCheckExpr returns a check constraint expression in canonical form:
// without a leading CHECK keyword, casts, redundant parentheses or extra whitespace.
func NormalizeCheckExpr(expr string) string {
	s := strings.TrimSpace(expr)
	if len(s) >= 5 && strings.EqualFold(s[:5], "CHECK") {
		s = strings.TrimSpace(s[5:])
	}
	s = castRe.ReplaceAllString(s, "")
	for {
		next := simpleParenRe.ReplaceAllString(s, "$1")
		if next == s {
			break
		}
		s = next
	}
	s = spaceRe.ReplaceAllString(strings.TrimSpace(s), " ")
	for wrapsWhole(s) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

// NormalizeDefault returns a column default in canonical form: casts on literals are
// removed and the current-timestamp spellings collapse to now().
func NormalizeDefault(def string) string {
	s := strings.TrimSpace(castRe.ReplaceAllString(def, ""))
	for wrapsWhole(s) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	switch strings.ToLower(s) {
	case "now()", "current_timestamp", "current_timestamp()":
		return "now()"
	}
	return s
}

// wrapsWhole reports whether s is entirely enclosed in one pair of parentheses,
// e.g. "(a > 0)" but not "(a > 0) AND (b > 0)".
func wrapsWhole(s string) bool {
	if len(s) < 2 || s[0] != '(' || s[len(s)-1] != ')' {
		return false
	}
	depth := 0
	inQuote := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\'':
			inQuote = !inQuote
		case inQuote:
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 && i != len(s)-1 {
				return false
			}
		}
	}
	return depth == 0
}
