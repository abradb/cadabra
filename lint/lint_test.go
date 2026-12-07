package lint

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/schema"
)

func parse(t *testing.T, dbType, src string) *schema.Schema {
	t.Helper()
	s, err := lang.ParseBytes([]byte("db \""+dbType+"\" {}\n"+src), "schema.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// planLint lints the plan from current to desired, both given as schema files.
func planLint(t *testing.T, dbType, current, desired string) Result {
	t.Helper()
	d, c := parse(t, dbType, desired), parse(t, dbType, current)
	res, err := CheckPlan(Plan{Desired: d, Current: c, Ops: schema.Diff(d, c), Destructive: func(op schema.Operation) string {
		if op.Type == schema.OpDropColumn {
			return "drops column " + op.Column.Name
		}
		return ""
	}})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func rules(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Rule+" "+f.Object)
	}
	return out
}

func requireRules(t *testing.T, got []Finding, want ...string) {
	t.Helper()
	g := rules(got)
	if strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Errorf("findings:\n  %s\nwant:\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

const users = `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" { type = "varchar(50)" }
  column "age" { type = integer }
}
`

func TestCheckPlan_Postgres(t *testing.T) {
	desired := `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" {
    type = "varchar(100)"
    not_null = true
    unique = true
  }
  column "age" { type = bigint }
  column "token" {
    type = uuid
    default = "gen_random_uuid()"
  }
  column "created_at" {
    type = timestamptz
    not_null = true
    default = "now()"
  }
  column "level" {
    type = integer
    not_null = true
  }
  column "seq" { type = bigserial }
  column "code" {
    type = text
    unique = true
  }
  index "idx_users_age" { columns = ["age"] }
  check "age_positive" { expr = "age > 0" }
  foreign_key "fk_users_self" {
    columns = ["age"]
    references = "users"
    ref_columns = ["id"]
  }
}
`
	res := planLint(t, "postgres", users, desired)
	requireRules(t, res.Findings,
		`lock/add-column-rewrite column "token" of table "users"`,
		`safety/not-null-without-default column "level" of table "users"`,
		`lock/add-column-rewrite column "seq" of table "users"`,
		`lock/index-not-concurrent column "code" of table "users"`,
		`lock/set-not-null column "email" of table "users"`,
		`lock/index-not-concurrent column "email" of table "users"`,
		`lock/column-type-change column "age" of table "users"`,
		`lock/index-not-concurrent index "idx_users_age" of table "users"`,
		`lock/add-check check "age_positive" of table "users"`,
		`lock/add-foreign-key foreign key "fk_users_self" of table "users"`,
	)
	for _, f := range res.Findings {
		if f.Severity != Warning || f.Message == "" || f.Fix == "" || f.Table != "users" {
			t.Errorf("incomplete finding: %+v", f)
		}
	}
}

func TestCheckPlan_MySQL(t *testing.T) {
	current := `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" { type = "varchar(50)" }
  column "name" { type = "varchar(50)" }
  column "age" { type = integer }
  column "status" { type = native("enum('a','b')") }
  column "kind" { type = native("enum('a','b')") }
  column "virt" {
    type = bigint
    computed = "id * 3"
  }
  column "stot" {
    type = bigint
    computed = "id * 2"
    stored = true
  }
  column "plain" { type = bigint }
}
`
	desired := `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" { type = "varchar(60)" }
  column "name" { type = "varchar(300)" }
  column "age" {
    type = bigint
    not_null = true
  }
  column "status" { type = native("enum('a','b','c')") }
  column "kind" { type = native("enum('b','a')") }
  column "virt" {
    type = bigint
    computed = "id * 4"
  }
  column "stot" {
    type = bigint
    computed = "id * 5"
    stored = true
  }
  column "plain" {
    type = bigint
    computed = "id * 6"
    stored = true
  }
  column "total" {
    type = integer
    computed = "age * 2"
    stored = true
  }
  column "v" {
    type = integer
    computed = "age * 3"
  }
  column "n" {
    type = integer
    not_null = true
  }
  column "u" {
    type = integer
    unique = true
  }
  index "idx_users_age" { columns = ["age"] }
  check "age_positive" { expr = "age > 0" }
}
`
	res := planLint(t, "mysql", current, desired)
	// varchar(50) to varchar(60) stays under 255 bytes in utf8mb4 (and in any character
	// set, as the current one isn't known here), and an ENUM that gets
	// a value at the end is changed in place, as are indexes, virtual columns and NOT NULL.
	requireRules(t, res.Findings,
		`lock/add-column-rewrite column "total" of table "users"`,
		`safety/not-null-without-default column "n" of table "users"`,
		`lock/column-type-change column "name" of table "users"`,
		`lock/column-type-change column "age" of table "users"`,
		`lock/column-type-change column "kind" of table "users"`,
		`lock/column-type-change column "virt" of table "users"`,
		`lock/column-type-change column "stot" of table "users"`,
		`lock/column-type-change column "plain" of table "users"`,
		`lock/add-check check "age_positive" of table "users"`,
	)
}

func TestCheckPlan_NewTablesAreNotLocked(t *testing.T) {
	desired := users + `
table "posts" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "user_id" {
    type = bigint
    not_null = true
  }
  index "idx_posts_user" { columns = ["user_id"] }
  foreign_key "fk_posts_user" {
    columns = ["user_id"]
    references = "users"
    ref_columns = ["id"]
  }
  check "positive" { expr = "id > 0" }
}
`
	for _, db := range []string{"postgres", "mysql"} {
		res := planLint(t, db, users, desired)
		requireRules(t, res.Findings)
	}
}

func TestCheckPlan_SchemaRulesOnlyForChangedObjects(t *testing.T) {
	current := `
table "logs" {
  column "msg" { type = text }
}
` + users
	// logs has no primary key, but the plan doesn't change it.
	desired := current + `
table "events" {
  column "msg" { type = text }
}
`
	res := planLint(t, "postgres", current, desired)
	requireRules(t, res.Findings, `schema/no-primary-key table "events"`)

	// Dropping an index a foreign key used reports the foreign key.
	withIndex := users + `
table "posts" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "user_id" { type = bigint }
  index "idx_posts_user" { columns = ["user_id"] }
  foreign_key "fk_posts_user" {
    columns = ["user_id"]
    references = "users"
    ref_columns = ["id"]
  }
}
`
	withoutIndex := strings.Replace(withIndex, `index "idx_posts_user" { columns = ["user_id"] }`, "", 1)
	res = planLint(t, "postgres", withIndex, withoutIndex)
	requireRules(t, res.Findings, `schema/missing-fk-index foreign key "fk_posts_user" of table "posts"`)
	// MySQL creates an index for every foreign key itself.
	res = planLint(t, "mysql", withIndex, withoutIndex)
	requireRules(t, res.Findings)

	if res := planLint(t, "postgres", current, current); len(res.Findings) != 0 {
		t.Errorf("a plan without changes has findings: %v", rules(res.Findings))
	}
}

func TestCheckPlan_Destructive(t *testing.T) {
	desired := strings.Replace(users, `column "age" { type = integer }`, "", 1)
	res := planLint(t, "postgres", users, desired)
	requireRules(t, res.Findings, `destructive/data-loss column "age" of table "users"`)
	if !strings.Contains(res.Findings[0].Message, "drops column age") {
		t.Errorf("message = %q", res.Findings[0].Message)
	}
}

func TestCheckPlan_Suppressions(t *testing.T) {
	desired := `
table "users" {
  lint_ignore "lock/add-check" {
    reason = "users is small"
  }
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" { type = "varchar(50)" }
  column "age" {
    type = bigint
    lint_ignore "lock/column-type-change" {
      reason = "maintenance window"
    }
  }
  column "n" {
    type = integer
    not_null = true
    lint_ignore "lock/column-type-change" {
      reason = "does not apply to this column"
    }
  }
  check "age_positive" { expr = "age > 0" }
}
`
	res := planLint(t, "postgres", users, desired)
	requireRules(t, res.Findings, `safety/not-null-without-default column "n" of table "users"`)
	requireRules(t, res.Suppressed,
		`lock/column-type-change column "age" of table "users"`,
		`lock/add-check check "age_positive" of table "users"`)
	if res.Suppressed[0].Reason != "maintenance window" || res.Suppressed[1].Reason != "users is small" {
		t.Errorf("reasons: %+v", res.Suppressed)
	}
}

func TestCheckPlan_Severities(t *testing.T) {
	desired := `
lint {
  rule "lock/column-type-change" {
    severity = "error"
  }
  rule "lock/add-check" {
    severity = "off"
  }
}
` + strings.Replace(users, `column "age" { type = integer }`, `column "age" { type = bigint }
  check "age_positive" { expr = "age > 0" }`, 1)
	res := planLint(t, "postgres", users, desired)
	requireRules(t, res.Findings, `lock/column-type-change column "age" of table "users"`)
	if res.Findings[0].Severity != Error {
		t.Errorf("severity = %s", res.Findings[0].Severity)
	}
	if err := res.Failure(Error, "--lint-fail-on"); err == nil || !strings.Contains(err.Error(), "1 error") {
		t.Errorf("Failure(error) = %v", err)
	}
	if err := res.Failure(Off, "--lint-fail-on"); err != nil {
		t.Errorf("Failure(none) = %v", err)
	}
	warn := Result{Findings: []Finding{{Rule: "x", Severity: Warning}}}
	if warn.Failure(Error, "f") != nil || warn.Failure(Warning, "f") == nil {
		t.Error("a warning should fail only --lint-fail-on=warning")
	}
}

func TestSetNotNull_ExistingCheck(t *testing.T) {
	current := `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" { type = text }
  check "email_not_null" { expr = "(email IS NOT NULL)" }
}
`
	desired := strings.Replace(current, `column "email" { type = text }`, `column "email" {
    type = text
    not_null = true
  }`, 1)
	requireRules(t, planLint(t, "postgres", current, desired).Findings)
	other := strings.Replace(current, "(email IS NOT NULL)", "(id IS NOT NULL)", 1)
	requireRules(t, planLint(t, "postgres", other, strings.Replace(desired, "(email IS NOT NULL)", "(id IS NOT NULL)", 1)).Findings,
		`lock/set-not-null column "email" of table "users"`)
}

func TestVolatileCall(t *testing.T) {
	s := parse(t, "postgres", `
function "next_code" {
  returns = "text"
  language = "sql"
  body = "SELECT 'x'"
}
function "stable_code" {
  returns = "text"
  language = "sql"
  volatility = "stable"
  body = "SELECT 'x'"
}
`)
	c := newChecker(&settings{}, s)
	for def, want := range map[string]string{
		"gen_random_uuid()":            "gen_random_uuid()",
		"(random() * 10)::int":         "random()",
		"nextval('seq'::regclass)":     "nextval()",
		"public.next_code()":           "next_code()",
		"now()":                        "",
		"CURRENT_TIMESTAMP":            "",
		"'random()'":                   "",
		"stable_code()":                "",
		"lower('a')":                   "",
		"clock_timestamp() + interval": "clock_timestamp()",
	} {
		if got := c.volatileCall(def); got != want {
			t.Errorf("volatileCall(%q) = %q, want %q", def, got, want)
		}
	}
}

// columnType reads a type as a schema file declares it, with native("...") for a native one.
func columnType(t *testing.T, s string) schema.ColumnType {
	t.Helper()
	if inner, ok := strings.CutPrefix(s, `native("`); ok {
		native := strings.TrimSuffix(inner, `")`)
		return schema.ColumnType{Native: &native}
	}
	c, err := lang.ParseColumnType(s)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPgTypeChangeInPlace(t *testing.T) {
	ct := func(s string) schema.ColumnType { return columnType(t, s) }
	// Checked against PostgreSQL 19, by whether the table's relfilenode changes.
	for _, tc := range []struct {
		from, to string
		inPlace  bool
	}{
		{"varchar(50)", "varchar(100)", true},
		{"varchar(100)", "varchar", true},
		{"varchar(100)", "text", true},
		{"text", "varchar", true},
		{"varchar(100)", "varchar(50)", false},
		{"text", "varchar(10)", false},
		{"char(5)", "char(10)", false},
		{"numeric(10,2)", "numeric(12,2)", true},
		{"numeric(10,2)", "numeric", true},
		{"numeric", "numeric(20,4)", false},
		{"numeric(10,2)", "numeric(12,3)", false},
		{"integer", "bigint", false},
		{"serial", "integer", true},
		{"timestamp(3)", "timestamp(6)", true},
		{"timestamp(6)", "timestamp(3)", false},
		{"timestamp", "timestamptz", false}, // rewrites unless the session's TimeZone is UTC
		{"timestamptz", "timestamp", false},
		{"timestamp(3)", "timestamptz(3)", false}, // rewrites even when it is UTC
		{"json", "jsonb", false},
		{`native("integer[]")`, `native("bigint[]")`, true}, // not known: not reported
	} {
		if got := pgTypeChangeInPlace(ct(tc.from), ct(tc.to)); got != tc.inPlace {
			t.Errorf("%s -> %s: in place = %v, want %v", tc.from, tc.to, got, tc.inPlace)
		}
	}
}

func TestMySQLTypeChangeInPlace(t *testing.T) {
	col := func(typ, collation string) *schema.Column {
		return &schema.Column{Type: columnType(t, typ), IntrospectedCollation: collation}
	}
	// Checked against MySQL 26 with ALGORITHM=INPLACE and INSTANT.
	for _, tc := range []struct {
		from, to, collation string
		inPlace             bool
	}{
		{"varchar(10)", "varchar(63)", "utf8mb4_0900_ai_ci", true},   // 252 bytes
		{"varchar(63)", "varchar(64)", "utf8mb4_0900_ai_ci", false},  // 256 bytes
		{"varchar(100)", "varchar(255)", "latin1_swedish_ci", true},  // 255 bytes
		{"varchar(255)", "varchar(256)", "latin1_swedish_ci", false}, // 256 bytes
		{"varchar(100)", "varchar(300)", "utf8mb4_bin", true},
		{"varchar(100)", "varchar(50)", "utf8mb4_bin", false},
		{"varchar(10)", "varchar(300)", "", false},     // over 255 bytes in any character set
		{"varchar(10)", "varchar(100)", "", true},      // not known
		{"varchar(10)", "varchar(70)", "big5_x", true}, // character set not known
		{"varchar(10)", "text", "utf8mb4_bin", false},
		{"integer", "bigint", "", false},
		{"numeric(10,2)", "numeric(12,2)", "", false},
		{`native("enum('a','b')")`, `native("enum('a','b','c')")`, "", true},
		{`native("enum('a','b')")`, `native("enum('a','z','b')")`, "", false},
		{`native("int unsigned")`, `native("bigint unsigned")`, "", false},
		{`native("set('a','b')")`, `native("set('a','b','c')")`, "", true},
		{`native("set('a','b')")`, `native("set('a','z','b')")`, "", false},
		{`native("set('a','b','c','d','e','f','g','h')")`, `native("set('a','b','c','d','e','f','g','h','i')")`, "", false},
	} {
		if got := mysqlTypeChangeInPlace(col(tc.from, tc.collation), col(tc.to, "")); got != tc.inPlace {
			t.Errorf("%s -> %s (%s): in place = %v, want %v", tc.from, tc.to, tc.collation, got, tc.inPlace)
		}
	}
	many := make([]string, 256)
	for i := range many {
		many[i] = "'v" + strconv.Itoa(i) + "'"
	}
	from := col(`native("enum(`+strings.Join(many[:255], ",")+`)")`, "")
	to := col(`native("enum(`+strings.Join(many, ",")+`)")`, "")
	if mysqlTypeChangeInPlace(from, to) {
		t.Error("an ENUM that grows past 255 values needs another byte, so MySQL copies the table")
	}
}

func TestCheckSchema(t *testing.T) {
	s := parse(t, "postgres", `
lint {
  rule "naming/index-name" {
    severity = "error"
    pattern  = "^idx_"
  }
  rule "naming/table-name" { severity = "warning" }
  rule "schema/nullable-unique" { severity = "warning" }
  rule "schema/long-varchar" {
    severity   = "warning"
    max_length = 500
  }
}
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" {
    type = "varchar(255)"
    unique = true
  }
  column "bio" { type = "varchar(1000)" }
}
table "Events" {
  lint_ignore "schema/no-primary-key" {
    reason = "append-only log"
  }
  column "user_id" { type = bigint }
  index "EventsByUser" { columns = ["user_id"] }
  foreign_key "fk_events_user" {
    columns = ["user_id"]
    references = "users"
    ref_columns = ["id"]
  }
}
table "posts" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "user_id" { type = bigint }
  column "editor_id" { type = bigint }
  index "idx_posts_editor_user" { columns = ["editor_id", "user_id"] }
  foreign_key "fk_posts_user" {
    columns = ["user_id"]
    references = "users"
    ref_columns = ["id"]
  }
  foreign_key "fk_posts_editor" {
    columns = ["editor_id"]
    references = "users"
    ref_columns = ["id"]
  }
}
function "f" {
  returns = "integer"
  language = "sql"
  security = "definer"
  body = "SELECT 1"
}
`)
	res, err := CheckSchema(s)
	if err != nil {
		t.Fatal(err)
	}
	requireRules(t, res.Findings,
		`schema/nullable-unique column "email" of table "users"`,
		`schema/long-varchar column "bio" of table "users"`,
		`naming/table-name table "Events"`,
		`naming/index-name index "EventsByUser" of table "Events"`,
		`schema/missing-fk-index foreign key "fk_posts_user" of table "posts"`,
		`security/definer-search-path function "f()"`,
	)
	requireRules(t, res.Suppressed, `schema/no-primary-key table "Events"`)
	if res.Findings[3].Severity != Error || res.Findings[0].Severity != Warning {
		t.Errorf("severities: %+v", res.Findings)
	}
	if !strings.Contains(res.Findings[5].Message, "SECURITY DEFINER without a fixed search_path") {
		t.Errorf("message = %q", res.Findings[5].Message)
	}
}

func TestCheckConfig_Errors(t *testing.T) {
	s := parse(t, "postgres", `
lint {
  rule "lock/no-such-rule" { severity = "error" }
  rule "lock/add-check" { severity = "fatal" }
  rule "lock/set-not-null" { pattern = "x" }
  rule "naming/fk-name" { pattern = "(" }
  rule "schema/long-varchar" { max_length = -1 }
  rule "schema/no-primary-key" {}
  rule "schema/no-primary-key" {}
}
table "users" {
  column "id" {
    type = bigint
    lint_ignore "nope" {
      reason = "x"
    }
  }
  index "idx" {
    columns = ["id"]
    lint_ignore "naming/index-name" {
      reason = "  "
    }
  }
}
`)
	err := CheckConfig(s)
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{
		`lint rule "lock/no-such-rule" is not a rule cadabra knows. The rules are destructive/data-loss, `,
		`lint rule "lock/add-check": severity = "fatal" must be "error", "warning" or "off"`,
		`lint rule "lock/set-not-null" has no setting "pattern": it has only severity`,
		`lint rule "naming/fk-name": pattern = "(": error parsing regexp`,
		`lint rule "schema/long-varchar": max_length = "-1": must be a positive whole number`,
		`lint rule "schema/no-primary-key" is configured twice`,
		`column "id" of table "users": lint_ignore "nope" is not a rule cadabra knows`,
		`index "idx" of table "users": lint_ignore "naming/index-name" needs a reason`,
		"schema.cadabra:",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}

	s = parse(t, "postgres", `
lint {
  rule "add-check" { severity = "off" }
}
`)
	if err := CheckConfig(s); err == nil || !strings.Contains(err.Error(), `Did you mean "lock/add-check"?`) {
		t.Errorf("err = %v", err)
	}

	if _, err := lang.ParseBytes([]byte("lint {}\nlint {}\n"), "x.cadabra"); err == nil ||
		!strings.Contains(err.Error(), "only one lint block") {
		t.Errorf("two lint blocks: %v", err)
	}
	if _, err := lang.ParseBytes([]byte(`table "t" {
  lint_ignore "schema/no-primary-key" {}
  column "a" { type = text }
}`), "x.cadabra"); err == nil || !strings.Contains(err.Error(), "reason") {
		t.Errorf("lint_ignore without reason: %v", err)
	}
}

func TestFormat(t *testing.T) {
	res := Result{
		Findings: []Finding{
			{Rule: "lock/add-check", Severity: Error, Object: `check "c" of table "t"`, Message: "Locks.", Fix: "Do X.",
				Source: "schema.cadabra:3"},
			{Rule: "destructive/data-loss", Severity: Warning, Object: "a", Message: "m"},
			{Rule: "destructive/data-loss", Severity: Warning, Object: "b", Message: "m"},
		},
		Suppressed: []Finding{{Rule: "schema/no-primary-key", Object: `table "logs"`, Reason: "append-only"}},
	}
	var b bytes.Buffer
	Format(&b, res, map[string]string{"destructive/data-loss": "listed above"}, false)
	out := b.String()
	for _, want := range []string{
		"Lint: 1 error, 2 warnings, 1 suppressed",
		`error   lock/add-check: check "c" of table "t" (schema.cadabra:3)`,
		"Locks.", "Fix: Do X.",
		"warning destructive/data-loss: 2 findings, listed above",
		`schema/no-primary-key: table "logs": append-only`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "destructive/data-loss") != 1 {
		t.Errorf("findings shown above should be summarized once:\n%s", out)
	}

	b.Reset()
	Format(&b, Result{}, nil, false)
	if b.Len() != 0 {
		t.Errorf("an empty result should print nothing: %q", b.String())
	}
	Format(&b, Result{}, nil, true)
	if !strings.Contains(b.String(), "no problems found") {
		t.Errorf("got %q", b.String())
	}
}

func TestParseFailOn(t *testing.T) {
	for in, want := range map[string]Severity{"error": Error, "WARNING": Warning, "none": Off} {
		if got, err := ParseFailOn(in); err != nil || got != want {
			t.Errorf("ParseFailOn(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := ParseFailOn("off"); err == nil {
		t.Error("off is not a --lint-fail-on value")
	}
}

// Every rule is documented in the README, with its ID, default severity and database.
func TestRulesDocumented(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range Rules {
		db := "both"
		switch r.Database {
		case "postgres":
			db = "PostgreSQL"
		case "mysql":
			db = "MySQL"
		}
		// The README says the destructive, lock and safety rules are the ones about a plan.
		category := r.ID[:strings.Index(r.ID, "/")]
		if planCategory := category == "destructive" || category == "lock" || category == "safety"; planCategory != r.Plan {
			t.Errorf("%s: Plan = %v", r.ID, r.Plan)
		}
		if r.Summary == "" {
			t.Errorf("%s has no summary", r.ID)
		}
		row := "| `" + r.ID + "` | " + string(r.Default) + " | " + db + " |"
		if !strings.Contains(string(readme), row) {
			t.Errorf("README.md has no row starting %q", row)
		}
	}
}

// lint never talks to a database: it imports nothing that can.
func TestImports(t *testing.T) {
	allowed := map[string]bool{"fmt": true, "io": true, "regexp": true, "sort": true, "strconv": true, "strings": true,
		"github.com/abradb/cadabra/schema": true, "github.com/fatih/color": true}
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); !allowed[path] {
				t.Errorf("%s imports %s", name, path)
			}
		}
	}
}

// A change that removes the only index covering a foreign key reports the key: a
// column that stops being unique, or stops being the primary key.
func TestCheckPlan_FKIndexDroppedByColumnChange(t *testing.T) {
	profiles := func(userID, extra string) string {
		return users + `
table "profiles" {
` + extra + `
  column "user_id" {
    type = bigint
` + userID + `
  }
  foreign_key "fk_profiles_user" {
    columns = ["user_id"]
    references = "users"
    ref_columns = ["id"]
  }
}
`
	}
	want := `schema/missing-fk-index foreign key "fk_profiles_user" of table "profiles"`
	pk := `  column "id" {
    type = bigint
    primary_key = true
  }`

	res := planLint(t, "postgres", profiles("    unique = true", pk), profiles("", pk))
	requireRules(t, res.Findings, want)

	res = planLint(t, "postgres", profiles("    primary_key = true", ""), profiles("    not_null = true", pk))
	var got []string
	for _, f := range res.Findings {
		if f.Rule == "schema/missing-fk-index" {
			got = append(got, f.Rule)
		}
	}
	if len(got) != 1 {
		t.Errorf("moving the primary key off the foreign key column: %v", rules(res.Findings))
	}
}

// MySQL copies the table to drop a primary key alone, but not to replace one.
func TestCheckPlan_MySQLDropPrimaryKey(t *testing.T) {
	keyed := func(on string) string {
		return `
table "t" {
  column "id" {
    type = bigint
    not_null = true
` + map[bool]string{true: "    primary_key = true\n"}[on == "id"] + `  }
  column "code" {
    type = bigint
    not_null = true
` + map[bool]string{true: "    primary_key = true\n"}[on == "code"] + `  }
}
`
	}
	has := func(res Result) bool {
		for _, f := range res.Findings {
			if f.Rule == "lock/drop-primary-key" {
				return true
			}
		}
		return false
	}
	if !has(planLint(t, "mysql", keyed("id"), keyed(""))) {
		t.Error("dropping the primary key alone should be reported")
	}
	if has(planLint(t, "mysql", keyed("id"), keyed("code"))) {
		t.Error("replacing the primary key should not be reported")
	}
	if has(planLint(t, "postgres", keyed("id"), keyed(""))) {
		t.Error("PostgreSQL drops a primary key quickly")
	}
}

// Text from the schema files can't put control characters, such as ANSI escapes, in
// the output.
func TestFormat_ControlCharacters(t *testing.T) {
	res := Result{
		Findings: []Finding{{Rule: "lock/add-check", Severity: Warning, Object: "check \"c\x1b[2K\" of table \"t\"",
			Message: "m\x07", Fix: "CHECK (a\nb\r)", Source: "s\x1b.cadabra:1"}},
		Suppressed: []Finding{{Rule: "schema/no-primary-key", Object: "table \"x\"", Reason: "fine\x1b[1A\x1b[2K\u009b\x7f"}},
	}
	var b bytes.Buffer
	Format(&b, res, nil, false)
	out := b.String()
	for _, bad := range []string{"\x1b[", "\x07", "\r", "\u009b", "\x7f", "a\nb"} {
		if strings.Contains(out, bad) {
			t.Errorf("output contains %q:\n%q", bad, out)
		}
	}
	for _, want := range []string{`c\x1b[2K`, `m\x07`, `CHECK (a b\x0d)`, `fine\x1b[1A\x1b[2K\x9b\x7f`, `s\x1b.cadabra:1`} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// Operations on a table the plan creates lock nothing anyone uses yet, even when they
// come as operations of their own.
func TestCheckPlan_CreatedTableOperations(t *testing.T) {
	desired := parse(t, "postgres", users)
	tbl := desired.Tables[0]
	ops := []schema.Operation{
		{Type: schema.OpCreateTable, Table: "users", SchemaName: "public", TableDef: tbl},
		{Type: schema.OpAddIndex, Table: "users", SchemaName: "public", Index: &schema.Index{Name: "i", Columns: []string{"age"}}},
		{Type: schema.OpAddCheck, Table: "users", SchemaName: "public", Check: &schema.Check{Name: "c", Expr: "age > 0"}},
		{Type: schema.OpAddForeignKey, Table: "users", SchemaName: "public", ForeignKey: &schema.ForeignKey{Name: "f",
			Columns: []string{"age"}, References: "users", RefColumns: []string{"id"}}},
		{Type: schema.OpAddPrimaryKey, Table: "users", SchemaName: "public", PrimaryKey: []string{"id"}},
		{Type: schema.OpAddColumn, Table: "users", SchemaName: "public", Column: &schema.Column{Name: "n",
			Type: schema.ColumnType{Generic: "integer"}, NotNull: true}},
	}
	for _, db := range []string{"postgres", "mysql"} {
		desired.Database.Type = db
		res, err := CheckPlan(Plan{Desired: desired, Current: &schema.Schema{}, Ops: ops})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range res.Findings {
			if !strings.HasPrefix(f.Rule, "schema/") {
				t.Errorf("%s: %s %s", db, f.Rule, f.Object)
			}
		}
	}
}

// A partial index doesn't cover a foreign key: it holds only some of the rows.
func TestCheckSchema_PartialIndexDoesNotCoverFK(t *testing.T) {
	s := parse(t, "postgres", users+`
table "posts" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "user_id" { type = bigint }
  index "idx_posts_user_live" {
    columns = ["user_id"]
    where   = "id > 0"
  }
  foreign_key "fk_posts_user" {
    columns = ["user_id"]
    references = "users"
    ref_columns = ["id"]
  }
}
`)
	res, err := CheckSchema(s)
	if err != nil {
		t.Fatal(err)
	}
	requireRules(t, res.Findings, `schema/missing-fk-index foreign key "fk_posts_user" of table "posts"`)
}
