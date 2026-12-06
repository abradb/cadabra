//go:build integration

package integration

import (
	"context"
	"testing"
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

// Type changes PostgreSQL has no assignment cast for get a USING clause, and convert
// the existing values.
func TestPostgres_TypeChangeWithUsing(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgTypeChangeSchema("text", "integer"))
	applyAndConverge(t, dir)

	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), "INSERT INTO items VALUES (1, '42', 1), (2, ' 7', 0)"); err != nil {
		t.Fatal(err)
	}

	writeProject(t, dir, "postgres", cfg, pgTypeChangeSchema("integer", "boolean"))
	applyAndConverge(t, dir)

	var sum int
	var trues int
	if err := conn.QueryRow(context.Background(), "SELECT sum(qty), count(*) FILTER (WHERE flag) FROM items").Scan(&sum, &trues); err != nil {
		t.Fatal(err)
	}
	if sum != 49 || trues != 1 {
		t.Errorf("sum = %d, trues = %d; want 49 and 1", sum, trues)
	}
}
