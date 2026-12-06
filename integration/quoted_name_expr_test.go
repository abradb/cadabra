//go:build integration

package integration

import (
	"testing"

	"github.com/abradb/cadabra/schema"
)

// A column whose name needs quotes, such as Status, appears in the database's rendering
// of an expression in parentheses: ("Status")::text. The declared text matches it
// without asking the database.
func TestPostgres_QuotedNameInExpressions(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
table "orders" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "Status" {
    type = "varchar(20)"
  }
  index "idx_orders_open" {
    columns = ["id"]
    where   = "\"Status\" <> 'closed'"
  }
  check "status_known" {
    expr = "\"Status\" IN ('open', 'closed')"
  }
}
`)
	declared := applyAndConverge(t, dir).Desired.Tables[0]
	current := introspect(t, "postgres", cfg, []string{"public"}).Tables[0]
	if !schema.ExprEqual(declared.Checks[0].Expr, current.Checks[0].Expr) {
		t.Errorf("check %s doesn't match the stored %s", declared.Checks[0].Expr, current.Checks[0].Expr)
	}
	if !schema.ExprEqual(declared.Indexes[0].Where, current.Indexes[0].Where) {
		t.Errorf("predicate %s doesn't match the stored %s", declared.Indexes[0].Where, current.Indexes[0].Where)
	}
	inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
}
