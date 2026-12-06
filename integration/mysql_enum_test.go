//go:build integration

package integration

import (
	"errors"
	"strings"
	"testing"

	"github.com/abradb/cadabra/planner"
)

func mysqlEnumSchema(values string) string {
	return `
enum "status" {
  values = [` + values + `]
}

table "orders" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "status" {
    type     = "enum.status"
    not_null = true
    default  = "'Pending'"
  }
  column "previous_status" {
    type = "enum.status"
  }
}
`
}

// Enum blocks become ENUM column types on MySQL. Value changes converge, removing a
// value still in use fails with MySQL's error, and inspect writes the enum back.
func TestMySQL_Enums(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, mysqlEnumSchema(`"Pending", "it's", "paid"`))
	first := applyAndConverge(t, dir)
	if sql := strings.Join(first.SQL, "\n"); !strings.Contains(sql, "`status` enum('Pending','it''s','paid') NOT NULL DEFAULT 'Pending'") {
		t.Errorf("unexpected SQL:\n%s", sql)
	}

	// Adding a value changes both columns and keeps the data.
	writeProject(t, dir, "mysql", cfg, mysqlEnumSchema(`"Pending", "it's", "paid", "shipped"`))
	added := applyAndConverge(t, dir)
	if len(added.Operations) != 2 || len(added.Destructive) != 0 {
		t.Errorf("adding a value: %d operations, destructive %q", len(added.Operations), added.Destructive)
	}

	// The case of a value is part of it.
	writeProject(t, dir, "mysql", cfg, mysqlEnumSchema(`"pending", "it's", "paid", "shipped"`))
	if p := plan(t, dir); len(p.Operations) == 0 {
		t.Error("changing the case of a value should be a change")
	}

	// Removing a value that rows still use fails clearly, and is flagged first.
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec("INSERT INTO orders (id, status) VALUES (1, 'shipped')"); err != nil {
		t.Fatal(err)
	}
	writeProject(t, dir, "mysql", cfg, mysqlEnumSchema(`"Pending", "it's", "paid"`))
	removal := plan(t, dir)
	if len(removal.Destructive) == 0 {
		t.Error("removing an enum value should be flagged as able to lose data")
	}
	err := (&planner.Planner{SchemaDir: dir}).ApplyPlan(removal)
	var applyErr *planner.ApplyError
	if !errors.As(err, &applyErr) || !strings.Contains(err.Error(), "status") {
		t.Fatalf("expected the apply to fail on the status column, got %v", err)
	}

	// Once the row is gone, the removal converges.
	if _, err := db.Exec("DELETE FROM orders"); err != nil {
		t.Fatal(err)
	}
	applyAndConverge(t, dir)

	// inspect writes an enum block and references it from both columns.
	inspected, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), nil)
	requireInspected(t, inspected, inspectExpect{enums: map[string][]string{"status": {"Pending", "it's", "paid"}}})
	if strings.Count(out, `type = "enum.status"`) != 2 || strings.Contains(out, "native(") {
		t.Errorf("inspect output:\n%s", out)
	}
}
