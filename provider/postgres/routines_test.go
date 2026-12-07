package postgres

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestGenerateSQL_Functions(t *testing.T) {
	def := "'x'"
	f := &schema.Function{Name: `a"b`, SchemaName: "app", Language: "plpgsql", Returns: "text",
		Args:       []schema.FunctionArg{{Name: "n", Type: "integer"}, {Name: `q"`, Type: "text", Mode: "inout", Default: &def}},
		Volatility: "stable", Strict: true, Security: "definer", Parallel: "safe", Leakproof: true,
		Set:  map[string]string{"search_path": `"$user", app's, pg_temp`, "work_mem": "64MB"},
		Body: "BEGIN RETURN $$x$$ || $body1$; END $"}
	sqlFn := &schema.Function{Name: "s", SchemaName: "public", Language: "sql", Returns: "int", Body: "SELECT 1"}
	py := &schema.Function{Name: "p", SchemaName: "public", Language: "plpython3u", Returns: "int", Body: "return 1",
		Procedure: false}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropFunction, Function: &schema.Function{Name: "old", SchemaName: "public",
			Args: []schema.FunctionArg{{Type: "integer"}, {Type: "text", Mode: "out"}, {Type: "int[]", Mode: "variadic"}}}},
		{Type: schema.OpCreateFunction, Function: f},
		{Type: schema.OpReplaceFunction, Function: sqlFn},
		{Type: schema.OpCreateFunction, Function: py},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`SET LOCAL check_function_bodies = off;`,
		`DROP FUNCTION IF EXISTS "old"(integer, VARIADIC int[]);`,
		`CREATE FUNCTION "app"."a""b"("n" integer, INOUT "q""" text DEFAULT 'x')
RETURNS text
LANGUAGE "plpgsql" STABLE STRICT SECURITY DEFINER PARALLEL SAFE LEAKPROOF
SET "search_path" TO '$user', 'app''s', 'pg_temp'
SET "work_mem" TO '64MB'
AS $body2$BEGIN RETURN $$x$$ || $body1$; END $$body2$;`,
		`CREATE OR REPLACE FUNCTION "s"()
RETURNS int
LANGUAGE "sql"
AS $$SELECT 1$$;`,
		`CREATE FUNCTION "p"()
RETURNS int
LANGUAGE "plpython3u"
AS $$return 1$$;`,
		`SET LOCAL check_function_bodies TO DEFAULT;`,
		`SELECT pg_catalog.plpgsql_validator('"app"."a""b"(integer, text)'::pg_catalog.regprocedure::pg_catalog.oid);`,
		`SELECT pg_catalog.fmgr_sql_validator('"s"()'::pg_catalog.regprocedure::pg_catalog.oid);`,
	}
	if got := strings.Join(stmts, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
	// A plan without routines runs nothing extra.
	stmts, err = GenerateSQL([]schema.Operation{{Type: schema.OpDropFunction, Function: sqlFn}})
	if err != nil || len(stmts) != 1 {
		t.Errorf("stmts = %v, %v", stmts, err)
	}
}

func TestDollarQuote(t *testing.T) {
	for _, body := range []string{"", "x", "$", "a$$b", "$$", "x$body1$y$$", "ends with $"} {
		q := dollarQuote(body)
		tag := q[:strings.Index(q[1:], "$")+2]
		if !strings.HasSuffix(q, tag) || q[len(tag):len(q)-len(tag)] != body || strings.Index(q[len(tag):], tag) != len(body) {
			t.Errorf("dollarQuote(%q) = %q", body, q)
		}
	}
}

func TestGenerateSQL_Triggers(t *testing.T) {
	trig := &schema.Trigger{Name: `t"x`, Timing: "before", Events: []string{"update", "insert"}, Columns: []string{"a", `b"`},
		ForEach: "row", When: "OLD.a IS DISTINCT FROM NEW.a -- changed", FunctionSchema: "app", FunctionName: "stamp",
		Args: []string{"it's", "$$"}}
	view := &schema.Trigger{Name: "ins", Timing: "instead of", Events: []string{"insert"}, ForEach: "row", FunctionName: "f",
		OldTable: "", NewTable: ""}
	stmt := &schema.Trigger{Name: "s", Timing: "after", Events: []string{"delete"}, ForEach: "statement", FunctionName: "f",
		OldTable: "gone"}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropTrigger, SchemaName: "app", Table: "users", Trigger: trig},
		{Type: schema.OpCreateTrigger, SchemaName: "app", Table: "users", Trigger: trig},
		{Type: schema.OpReplaceTrigger, SchemaName: "public", Table: "v", Trigger: view, TriggerOnView: true},
		{Type: schema.OpCreateTrigger, SchemaName: "public", Table: "users", Trigger: stmt},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`DROP TRIGGER IF EXISTS "t""x" ON "app"."users";`,
		`CREATE TRIGGER "t""x" BEFORE INSERT OR UPDATE OF "a", "b""" ON "app"."users"
FOR EACH ROW
WHEN (OLD.a IS DISTINCT FROM NEW.a -- changed
)
EXECUTE FUNCTION "app"."stamp"('it''s', '$$');`,
		`CREATE OR REPLACE TRIGGER "ins" INSTEAD OF INSERT ON "v"
FOR EACH ROW
EXECUTE FUNCTION "f"();`,
		`CREATE TRIGGER "s" AFTER DELETE ON "users"
REFERENCING OLD TABLE AS "gone"
FOR EACH STATEMENT
EXECUTE FUNCTION "f"();`,
	}
	if got := strings.Join(stmts, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

func TestTriggerWhen(t *testing.T) {
	def := `CREATE TRIGGER tr1 BEFORE UPDATE OF v ON exp.t FOR EACH ROW WHEN (old.v::text IS DISTINCT FROM ')(' AND f(new.id) > 0) EXECUTE FUNCTION tf('a''b')`
	if got := triggerWhen(def); got != `old.v::text IS DISTINCT FROM ')(' AND f(new.id) > 0` {
		t.Errorf("when = %q", got)
	}
}
