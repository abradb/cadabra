package schema

import (
	"strings"
	"testing"
)

func TestNormalizeArgType(t *testing.T) {
	for _, tc := range []struct{ db, in, want string }{
		{"postgres", "int", "integer"},
		{"postgres", "INT4", "integer"},
		{"postgres", "varchar(255)", "character varying"},
		{"postgres", "Character  Varying(10)", "character varying"},
		{"postgres", "numeric(10, 2)", "numeric"},
		{"postgres", "timestamptz", "timestamp with time zone"},
		{"postgres", "timestamp(3) with time zone", "timestamp with time zone"},
		{"postgres", "int[]", "integer[]"},
		{"postgres", "integer[][]", "integer[]"},
		{"postgres", "text ARRAY", "text[]"},
		{"postgres", "pg_catalog.int8", "bigint"},
		{"postgres", "public.users", "users"},
		{"postgres", `app."Status"`, `app."Status"`},
		{"postgres", "interval day to second", "interval"},
		{"mysql", "INTEGER", "int"},
		{"mysql", "int(11)", "int"},
		{"mysql", "INT UNSIGNED", "int unsigned"},
		{"mysql", "bool", "tinyint(1)"},
		{"mysql", "DECIMAL", "decimal(10,0)"},
		{"mysql", "decimal(10, 2)", "decimal(10,2)"},
		{"mysql", "numeric(8)", "decimal(8,0)"},
		{"mysql", "VARCHAR(20) CHARSET latin1", "varchar(20)"},
		{"mysql", "varchar(20) character set utf8mb4 collate utf8mb4_bin", "varchar(20)"},
	} {
		if got := NormalizeArgType(tc.db, tc.in); got != tc.want {
			t.Errorf("NormalizeArgType(%s, %q) = %q, want %q", tc.db, tc.in, got, tc.want)
		}
	}
	if got := NormalizeReturns("postgres", "TABLE(Id int, \"Name\" varchar(10))"); got != `table(id integer, Name character varying)` {
		t.Errorf("returns table: %q", got)
	}
	if got := NormalizeReturns("postgres", "SETOF users"); got != "setof users" {
		t.Errorf("returns setof: %q", got)
	}
}

func fn(name string, types ...string) *Function {
	f := &Function{Name: name, SchemaName: "public", Language: "plpgsql", Returns: "integer", Body: "BEGIN RETURN 1; END"}
	for _, t := range types {
		f.Args = append(f.Args, FunctionArg{Name: "a" + t, Type: t})
	}
	return f
}

func opsString(ops []Operation) string {
	var out []string
	for _, op := range ops {
		s := op.Type.String()
		if op.Function != nil {
			s += " " + op.Function.Label("")
		}
		if op.Rebuild {
			s += " (rebuild)"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func TestDiff_Functions(t *testing.T) {
	pg := DatabaseConfig{Type: "postgres"}
	current := &Schema{Functions: []*Function{
		fn("add", "integer"), fn("add", "text"), fn("kept"), fn("rebuilt", "integer"),
		{Name: "other", SchemaName: "app", Language: "sql", Returns: "int", Body: "SELECT 1"},
	}}
	// Files without functions manage none.
	if ops := Diff(&Schema{Database: pg}, current); len(ops) != 0 {
		t.Fatalf("files without functions: %s", opsString(ops))
	}

	addInt := fn("add", "int") // the same overload, written differently
	addInt.Args[0].Name = "ainteger"
	addInt.Body = "BEGIN RETURN 2; END" // replaced in place
	rebuilt := fn("rebuilt", "integer")
	rebuilt.Returns = "bigint" // a new result type can't be replaced in place
	kept := fn("kept")
	kept.Body = "BEGIN RETURN 1; END  \n" // trailing whitespace only
	desired := &Schema{Database: pg, Functions: []*Function{addInt, kept, rebuilt, fn("added", "integer")}}
	got := opsString(Diff(desired, current))
	want := "DropFunction rebuilt(integer) (rebuild), ReplaceFunction add(integer), CreateFunction rebuilt(integer) (rebuild), " +
		"CreateFunction added(integer), DropFunction add(text)"
	if got != want {
		t.Errorf("ops = %s\nwant  %s", got, want)
	}

	// MySQL drops and creates a changed routine again; routines are named by kind.
	my := DatabaseConfig{Type: "mysql"}
	cur := &Schema{Functions: []*Function{
		{Name: "f", SchemaName: "public", Returns: "int", Body: "RETURN 1", Definer: "root@%", Security: "definer"},
		{Name: "f", SchemaName: "public", Procedure: true, Body: "BEGIN END", Definer: "root@%"},
	}}
	des := &Schema{Database: my, Functions: []*Function{{Name: "f", SchemaName: "public", Returns: "INTEGER", Body: "RETURN 2"}}}
	if got := opsString(Diff(des, cur)); got != "DropFunction f() (rebuild), CreateFunction f() (rebuild)" {
		t.Errorf("mysql ops = %s", got)
	}
	// A MySQL routine that declares no security keeps the current one.
	des.Functions[0].Body = " RETURN 1\n"
	if ops := Diff(des, cur); len(ops) != 0 {
		t.Errorf("mysql unchanged: %s", opsString(ops))
	}
}

func TestFunctionChanges(t *testing.T) {
	def := func(s string) *string { return &s }
	old := fn("f", "text")
	old.Args[0].Default = def("'x'::text")
	old.Set = map[string]string{"search_path": `"$user", public`}
	new := fn("f", "text")
	new.Args[0].Default = def("'x'")
	new.Set = map[string]string{"search_path": `"$user",public`}
	if c := FunctionChanges("postgres", DialectStandard, old, new); len(c) != 0 {
		t.Errorf("changes = %v", c)
	}
	new.Security, new.Volatility = "definer", "stable"
	got := strings.Join(FunctionChanges("postgres", DialectStandard, old, new), "; ")
	if got != "volatility: volatile -> stable; security: invoker -> definer" {
		t.Errorf("changes = %s", got)
	}
	if !ReplaceableInPlace(old, new) {
		t.Error("attribute changes are replaceable in place")
	}
	new.Args[0].Default = nil
	if ReplaceableInPlace(old, new) {
		t.Error("removing a default is not replaceable in place")
	}
}

func TestDiff_FunctionOrder(t *testing.T) {
	pg := DatabaseConfig{Type: "postgres"}
	late := &Function{Name: "all_users", Language: "sql", Returns: "SETOF users", Body: "SELECT * FROM users"}
	early := &Function{Name: "code", Language: "sql", Returns: "text", Body: "SELECT 'x'"}
	desired := &Schema{Database: pg, Functions: []*Function{late, early},
		Enums:  []*Enum{{Name: "e", SchemaName: "public", Values: []string{"a"}}},
		Tables: []*Table{{Name: "users", SchemaName: "public"}},
		Views:  []*View{{Name: "v", SchemaName: "public", Definition: "SELECT code()"}}}
	var got []string
	for _, op := range Diff(desired, &Schema{}) {
		got = append(got, op.Type.String())
	}
	want := "CreateEnum, CreateFunction, CreateTable, CreateFunction, CreateView"
	if strings.Join(got, ", ") != want {
		t.Errorf("order = %s\nwant    %s", strings.Join(got, ", "), want)
	}

	// A routine that uses a view's row type comes after the views.
	desired.Functions = append(desired.Functions, &Function{Name: "of_view", Language: "sql", Returns: "SETOF v", Body: "x"})
	got = nil
	for _, op := range Diff(desired, &Schema{}) {
		got = append(got, op.Type.String())
	}
	if want += ", CreateFunction"; strings.Join(got, ", ") != want {
		t.Errorf("order = %s\nwant    %s", strings.Join(got, ", "), want)
	}
}

// What a table calls is created with it, before a routine that uses a table's row type,
// so plan refuses it; a view comes after such a routine, and may call it.
func TestCheckLateRoutines(t *testing.T) {
	def := "(first_user()).email"
	desired := &Schema{Database: DatabaseConfig{Type: "postgres"},
		Functions: []*Function{{Name: "first_user", Language: "sql", Returns: "users", Body: "SELECT * FROM users LIMIT 1"}},
		Tables: []*Table{{Name: "users", SchemaName: "public", Columns: []*Column{{Name: "email", Type: ColumnType{Generic: "text"}}}},
			{Name: "copies", SchemaName: "public", Columns: []*Column{{Name: "email", Type: ColumnType{Generic: "text"}, Default: &def}},
				Checks: []*Check{{Name: "c", Expr: "\"First_user\"() IS NULL OR first_user_id() > 0"}}}},
		Views: []*View{{Name: "v", SchemaName: "public", Definition: "SELECT (first_user()).email"}}}
	err := CheckLateRoutines("postgres", DialectStandard, Diff(desired, &Schema{}))
	if err == nil || !strings.Contains(err.Error(), `function "first_user()" uses the row type of one of the tables it declares, `+
		`so apply creates it after them, but the default of column "email" of table "copies" calls it`) ||
		strings.Contains(err.Error(), "check") || strings.Contains(err.Error(), "view") {
		t.Errorf("err = %v", err)
	}
	desired.Tables[1].Columns[0].Default = nil
	if err := CheckLateRoutines("postgres", DialectStandard, Diff(desired, &Schema{})); err != nil {
		t.Errorf("err = %v", err)
	}
	if !CallsFunction(DialectStandard, "app.f (1) + f2(2)", "app", "f") || CallsFunction(DialectStandard, "other.f(1) + 'f(2)'", "app", "f") {
		t.Error("CallsFunction")
	}
}

func TestValidate_Functions(t *testing.T) {
	s := &Schema{Database: DatabaseConfig{Type: "postgres"}, Functions: []*Function{
		{Name: "f", Source: "a:1", Body: "x", Returns: "int"},
		{Name: "g", Source: "a:2", Language: "sql", Body: "x", Returns: "int", Volatility: "sometimes",
			Args: []FunctionArg{{Name: "x", Type: "users.id%TYPE"}}},
		{Name: "h", Source: "a:3", Language: "sql", Body: "x", Returns: "int"},
		{Name: "h", Source: "a:4", Language: "sql", Body: "y", Returns: "int"},
		{Name: "p", Source: "a:5", Language: "sql", Body: "x", Procedure: true, Strict: true},
	}}
	err := Validate(s)
	for _, want := range []string{
		`a:1: function "f()" needs language`,
		`a:2: function "g(users.id%type)": volatility = "sometimes" is not valid`,
		`a:2: function "g(users.id%type)": argument "x": a type copied with %TYPE`,
		`a:4: function "h()" is declared more than once (also at a:3)`,
		`a:5: procedure "p()": a procedure has no strict`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
	s = &Schema{Database: DatabaseConfig{Type: "mysql"}, Functions: []*Function{
		{Name: "f", Source: "a:1", Body: "x", Language: "plpgsql", Volatility: "stable",
			Args: []FunctionArg{{Name: "", Type: "int"}, {Name: "y", Type: "int", Mode: "out"}}},
	}}
	err = Validate(s)
	for _, want := range []string{
		`language = "plpgsql" is not supported`,
		"volatility is PostgreSQL's",
		"needs returns",
		"argument 1 needs a name",
		`argument "y": mode = "out" is not supported here`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
}

func TestWarnings_SecurityDefiner(t *testing.T) {
	s := &Schema{Database: DatabaseConfig{Type: "postgres"}, Functions: []*Function{
		{Name: "a", Security: "definer", Source: "x:1"},
		{Name: "b", Security: "definer", Set: map[string]string{"search_path": "public"}},
		{Name: "c", Security: "definer", Set: map[string]string{"search_path": "public, pg_temp"}},
		{Name: "d"},
	}}
	got := strings.Join(Warnings(s), "\n")
	if !strings.Contains(got, `x:1: function "a()" is SECURITY DEFINER without a fixed search_path`) ||
		!strings.Contains(got, `function "b()" is SECURITY DEFINER and its search_path doesn't end with pg_temp`) ||
		strings.Contains(got, `"c()"`) || strings.Contains(got, `"d()"`) {
		t.Errorf("warnings:\n%s", got)
	}
	s.Database.Type = "mysql"
	if w := Warnings(s); len(w) != 0 {
		t.Errorf("mysql warnings: %v", w)
	}
}

func TestCheckSkippedRoutines(t *testing.T) {
	desired := &Schema{Database: DatabaseConfig{Type: "postgres"}, Functions: []*Function{fn("f", "int")}}
	current := &Schema{SkippedRoutines: map[string]string{"public.f(integer)": "it has an SQL-standard body"}}
	if err := CheckSkippedRoutines(desired, current); err == nil || !strings.Contains(err.Error(), "it has an SQL-standard body") {
		t.Errorf("err = %v", err)
	}
}
