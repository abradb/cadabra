package schema

import (
	"testing"
)

func TestNormalizeCheckExpr(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"age > 0", "age > 0"},
		{"(age > 0)", "age > 0"},
		{"CHECK ((age > 0))", "age > 0"},                       // pg_get_constraintdef
		{"CHECK ((total >= (0)::numeric))", "total >= 0"},      // PostgreSQL casts literals
		{"CHECK (((email)::text <> ''::text))", "email <> ''"}, // ...and columns
		{"((status)::text = 'a'::character varying)", "status = 'a'"},
		// Parentheses around comparisons combined with AND, OR and NOT don't matter...
		{"(age > 0) AND (age < 200)", "age > 0 AND age < 200"},
		{"CHECK (((age > 0) AND (age < 200)))", "age > 0 AND age < 200"},
		{"((status)::text <> 'archived'::text) AND (deleted_at IS NULL)", "status <> 'archived' AND deleted_at IS NULL"},
		{"NOT (a IS NULL) or (b = 'x (y) and z')", "NOT a IS NULL or b = 'x (y) and z'"},
		// ...but around AND or OR inside another AND or OR, arithmetic and function
		// arguments they do.
		{"((a > 0) OR (b > 0)) AND (c > 0)", "(a > 0 OR b > 0) AND c > 0"},
		{"(a + b) * c > 0", "(a + b) * c > 0"},
		{"lower(email) = email", "lower(email) = email"},
		{"(a > 0) = (b > 0)", "(a > 0) = (b > 0)"},
		{"  age   >  0 ", "age > 0"},
		{"note = 'a  b'", "note = 'a  b'"}, // spacing inside literals is kept
		{"NOT (a IS NULL)", "NOT a IS NULL"},
	}
	for _, c := range cases {
		if got := NormalizeCheckExpr(c.in); got != c.want {
			t.Errorf("NormalizeCheckExpr(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeDefault(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"'active'::user_status", "'active'"},
		{"'x'::character varying", "'x'"},
		{"now()", "now()"},
		{"CURRENT_TIMESTAMP", "now()"},
		{"current_timestamp()", "now()"},
		{"false", "false"},
		{"0", "0"},
	}
	for _, c := range cases {
		if got := NormalizeDefault(c.in); got != c.want {
			t.Errorf("NormalizeDefault(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDiff_EquivalentCheckAndDefaultAreNoChange(t *testing.T) {
	active := "'active'"
	activeCast := "'active'::user_status"
	desired := &Schema{Tables: []*Table{{
		Name: "users", SchemaName: "public",
		Columns: []*Column{{Name: "status", Type: ColumnType{Generic: "text"}, Default: &active}},
		Checks:  []*Check{{Name: "status_set", Expr: "status <> ''"}},
	}}}
	current := &Schema{Tables: []*Table{{
		Name: "users", SchemaName: "public",
		Columns: []*Column{{Name: "status", Type: ColumnType{Generic: "text"}, Default: &activeCast}},
		Checks:  []*Check{{Name: "status_set", Expr: "CHECK ((status <> ''::text))"}},
	}}}

	if ops := Diff(desired, current); len(ops) != 0 {
		t.Errorf("expected no operations, got %d: %+v", len(ops), ops)
	}
}

func TestDiff_CreatesTablesInDeclaredOrder(t *testing.T) {
	desired := &Schema{}
	names := []string{"users", "posts", "comments", "tags", "likes", "follows"}
	for _, n := range names {
		desired.Tables = append(desired.Tables, &Table{Name: n, SchemaName: "public"})
	}

	// Map iteration used to make this order random from run to run.
	for run := 0; run < 20; run++ {
		ops := Diff(desired, &Schema{})
		for i, op := range ops {
			if op.Table != names[i] {
				t.Fatalf("run %d: op %d is %q, want %q", run, i, op.Table, names[i])
			}
		}
	}
}

func TestExprEqual(t *testing.T) {
	if !ExprEqual("age > 0 AND email IS NOT NULL", "((age > 0) and (email is not null))") {
		t.Error("keyword case should not matter")
	}
	if ExprEqual("status = 'A'", "status = 'a'") {
		t.Error("case inside string literals matters")
	}
}

func TestExprEqual_DatabaseRenderings(t *testing.T) {
	equal := [][2]string{
		// declared, as the database reports it
		{"status IN ('open','pending')", "((status)::text = ANY ((ARRAY['open'::character varying, 'pending'::character varying])::text[]))"},
		{"status IN ('a', 'b')", "(status = ANY (ARRAY['a'::text, 'b'::text]))"},
		{"status NOT IN ('a', 'b')", "(status <> ALL (ARRAY['a'::text, 'b'::text]))"},
		{"status IN ('a', 'b')", "(status in ('a','b'))"}, // MySQL, after backticks and introducers are removed
		{"email LIKE '%@example.com'", "(email ~~ '%@example.com'::text)"},
		{"email NOT LIKE 'test%'", "(email !~~ 'test%'::text)"},
		{"email NOT LIKE 'test%'", "(not((email like 'test%')))"},
		{"name ILIKE 'a%'", "(name ~~* 'a%'::text)"},
		{"status != 'void'", "((status)::text <> 'void'::text)"},
		{"amount>0", "(amount > (0)::numeric)"},
		{"COALESCE(amount, 0)>=0", "(COALESCE(amount, (0)::numeric) >= (0)::numeric)"},
		{"coalesce(amount,0) >= 0", "(coalesce(amount,0) >= 0)"},
		{"amount BETWEEN 0 AND 10", "(amount between 0 and 10)"},
	}
	for _, c := range equal {
		if !ExprEqual(c[0], c[1]) {
			t.Errorf("%q should equal %q\n  keys %q\n       %q", c[0], c[1], exprKey(c[0]), exprKey(c[1]))
		}
	}

	different := [][2]string{
		{"status IN ('a', 'b')", "status IN ('a', 'c')"},
		{"status IN ('a', 'b')", "status NOT IN ('a', 'b')"},
		{"email LIKE 'A%'", "email LIKE 'a%'"},
		{"a > 0 OR b > 0", "a > 0 AND b > 0"},
		{"note = 'x != y'", "note = 'x <> y'"},
		{"note = 'a  b'", "note = 'a b'"},
	}
	for _, c := range different {
		if ExprEqual(c[0], c[1]) {
			t.Errorf("%q should not equal %q (key %q)", c[0], c[1], exprKey(c[0]))
		}
	}
}

// Normalization must not hide a real change: casts that change meaning are kept, and
// dollar-quoted and escape-string literals are compared exactly.
func TestExprEqual_KeepsMeaningfulDifferences(t *testing.T) {
	different := [][2]string{
		{"price::integer > 0", "price > 0"},
		{"(amount / 3)::numeric(10,2) > 1", "amount / 3 > 1"},
		{"x = $$Foo$$", "x = $$foo$$"},
		{"x = $$a  b$$", "x = $$a b$$"},
		{"x = $t$(a)$t$", "x = $t$a$t$"},
		{`x = E'A\'b'`, `x = E'a\'b'`},
		{`x = E'a  b'`, `x = E'a b'`},
	}
	for _, d := range different {
		if ExprEqual(d[0], d[1]) {
			t.Errorf("%q and %q should differ", d[0], d[1])
		}
	}
	same := [][2]string{
		{"(status)::text = 'a'::text", "status = 'a'"},
		{"(status)::character varying(20) = 'a'", "status = 'a'"},
		{"(total >= (0)::numeric)", "total >= 0"},
		{"(total >= (-1.5)::numeric)", "total >= -1.5"},
		{"x IS DISTINCT FROM NULL::integer", "x IS DISTINCT FROM NULL"},
		{"X = $$Foo$$", "x = $$Foo$$"},
		{"price::integer > 0", "(price)::integer > 0"},
	}
	for _, s := range same {
		if !ExprEqual(s[0], s[1]) {
			t.Errorf("%q and %q should be equal", s[0], s[1])
		}
	}
	if got := NormalizeCheckExpr("(x = $$Foo  (Bar)$$)"); got != "x = $$Foo  (Bar)$$" {
		t.Errorf("dollar-quoted literal changed: %q", got)
	}
}

func TestNormalizeDefault_QualifiedCast(t *testing.T) {
	for in, want := range map[string]string{
		"'low'::app.level":           "'low'",
		`'low'::"my app"."my level"`: "'low'",
		"'x'::pg_catalog.text":       "'x'",
	} {
		if got := NormalizeDefault(in); got != want {
			t.Errorf("NormalizeDefault(%q) = %q, want %q", in, got, want)
		}
	}
	if got := NormalizeCheckExpr("(status)::pg_catalog.text <> 'x'::text"); got != "status <> 'x'" {
		t.Errorf("got %q", got)
	}
}

// Quoted names, such as a column named Status, are names: PostgreSQL's parentheses
// around them don't matter, and their case and spacing do.
func TestNormalize_QuotedNames(t *testing.T) {
	for in, want := range map[string]string{
		`CHECK ((("Status")::text = 'a'::text))`:  `"Status" = 'a'`,
		`("Status" > 0)`:                          `"Status" > 0`,
		`(("my col") > (0)::numeric)`:             `"my col" > 0`,
		`("a""b") > 0`:                            `"a""b" > 0`,
		`("it's (odd)") > 0`:                      `"it's (odd)" > 0`,
		`"Lower"("Name") = 'x'`:                   `"Lower"("Name") = 'x'`,
		`(("Status")::text <> 'x') AND ("A" > 0)`: `"Status" <> 'x' AND "A" > 0`,
		"(`order`) > 0":                           "`order` > 0",
	} {
		if got := NormalizeCheckExpr(in); got != want {
			t.Errorf("NormalizeCheckExpr(%s) = %s, want %s", in, got, want)
		}
	}

	equal := [][2]string{
		{`"Status" IN ('a', 'b')`, `(("Status")::text = ANY ((ARRAY['a'::character varying, 'b'::character varying])::text[]))`},
		{`("Status") > 0`, `"Status" > 0`},
		{`"status" > 0`, `status > 0`}, // quoting a lower-case name doesn't change it
		{`"order" > 0`, "`order` > 0"},
	}
	for _, c := range equal {
		if !ExprEqual(c[0], c[1]) {
			t.Errorf("%s should equal %s\n  keys %s\n       %s", c[0], c[1], exprKey(c[0]), exprKey(c[1]))
		}
	}
	different := [][2]string{
		{`"Status" > 0`, `status > 0`},
		{`"Status" > 0`, `"STATUS" > 0`},
		{`"my  col" > 0`, `"my col" > 0`},
	}
	for _, c := range different {
		if ExprEqual(c[0], c[1]) {
			t.Errorf("%s should not equal %s (key %s)", c[0], c[1], exprKey(c[0]))
		}
	}
}

// inspect before version 0.5 wrote 'low'.level for a default cast to an enum of another
// schema, 'low'::app.level.
func TestRepairLiteralSuffixes(t *testing.T) {
	for in, want := range map[string]string{
		"'low'.level":                       "'low'",
		`'low'."My Level"`:                  "'low'",
		"status <> 'x'.level AND a = 'y'.b": "status <> 'x' AND a = 'y'",
		"'it''s'.level":                     "'it''s'",
		"'a.b'":                             "'a.b'",
		"'x'.f(1)":                          "'x'.f(1)",
		"'x'.a.b":                           "'x'.a.b",
		"t.col = 'x'":                       "t.col = 'x'",
	} {
		if got := RepairLiteralSuffixes(in); got != want {
			t.Errorf("RepairLiteralSuffixes(%s) = %s, want %s", in, got, want)
		}
	}
	if !DefaultsEqual(str("'low'.level"), str("'low'::app.level")) {
		t.Error("the default written by older inspect should match the stored one")
	}
	if !ExprEqual("status <> 'x'.level", "(status <> 'x'::app.level)") {
		t.Error("the check written by older inspect should match the stored one")
	}
}

// Double quotes delimit a name on PostgreSQL, and a string on MySQL unless ANSI_QUOTES
// is set. A quote inside either, or a backslash-escaped quote in a MySQL string, does
// not start or end a literal.
func TestExprEqualIn_DoubleQuotes(t *testing.T) {
	for _, c := range []struct {
		d     Dialect
		a, b  string
		equal bool
	}{
		// PostgreSQL: a quoted name with a quote in it is a name.
		{DialectStandard, `"it's" > 0 AND label <> '.x'`, `("it's" > 0) and (LABEL <> '.x'::text)`, true},
		{DialectStandard, `"it's" > 0 AND label <> 'A'`, `"it's" > 0 AND label <> 'a'`, false},
		{DialectStandard, `"Status" = 'a'`, `status = 'a'`, false},
		// MySQL: double quotes are strings, as MySQL reports them in single quotes.
		{DialectMySQL, `status IN ("active", "it's")`, `status in ('active','it''s')`, true},
		{DialectMySQL, `status = "say \"hi\""`, `status = 'say "hi"'`, true},
		{DialectMySQL, `status = 'it\'s'`, `status = 'it''s'`, true},
		{DialectMySQL, `status = "Active"`, `status = 'active'`, false},
		{DialectMySQL, `status = "active"`, `status = active`, false},
		{DialectMySQL, "`it's` > 0 AND `Order` = 'a'", "`it's` > 0 and `order` = 'a'", true},
		{DialectMySQL, "`it's` > 0 AND x = 'a'", "`it's` > 0 AND x = 'A'", false},
		// With ANSI_QUOTES, double quotes are names, like backticks.
		{DialectMySQLANSIQuotes, `"status" = 'a'`, "`status` = 'a'", true},
		{DialectMySQLANSIQuotes, `"status" = 'a'`, `status = 'a'`, true},
		{DialectMySQLANSIQuotes, `status = "a"`, `status = 'a'`, false},
		{DialectMySQLANSIQuotes, `"Status" = 'a'`, "`status` = 'a'", true},
		{DialectMySQLANSIQuotes, `"My Status" = 'a'`, "`my status` = 'a'", true},
		{DialectMySQLANSIQuotes, `"it""s" > 0`, "`it\"s` > 0", true},
		{DialectMySQL, "`My Status` = 'a'", "`my status` = 'a'", true},
	} {
		if got := ExprEqualIn(c.d, c.a, c.b); got != c.equal {
			t.Errorf("dialect %d: ExprEqualIn(%s, %s) = %v\n  keys %s\n       %s", c.d, c.a, c.b, got, exprKeyIn(c.d, c.a), exprKeyIn(c.d, c.b))
		}
	}
}

// A quote inside a quoted name does not start a literal, so the suffix repair leaves
// the literal after it alone.
func TestRepairLiteralSuffixes_QuotedName(t *testing.T) {
	for in, want := range map[string]string{
		`"it's" > 0 AND label <> '.x'`: `"it's" > 0 AND label <> '.x'`,
		`"it's" = 'low'.level`:         `"it's" = 'low'`,
	} {
		if got := RepairLiteralSuffixes(in); got != want {
			t.Errorf("RepairLiteralSuffixes(%s) = %s, want %s", in, got, want)
		}
	}
	if got := NormalizeCheckExprIn(DialectMySQL, `x IN ("a", 'it\'s')`); got != `x IN ('a', 'it''s')` {
		t.Errorf("NormalizeCheckExprIn = %s", got)
	}
}

func TestNormalizeDefaultIn_MySQLStrings(t *testing.T) {
	for _, c := range [][2]string{{`"active"`, `'active'`}, {`"it's"`, `'it''s'`}, {`'a\'b'`, `'a''b'`}, {`"a\\b"`, `'a\\b'`}} {
		if got := NormalizeDefaultIn(DialectMySQL, c[0]); got != c[1] {
			t.Errorf("NormalizeDefaultIn(%s) = %s, want %s", c[0], got, c[1])
		}
	}
	if got := NormalizeDefault(`"active"`); got != `"active"` {
		t.Errorf("standard: %s", got)
	}
}

// exprUsesAny reads a MySQL string in double quotes as a string, not as the column.
func TestExprUsesAny_Dialect(t *testing.T) {
	set := map[string]bool{"total": true}
	for _, c := range []struct {
		d    Dialect
		expr string
		want bool
	}{
		{DialectStandard, `"total" > 0`, true},
		{DialectStandard, `x <> E'it\'s' AND total > 0`, true},
		{DialectMySQL, `"total" > 0`, false},
		{DialectMySQL, "`total` > 0", true},
		{DialectMySQL, `x = 'it\'s' AND total > 0`, true},
		{DialectMySQLANSIQuotes, `"total" > 0`, true},
	} {
		if got := exprUsesAny(c.expr, set, c.d); got != c.want {
			t.Errorf("dialect %d: exprUsesAny(%s) = %v", c.d, c.expr, got)
		}
	}
}

func TestDialectOf(t *testing.T) {
	for _, c := range []struct {
		db, mode string
		want     Dialect
	}{
		{"postgres", "ANSI_QUOTES", DialectStandard},
		{"mysql", "STRICT_TRANS_TABLES", DialectMySQL},
		{"mysql", "REAL_AS_FLOAT,PIPES_AS_CONCAT,ANSI_QUOTES,IGNORE_SPACE,ANSI", DialectMySQLANSIQuotes},
		{"mysql", "NO_BACKSLASH_ESCAPES", DialectMySQLNoBackslashEscapes},
		{"mysql", "ansi_quotes,NO_BACKSLASH_ESCAPES", DialectMySQLANSIQuotes | DialectMySQLNoBackslashEscapes},
		{"mysql", "NO_ANSI_QUOTES_X", DialectMySQL},
	} {
		if got := DialectOf(c.db, c.mode); got != c.want {
			t.Errorf("DialectOf(%s, %s) = %d, want %d", c.db, c.mode, got, c.want)
		}
	}
}

// With NO_BACKSLASH_ESCAPES a backslash in a string is a backslash: it doesn't escape
// the quote after it, and it matches the escaped backslash MySQL reports.
func TestExprEqualIn_NoBackslashEscapes(t *testing.T) {
	nbe := DialectMySQLNoBackslashEscapes
	for _, c := range []struct {
		d     Dialect
		a, b  string
		equal bool
	}{
		// What introspection reports, in this mode, for x <> 'a\' or y = '\n'.
		{nbe, `x <> 'a\' OR y = '\n'`, `(x <> 'a\') or (y = '\n')`, true},
		{nbe, `x <> 'a\'`, `x <> 'a\\'`, false},
		// Read with backslash escapes, 'a\', ' would be one literal and B a word,
		// whose case is ignored: a false equal.
		{nbe, `x IN ('a\', 'b')`, `x IN ('a\', 'B')`, false},
		{DialectMySQL, `x IN ('a\', 'b')`, `x IN ('a\', 'B')`, true},
		{nbe, `x = "a\"`, `x = 'a\'`, true},
	} {
		if got := ExprEqualIn(c.d, c.a, c.b); got != c.equal {
			t.Errorf("dialect %d: ExprEqualIn(%s, %s) = %v\n  keys %s\n       %s", c.d, c.a, c.b, got, exprKeyIn(c.d, c.a), exprKeyIn(c.d, c.b))
		}
	}
	if got := NormalizeDefaultIn(nbe, `'d\e'`); got != `'d\\e'` {
		t.Errorf("default = %s", got)
	}
}
