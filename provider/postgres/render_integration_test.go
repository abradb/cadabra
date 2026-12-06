//go:build integration

package postgres

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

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
