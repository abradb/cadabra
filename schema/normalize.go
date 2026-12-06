package schema

import (
	"fmt"
	"regexp"
	"strings"
)

// Databases echo expressions back in their own canonical form (PostgreSQL adds casts and
// parentheses, MySQL adds backticks), so declared and introspected expressions are
// compared after normalization rather than byte for byte.

var (
	// castRe matches PostgreSQL casts such as ::text, ::character varying, ::numeric(10,2).
	// The type may be qualified with its schema, e.g. ::app.level.
	castRe = regexp.MustCompile(`::(?:(?:"[^"]+"|[A-Za-z_][A-Za-z0-9_]*)\.)?(?:"[^"]+"|[A-Za-z_][A-Za-z0-9_]*)(?:\s+varying|\s+precision|\s+with(?:out)?\s+time\s+zone)?(?:\([0-9, ]*\))?(?:\[\])?`)

	// simpleOperandRe matches a single identifier or literal, e.g. email, 0 or 'x'. A
	// name in double quotes is a placeholder by then (see protectLiterals); MySQL's
	// backticks are kept.
	simpleOperandRe = regexp.MustCompile("^(?:[A-Za-z_][A-Za-z0-9_]*|`(?:[^`]|``)+`|-?[0-9]+(?:\\.[0-9]+)?|'(?:[^']|'')*')$")

	spaceRe = regexp.MustCompile(`\s+`)
)

// NormalizeCheckExpr returns a check constraint expression in canonical form:
// without a leading CHECK keyword, casts, redundant parentheses or extra whitespace.
func NormalizeCheckExpr(expr string) string {
	s := strings.TrimSpace(expr)
	if len(s) >= 5 && strings.EqualFold(s[:5], "CHECK") {
		s = strings.TrimSpace(s[5:])
	}
	s = RepairLiteralSuffixes(s)
	s, literals := protectLiterals(s, false)
	s = stripAddedCasts(s)
	for {
		next := stripSimpleParens(s)
		if next == s {
			break
		}
		s = next
	}
	s = mapOutsideQuotes(strings.TrimSpace(s), func(part string) string { return spaceRe.ReplaceAllString(part, " ") })
	for wrapsWhole(s) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	for {
		next := stripBooleanOperandParens(s)
		if next == s {
			break
		}
		s = next
	}
	return restoreLiterals(s, literals)
}

// protectLiterals replaces dollar-quoted strings ($$x$$, $tag$x$tag$) and escape strings
// (E'x') with placeholder literals, and names in double quotes ("Status") with
// placeholder names, so normalization, which only knows plain '...' literals and plain
// names, can't change their contents (case, spacing, parentheses) and treats a quoted
// name as a name. restoreLiterals puts them back. With unquotePlain, a quoted name that
// is the same without quotes (lower case, e.g. "status") is written without them.
func protectLiterals(s string, unquotePlain bool) (string, []string) {
	var b strings.Builder
	var lits []string
	placeholder := func(lit string) {
		fmt.Fprintf(&b, "'\x01%d\x01'", len(lits))
		lits = append(lits, lit)
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '"':
			end := i + 1
			for end < len(s) {
				if s[end] == '"' {
					if end+1 < len(s) && s[end+1] == '"' {
						end += 2
						continue
					}
					break
				}
				end++
			}
			end = min(end+1, len(s))
			if name := s[i+1 : max(i+1, end-1)]; unquotePlain && plainLowerNameRe.MatchString(name) {
				b.WriteString(name)
			} else {
				fmt.Fprintf(&b, "%s%d__", quotedNamePrefix, len(lits))
				lits = append(lits, s[i:end])
			}
			i = end
		case c == '\'':
			end := i + 1
			for end < len(s) {
				if s[end] == '\'' {
					if end+1 < len(s) && s[end+1] == '\'' {
						end += 2
						continue
					}
					break
				}
				end++
			}
			end = min(end+1, len(s))
			b.WriteString(s[i:end])
			i = end
		case (c == 'E' || c == 'e') && i+1 < len(s) && s[i+1] == '\'' && (i == 0 || !isWordChar(s[i-1])):
			end := i + 2
			for end < len(s) {
				if s[end] == '\\' {
					end += 2
					continue
				}
				if s[end] == '\'' {
					if end+1 < len(s) && s[end+1] == '\'' {
						end += 2
						continue
					}
					break
				}
				end++
			}
			end = min(end+1, len(s))
			placeholder(s[i:end])
			i = end
		case c == '$' && (i == 0 || !isWordChar(s[i-1])):
			tag := dollarTagRe.FindString(s[i:])
			if tag == "" {
				b.WriteByte(c)
				i++
				continue
			}
			end := strings.Index(s[i+len(tag):], tag)
			if end < 0 {
				end = len(s)
			} else {
				end += i + 2*len(tag)
			}
			placeholder(s[i:end])
			i = end
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), lits
}

// quotedNamePrefix starts the placeholder protectLiterals puts in place of a quoted
// name: a plain name, so normalization treats it as one.
const quotedNamePrefix = "__cadabra_quoted_"

var (
	dollarTagRe      = regexp.MustCompile(`^\$(?:[A-Za-z_][A-Za-z0-9_]*)?\$`)
	placeholderRe    = regexp.MustCompile("'\x01([0-9]+)\x01'|" + quotedNamePrefix + "([0-9]+)__")
	plainLowerNameRe = regexp.MustCompile(`^[a-z_][a-z0-9_$]*$`)
)

func restoreLiterals(s string, lits []string) string {
	if len(lits) == 0 {
		return s
	}
	return placeholderRe.ReplaceAllStringFunc(s, func(m string) string {
		var i int
		sub := placeholderRe.FindStringSubmatch(m)
		fmt.Sscanf(sub[1]+sub[2], "%d", &i)
		if i < len(lits) {
			return lits[i]
		}
		return m
	})
}

var (
	// numberBeforeRe matches a number, or one in parentheses, at the end of the text
	// before a cast: (0) in (0)::numeric.
	numberBeforeRe = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])\(?-?[0-9]+(?:\.[0-9]+)?\)?$`)
	// nameBeforeRe matches a name, or one in parentheses, at the end of the text before
	// a cast: (status) in (status)::text.
	nameBeforeRe = regexp.MustCompile(`(?:^|[^A-Za-z0-9_."])\(?(?:[A-Za-z_][A-Za-z0-9_]*|"[^"]+")\)?$`)
	nullBeforeRe = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_])null$`)
	textTypes    = map[string]bool{"text": true, "character varying": true, "varchar": true, "bpchar": true,
		"character": true, "char": true, "name": true, "citext": true}
)

// stripAddedCasts removes the casts PostgreSQL adds when it stores an expression, which
// don't change its meaning: casts of literals ('x'::text, (0)::numeric, ARRAY[...]::text[],
// NULL::integer) and of a column to a text type ((status)::text, which PostgreSQL adds to
// compare varchar and enum columns). Other casts, such as price::integer, change what an
// expression means and are kept.
func stripAddedCasts(s string) string {
	inQuote := make([]bool, len(s))
	q := false
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' {
			q = !q
		}
		inQuote[i] = q
	}
	var b strings.Builder
	last := 0
	for _, m := range castRe.FindAllStringIndex(s, -1) {
		if inQuote[m[0]] {
			continue
		}
		before := strings.TrimRight(s[:m[0]], " ")
		castType := strings.ToLower(strings.Trim(s[m[0]+2:m[1]], `"`))
		castType = strings.TrimSuffix(castType, "[]")
		if i := strings.Index(castType, "("); i >= 0 {
			castType = strings.TrimSpace(castType[:i])
		}
		castType = strings.TrimPrefix(strings.Join(strings.Fields(castType), " "), "pg_catalog.")
		strip := strings.HasSuffix(before, "'") || strings.HasSuffix(before, "]") || strings.HasSuffix(before, "])") ||
			numberBeforeRe.MatchString(before) || nullBeforeRe.MatchString(before) ||
			(textTypes[castType] && nameBeforeRe.MatchString(before))
		if !strip {
			continue
		}
		b.WriteString(s[last:m[0]])
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// stripSimpleParens removes one pair of parentheses around a single identifier or
// literal, e.g. (email) or (0), outside string literals and not around the argument
// of a function call such as lower(email).
func stripSimpleParens(s string) string {
	inQuote := false
	open := -1
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\'':
			inQuote = !inQuote
		case inQuote:
		case c == '(':
			open = i
		case c == ')' && open >= 0:
			if simpleOperandRe.MatchString(s[open+1:i]) && (open == 0 || !isWordChar(s[open-1])) {
				return s[:open] + s[open+1:i] + s[i+1:]
			}
			open = -1
		}
	}
	return s
}

// boolKeywordRe matches AND, OR and NOT as whole words.
var boolKeywordRe = regexp.MustCompile(`(?i)^(AND|OR|NOT)$`)

// stripBooleanOperandParens removes one pair of parentheses around an operand of
// AND, OR or NOT whose content has no AND or OR of its own, e.g. PostgreSQL's
// "(a > 0) AND (b IS NULL)" becomes "a > 0 AND b IS NULL". Comparisons bind tighter
// than NOT, AND and OR, so those parentheses never change the meaning. Groups that
// hold AND or OR, function arguments and arithmetic are left alone.
func stripBooleanOperandParens(s string) string {
	inQuote := false
	var stack []int
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\'':
			inQuote = !inQuote
		case inQuote:
		case c == '(':
			stack = append(stack, i)
		case c == ')' && len(stack) > 0:
			open := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			before := lastWord(s[:open])
			after := firstWord(s[i+1:])
			if (before == "" || before == "(" || boolKeywordRe.MatchString(before)) &&
				(after == "" || after == ")" || (boolKeywordRe.MatchString(after) && !strings.EqualFold(after, "NOT"))) &&
				!hasTopLevelAndOr(s[open+1:i]) {
				// Keep words apart where the parentheses were: "not(a)" is "not a", not "nota".
				left, inner, right := s[:open], strings.TrimSpace(s[open+1:i]), s[i+1:]
				if left != "" && isWordChar(left[len(left)-1]) {
					left += " "
				}
				if right != "" && isWordChar(right[0]) {
					right = " " + right
				}
				return left + inner + right
			}
		}
	}
	return s
}

// lastWord returns the word or punctuation character just before the end of s.
func lastWord(s string) string {
	s = strings.TrimRight(s, " ")
	if s == "" {
		return ""
	}
	end := len(s)
	start := end
	for start > 0 && isWordChar(s[start-1]) {
		start--
	}
	if start == end {
		return s[end-1:]
	}
	return s[start:end]
}

// firstWord returns the word or punctuation character at the start of s.
func firstWord(s string) string {
	s = strings.TrimLeft(s, " ")
	if s == "" {
		return ""
	}
	end := 0
	for end < len(s) && isWordChar(s[end]) {
		end++
	}
	if end == 0 {
		return s[:1]
	}
	return s[:end]
}

func isWordChar(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// hasTopLevelAndOr reports whether s contains AND or OR outside parentheses and quotes.
func hasTopLevelAndOr(s string) bool {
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
		case depth == 0 && isWordChar(c) && (i == 0 || !isWordChar(s[i-1])):
			w := firstWord(s[i:])
			if strings.EqualFold(w, "AND") || strings.EqualFold(w, "OR") {
				return true
			}
			i += len(w) - 1
		}
	}
	return false
}

// ExprEqual reports whether two SQL expressions (check constraints, index predicates)
// are the same after normalization. Beyond NormalizeCheckExpr, it ignores case and
// spacing outside string literals, and treats the spellings the databases rewrite to
// as equal: != and <>, PostgreSQL's ~~ operators and LIKE, = ANY (ARRAY[...]) and IN,
// and a plain name with and without MySQL's backticks.
func ExprEqual(a, b string) bool {
	return exprKey(a) == exprKey(b)
}

var (
	// likeOperatorRe matches PostgreSQL's spellings of LIKE, NOT LIKE, ILIKE and NOT ILIKE.
	likeOperatorRe = regexp.MustCompile(`!~~\*|~~\*|!~~|~~`)
	likeWords      = map[string]string{"!~~*": " not ilike ", "~~*": " ilike ", "!~~": " not like ", "~~": " like "}
	// anyArrayRe matches PostgreSQL's rendering of IN and NOT IN (in a key, without spaces).
	anyArrayRe = regexp.MustCompile(`(=any|<>all)\(\(?array\[([^\]]*)\]\)?\)`)
	// notLikeRe matches MySQL's rendering of NOT LIKE: not x like y.
	notLikeRe = regexp.MustCompile(`(^|[(\s])not ([a-z_][a-z0-9_.]*) (like|ilike) `)
	// backtickNameRe matches a MySQL name in backticks that would be the same name
	// without them, e.g. `order`.
	backtickNameRe = regexp.MustCompile("`([A-Za-z_][A-Za-z0-9_$]*)`")
)

// exprKey returns the form of an expression that ExprEqual compares.
func exprKey(expr string) string {
	s, literals := protectLiterals(NormalizeCheckExpr(expr), true)
	s = lowerOutsideQuotes(s)
	s = mapOutsideQuotes(s, func(part string) string {
		part = backtickNameRe.ReplaceAllString(part, "$1")
		part = strings.ReplaceAll(part, "!=", "<>")
		return likeOperatorRe.ReplaceAllStringFunc(part, func(op string) string { return likeWords[op] })
	})
	s = mapOutsideQuotes(s, func(part string) string {
		return notLikeRe.ReplaceAllString(spaceRe.ReplaceAllString(part, " "), "$1$2 not $3 ")
	})
	s = compactSpaces(s)
	s = anyArrayRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := anyArrayRe.FindStringSubmatch(m)
		if sub[1] == "=any" {
			return " in(" + sub[2] + ")"
		}
		return " not in(" + sub[2] + ")"
	})
	return restoreLiterals(compactSpaces(s), literals)
}

// mapOutsideQuotes applies f to the parts of s outside string literals.
func mapOutsideQuotes(s string, f func(string) string) string {
	var b strings.Builder
	start := 0
	inQuote := false
	for i := 0; i < len(s); i++ {
		if s[i] != '\'' {
			continue
		}
		if !inQuote {
			b.WriteString(f(s[start:i]))
			start = i
		} else {
			b.WriteString(s[start : i+1])
			start = i + 1
		}
		inQuote = !inQuote
	}
	if inQuote {
		b.WriteString(s[start:])
	} else {
		b.WriteString(f(s[start:]))
	}
	return b.String()
}

// compactSpaces removes whitespace outside string literals except a single space
// between two words, so "a > 0" and "a>0", or "f(a, b)" and "f(a,b)", are the same.
func compactSpaces(s string) string {
	var b strings.Builder
	inQuote := false
	pendingSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'':
			if pendingSpace && b.Len() > 0 && isWordChar(b.String()[b.Len()-1]) {
				// A literal after a word, e.g. the introducer-free 'x' after "like".
				b.WriteByte(' ')
			}
			pendingSpace = false
			inQuote = !inQuote
			b.WriteByte(c)
		case inQuote:
			b.WriteByte(c)
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			pendingSpace = true
		default:
			if pendingSpace && b.Len() > 0 && isWordChar(b.String()[b.Len()-1]) && isWordChar(c) {
				b.WriteByte(' ')
			}
			pendingSpace = false
			b.WriteByte(c)
		}
	}
	return b.String()
}

func lowerOutsideQuotes(s string) string {
	out := []byte(s)
	inQuote := false
	for i, c := range out {
		switch {
		case c == '\'':
			inQuote = !inQuote
		case !inQuote && c >= 'A' && c <= 'Z':
			out[i] = c + ('a' - 'A')
		}
	}
	return string(out)
}

// NormalizeDefault returns a column default in canonical form: casts on literals are
// removed and the current-timestamp spellings collapse to now().
func NormalizeDefault(def string) string {
	s := strings.TrimSpace(castRe.ReplaceAllString(RepairLiteralSuffixes(def), ""))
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

// RepairLiteralSuffixes removes the remains of a cast to a type of another schema that
// cadabra inspect before version 0.5 left after a string literal: it removed only the
// schema from 'low'::app.level, writing 'low'.level, which isn't valid SQL. A literal
// followed by a dot and a name is written as the literal alone.
func RepairLiteralSuffixes(s string) string {
	if !strings.Contains(s, "'.") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '\'' {
			b.WriteByte(s[i])
			i++
			continue
		}
		end := quotedEnd(s, i, '\'')
		b.WriteString(s[i:end])
		i = end
		if m := literalSuffixRe.FindString(s[i:]); m != "" && (len(m) == len(s[i:]) || !isNameStart(s[i+len(m)])) {
			i += len(m)
		}
	}
	return b.String()
}

// literalSuffixRe matches a dot and a name, plain or quoted.
var literalSuffixRe = regexp.MustCompile(`^\.(?:"(?:[^"]|"")+"|[A-Za-z_][A-Za-z0-9_$]*)`)

// isNameStart reports whether c continues a name or starts a call or another part of a
// qualified name, after which a literal's suffix is something else.
func isNameStart(c byte) bool {
	return c == '(' || c == '.' || c == '$' || isWordChar(c)
}
