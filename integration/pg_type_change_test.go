//go:build integration

package integration

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/abradb/cadabra/planner"
)

func pgTypeChangeSchema(qty, flag string) string {
	return `
table "items" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "qty" {
    type = ` + qty + `
  }
  column "flag" {
    type = ` + flag + `
  }
}
`
}

// Strict conversions PostgreSQL has no automatic cast for get a USING clause and
// convert the existing values.
func TestPostgres_StrictTypeChange(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgTypeChangeSchema("text", "text"))
	applyAndConverge(t, dir)

	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), "INSERT INTO items VALUES (1, '42', 'yes'), (2, ' 7', 'f')"); err != nil {
		t.Fatal(err)
	}

	writeProject(t, dir, "postgres", cfg, pgTypeChangeSchema("integer", "boolean"))
	applyAndConverge(t, dir)

	var sum, trues int
	if err := conn.QueryRow(context.Background(), "SELECT sum(qty), count(*) FILTER (WHERE flag) FROM items").Scan(&sum, &trues); err != nil {
		t.Fatal(err)
	}
	if sum != 49 || trues != 1 {
		t.Errorf("sum = %d, trues = %d; want 49 and 1", sum, trues)
	}
}

// A value a strict conversion can't convert fails the apply, which rolls back and
// leaves the data as it was.
func TestPostgres_StrictTypeChangeRejectsBadData(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgTypeChangeSchema("text", "text"))
	applyAndConverge(t, dir)

	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), "INSERT INTO items VALUES (1, '1.5', 'yes')"); err != nil {
		t.Fatal(err)
	}

	writeProject(t, dir, "postgres", cfg, pgTypeChangeSchema("integer", "text"))
	result := plan(t, dir)
	err := (&planner.Planner{SchemaDir: dir}).ApplyPlan(result)
	var applyErr *planner.ApplyError
	if !errors.As(err, &applyErr) || !strings.Contains(err.Error(), "invalid input syntax for type integer") ||
		!strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("expected the apply to fail and roll back, got %v", err)
	}

	var qty, dataType string
	if err := conn.QueryRow(context.Background(),
		"SELECT qty, (SELECT data_type FROM information_schema.columns WHERE table_name = 'items' AND column_name = 'qty') FROM items").
		Scan(&qty, &dataType); err != nil {
		t.Fatal(err)
	}
	if qty != "1.5" || dataType != "text" {
		t.Errorf("qty = %q (%s), want the text value 1.5 unchanged", qty, dataType)
	}
}

// A change whose conversion can round or reinterpret values is refused at plan time.
func TestPostgres_LossyTypeChangeRefusedAtPlan(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgTypeChangeSchema("text", "integer"))
	applyAndConverge(t, dir)

	for _, tc := range []struct{ qty, flag string }{
		{`"numeric(8,2)"`, "integer"},
		{"text", "boolean"},
		{"timestamp", "integer"},
	} {
		writeProject(t, dir, "postgres", cfg, pgTypeChangeSchema(tc.qty, tc.flag))
		err := planError(t, dir)
		if !strings.Contains(err.Error(), "round or reinterpret values") || !strings.Contains(err.Error(), "Migrate it by hand") {
			t.Errorf("%s/%s: unexpected error: %v", tc.qty, tc.flag, err)
		}
	}
}
