//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func computedHCL(total, label string) string {
	return `
table "items" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "price" {
    type     = "numeric(10,2)"
    not_null = true
  }
  column "qty" {
    type     = "numeric(10,2)"
    not_null = true
  }
  column "name" {
    type = "varchar(100)"
  }
` + total + label + `
  index "idx_items_total" {
    columns = ["total", "id"]
  }
  check "total_positive" {
    expr = "total >= 0"
  }
}
`
}

func computedColumn(name, typ, expr, extra string) string {
	return `
  column "` + name + `" {
    type     = ` + typ + `
    computed = "` + expr + `"
` + extra + `
  }
`
}

// Stored computed columns are created, read back, and changed: a new expression
// re-creates the column with its index and check, and a computed column can become a
// plain one, keeping its values.
func TestPostgres_ComputedColumns(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	total := computedColumn("total", `"numeric(20,4)"`, "price * qty", "stored = true")
	label := computedColumn("label", "text", "lower(name)", "stored = true\n    not_null = false")
	writeProject(t, dir, "postgres", cfg, computedHCL(total, label))
	first := applyAndConverge(t, dir)
	if sql := strings.Join(first.SQL, "\n"); !strings.Contains(sql, `"total" NUMERIC(20, 4) GENERATED ALWAYS AS (price * qty) STORED`) {
		t.Errorf("SQL:\n%s", sql)
	}
	pgExec(t, cfg, `INSERT INTO items (id, price, qty, name) VALUES (1, 2.5, 4, 'Widget')`)

	_, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
	if !strings.Contains(out, `computed = "price * qty"`) || !strings.Contains(out, `stored = true`) {
		t.Errorf("inspect output:\n%s", out)
	}

	// A new expression drops and adds the column, and its index and check, again.
	writeProject(t, dir, "postgres", cfg, computedHCL(computedColumn("total", `"numeric(20,4)"`, "(price * qty) * 2", "stored = true"), label))
	change := plan(t, dir)
	if len(change.Destructive) != 1 || !strings.Contains(change.Destructive[0], `drops computed column "total"`) {
		t.Errorf("destructive = %v", change.Destructive)
	}
	requireOps(t, change, schema.OpDropColumn, schema.OpAddColumn, schema.OpDropIndex, schema.OpAddIndex, schema.OpDropCheck, schema.OpAddCheck)
	apply(t, dir, change)
	requireNoChanges(t, plan(t, dir))
	requireValue(t, cfg, `SELECT total::text FROM items`, "20.0000")

	// Computed to plain keeps the values, and is flagged, with a warning about inspect
	// output from older versions, which wrote computed columns as plain ones.
	writeProject(t, dir, "postgres", cfg, computedHCL(`
  column "total" {
    type = "numeric(20,4)"
  }
`, label))
	plain := applyAndConverge(t, dir)
	if sql := strings.Join(plain.SQL, "\n"); !strings.Contains(sql, `ALTER COLUMN "total" DROP EXPRESSION`) ||
		len(plain.Destructive) != 1 || !strings.Contains(plain.Destructive[0], `makes column "total" of table "items" stop being computed`) {
		t.Errorf("SQL:\n%s\ndestructive: %v", sql, plain.Destructive)
	}
	if w := strings.Join(plain.Warnings, "\n"); !strings.Contains(w, "run cadabra inspect again") {
		t.Errorf("warnings = %s", w)
	}
	requireValue(t, cfg, `SELECT total::text FROM items`, "20.0000")

	// Plain to computed re-creates the column, and says the data is replaced.
	writeProject(t, dir, "postgres", cfg, computedHCL(total, label))
	back := applyAndConverge(t, dir)
	if len(back.Destructive) != 1 || !strings.Contains(back.Destructive[0], "to add it back as a computed column") {
		t.Errorf("destructive = %v", back.Destructive)
	}
	requireValue(t, cfg, `SELECT total::text FROM items`, "10.0000")
}

func TestPostgres_ComputedColumnMustBeStored(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, computedHCL(computedColumn("total", "integer", "1", ""), ""))
	if err := planError(t, dir); !strings.Contains(err.Error(), "must set stored = true") {
		t.Errorf("error = %v", err)
	}
}

// MySQL has stored and virtual computed columns, and changes a computed expression in
// place. Changing between stored and virtual re-creates the column.
func TestMySQL_ComputedColumns(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	total := computedColumn("total", `"numeric(20,4)"`, "price * qty", "stored = true")
	label := computedColumn("label", `"varchar(210)"`, "concat(name, ' (', id, ')')", "")
	writeProject(t, dir, "mysql", cfg, computedHCL(total, label))
	applyAndConverge(t, dir)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO items (id, price, qty, name) VALUES (1, 2.5, 4, 'Widget')`); err != nil {
		t.Fatal(err)
	}

	_, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
	if !strings.Contains(out, `computed = "price * qty"`) || !strings.Contains(out, `computed = "concat(name,' (',id,')')"`) {
		t.Errorf("inspect output:\n%s", out)
	}

	// A new expression is changed in place.
	writeProject(t, dir, "mysql", cfg, computedHCL(computedColumn("total", `"numeric(20,4)"`, "(price * qty) * 2", "stored = true"), label))
	change := applyAndConverge(t, dir)
	requireOps(t, change, schema.OpAlterColumn)
	if len(change.Destructive) != 0 {
		t.Errorf("destructive = %v", change.Destructive)
	}
	var got string
	if err := db.QueryRow(`SELECT CAST(total AS CHAR) FROM items`).Scan(&got); err != nil || got != "20.0000" {
		t.Errorf("total = %q, %v", got, err)
	}

	// Virtual to stored re-creates the column.
	writeProject(t, dir, "mysql", cfg, computedHCL(computedColumn("total", `"numeric(20,4)"`, "(price * qty) * 2", "stored = true"),
		computedColumn("label", `"varchar(210)"`, "concat(name, ' (', id, ')')", "stored = true")))
	requireOps(t, applyAndConverge(t, dir), schema.OpDropColumn, schema.OpAddColumn)

	// Stored to plain keeps the values, and plain to stored replaces them.
	writeProject(t, dir, "mysql", cfg, computedHCL(`
  column "total" {
    type = "numeric(20,4)"
  }
`, label))
	plain := applyAndConverge(t, dir)
	requireOps(t, plain, schema.OpAlterColumn)
	if d := strings.Join(plain.Destructive, "\n"); !strings.Contains(d, `makes column "total" of table "items" stop being computed`) {
		t.Errorf("destructive = %v", plain.Destructive)
	}
	if err := db.QueryRow(`SELECT CAST(total AS CHAR) FROM items`).Scan(&got); err != nil || got != "20.0000" {
		t.Errorf("total = %q, %v", got, err)
	}
	writeProject(t, dir, "mysql", cfg, computedHCL(total, label))
	back := applyAndConverge(t, dir)
	if len(back.Destructive) != 1 || !strings.Contains(back.Destructive[0], "replaces its values with computed ones") {
		t.Errorf("destructive = %v", back.Destructive)
	}
}

// requireValue fails unless a PostgreSQL query returns want.
func requireValue(t *testing.T, cfg map[string]string, query, want string) {
	t.Helper()
	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	var got string
	if err := conn.QueryRow(context.Background(), query).Scan(&got); err != nil || got != want {
		t.Errorf("%s = %q, %v; want %q", query, got, err, want)
	}
}
