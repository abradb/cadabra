//go:build integration

package integration

import (
	"strings"
	"testing"
)

// Rebuilding a computed column that views use fails on PostgreSQL, which refuses to drop
// a column a view depends on. Plan says so, naming the views, instead of planning an
// apply that fails. Dropping such a column, or changing its type, fails the same way.
// Once the views are dropped, the plan works.
func TestPostgres_ComputedRebuildWithDependentViews(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	total := computedColumn("total", `"numeric(20,4)"`, "price * qty", "stored = true")
	writeProject(t, dir, "postgres", cfg, computedHCL(total, ""))
	applyAndConverge(t, dir)
	pgExec(t, cfg, `CREATE SCHEMA reports`)
	pgExec(t, cfg, `CREATE VIEW item_totals AS SELECT id, total FROM items`)
	pgExec(t, cfg, `CREATE MATERIALIZED VIEW reports."Big items" AS SELECT id FROM items WHERE total > 100`)
	pgExec(t, cfg, `CREATE VIEW item_names AS SELECT id, name FROM items`)

	writeProject(t, dir, "postgres", cfg, computedHCL(computedColumn("total", `"numeric(20,4)"`, "(price * qty) * 2", "stored = true"), ""))
	err := planError(t, dir).Error()
	for _, want := range []string{
		`column "total" of table "items" is dropped and added back, because the database can't change it in place, ` +
			`and views "item_totals", "reports.Big items" use it`,
		"Drop the views (and any views that use them) before applying this plan, and create them again afterwards",
	} {
		if !strings.Contains(err, want) {
			t.Errorf("error lacks %q:\n%s", want, err)
		}
	}
	if strings.Contains(err, "item_names") {
		t.Errorf("a view that doesn't use the column is named:\n%s", err)
	}

	// A type change of a column a view uses fails too, and one no view uses doesn't.
	retyped := strings.Replace(computedHCL(total, ""), `"varchar(100)"`, `"varchar(200)"`, 1)
	writeProject(t, dir, "postgres", cfg, retyped)
	if err := planError(t, dir).Error(); !strings.Contains(err, `column "name" of table "items" changes type, and view "item_names" uses it`) {
		t.Errorf("error:\n%s", err)
	}
	pgExec(t, cfg, `DROP VIEW item_names`)
	applyAndConverge(t, dir)

	// Without the views, the rebuild is planned and applied.
	pgExec(t, cfg, `DROP VIEW item_totals`)
	pgExec(t, cfg, `DROP MATERIALIZED VIEW reports."Big items"`)
	writeProject(t, dir, "postgres", cfg, strings.Replace(computedHCL(computedColumn("total", `"numeric(20,4)"`, "(price * qty) * 2", "stored = true"), ""),
		`"varchar(100)"`, `"varchar(200)"`, 1))
	applyAndConverge(t, dir)
}

// MySQL drops a column a view uses, and the view fails when read until a column of that
// name exists again. Plan warns, naming the views, and after the rebuild the view works.
func TestMySQL_ComputedRebuildWithDependentViews(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	label := computedColumn("label", `"varchar(210)"`, "concat(name, ' (', id, ')')", "")
	writeProject(t, dir, "mysql", cfg, computedHCL(computedColumn("total", `"numeric(20,4)"`, "price * qty", "stored = true"), label))
	applyAndConverge(t, dir)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	for _, stmt := range []string{
		`INSERT INTO items (id, price, qty, name) VALUES (1, 2.5, 4, 'Widget')`,
		"CREATE VIEW item_labels AS SELECT id, `LABEL` FROM items",
		`CREATE VIEW item_names AS SELECT id, name FROM items`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}

	// Virtual to stored drops the column and adds it back.
	writeProject(t, dir, "mysql", cfg, computedHCL(computedColumn("total", `"numeric(20,4)"`, "price * qty", "stored = true"),
		computedColumn("label", `"varchar(210)"`, "concat(name, ' (', id, ')')", "stored = true")))
	change := applyAndConverge(t, dir)
	w := strings.Join(change.Warnings, "\n")
	if !strings.Contains(w, `column "label" of table "items" is dropped and added back, because the database can't change it in place, `+
		`and view "item_labels" uses it. MySQL allows this, and reading it works again once the column is added back`) || strings.Contains(w, "item_names") {
		t.Errorf("warnings:\n%s", w)
	}
	var got string
	if err := db.QueryRow(`SELECT label FROM item_labels`).Scan(&got); err != nil || got != "Widget (1)" {
		t.Errorf("label = %q, %v", got, err)
	}

	// Dropping the column leaves the view failing, which plan warns about.
	writeProject(t, dir, "mysql", cfg, computedHCL(computedColumn("total", `"numeric(20,4)"`, "price * qty", "stored = true"), ""))
	drop := applyAndConverge(t, dir)
	if w := strings.Join(drop.Warnings, "\n"); !strings.Contains(w, `column "label" of table "items" is dropped, and view "item_labels" uses it. `+
		`MySQL allows this, but reading it fails afterwards`) {
		t.Errorf("warnings:\n%s", w)
	}
}

// Dropping a table a view uses fails on PostgreSQL, so plan says so, naming the view.
func TestPostgres_DropTableWithDependentView(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	keep := `
table "keep" {
  column "id" {
    type = integer
  }
}
`
	writeProject(t, dir, "postgres", cfg, keep+`
table "old" {
  column "id" {
    type = integer
  }
}
`)
	applyAndConverge(t, dir)
	pgExec(t, cfg, `CREATE VIEW old_ids AS SELECT * FROM old`)
	pgExec(t, cfg, `CREATE VIEW keep_ids AS SELECT id FROM keep`)
	writeProject(t, dir, "postgres", cfg, keep)
	err := planError(t, dir).Error()
	if !strings.Contains(err, `table "old" is dropped, and view "old_ids" uses it`) || strings.Contains(err, "keep_ids") {
		t.Errorf("error:\n%s", err)
	}
	pgExec(t, cfg, `DROP VIEW old_ids`)
	applyAndConverge(t, dir)
}

// MySQL drops a table a view uses, and plan warns that the view fails afterwards.
func TestMySQL_DropTableWithDependentView(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	keep := `
table "keep" {
  column "id" {
    type = integer
  }
}
`
	writeProject(t, dir, "mysql", cfg, keep+`
table "old" {
  column "id" {
    type = integer
  }
}
`)
	applyAndConverge(t, dir)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	for _, stmt := range []string{`CREATE VIEW old_ids AS SELECT id FROM old`, `CREATE VIEW keep_ids AS SELECT id FROM keep`} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	writeProject(t, dir, "mysql", cfg, keep)
	drop := applyAndConverge(t, dir)
	if w := strings.Join(drop.Warnings, "\n"); !strings.Contains(w, `table "old" is dropped, and view "old_ids" uses it. MySQL allows this`) ||
		strings.Contains(w, "keep_ids") {
		t.Errorf("warnings:\n%s", w)
	}
}

// A change cadabra can't make is reported as such, even when a view uses the column.
func TestPostgres_UnsupportedChangeReportedBeforeViews(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	table := func(typ string) string {
		return `
table "counters" {
  column "n" {
    type = ` + typ + `
  }
}
`
	}
	writeProject(t, dir, "postgres", cfg, table("integer"))
	applyAndConverge(t, dir)
	pgExec(t, cfg, `CREATE VIEW counter_values AS SELECT n FROM counters`)
	writeProject(t, dir, "postgres", cfg, table("serial"))
	if err := planError(t, dir).Error(); !strings.Contains(err, "PostgreSQL has no serial type") || strings.Contains(err, "counter_values") {
		t.Errorf("error:\n%s", err)
	}
}
