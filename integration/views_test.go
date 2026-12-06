//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/abradb/cadabra/planner"
	"github.com/abradb/cadabra/schema"
)

const viewTables = `
table "users" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "email" {
    type = "varchar(100)"
  }
  column "status" {
    type = "varchar(20)"
  }
}

table "orders" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "user_id" {
    type = integer
  }
  column "total" {
    type = "numeric(10,2)"
  }
}
`

// Views as a user writes them: PostgreSQL stores them differently (casts, one column
// per line, ANY (ARRAY[...])), and plan asks it to render the declared queries to see
// that nothing changed. The second view uses the first, declared after it.
const pgViews = `
view "big_spenders" {
  as = <<-EOT
    SELECT u.id, u.email, sum(o.total) AS spent
    FROM active_users u JOIN orders o ON o.user_id = u.id
    GROUP BY u.id, u.email
  EOT
}

view "active_users" {
  as = "select id, email from users where status in ('active', 'trial')"
}
`

func requireViewOp(t *testing.T, ops []schema.Operation, typ schema.OperationType, view string, rebuild bool) {
	t.Helper()
	for _, op := range ops {
		if op.Type == typ && op.View != nil && op.View.Name == view && op.Rebuild == rebuild {
			return
		}
	}
	t.Fatalf("plan lacks %s of view %q (rebuild %v):\n%s", typ, view, rebuild, describeOps(ops))
}

func TestPostgres_Views(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, viewTables+pgViews)
	first := applyAndConverge(t, dir)
	// The view that is used is created first.
	var order []string
	for _, op := range first.Operations {
		if op.Type == schema.OpCreateView {
			order = append(order, op.View.Name)
		}
	}
	if strings.Join(order, ",") != "active_users,big_spenders" {
		t.Errorf("views created in order %v", order)
	}
	if len(first.Warnings) != 0 {
		t.Errorf("warnings: %q", first.Warnings)
	}

	// inspect -> plan, and inspect -> apply to a fresh database -> plan.
	_, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
	if !strings.Contains(out, `view "active_users"`) || !strings.Contains(out, `view "big_spenders"`) {
		t.Errorf("inspect lost the views:\n%s", out)
	}

	// A new column at the end: replaced in place.
	added := strings.Replace(pgViews, "select id, email from", "select id, email, status from", 1)
	writeProject(t, dir, "postgres", cfg, viewTables+added)
	result := applyAndConverge(t, dir)
	requireViewOp(t, result.Operations, schema.OpReplaceView, "active_users", false)
	if len(result.Operations) != 1 {
		t.Errorf("expected only the replacement:\n%s", describeOps(result.Operations))
	}

	// A column removed: PostgreSQL can't replace it, so it is dropped and created
	// again, and so is the view that uses it.
	writeProject(t, dir, "postgres", cfg, viewTables+strings.Replace(pgViews, "select id, email from", "select id, status, email from", 1))
	result = applyAndConverge(t, dir)
	requireViewOp(t, result.Operations, schema.OpCreateView, "active_users", true)
	requireViewOp(t, result.Operations, schema.OpCreateView, "big_spenders", true)

	// A column a view uses changes type: the view is rebuilt around it instead of
	// failing, as it is declared.
	writeProject(t, dir, "postgres", cfg, strings.Replace(viewTables, `"varchar(100)"`, "text", 1)+
		strings.Replace(pgViews, "select id, email from", "select id, status, email from", 1))
	result = applyAndConverge(t, dir)
	requireViewOp(t, result.Operations, schema.OpDropView, "active_users", true)
	requireViewOp(t, result.Operations, schema.OpCreateView, "big_spenders", true)

	// A view that isn't declared, in a schema where views are declared, is dropped.
	pgExec(t, cfg, `CREATE VIEW extra AS SELECT id FROM users`)
	// One in a schema without declared views is left alone, but blocks a change to a
	// column it uses.
	pgExec(t, cfg, `CREATE SCHEMA reports`)
	pgExec(t, cfg, `CREATE VIEW reports.user_status AS SELECT status FROM users`)
	result = plan(t, dir)
	requireViewOp(t, result.Operations, schema.OpDropView, "extra", false)
	if len(result.Operations) != 1 {
		t.Errorf("expected only the drop:\n%s", describeOps(result.Operations))
	}
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))

	writeProject(t, dir, "postgres", cfg, strings.Replace(viewTables, `"varchar(20)"`, `"varchar(30)"`, 1)+pgViews)
	err := planError(t, dir).Error()
	if !strings.Contains(err, `column "status" of table "users" changes type, and view "reports.user_status" uses it`) ||
		strings.Contains(err, "active_users") {
		t.Errorf("error:\n%s", err)
	}

	// Dropping a declared view that an undeclared one uses fails at plan.
	pgExec(t, cfg, `CREATE VIEW reports.spenders AS SELECT id FROM big_spenders`)
	writeProject(t, dir, "postgres", cfg, viewTables+`
view "active_users" {
  as = "select id, status, email from users"
}
`)
	err = planError(t, dir).Error()
	if !strings.Contains(err, `view "big_spenders" is dropped, and view "reports.spenders" uses it`) {
		t.Errorf("error:\n%s", err)
	}
}

// A query PostgreSQL rejects or cadabra won't send is planned as a change, with a
// warning, and never runs: a data-modifying WITH can't be a view.
func TestPostgres_ViewRenderingRefusesUnsafeQueries(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, viewTables+`
view "ids" {
  as = "SELECT id FROM users"
}
`)
	applyAndConverge(t, dir)
	pgExec(t, cfg, `INSERT INTO users (id, email) VALUES (1, 'a@example.com')`)

	for _, query := range []string{
		"WITH gone AS (DELETE FROM users RETURNING id) SELECT id FROM gone",
		"SELECT id FROM users; DELETE FROM users",
		"SELECT id FROM users WHERE id > 0 -- a comment cadabra won't send",
	} {
		writeProject(t, dir, "postgres", cfg, viewTables+`
view "ids" {
  as = "`+strings.ReplaceAll(query, `"`, `\"`)+`"
}
`)
		p, err := (&planner.Planner{SchemaDir: dir}).GeneratePlan()
		if strings.Contains(query, ";") {
			// validate rejects a second statement before anything runs.
			if err == nil || !strings.Contains(err.Error(), "must be a single query") {
				t.Errorf("%s: err = %v", query, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if w := strings.Join(p.Warnings, "\n"); !strings.Contains(w, `could not ask the database whether the declared query of view "ids"`) {
			t.Errorf("%s: warnings = %q", query, p.Warnings)
		}
	}
	var n int
	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	if err := conn.QueryRow(context.Background(), "SELECT count(*) FROM users").Scan(&n); err != nil || n != 1 {
		t.Errorf("users has %d rows, %v", n, err)
	}
}

// MySQL stores a view's query in its own form, which plan can't render without running
// DDL, which MySQL commits. A query written differently is replaced on every plan, with
// a warning; written as inspect prints it, it plans no changes.
func TestMySQL_Views(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	userStyle := `
view "big_spenders" {
  as = "SELECT u.id, u.email, sum(o.total) AS spent FROM active_users u JOIN orders o ON o.user_id = u.id GROUP BY u.id, u.email"
}

view "active_users" {
  as = "select id, email from users where status in ('active', \"trial\")"
}
`
	writeProject(t, dir, "mysql", cfg, viewTables+userStyle)
	first := plan(t, dir)
	var order []string
	for _, op := range first.Operations {
		if op.Type == schema.OpCreateView {
			order = append(order, op.View.Name)
		}
	}
	if strings.Join(order, ",") != "active_users,big_spenders" {
		t.Errorf("views created in order %v", order)
	}
	apply(t, dir, first)
	again := plan(t, dir)
	requireViewOp(t, again.Operations, schema.OpReplaceView, "active_users", false)
	if w := strings.Join(again.Warnings, "\n"); !strings.Contains(w, `the query of view "active_users" is written differently from how MySQL stores it`) ||
		!strings.Contains(w, "write it as stored, which is how cadabra inspect prints it") {
		t.Errorf("warnings = %q", again.Warnings)
	}

	// Written as inspect prints them, they plan no changes, here and on a fresh database.
	_, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
	if strings.Contains(out, cfg["name"]+".") || strings.Contains(out, "`") {
		t.Errorf("inspect output names the database or quotes plain names:\n%s", out)
	}
	inspectDir := t.TempDir()
	inspectInto(t, "mysql", cfg, []string{cfg["name"]}, inspectDir)
	requireNoChanges(t, plan(t, inspectDir))

	// A view that isn't declared is dropped where views are declared.
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec("CREATE VIEW extra AS SELECT id FROM users"); err != nil {
		t.Fatal(err)
	}
	result := plan(t, inspectDir)
	requireViewOp(t, result.Operations, schema.OpDropView, "extra", false)
	apply(t, inspectDir, result)
	requireNoChanges(t, plan(t, inspectDir))
}
