package lang

import (
	"strings"
)

// The SQL converter reads DDL as tokens rather than with regular expressions, so a ';',
// ',' or parenthesis inside a string literal, quoted name, comment or dollar-quoted body
// is never mistaken for SQL syntax.

type tokenKind int

const (
	tokWord   tokenKind = iota // keyword or unquoted name
	tokIdent                   // quoted name: "x" or `x`
	tokString                  // string literal, including any prefix: 'x', E'x', _utf8mb4'x'
	tokNumber                  // numeric literal
	tokDollar                  // dollar-quoted string: $$x$$, $tag$x$tag$
	tokPunct                   // anything else, one character, or ::
)

type token struct {
	kind       tokenKind
	text       string // as written
	start, end int    // byte offsets in the statement's source
}

// statement is one SQL statement: its source text and tokens, comments excluded.
type statement struct {
	src  string
	toks []token

	// versioned is set for a statement read from a MySQL versioned comment
	// (/*!50001 ... */), which convert warns about if it doesn't recognize it.
	versioned bool
}

// lexStatements splits sql into statements at semicolons outside literals, quoted names,
// comments and dollar quotes. psql meta-commands (lines starting with a backslash, such
// as pg_dump's \restrict) are skipped. In MySQL mode, backslashes escape characters in
// string literals, double quotes delimit strings, # starts a comment, and a DELIMITER
// line, as the mysql client reads it and mysqldump writes it around routines and
// triggers (DELIMITER ;;), sets what ends a statement until the next one.
func lexStatements(sql string, mysql bool) []statement {
	var stmts []statement
	var cur []token
	var code [][2]int // the parts of versioned comments read as SQL
	stmtStart := 0
	flush := func(end int) {
		if len(cur) > 0 {
			src := sql[stmtStart:end]
			versioned := false
			for i := range cur {
				for _, r := range code {
					versioned = versioned || (cur[i].start >= r[0] && cur[i].start < r[1])
				}
				cur[i].start -= stmtStart
				cur[i].end -= stmtStart
			}
			stmts = append(stmts, statement{src: src, toks: cur, versioned: versioned})
		}
		cur = nil
	}
	startOfLine := true
	i := 0
	closeAt := -1 // the */ ending a MySQL versioned comment whose text is read as SQL
	delimiter := ";"
	for i < len(sql) {
		if i == closeAt {
			closeAt = -1
			i += 2
			continue
		}
		c := sql[i]
		switch {
		case c == '\n':
			startOfLine = true
			i++
			continue
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			i++
			continue
		}
		atLineStart := startOfLine
		startOfLine = false
		if len(cur) == 0 {
			stmtStart = i
		}

		if mysql && atLineStart && len(cur) == 0 && isDelimiterCommand(sql[i:]) {
			end := strings.IndexByte(sql[i:], '\n')
			if end < 0 {
				end = len(sql) - i
			}
			if d := strings.TrimSpace(sql[i+len("DELIMITER") : i+end]); d != "" {
				delimiter = d
			}
			i += end
			continue
		}
		if delimiter != ";" && strings.HasPrefix(sql[i:], delimiter) {
			flush(i)
			i += len(delimiter)
			continue
		}

		switch {
		case c == '\\' && atLineStart && len(cur) == 0:
			// A psql meta-command runs to the end of the line.
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '-' && i+1 < len(sql) && sql[i+1] == '-', mysql && c == '#':
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			end := blockCommentEnd(sql, i)
			if mysql && i+2 < len(sql) && sql[i+2] == '!' {
				// A versioned comment holds SQL, whose strings may hold */.
				end = versionedCommentEnd(sql, i)
			}
			if mysql && closeAt < 0 {
				if start, ok := versionedViewCode(sql[i:end]); ok {
					closeAt = end - 2
					code = append(code, [2]int{i + start, closeAt})
					i += start
					continue
				}
			}
			i = end
		case c == ';' && delimiter == ";":
			flush(i)
			i++
		case c == '\'':
			end := stringEnd(sql, i, mysql)
			cur = append(cur, token{tokString, sql[i:end], i, end})
			i = end
		case c == '"' && mysql:
			end := quotedEnd(sql, i, '"', true)
			cur = append(cur, token{tokString, sql[i:end], i, end})
			i = end
		case c == '"' || c == '`':
			end := quotedEnd(sql, i, c, false)
			cur = append(cur, token{tokIdent, sql[i:end], i, end})
			i = end
		case c == '$' && dollarTagEnd(sql, i) > 0:
			tagEnd := dollarTagEnd(sql, i)
			tag := sql[i:tagEnd]
			end := strings.Index(sql[tagEnd:], tag)
			if end < 0 {
				end = len(sql)
			} else {
				end += tagEnd + len(tag)
			}
			cur = append(cur, token{tokDollar, sql[i:end], i, end})
			i = end
		case isWordStart(c):
			j := i + 1
			for j < len(sql) && isWordPart(sql[j]) {
				j++
			}
			// A string with a prefix: E'..', N'..', B'..', X'..', U&'..' or a MySQL
			// charset introducer such as _utf8mb4'..'.
			if j < len(sql) && sql[j] == '\'' && isStringPrefix(sql[i:j]) {
				end := stringEnd(sql, j, mysql || strings.EqualFold(sql[i:j], "E"))
				cur = append(cur, token{tokString, sql[i:end], i, end})
				i = end
				continue
			}
			cur = append(cur, token{tokWord, sql[i:j], i, j})
			i = j
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(sql) && sql[i+1] >= '0' && sql[i+1] <= '9':
			j := i + 1
			for j < len(sql) && (sql[j] >= '0' && sql[j] <= '9' || sql[j] == '.' || sql[j] == 'e' || sql[j] == 'E') {
				j++
			}
			cur = append(cur, token{tokNumber, sql[i:j], i, j})
			i = j
		case c == ':' && i+1 < len(sql) && sql[i+1] == ':':
			cur = append(cur, token{tokPunct, "::", i, i + 2})
			i += 2
		default:
			cur = append(cur, token{tokPunct, sql[i : i+1], i, i + 1})
			i++
		}
	}
	flush(len(sql))
	return stmts
}

// versionedCommentEnd returns the index just past the MySQL versioned comment starting
// at start (/*!...*/). The comment holds SQL, so a */ inside a string literal or quoted
// name doesn't end it.
func versionedCommentEnd(s string, start int) int {
	for i := start + 3; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\'' || c == '"':
			i = stringEndQuote(s, i, c) - 1
		case c == '`':
			i = quotedEnd(s, i, '`', false) - 1
		case c == '*' && i+1 < len(s) && s[i+1] == '/':
			return i + 2
		}
	}
	return len(s)
}

// stringEndQuote returns the index just past the MySQL string literal quoted with q
// that starts at s[start], where a backslash or a doubled quote escapes a quote.
func stringEndQuote(s string, start int, q byte) int {
	for i := start + 1; i < len(s); i++ {
		switch {
		case s[i] == '\\':
			i++
		case s[i] == q && i+1 < len(s) && s[i+1] == q:
			i++
		case s[i] == q:
			return i + 1
		}
	}
	return len(s)
}

// isDelimiterCommand reports whether s starts with the mysql client's DELIMITER command.
func isDelimiterCommand(s string) bool {
	n := len("DELIMITER")
	return len(s) > n && strings.EqualFold(s[:n], "DELIMITER") && (s[n] == ' ' || s[n] == '\t')
}

// versionedViewCode reports whether comment, a /* */ comment, is a MySQL versioned
// comment (/*!50001 ... */) holding part of a CREATE VIEW or CREATE TRIGGER statement,
// as mysqldump writes views and triggers, and where in it the SQL starts. Other
// versioned comments, such as mysqldump's SET statements and its DROP statements, stay
// comments.
func versionedViewCode(comment string) (int, bool) {
	if !strings.HasPrefix(comment, "/*!") || !strings.HasSuffix(comment, "*/") {
		return 0, false
	}
	start := 3
	for start < len(comment) && comment[start] >= '0' && comment[start] <= '9' {
		start++
	}
	code := strings.ToUpper(strings.Join(strings.Fields(comment[start:len(comment)-2]), " "))
	switch {
	case strings.HasPrefix(code, "CREATE ALGORITHM"), strings.HasPrefix(code, "CREATE VIEW "),
		strings.HasPrefix(code, "CREATE OR REPLACE ALGORITHM"), strings.HasPrefix(code, "CREATE OR REPLACE VIEW "),
		strings.HasPrefix(code, "DEFINER="),
		strings.HasPrefix(code, "VIEW "), code == "CREATE", strings.HasPrefix(code, "TRIGGER "):
		return start, true
	}
	return 0, false
}

func isWordStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isWordPart(c byte) bool {
	return isWordStart(c) || c >= '0' && c <= '9' || c == '$'
}

func isStringPrefix(word string) bool {
	switch strings.ToUpper(word) {
	case "E", "N", "B", "X", "U":
		return true
	}
	return strings.HasPrefix(word, "_")
}

// blockCommentEnd returns the index just past the /* comment starting at start.
// PostgreSQL allows these comments to nest.
func blockCommentEnd(s string, start int) int {
	depth := 0
	for i := start; i < len(s)-1; i++ {
		switch {
		case s[i] == '/' && s[i+1] == '*':
			depth++
			i++
		case s[i] == '*' && s[i+1] == '/':
			depth--
			i++
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

// stringEnd returns the index just past the string literal starting at s[start]. A
// doubled quote is part of the string; with backslashes, so is a backslash-escaped one.
func stringEnd(s string, start int, backslashes bool) int {
	for i := start + 1; i < len(s); i++ {
		switch {
		case backslashes && s[i] == '\\':
			i++
		case s[i] == '\'':
			if i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(s)
}

// quotedEnd returns the index just past the quoted name (or MySQL string) starting at
// s[start], where a doubled quote character is part of the name.
func quotedEnd(s string, start int, q byte, backslashes bool) int {
	for i := start + 1; i < len(s); i++ {
		switch {
		case backslashes && s[i] == '\\':
			i++
		case s[i] == q:
			if i+1 < len(s) && s[i+1] == q {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(s)
}

// dollarTagEnd returns the index just past a dollar-quote opening tag ($$ or $tag$)
// at s[start], or 0 if there is none there.
func dollarTagEnd(s string, start int) int {
	if start > 0 && isWordPart(s[start-1]) {
		return 0 // part of a name, e.g. a$b
	}
	j := start + 1
	if j < len(s) && s[j] == '$' {
		return j + 1
	}
	if j >= len(s) || !(s[j] == '_' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z') {
		return 0
	}
	for j < len(s) && (s[j] == '_' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9') {
		j++
	}
	if j < len(s) && s[j] == '$' {
		return j + 1
	}
	return 0
}

// unquoteString returns the value of a string literal token: without its prefix and
// quotes, with doubled quotes (and, with backslashes, backslash escapes) undone.
func unquoteString(lit string, backslashes bool) string {
	i := strings.IndexAny(lit, `'"`)
	if i < 0 || len(lit) < i+2 {
		return lit
	}
	q := lit[i]
	if strings.EqualFold(lit[:i], "E") {
		backslashes = true
	}
	body := lit[i+1 : len(lit)-1]
	var b strings.Builder
	for j := 0; j < len(body); j++ {
		c := body[j]
		switch {
		case backslashes && c == '\\' && j+1 < len(body):
			j++
			switch body[j] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case '0':
				b.WriteByte(0)
			default:
				b.WriteByte(body[j])
			}
		case c == q && j+1 < len(body) && body[j+1] == q:
			b.WriteByte(q)
			j++
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
