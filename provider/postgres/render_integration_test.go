//go:build integration

package postgres

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// testProvider connects to the test database from docker-compose.yml (see
// integration/helpers_test.go for the same settings).
func testProvider(t *testing.T) *PostgresProvider {
	t.Helper()
	raw := os.Getenv("CADABRA_TEST_POSTGRES_URL")
	if raw == "" {
		raw = "postgres://cadabra:cadabra@localhost:5432/cadabra?sslmode=disable"
		if port := os.Getenv("CADABRA_TEST_POSTGRES_PORT"); port != "" {
			raw = strings.Replace(raw, ":5432/", ":"+port+"/", 1)
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := u.User.Password()
	cfg := map[string]string{"host": u.Hostname(), "port": u.Port(), "user": u.User.Username(),
		"password": password, "name": strings.TrimPrefix(u.Path, "/"), "sslmode": u.Query().Get("sslmode")}
	if cfg["sslmode"] == "" {
		cfg["sslmode"] = "disable"
	}
	p := &PostgresProvider{}
	if err := p.Connect(cfg); err != nil {
		t.Fatalf("connect: %v (is the test database running? make db-up)", err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

// The table-shape check catches a statement that changes more than the one
// constraint, even if an expression got past checkExpression.
func TestRenderExpressions_ShapeCheck(t *testing.T) {
	p := testProvider(t)
	ctx := context.Background()
	if _, err := p.conn.Exec(ctx, "CREATE TEMP TABLE render_src (a integer)"); err != nil {
		t.Fatal(err)
	}

	expressionCheck = func(string) error { return nil }
	defer func() { expressionCheck = checkExpression }()

	src := &schema.Table{Name: "render_src", SchemaName: "pg_temp"}
	got, err := p.RenderExpressions(src, []provider.Expression{
		{Check: true, Expr: "a > 0), ADD COLUMN secret text, ADD CONSTRAINT zz CHECK (true"},
		{Check: true, Expr: "a BETWEEN 1 AND 2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "changed more of the temporary table") {
		t.Errorf("breakout: got %+v", got[0])
	}
	if got[1].Err != nil || got[1].Expr != "a >= 1 AND a <= 2" {
		t.Errorf("the next expression should still render, got %+v", got[1])
	}
}

// Constant parts of an expression are evaluated when it is stored; the statement
// timeout stops one that makes the server work.
func TestRenderExpressions_Timeout(t *testing.T) {
	p := testProvider(t)
	ctx := context.Background()
	for _, stmt := range []string{
		"CREATE TEMP TABLE render_slow (a integer)",
		// Marked immutable, so PostgreSQL evaluates it when storing the constraint.
		`CREATE FUNCTION pg_temp.cadabra_slow() RETURNS integer IMMUTABLE LANGUAGE plpgsql AS
		 'BEGIN PERFORM pg_sleep(30); RETURN 1; END'`,
	} {
		if _, err := p.conn.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}

	start := time.Now()
	got, err := p.RenderExpressions(&schema.Table{Name: "render_slow", SchemaName: "pg_temp"},
		[]provider.Expression{{Check: true, Expr: "a > pg_temp.cadabra_slow()"}})
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Errorf("rendering took %s", elapsed)
	}
	if got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "statement timeout") {
		t.Errorf("expected a statement timeout, got %+v", got[0])
	}
}

// A view query is created as a temporary view and never run: a query that would change
// data is refused by PostgreSQL or by the checks, and leaves the data alone. The others
// render as introspection reads them, with their columns.
func TestRenderExpressions_ViewQueries(t *testing.T) {
	p := testProvider(t)
	ctx := context.Background()
	for _, stmt := range []string{
		"CREATE TEMP TABLE render_rows (id integer, status varchar(10))",
		"INSERT INTO render_rows VALUES (1, 'a')",
		`CREATE FUNCTION pg_temp.cadabra_wipe() RETURNS integer VOLATILE LANGUAGE sql AS 'DELETE FROM pg_temp.render_rows RETURNING 1'`,
	} {
		if _, err := p.conn.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	got, err := p.RenderViews([]string{
		"WITH gone AS (DELETE FROM render_rows RETURNING id) SELECT id FROM gone",
		"SELECT pg_temp.cadabra_wipe() AS n",
		"SELECT id FROM render_rows; DELETE FROM render_rows",
		"SELECT 1) AS x, (SELECT 1",
		"SELECT id, status FROM render_rows WHERE status IN ('a', 'b')",
		"SELECT id, nope FROM render_rows",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "data-modifying") {
		t.Errorf("data-modifying WITH: %+v", got[0])
	}
	if got[1].Err != nil {
		t.Errorf("a function is only referenced, not called: %+v", got[1])
	}
	if got[2].Err == nil || !strings.Contains(got[2].Err.Error(), "not sent") || got[3].Err == nil {
		t.Errorf("second statement / unbalanced: %+v, %+v", got[2], got[3])
	}
	// PostgreSQL 15 qualifies the columns with the table's name; later versions don't.
	want := "status::text = ANY (ARRAY['a'::character varying, 'b'::character varying]::text[])"
	if got[4].Err != nil || !strings.HasSuffix(got[4].Definition, want) || strings.Contains(got[4].Definition, "\n") ||
		len(got[4].Columns) != 2 || got[4].Columns[1].Type != "character varying(10)" {
		t.Errorf("rendering: %+v", got[4])
	}
	if got[5].Err == nil || !got[5].Missing {
		t.Errorf("missing column: %+v", got[5])
	}
	var n int
	if err := p.conn.QueryRow(ctx, "SELECT count(*) FROM render_rows").Scan(&n); err != nil || n != 1 {
		t.Errorf("render_rows has %d rows, %v", n, err)
	}
	var views int
	if err := p.conn.QueryRow(ctx, "SELECT count(*) FROM pg_class WHERE relname LIKE 'cadabra_render_view%'").Scan(&views); err != nil || views != 0 {
		t.Errorf("%d rendering views were left, %v", views, err)
	}
}

// The check after rendering a view catches a statement that made anything but the one
// temporary view, even if it got past the checks on the query: another kind of
// relation, or more than one.
func TestRenderExpressions_ViewShapeCheck(t *testing.T) {
	p := testProvider(t)
	defer func() {
		renderViewStatement = func(name, query string) string {
			return fmt.Sprintf("CREATE TEMP VIEW %s AS %s", quoteIdent(name), query)
		}
	}()
	for _, stmt := range []func(name, query string) string{
		func(name, query string) string {
			return fmt.Sprintf("CREATE TEMP TABLE %s AS %s", quoteIdent(name), query)
		},
		func(name, query string) string {
			return fmt.Sprintf("CREATE TEMP TABLE %s (id serial)", quoteIdent(name))
		},
	} {
		renderViewStatement = stmt
		got, err := p.RenderViews([]string{"SELECT 1 AS one"})
		if err != nil {
			t.Fatal(err)
		}
		if got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "changed more than the one temporary view") {
			t.Errorf("%s: got %+v", stmt("x", "SELECT 1"), got[0])
		}
	}
}
