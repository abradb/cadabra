package schema

import (
	"strings"
)

// View is a view or, with Materialized, a PostgreSQL materialized view. Its Definition
// is the query, raw SQL that cadabra writes into CREATE VIEW as declared.
type View struct {
	Name       string
	SchemaName string
	Definition string

	// Materialized makes a materialized view (PostgreSQL), whose rows are stored.
	// WithNoData creates one empty (WITH NO DATA), to be filled by REFRESH MATERIALIZED
	// VIEW. It applies when cadabra creates the view and is not compared: refreshing the
	// view changes it.
	Materialized bool     `json:",omitempty"`
	WithNoData   bool     `json:",omitempty"`
	Indexes      []*Index `json:",omitempty"` // a materialized view's indexes

	// SQLSecurity is a MySQL view's SQL SECURITY: "definer", MySQL's default, runs its
	// query with its definer's privileges, and "invoker" with those of the user who
	// reads it. "" for a declared view leaves the view's as it is.
	SQLSecurity string `json:",omitempty"`

	// Definer is a current MySQL view's definer, as user@host, read from the database,
	// or recorded in the state file after an apply. Replacing the view keeps it, as
	// MySQL would otherwise make the user cadabra connects as the definer.
	Definer string `json:",omitempty"`

	// Columns are the view's columns, by name and type, when known: read from the
	// database for a current view, or for a declared one, from the database's rendering
	// of its query (see provider.ViewRenderer). nil means unknown. PostgreSQL replaces a
	// view in place only when its columns stay and new ones come last.
	Columns []ViewColumn `json:"-"`

	// Rendered is the database's rendering of a declared view's query, when plan asked
	// for it (see provider.ViewRenderer). The query is compared in this form, and
	// created as declared.
	Rendered string `json:"-"`

	// Uses lists the tables and views a current view uses, read from the database's
	// catalog. nil means unknown; the names in the definition are used instead.
	Uses []ViewDependency `json:"-"`

	// Functions lists the functions a current view uses, by FunctionKey, read from the
	// database's catalog (PostgreSQL). nil means unknown; the names in the definition
	// are used instead.
	Functions []string `json:"-"`

	// Triggers are a view's triggers (PostgreSQL).
	Triggers []*Trigger `json:",omitempty"`

	// SkippedIndexes are a materialized view's indexes that cadabra can't represent (see
	// Table.SkippedIndexes).
	SkippedIndexes map[string]string `json:"-"`

	// Source is where the view is declared, e.g. "schema.cadabra:12", for messages.
	Source string `json:"-"`

	// LintIgnores are the lint_ignore blocks of the declaration. They are not compared.
	LintIgnores []LintIgnore `json:"-"`
}

// ViewColumn is a column of a view.
type ViewColumn struct {
	Name string
	Type string
}

// ViewDependency is a table or view that a view uses, and the columns of it the view
// uses, where the database records them (PostgreSQL). Columns nil means unknown.
type ViewDependency struct {
	SchemaName string
	Name       string
	Columns    []string
}

// Kind returns "view" or "materialized view".
func (v *View) Kind() string {
	if v.Materialized {
		return "materialized view"
	}
	return "view"
}

// Label returns the view's name, qualified with its schema when that isn't public.
func (v *View) Label() string {
	return qualified(v.SchemaName, v.Name)
}

// SecurityOf returns a view's SQL SECURITY as MySQL has it: definer when not set.
func SecurityOf(v *View) string {
	if v.SQLSecurity == "" {
		return "definer"
	}
	return v.SQLSecurity
}

// SecurityChanges reports whether declared view v changes the SQL SECURITY of current
// view cur. A view that declares none keeps the current one.
func SecurityChanges(v, cur *View) bool {
	return v.SQLSecurity != "" && v.SQLSecurity != SecurityOf(cur)
}

// comparedDefinition returns the form of a declared view's query that is compared with
// the current view's: the database's rendering of it, when plan asked for one.
func (v *View) comparedDefinition() string {
	if v.Rendered != "" {
		return v.Rendered
	}
	return v.Definition
}

// SameDefinition reports whether declared view v has the query of current view cur
// (see ViewDefinitionsEqual), in dialect d with the db block's database dbName.
func (v *View) SameDefinition(d Dialect, dbName string, cur *View) bool {
	return ViewDefinitionsEqual(d, dbName, v.comparedDefinition(), cur.Definition)
}

func viewKey(v *View) string {
	return orPublic(v.SchemaName) + "." + v.Name
}

// CleanViewDefinition returns a view's query in the form cadabra writes and stores it:
// without surrounding whitespace or a trailing semicolon, and with each run of
// whitespace outside string literals and quoted names written as one space. Databases
// report a view's query spread over lines.
func CleanViewDefinition(d Dialect, def string) string {
	toks := sqlTokens(d, def)
	var b strings.Builder
	for i, t := range toks {
		if t.kind == sqlComment {
			continue
		}
		if i > 0 && t.spaceBefore && b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(t.text)
	}
	return strings.TrimRight(strings.TrimSpace(b.String()), "; \t\r\n")
}

// ViewDefinitionsEqual reports whether two view queries are the same query written
// alike: they have the same tokens, ignoring whitespace, comments and a trailing
// semicolon, and the case of words where the database ignores it. On PostgreSQL
// unquoted names and keywords ignore case. On MySQL, keywords and function names do;
// strings are compared in standard form (see standardStrings), a plain name in
// backticks is the same name without them, and a name qualified with database dbName
// (the db block's) is the same name unqualified, as MySQL reports it qualified.
//
// It doesn't know how the database rewrites a query, so a query written differently from
// how the database stores it differs. PostgreSQL can render a declared query in its own
// form for comparison (see provider.ViewRenderer).
func ViewDefinitionsEqual(d Dialect, dbName, a, b string) bool {
	return viewDefinitionKey(d, dbName, a) == viewDefinitionKey(d, dbName, b)
}

func viewDefinitionKey(d Dialect, dbName, def string) string {
	toks := sqlTokens(d, def)
	var out []string
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch t.kind {
		case sqlComment:
			continue
		case sqlWord:
			switch {
			case d.mysql() && dbName != "" && t.text == dbName && !prevIsDot(toks, i) && nextIsQualifiedName(toks, i):
				i++ // a name qualified with the db block's database, as MySQL reports it
			case !d.mysql():
				out = append(out, strings.ToLower(t.text))
			case mysqlKeywords[strings.ToLower(t.text)] || nextIsOpenParen(toks, i):
				out = append(out, strings.ToLower(t.text))
			default:
				out = append(out, t.text)
			}
			continue
		case sqlQuotedName:
			name := t.name()
			if d.mysql() && dbName != "" && name == dbName && !prevIsDot(toks, i) && nextIsQualifiedName(toks, i) {
				i++ // the dot
				continue
			}
			if d.mysql() && plainNameRe.MatchString(name) {
				out = append(out, name)
				continue
			}
			out = append(out, t.text)
			continue
		case sqlString:
			if d.mysql() {
				out = append(out, standardStrings(stripIntroducer(t.text), d))
				continue
			}
		}
		out = append(out, t.text)
	}
	for len(out) > 0 && out[len(out)-1] == ";" {
		out = out[:len(out)-1]
	}
	if d.mysql() {
		out = mysqlViewKey(out)
	}
	return strings.Join(out, " ")
}

// mysqlViewKey rewrites the tokens of a MySQL view query so that the forms MySQL stores
// a query in compare equal to the ways it is commonly written. Each rewrite keeps the
// query's meaning, applied to both sides:
//
//   - AS before an alias is left out, as is an alias that repeats the column's name
//     (users.id AS id), which MySQL adds to every column.
//   - != is <>.
//   - In a query of one table, without joins or subqueries, the table's name or alias
//     qualifying a column is left out, which MySQL adds to every column.
//   - Parentheses around a whole WHERE, ON or HAVING condition, around the tables after
//     FROM, around a single comparison that is an operand of AND, OR or XOR (which bind
//     more loosely than comparisons and arithmetic), and around arithmetic that is the
//     right operand of a comparison are left out, which MySQL adds.
func mysqlViewKey(toks []string) []string {
	var out []string
	for i := 0; i < len(toks); i++ {
		switch {
		case toks[i] == "as":
			continue
		case toks[i] == "!" && i+1 < len(toks) && toks[i+1] == "=":
			out = append(out, "<", ">")
			i++
			continue
		}
		out = append(out, toks[i])
	}
	toks = out
	out = nil
	for i, t := range toks {
		// An alias that repeats the column's name: id id, or users . id id.
		if i > 0 && isViewName(t) && strings.EqualFold(t, toks[i-1]) && isViewName(toks[i-1]) &&
			(i+1 == len(toks) || toks[i+1] == "," || toks[i+1] == "from") {
			continue
		}
		out = append(out, t)
	}
	toks = stripSingleTableQualifiers(out)
	for {
		next, changed := stripRedundantParens(toks)
		toks = next
		if !changed {
			return toks
		}
	}
}

// isViewName reports whether a key token is a name: a plain word that isn't a keyword,
// or a name in backticks.
func isViewName(t string) bool {
	if strings.HasPrefix(t, "`") {
		return true
	}
	return t != "" && (isWordChar(t[0]) && !(t[0] >= '0' && t[0] <= '9')) && !mysqlKeywords[t]
}

// clauseEnd reports whether key token t ends a FROM, WHERE, ON or HAVING clause.
func clauseEnd(t string) bool {
	switch t {
	case ")", "where", "group", "order", "limit", "having", "window", "union", "join", "left", "right", "inner",
		"cross", "natural", "straight_join", "on", "for", "lock", "into":
		return true
	}
	return false
}

// stripSingleTableQualifiers leaves out the table name or alias qualifying columns in a
// query of a single table, without joins or subqueries.
func stripSingleTableQualifiers(toks []string) []string {
	selects, from := 0, -1
	for i, t := range toks {
		if t == "select" {
			selects++
		}
		if t == "from" && from < 0 {
			from = i
		}
	}
	if selects != 1 || from < 0 {
		return toks
	}
	end := from + 1
	for end < len(toks) && !clauseEnd(toks[end]) {
		end++
	}
	if end < len(toks) {
		switch toks[end] {
		case "join", "left", "right", "inner", "cross", "natural", "straight_join", "on", ")":
			return toks // a join, or a FROM inside parentheses
		}
	}
	rel := toks[from+1 : end]
	if (len(rel) != 1 && len(rel) != 2) || !isViewName(rel[0]) || (len(rel) == 2 && !isViewName(rel[1])) {
		return toks
	}
	quals := map[string]bool{rel[0]: true}
	if len(rel) == 2 {
		quals = map[string]bool{rel[1]: true} // with an alias, columns are qualified with it
	}
	var out []string
	for i := 0; i < len(toks); i++ {
		if quals[toks[i]] && i+2 < len(toks) && toks[i+1] == "." && isViewName(toks[i+2]) && (i == 0 || toks[i-1] != ".") {
			i++ // the qualifier and its dot
			continue
		}
		out = append(out, toks[i])
	}
	return out
}

// stripRedundantParens leaves out one pair of parentheses that don't change the query
// (see mysqlViewKey), and reports whether it did.
func stripRedundantParens(toks []string) ([]string, bool) {
	for i, t := range toks {
		if t != "(" || i == 0 {
			continue
		}
		depth, j := 0, i
		for ; j < len(toks); j++ {
			if toks[j] == "(" {
				depth++
			} else if toks[j] == ")" {
				depth--
				if depth == 0 {
					break
				}
			}
		}
		if j >= len(toks) {
			return toks, false
		}
		prev, next := toks[i-1], ")"
		if j+1 < len(toks) {
			next = toks[j+1]
		}
		atEnd := j+1 == len(toks) || clauseEnd(next)
		inner := toks[i+1 : j]
		strip := false
		switch {
		case (prev == "where" || prev == "on" || prev == "having") && atEnd:
			strip = true // a whole condition
		case prev == "from" && atEnd && !containsToken(inner, "select"):
			strip = true // the whole FROM clause
		case (prev == "where" || prev == "on" || prev == "having" || prev == "and" || prev == "or" || prev == "xor" || prev == "(") &&
			(atEnd || next == "and" || next == "or" || next == "xor"):
			strip = singleComparison(inner)
		case (prev == "=" || prev == "<" || prev == ">") && (atEnd || next == "and" || next == "or" || next == "xor"):
			strip = arithmeticOnly(inner) // the right operand of a comparison
		}
		if strip {
			out := append(append(append([]string{}, toks[:i]...), inner...), toks[j+1:]...)
			return out, true
		}
	}
	return toks, false
}

// singleComparison reports whether key tokens are one comparison, whose operands may
// use arithmetic, which binds more tightly: no AND, OR, XOR, NOT (but IS NOT, NOT IN,
// NOT LIKE), BETWEEN, comma or logical || and && outside parentheses, and no subquery.
func singleComparison(toks []string) bool {
	if len(toks) == 0 || toks[0] == "select" {
		return false
	}
	depth := 0
	comparison := false
	for i, t := range toks {
		switch t {
		case "(":
			depth++
			continue
		case ")":
			depth--
			continue
		}
		if depth > 0 {
			continue
		}
		switch t {
		case "not":
			negates := i > 0 && toks[i-1] == "is"
			if i+1 < len(toks) {
				switch toks[i+1] {
				case "in", "like", "regexp", "rlike":
					negates = true
				}
			}
			if !negates {
				return false
			}
		case "and", "or", "xor", "between", ",", "|", "&", "case", ":":
			return false
		case "=", "<", ">", "like", "in", "is", "regexp", "rlike":
			comparison = true
		}
	}
	return comparison
}

// arithmeticOnly reports whether key tokens are an operand that binds more tightly than
// a comparison: no comparison, logical operator, comma or subquery outside parentheses.
func arithmeticOnly(toks []string) bool {
	if len(toks) == 0 || toks[0] == "select" {
		return false
	}
	depth := 0
	for _, t := range toks {
		switch t {
		case "(":
			depth++
		case ")":
			depth--
		case "=", "<", ">", "!", "like", "in", "is", "regexp", "rlike", "and", "or", "xor", "not", "between", ",", "|", "&",
			"case", ":", "collate", "escape", "sounds":
			if depth == 0 {
				return false
			}
		}
	}
	return true
}

func containsToken(toks []string, t string) bool {
	for _, x := range toks {
		if x == t {
			return true
		}
	}
	return false
}

// stripIntroducer removes a MySQL character set introducer, such as _utf8mb4, from a
// string literal.
func stripIntroducer(lit string) string {
	if strings.HasPrefix(lit, "_") {
		if i := strings.IndexAny(lit, `'"`); i > 0 {
			return lit[i:]
		}
	}
	return lit
}

func nextIsOpenParen(toks []sqlToken, i int) bool {
	return i+1 < len(toks) && toks[i+1].kind == sqlPunct && toks[i+1].text == "("
}

func prevIsDot(toks []sqlToken, i int) bool {
	return i > 0 && toks[i-1].kind == sqlPunct && toks[i-1].text == "."
}

// nextIsQualifiedName reports whether toks[i] is followed by a dot and a name, so that
// it qualifies that name.
func nextIsQualifiedName(toks []sqlToken, i int) bool {
	return i+2 < len(toks) && toks[i+1].kind == sqlPunct && toks[i+1].text == "." &&
		(toks[i+2].kind == sqlWord || toks[i+2].kind == sqlQuotedName)
}

// mysqlKeywords are the SQL keywords that commonly appear in a view's query, which
// MySQL reports in lower case. Other words keep their case when comparing MySQL view
// queries, as table names can be case-sensitive there.
var mysqlKeywords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`select from where and or not as join left right inner outer cross natural
		on using group by order having limit offset union all distinct case when then else end in is null like
		between exists asc desc with recursive true false interval cast convert collate div mod xor regexp rlike
		escape some any lateral window over partition rows range preceding following unbounded current row
		straight_join sql_calc_found_rows binary unsigned signed char integer decimal date time datetime json
		year month day hour minute second microsecond week quarter except intersect for update share lock mode
		into values ignore high_priority sql_no_cache sql_cache sql_small_result sql_big_result sql_buffer_result`) {
		mysqlKeywords[w] = true
	}
}

// ViewMentions reports whether a view's query mentions name as a name (not inside a
// string literal or comment): unquoted, in any case on MySQL or as PostgreSQL folds it,
// or quoted exactly. A false match only rebuilds or orders views where it wasn't needed.
func ViewMentions(d Dialect, def, name string) bool {
	for _, t := range sqlTokens(d, def) {
		switch t.kind {
		case sqlWord:
			if strings.EqualFold(t.text, name) && (d.mysql() || strings.ToLower(t.text) == name) {
				return true
			}
		case sqlQuotedName:
			n := t.name()
			if n == name || (d.mysql() && strings.EqualFold(n, name)) {
				return true
			}
		}
	}
	return false
}

// sqlTokenKind is the kind of an sqlToken.
type sqlTokenKind int

const (
	sqlWord       sqlTokenKind = iota // keyword or unquoted name
	sqlQuotedName                     // "x", or `x` on MySQL
	sqlString                         // 'x', E'x', $$x$$, or "x" on MySQL without ANSI_QUOTES
	sqlNumber                         // 1, 2.5
	sqlComment                        // -- x, /* x */, or # x on MySQL
	sqlPunct                          // any other character
)

// sqlToken is a token of an SQL text, as written.
type sqlToken struct {
	kind        sqlTokenKind
	text        string
	spaceBefore bool // whitespace (or a comment) comes before it
}

// name returns the name a quoted name token stands for.
func (t sqlToken) name() string {
	q := t.text[:1]
	inner := strings.TrimSuffix(t.text[1:], q)
	return strings.ReplaceAll(inner, q+q, q)
}

// sqlTokens splits an SQL text into tokens, reading string literals, quoted names and
// comments as dialect d does.
func sqlTokens(d Dialect, s string) []sqlToken {
	var toks []sqlToken
	space := false
	for i := 0; i < len(s); {
		c := s[i]
		start := i
		kind := sqlPunct
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			space = true
			i++
			continue
		case c == '-' && i+1 < len(s) && s[i+1] == '-', d.mysql() && c == '#':
			for i < len(s) && s[i] != '\n' {
				i++
			}
			kind = sqlComment
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				i = len(s)
			} else {
				i += end + 4
			}
			kind = sqlComment
		case c == '\'':
			i = quotedEndIn(s, i, '\'', d.backslashEscapes())
			kind = sqlString
		case c == '"' && d.mysql() && !d.ansiQuotes():
			i = quotedEndIn(s, i, '"', d.backslashEscapes())
			kind = sqlString
		case c == '"' || (c == '`' && d.mysql()):
			i = quotedEnd(s, i, c)
			kind = sqlQuotedName
		case !d.mysql() && c == '$' && dollarTagRe.MatchString(s[i:]):
			tag := dollarTagRe.FindString(s[i:])
			end := strings.Index(s[i+len(tag):], tag)
			if end < 0 {
				i = len(s)
			} else {
				i += 2*len(tag) + end
			}
			kind = sqlString
		case isWordChar(c) && !(c >= '0' && c <= '9'), c >= 0x80:
			for i < len(s) && (isWordChar(s[i]) || s[i] == '$' || s[i] >= 0x80) {
				i++
			}
			kind = sqlWord
			// A string with a prefix: E'..' on PostgreSQL, or a MySQL introducer such
			// as _utf8mb4'..'.
			if i < len(s) && s[i] == '\'' && (strings.EqualFold(s[start:i], "e") || (d.mysql() && s[start] == '_')) {
				escapes := d.backslashEscapes() || !d.mysql()
				i = quotedEndIn(s, i, '\'', escapes)
				kind = sqlString
			}
		case c >= '0' && c <= '9':
			for i < len(s) && (isWordChar(s[i]) || s[i] == '.') {
				i++
			}
			kind = sqlNumber
		default:
			i++
		}
		toks = append(toks, sqlToken{kind: kind, text: s[start:i], spaceBefore: space})
		space = kind == sqlComment
	}
	return toks
}

// OrderViews returns views in an order in which each comes after the views it uses,
// for creating them; reversed, it is an order for dropping them. uses reports whether
// view a uses view b. Views in a cycle, which only a false match can make, keep their
// order.
func OrderViews(views []*View, uses func(a, b *View) bool) []*View {
	n := len(views)
	deps := make([][]int, n) // deps[i]: the views i uses
	for i, a := range views {
		for j, b := range views {
			if i != j && uses(a, b) {
				deps[i] = append(deps[i], j)
			}
		}
	}
	done := make([]bool, n)
	var out []*View
	for len(out) < n {
		progress := false
		for i := range views {
			if done[i] {
				continue
			}
			ready := true
			for _, j := range deps[i] {
				if !done[j] {
					ready = false
					break
				}
			}
			if ready {
				done[i] = true
				out = append(out, views[i])
				progress = true
			}
		}
		if !progress {
			// A cycle: take the first remaining view as it is.
			for i := range views {
				if !done[i] {
					done[i] = true
					out = append(out, views[i])
					break
				}
			}
		}
	}
	return out
}
