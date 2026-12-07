//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"
	"time"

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
// DDL, which MySQL commits. Normalization makes the common ways of writing a query
// compare equal to it; a query written differently in another way is replaced on every
// plan, with a warning; written as inspect prints it, any query plans no changes.
func TestMySQL_Views(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	userStyle := `
view "big_spenders" {
  as = "SELECT u.id, u.email, sum(o.total) AS spent FROM active_users u JOIN orders o ON o.user_id = u.id GROUP BY u.id, u.email"
}

view "active_users" {
  as = "select id, email from users where status in ('active', \"trial\") and id != 0"
}

view "user_count" {
  as = "SELECT count(*) AS n FROM users"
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
	if o := strings.Join(order, ","); strings.Index(o, "active_users") > strings.Index(o, "big_spenders") {
		t.Errorf("views created in order %v", order)
	}
	apply(t, dir, first)

	// MySQL stores count(*) as count(0), which normalization doesn't undo.
	again := plan(t, dir)
	if len(again.Operations) != 1 || again.Operations[0].Type != schema.OpReplaceView || again.Operations[0].View.Name != "user_count" {
		t.Errorf("ops:\n%s", describeOps(again.Operations))
	}
	if w := strings.Join(again.Warnings, "\n"); !strings.Contains(w, `the query of view "user_count" is written differently from how MySQL stores it`) ||
		!strings.Contains(w, "write it as stored, which is how cadabra inspect prints it") || len(again.Warnings) != 1 {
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

const pgMaterialized = `
materialized_view "user_totals" {
  as = "SELECT user_id, sum(total) AS spent, count(*) AS orders FROM orders GROUP BY user_id"

  index "user_totals_user" {
    columns = ["user_id"]
    unique  = true
  }
}

materialized_view "empty_totals" {
  as        = "SELECT user_id FROM orders"
  with_data = false
}

view "top_users" {
  as = "SELECT user_id FROM user_totals WHERE spent > 100"
}
`

func TestPostgres_MaterializedViews(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, viewTables+pgMaterialized)
	first := applyAndConverge(t, dir)
	if len(first.Destructive) != 0 {
		t.Errorf("creating is not destructive: %q", first.Destructive)
	}
	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	var populated, empty bool
	if err := conn.QueryRow(context.Background(), `SELECT
		(SELECT relispopulated FROM pg_class WHERE relname = 'user_totals'),
		(SELECT relispopulated FROM pg_class WHERE relname = 'empty_totals')`).Scan(&populated, &empty); err != nil || !populated || empty {
		t.Errorf("populated = %v, %v (%v)", populated, empty, err)
	}

	// Refreshing the empty one doesn't change the plan.
	pgExec(t, cfg, "REFRESH MATERIALIZED VIEW empty_totals")
	requireNoChanges(t, plan(t, dir))

	_, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
	if !strings.Contains(out, `materialized_view "user_totals"`) || !strings.Contains(out, `index "user_totals_user"`) {
		t.Errorf("inspect lost the materialized view or its index:\n%s", out)
	}

	// A new index only adds the index.
	withIndex := strings.Replace(pgMaterialized, `  with_data = false
}`, `  with_data = false

  index "empty_totals_user" {
    columns = ["user_id"]
  }
}`, 1)
	writeProject(t, dir, "postgres", cfg, viewTables+withIndex)
	result := applyAndConverge(t, dir)
	if len(result.Operations) != 1 || result.Operations[0].Type != schema.OpAddIndex || result.Operations[0].View == nil {
		t.Errorf("expected only the index:\n%s", describeOps(result.Operations))
	}

	// A new query rebuilds the view, and the view that uses it, and is flagged.
	changed := strings.Replace(withIndex, "sum(total) AS spent", "sum(total) * 2 AS spent", 1)
	writeProject(t, dir, "postgres", cfg, viewTables+changed)
	result = applyAndConverge(t, dir)
	requireViewOp(t, result.Operations, schema.OpCreateView, "user_totals", true)
	requireViewOp(t, result.Operations, schema.OpCreateView, "top_users", true)
	if d := strings.Join(result.Destructive, "\n"); !strings.Contains(d, `drops materialized view "user_totals" and creates it again, which runs its query`) {
		t.Errorf("destructive = %q", result.Destructive)
	}

	// Removed: dropped, and flagged. top_users was the last view declared in public, so
	// views there are no longer managed, and it stays.
	writeProject(t, dir, "postgres", cfg, viewTables+`
materialized_view "user_totals" {
  as = "SELECT user_id, sum(total) * 2 AS spent, count(*) AS orders FROM orders GROUP BY user_id"
}
`)
	result = applyAndConverge(t, dir)
	if d := strings.Join(result.Destructive, "\n"); !strings.Contains(d, `drops materialized view "empty_totals"`) {
		t.Errorf("destructive = %q", result.Destructive)
	}
	for _, op := range result.Operations {
		if op.View != nil && op.View.Name == "top_users" {
			t.Errorf("views are no longer managed in public:\n%s", describeOps(result.Operations))
		}
	}
}

func TestMySQL_MaterializedViewsRejected(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, viewTables+`
materialized_view "totals" {
  as = "select 1 AS one"
}
`)
	if err := planError(t, dir).Error(); !strings.Contains(err, `materialized view "totals": MySQL has no materialized views`) {
		t.Errorf("error:\n%s", err)
	}
}

// Removing a view that a declared view still uses is refused at plan, rather than
// planning to drop and create the declared view, which fails at apply.
func TestPostgres_DroppedViewStillUsed(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, viewTables+pgViews)
	applyAndConverge(t, dir)
	writeProject(t, dir, "postgres", cfg, viewTables+`
view "big_spenders" {
  as = "SELECT u.id, u.email, sum(o.total) AS spent FROM active_users u JOIN orders o ON o.user_id = u.id GROUP BY u.id, u.email"
}
`)
	if err := planError(t, dir).Error(); !strings.Contains(err, `view "big_spenders" uses view "active_users", which this plan drops`) {
		t.Errorf("error:\n%s", err)
	}
}

// Reading a view's definition waits for a lock on the tables it uses. plan reads only
// the views of schemas where the files declare views, so files without views don't
// wait for a view's table, and others fail within the lock timeout, naming the locked
// table, rather than hang.
func TestPostgres_PlanDoesNotHangOnLockedTables(t *testing.T) {
	cfg := newPostgresDB(t)
	tablesOnly := t.TempDir()
	writeProject(t, tablesOnly, "postgres", cfg, viewTables)
	applyAndConverge(t, tablesOnly)
	pgExec(t, cfg, `CREATE SCHEMA audit; CREATE TABLE audit.events (id integer);
		CREATE VIEW event_ids AS SELECT id FROM audit.events`)
	withViews := t.TempDir()
	writeProject(t, withViews, "postgres", cfg, viewTables+`
view "event_ids" {
  as = "SELECT id FROM audit.events"
}
`)
	requireNoChanges(t, plan(t, withViews))

	locker := pgConnect(t, cfg)
	defer locker.Close(context.Background())
	if _, err := locker.Exec(context.Background(), "BEGIN; LOCK TABLE audit.events IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	defer locker.Exec(context.Background(), "ROLLBACK")

	start := time.Now()
	requireNoChanges(t, plan(t, tablesOnly))
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("a plan without views took %s with a view's table locked", elapsed)
	}

	start = time.Now()
	err := planError(t, withViews).Error()
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Errorf("plan took %s", elapsed)
	}
	if !strings.Contains(err, `reading the definition of view "event_ids" waited more than 5s for a lock on "audit.events" (AccessExclusiveLock`) ||
		!strings.Contains(err, "Try again once the other session's transaction ends") {
		t.Errorf("error:\n%s", err)
	}

	// A declared table that is locked fails within the timeout too, where 0.6 waited.
	if _, err := locker.Exec(context.Background(), "ROLLBACK; BEGIN; LOCK TABLE users IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	if err := planError(t, tablesOnly).Error(); !strings.Contains(err, "Reading the schema waited more than 5s for a lock") {
		t.Errorf("error:\n%s", err)
	}
}
