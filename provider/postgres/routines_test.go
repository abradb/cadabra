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
