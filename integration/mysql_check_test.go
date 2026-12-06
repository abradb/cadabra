//go:build integration

package integration

import (
	"strings"
	"testing"
)

// Check expressions with names that need backticks, and literals with underscores,
// quotes and backslashes, must apply, converge, and come back from inspect unchanged.
func TestMySQL_CheckClauseQuoting(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "orders" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "order" {
    type = integer
  }
  column "my col" {
    type = integer
  }
  column "code" {
    type = "varchar(20)"
  }
  check "order_positive" {
    expr = "`+"`order`"+` > 0"
  }
  check "my_col_small" {
    expr = "`+"`my col`"+` < 100"
  }
  check "code_not_reserved" {
    expr = "code <> 'foo_bar' AND code <> 'it''s' AND code <> 'back\\\\slash'"
  }
}
`)
	applyAndConverge(t, dir)

	fresh := newMySQLDB(t)
	inspected, out := inspectRoundTrip(t, "mysql", cfg, fresh, nil)
	requireInspected(t, inspected, inspectExpect{checks: []string{
		"orders.order_positive", "orders.my_col_small", "orders.code_not_reserved",
	}})
	for _, want := range []string{"`order` > 0", "`my col` < 100", "'foo_bar'", "'it''s'"} {
		if !strings.Contains(out, unaligned(want)) {
			t.Errorf("inspect output lacks %q:\n%s", want, out)
		}
	}
}
