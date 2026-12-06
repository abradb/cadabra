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
