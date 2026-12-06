//go:build integration

package integration

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/abradb/cadabra/planner"
)

func pgEnumUseSchema(values, def string) string {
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
    default  = "'` + def + `'"
  }
}
`
}

// A value added to an enum can be used in the same apply, e.g. as a default. PostgreSQL
// can't use a new enum value in the transaction that adds it, so apply adds the values
// in a transaction of their own first.
func TestPostgres_AddEnumValueAndUseIt(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgEnumUseSchema(`"a", "b"`, "a"))
	applyAndConverge(t, dir)

	writeProject(t, dir, "postgres", cfg, pgEnumUseSchema(`"a", "b", "c"`, "c"))
	result := applyAndConverge(t, dir)
	if sql := strings.Join(result.SQL, "\n"); !strings.Contains(sql, "ADD VALUE 'c'") || !strings.Contains(sql, "SET DEFAULT 'c'") {
		t.Errorf("unexpected SQL:\n%s", sql)
	}
}

// When the rest of the plan fails, the enum values committed first stay, and the error
// says so.
func TestPostgres_EnumValuesStayWhenTheRestFails(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgEnumUseSchema(`"a", "b"`, "a"))
	applyAndConverge(t, dir)

	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), "INSERT INTO orders (id) VALUES (1), (2)"); err != nil {
		t.Fatal(err)
	}
	// The unique index fails on the duplicate statuses.
	writeProject(t, dir, "postgres", cfg, strings.Replace(pgEnumUseSchema(`"a", "b", "c"`, "c"), "  column \"status\"",
		"  index \"uq_status\" {\n    columns = [\"status\"]\n    unique  = true\n  }\n  column \"status\"", 1))
	result := plan(t, dir)
	err := (&planner.Planner{SchemaDir: dir}).ApplyPlan(result)
	var applyErr *planner.ApplyError
	if !errors.As(err, &applyErr) || len(applyErr.Applied()) != 1 || !strings.Contains(err.Error(), "They stay added") {
		t.Fatalf("expected the enum value to stay added, got %v", err)
	}
	if again := plan(t, dir); again.Summary.EnumsToModify != 0 {
		t.Errorf("the enum value should already be there:\n%s", describeOps(again.Operations))
	}
}
