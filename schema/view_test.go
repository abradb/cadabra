package schema

import (
	"strings"
	"testing"
)

func TestViewDefinitionsEqual(t *testing.T) {
	for _, c := range []struct {
		d      Dialect
		a, b   string
		equal  bool
		reason string
	}{
		{DialectStandard, "SELECT id FROM users", " select ID\n  from Users ; ", true, "case and spacing of plain names and keywords"},
		{DialectStandard, "SELECT id FROM users -- all of them", "SELECT id FROM users", true, "comments"},
		{DialectStandard, `SELECT "Id" FROM users`, "SELECT id FROM users", false, "quoted names keep their case"},
		{DialectStandard, "SELECT 'A' FROM t", "SELECT 'a' FROM t", false, "strings keep their case"},
		{DialectStandard, "SELECT a, b FROM t", "SELECT a , b FROM t", true, "spacing around punctuation"},
		{DialectStandard, "SELECT ab FROM t", "SELECT a b FROM t", false, "words stay apart"},
		{DialectStandard, "SELECT 'x -- y' FROM t", "SELECT 'x' FROM t", false, "a comment marker in a string"},
		{DialectMySQL, "select `users`.`id` AS `id` from `db`.`users`", "select users.id AS id from users", true,
			"backticks around plain names, and the db block's database"},
		{DialectMySQL, "SELECT users.id AS id FROM users", "select users.id AS id from users", true, "keywords"},
		{DialectMySQL, "select CONCAT(a, 'x') from t", "select concat(a, 'x') from t", true, "function names"},
		{DialectMySQL, "select a from Users", "select a from users", false, "table names keep their case"},
		{DialectMySQL, `select "it's" from t`, `select 'it\'s' from t`, true, "MySQL strings in standard form"},
		{DialectMySQL, "select _utf8mb4'x' from t", "select 'x' from t", true, "character set introducers"},
		{DialectMySQL, "select a from other.users", "select a from users", false, "another database stays"},
		{DialectMySQL, "select `my col` from t", "select `My col` from t", false, "names that need backticks keep them"},
	} {
		if got := ViewDefinitionsEqual(c.d, "db", c.a, c.b); got != c.equal {
			t.Errorf("%s: ViewDefinitionsEqual(%q, %q) = %v", c.reason, c.a, c.b, got)
		}
	}
}

func TestCleanViewDefinition(t *testing.T) {
	got := CleanViewDefinition(DialectStandard, " SELECT id,\n    'a\n  b' AS \"x  y\"\n   FROM users;")
	if want := "SELECT id, 'a\n  b' AS \"x  y\" FROM users"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestViewMentions(t *testing.T) {
	def := `SELECT a.id FROM active_users a WHERE note <> 'orders' AND "Big" > 0 -- totals`
	for name, want := range map[string]bool{"active_users": true, "orders": false, "Big": true, "big": false, "totals": false, "id": true} {
		if got := ViewMentions(DialectStandard, def, name); got != want {
			t.Errorf("ViewMentions(%q) = %v", name, got)
		}
	}
	if !ViewMentions(DialectMySQL, "select `Totals`.x from t", "totals") {
		t.Error("MySQL names ignore case")
	}
}

func TestOrderViews(t *testing.T) {
	a := &View{Name: "a", Definition: "SELECT * FROM b JOIN c ON true"}
	b := &View{Name: "b", Definition: "SELECT * FROM c"}
	c := &View{Name: "c", Definition: "SELECT 1"}
	uses := func(x, y *View) bool { return ViewMentions(DialectStandard, x.Definition, y.Name) }
	var names []string
	for _, v := range OrderViews([]*View{a, b, c}, uses) {
		names = append(names, v.Name)
	}
	if strings.Join(names, ",") != "c,b,a" {
		t.Errorf("order = %v", names)
	}
	// A cycle (a false match) keeps every view.
	x := &View{Name: "x", Definition: "SELECT y"}
	y := &View{Name: "y", Definition: "SELECT x"}
	if got := OrderViews([]*View{x, y, c}, uses); len(got) != 3 {
		t.Errorf("got %d views", len(got))
	}
}

func viewSchema(dbType string, views ...*View) *Schema {
	return &Schema{Database: DatabaseConfig{Type: dbType, Config: map[string]string{"name": "db"}}, Views: views}
}

func opsOf(ops []Operation) string {
	var out []string
	for _, op := range ops {
		s := op.Type.String()
		if op.View != nil {
			s += " " + op.View.Name
		}
		if op.Rebuild {
			s += " (rebuild)"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

// Views that the files don't declare are dropped only in a schema where they declare a
// view of the same kind.
func TestDiff_ViewOwnership(t *testing.T) {
	current := &Schema{Views: []*View{
		{Name: "kept", SchemaName: "public", Definition: "SELECT 1"},
		{Name: "extra", SchemaName: "public", Definition: "SELECT 2"},
		{Name: "elsewhere", SchemaName: "reports", Definition: "SELECT 3"},
		{Name: "stats", SchemaName: "public", Definition: "SELECT 4", Materialized: true},
	}}
	if ops := Diff(viewSchema("postgres"), current); len(ops) != 0 {
		t.Errorf("files without views manage none: %s", opsOf(ops))
	}
	desired := viewSchema("postgres", &View{Name: "kept", SchemaName: "public", Definition: "select 1"})
	if got := opsOf(Diff(desired, current)); got != "DropView extra" {
		t.Errorf("ops = %s", got)
	}
}

func TestDiff_ViewsCreatedAfterTheViewsTheyUse(t *testing.T) {
	desired := viewSchema("postgres",
		&View{Name: "top", SchemaName: "public", Definition: "SELECT * FROM middle"},
		&View{Name: "middle", SchemaName: "public", Definition: "SELECT * FROM base"},
		&View{Name: "base", SchemaName: "public", Definition: "SELECT 1"})
	if got := opsOf(Diff(desired, &Schema{})); got != "CreateView base, CreateView middle, CreateView top" {
		t.Errorf("ops = %s", got)
	}
	// Dropped in the reverse order: a view before the views it uses.
	current := &Schema{Views: desired.Views}
	if got := opsOf(Diff(viewSchema("postgres", &View{Name: "other", SchemaName: "public", Definition: "SELECT 2"}), current)); got !=
		"DropView top, DropView middle, DropView base, CreateView other" {
		t.Errorf("ops = %s", got)
	}
}

// PostgreSQL replaces a view in place only when it keeps its columns, adding any new
// ones last. Otherwise, or when the columns aren't known, it is rebuilt, and so are the
// views that use it. MySQL replaces any view.
func TestDiff_ViewReplaceOrRebuild(t *testing.T) {
	cols := func(names ...string) []ViewColumn {
		var out []ViewColumn
		for _, n := range names {
			out = append(out, ViewColumn{Name: n, Type: "integer"})
		}
		return out
	}
	current := &Schema{Views: []*View{
		{Name: "v", SchemaName: "public", Definition: "SELECT a, b FROM t", Columns: cols("a", "b")},
		{Name: "w", SchemaName: "public", Definition: "SELECT a FROM v", Columns: cols("a"),
			Uses: []ViewDependency{{SchemaName: "public", Name: "v", Columns: []string{"a"}}}},
	}}
	w := &View{Name: "w", SchemaName: "public", Definition: "SELECT a FROM v"}
	for _, c := range []struct {
		dbType string
		cols   []ViewColumn
		want   string
	}{
		{"postgres", cols("a", "b", "c"), "ReplaceView v"},
		{"postgres", cols("b", "a"), "DropView w (rebuild), DropView v (rebuild), CreateView v (rebuild), CreateView w (rebuild)"},
		{"postgres", nil, "DropView w (rebuild), DropView v (rebuild), CreateView v (rebuild), CreateView w (rebuild)"},
		{"mysql", nil, "ReplaceView v"},
	} {
		v := &View{Name: "v", SchemaName: "public", Definition: "SELECT x FROM t", Columns: c.cols}
		if got := opsOf(Diff(viewSchema(c.dbType, v, w), current)); got != c.want {
			t.Errorf("%s %v: ops = %s, want %s", c.dbType, c.cols, got, c.want)
		}
	}
}

// On PostgreSQL, a declared view that uses a column the plan drops or retypes, or a
// table it drops, is dropped before the change and created again after it.
func TestDiff_ViewsRebuiltAroundTableChanges(t *testing.T) {
	table := func(typ string) *Table {
		return &Table{Name: "t", SchemaName: "public", Columns: []*Column{
			{Name: "a", Type: ColumnType{Generic: typ}}, {Name: "b", Type: ColumnType{Generic: "integer"}}}}
	}
	uses := []ViewDependency{{SchemaName: "public", Name: "t", Columns: []string{"a"}}}
	current := &Schema{Tables: []*Table{table("integer")}, Views: []*View{
		{Name: "uses_a", SchemaName: "public", Definition: "SELECT a FROM t", Uses: uses},
		{Name: "uses_b", SchemaName: "public", Definition: "SELECT b FROM t",
			Uses: []ViewDependency{{SchemaName: "public", Name: "t", Columns: []string{"b"}}}},
		// Read from a state file: no catalog, so the names in the query count.
		{Name: "named", SchemaName: "public", Definition: "SELECT a FROM t"},
	}}
	desired := viewSchema("postgres",
		&View{Name: "uses_a", SchemaName: "public", Definition: "SELECT a FROM t"},
		&View{Name: "uses_b", SchemaName: "public", Definition: "SELECT b FROM t"},
		&View{Name: "named", SchemaName: "public", Definition: "SELECT a FROM t"})
	desired.Tables = []*Table{table("bigint")}
	got := opsOf(Diff(desired, current))
	for _, want := range []string{"DropView uses_a (rebuild)", "DropView named (rebuild)", "CreateView uses_a (rebuild)", "AlterColumn"} {
		if !strings.Contains(got, want) {
			t.Errorf("ops lack %s: %s", want, got)
		}
	}
	if strings.Contains(got, "uses_b") || strings.Index(got, "DropView") > strings.Index(got, "AlterColumn") ||
		strings.Index(got, "CreateView") < strings.Index(got, "AlterColumn") {
		t.Errorf("ops = %s", got)
	}

	// MySQL allows the change with views, so nothing is rebuilt.
	desired.Database.Type = "mysql"
	if got := opsOf(Diff(desired, current)); strings.Contains(got, "View") {
		t.Errorf("mysql ops = %s", got)
	}
}

func TestDiff_ViewSchemaCreated(t *testing.T) {
	desired := viewSchema("postgres", &View{Name: "v", SchemaName: "reports", Definition: "SELECT 1"})
	if got := opsOf(Diff(desired, &Schema{})); got != "CreateSchema, CreateView v" {
		t.Errorf("ops = %s", got)
	}
}

func TestValidate_Views(t *testing.T) {
	s := &Schema{
		Database: DatabaseConfig{Type: "postgres"},
		Tables:   []*Table{{Name: "users", SchemaName: "public", Source: "a.cadabra:1", Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "integer"}}}}},
		Views: []*View{
			{Name: "users", SchemaName: "public", Definition: "SELECT 1", Source: "a.cadabra:5"},
			{Name: "v", SchemaName: "public", Definition: "SELECT 1; DROP TABLE users", Source: "a.cadabra:9"},
			{Name: "v", SchemaName: "public", Definition: "SELECT 1", Source: "a.cadabra:12"},
			{Name: "empty", SchemaName: "public", Definition: " ", Source: "a.cadabra:15"},
			{Name: "ok", SchemaName: "public", Definition: "SELECT ';' AS semicolon", Source: "a.cadabra:18"},
		},
	}
	err := Validate(s)
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{
		`a.cadabra:5: view "users" has the name of table "users"`,
		`a.cadabra:9: view "v": as must be a single query`,
		`a.cadabra:12: view "v" is declared more than once (also at a.cadabra:9)`,
		`a.cadabra:15: view "empty" has an empty query`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("errors lack %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), `"ok"`) {
		t.Errorf("a ; in a string is not a second statement:\n%v", err)
	}
}

func TestDiff_MaterializedViews(t *testing.T) {
	idx := func(name string, cols ...string) *Index { return &Index{Name: name, Columns: cols} }
	current := &Schema{Views: []*View{
		{Name: "m", SchemaName: "public", Definition: "SELECT a FROM t", Materialized: true, Indexes: []*Index{idx("m_a", "a"), idx("m_old", "a")}},
		{Name: "was_view", SchemaName: "public", Definition: "SELECT 1"},
	}}
	desired := viewSchema("postgres",
		&View{Name: "m", SchemaName: "public", Definition: "select a from t", Materialized: true, Indexes: []*Index{idx("m_a", "a"), idx("m_new", "a")}},
		&View{Name: "was_view", SchemaName: "public", Definition: "SELECT 1", Materialized: true})
	got := opsOf(Diff(desired, current))
	if got != "DropView was_view (rebuild), DropIndex m, CreateView was_view (rebuild), AddIndex m" {
		t.Errorf("ops = %s", got)
	}
	// A new query rebuilds it, with its indexes.
	desired.Views[0].Definition = "SELECT a, b FROM t"
	desired.Views[0].Columns = []ViewColumn{{Name: "a"}, {Name: "b"}} // a new column last doesn't help
	current.Views[0].Columns = []ViewColumn{{Name: "a"}}
	if got := opsOf(Diff(desired, current)); !strings.Contains(got, "CreateView m (rebuild)") || strings.Contains(got, "Index") {
		t.Errorf("ops = %s", got)
	}
}

func TestValidate_MaterializedViews(t *testing.T) {
	s := &Schema{
		Database: DatabaseConfig{Type: "mysql"},
		Tables: []*Table{{Name: "t", SchemaName: "public", Columns: []*Column{{Name: "a", Type: ColumnType{Generic: "integer"}}},
			Indexes: []*Index{{Name: "idx", Columns: []string{"a"}}}}},
		Views: []*View{{Name: "m", SchemaName: "public", Definition: "SELECT a FROM t", Materialized: true, Source: "m.cadabra:1",
			Indexes: []*Index{{Name: "m_a"}}}},
	}
	err := Validate(s)
	if err == nil || !strings.Contains(err.Error(), `m.cadabra:1: materialized view "m": MySQL has no materialized views`) ||
		!strings.Contains(err.Error(), `index "m_a" has no columns`) {
		t.Errorf("err = %v", err)
	}
	s.Database.Type = "postgres"
	s.Views[0].Indexes = []*Index{{Name: "idx", Columns: []string{"a"}}}
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), `the name is already used by index "idx" of materialized view "m"`) {
		t.Errorf("err = %v", err)
	}
}

// A view dropped for good can't be rebuilt around: a declared view that still uses it
// isn't dropped and created again, and the plan is refused, naming both.
func TestCheckDroppedViews(t *testing.T) {
	current := &Schema{Views: []*View{
		{Name: "base", SchemaName: "public", Definition: "SELECT 1 AS a"},
		{Name: "top", SchemaName: "public", Definition: "SELECT a FROM base",
			Uses: []ViewDependency{{SchemaName: "public", Name: "base", Columns: []string{"a"}}}},
		{Name: "other", SchemaName: "public", Definition: "SELECT 2 AS base"},
	}}
	desired := viewSchema("postgres",
		&View{Name: "top", SchemaName: "public", Definition: "SELECT a FROM base"},
		&View{Name: "other", SchemaName: "public", Definition: "SELECT 2 AS base"})
	ops := Diff(desired, current)
	if got := opsOf(ops); got != "DropView base" {
		t.Errorf("ops = %s", got)
	}
	err := CheckDroppedViews(desired, current, ops)
	if err == nil || !strings.Contains(err.Error(), `view "top" uses view "base", which this plan drops`) ||
		strings.Contains(err.Error(), `"other"`) {
		t.Errorf("err = %v", err)
	}
	// Declared again, nothing is dropped.
	desired.Views = append(desired.Views, &View{Name: "base", SchemaName: "public", Definition: "SELECT 1 AS a"})
	if ops := Diff(desired, current); len(ops) != 0 || CheckDroppedViews(desired, current, ops) != nil {
		t.Errorf("ops = %s", opsOf(ops))
	}
}

func TestViewSQLSecurity(t *testing.T) {
	current := &Schema{Views: []*View{{Name: "v", SchemaName: "public", Definition: "select 1", SQLSecurity: "invoker"}}}
	desired := viewSchema("mysql", &View{Name: "v", SchemaName: "public", Definition: "select 1"})
	if ops := Diff(desired, current); len(ops) != 0 {
		t.Errorf("a view that declares no sql_security keeps it: %s", opsOf(ops))
	}
	desired.Views[0].SQLSecurity = "definer"
	if got := opsOf(Diff(desired, current)); got != "ReplaceView v" {
		t.Errorf("ops = %s", got)
	}
	s := &Schema{Database: DatabaseConfig{Type: "postgres"}, Views: []*View{
		{Name: "a", SchemaName: "public", Definition: "select 1", SQLSecurity: "invoker", Source: "v:1"}}}
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "sql_security is MySQL's SQL SECURITY") {
		t.Errorf("postgres: %v", err)
	}
	s.Database.Type = "mysql"
	s.Views[0].SQLSecurity = "owner"
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), `sql_security = "owner" is not valid`) {
		t.Errorf("mysql: %v", err)
	}
}

// MySQL stores a query with every column qualified and aliased and every condition in
// parentheses. Those forms compare equal to the query as commonly written; rewrites that
// could change a query's meaning are not made.
func TestViewDefinitionsEqual_MySQLStoredForms(t *testing.T) {
	for _, c := range []struct {
		stored, declared string
		equal            bool
	}{
		{"select users.id AS id,users.email AS email,'it''s' AS q,concat(users.email,'x') AS c from users " +
			"where ((users.status = 'active') and (users.id in (1,2)) and (users.deleted_at is not null))",
			"SELECT id, email, 'it''s' q, CONCAT(email, 'x') AS c FROM users WHERE status = 'active' AND id IN (1, 2) " +
				"AND deleted_at IS NOT NULL", true},
		{"select a.id AS id from (active a join users u on((u.id = a.id)))",
			"SELECT a.id FROM active a JOIN users u ON u.id = a.id", true},
		{"select u.id AS id from users u where (u.n <> (u.m + 1))", "select id from users u where n != m + 1", true},
		{"select t.a AS a from t where (((t.a = 1) or (t.b = 2)) and (t.c = 3))", "select a from t where a = 1 or b = 2 and c = 3", false},
		{"select -((t.a + t.b)) AS x from t", "select -t.a + t.b AS x from t", false},
		{"select t.a AS a from t where (not((t.a = 1)))", "select a from t where not a = 1 or b", false},
		{"select count(0) AS n from users", "select count(*) AS n from users", false},
		{"select a.x AS x from (a join b on((a.id = b.id)))", "select x from a join b on a.id = b.id", false},
		{"select t.a AS b from t", "select a from t", false},
	} {
		if got := ViewDefinitionsEqual(DialectMySQL, "db", c.stored, c.declared); got != c.equal {
			t.Errorf("ViewDefinitionsEqual(%q, %q) = %v", c.stored, c.declared, got)
		}
	}
}
