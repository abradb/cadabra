//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

// Two tables with a foreign key of the same name, and multi-column keys whose column
// order differs from the referenced key's.
const pgForeignKeysSQL = `
CREATE TABLE parent (a integer, b integer, PRIMARY KEY (a, b));
CREATE TABLE child1 (
  x integer,
  y integer,
  CONSTRAINT fk_parent FOREIGN KEY (y, x) REFERENCES parent (b, a)
);
CREATE TABLE child2 (
  p integer,
  q integer,
  CONSTRAINT fk_parent FOREIGN KEY (p, q) REFERENCES parent (a, b) ON DELETE CASCADE ON UPDATE SET NULL
);
`

func TestPostgres_InspectForeignKeys(t *testing.T) {
	cfg := newPostgresDB(t)
	conn := pgConnect(t, cfg)
	if _, err := conn.Exec(context.Background(), pgForeignKeysSQL); err != nil {
		t.Fatalf("seed: %v", err)
	}
	conn.Close(context.Background())

	inspected, _ := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
	want := map[string]string{
		"child1": "fk_parent (y,x) -> parent (b,a) on delete  on update ",
		"child2": "fk_parent (p,q) -> parent (a,b) on delete cascade on update set null",
	}
	for _, tbl := range inspected.Tables {
		w, ok := want[tbl.Name]
		if !ok {
			continue
		}
		if len(tbl.ForeignKeys) != 1 {
			t.Errorf("table %s: got %d foreign keys, want 1", tbl.Name, len(tbl.ForeignKeys))
			continue
		}
		if got := describeFK(tbl.ForeignKeys[0]); got != w {
			t.Errorf("table %s: got %s, want %s", tbl.Name, got, w)
		}
	}
}

func describeFK(fk *schema.ForeignKey) string {
	return fk.Name + " (" + strings.Join(fk.Columns, ",") + ") -> " + fk.References +
		" (" + strings.Join(fk.RefColumns, ",") + ") on delete " + fk.OnDelete + " on update " + fk.OnUpdate
}

// orders references a table in another schema (ref_schema) and items references a
// table in its own schema, which must not be resolved through the search_path.
func refSchemaHCL(refSchema string) string {
	return `
table "orders" {
  schema = "app"
  column "id" {
    type = integer
    primary_key = true
  }
  column "user_id" {
    type = integer
  }
  foreign_key "fk_orders_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_schema  = "` + refSchema + `"
    ref_columns = ["id"]
  }
}

table "items" {
  schema = "app"
  column "order_id" {
    type = integer
  }
  foreign_key "fk_items_order" {
    columns     = ["order_id"]
    references  = "orders"
    ref_columns = ["id"]
  }
}
`
}

func pgExec(t *testing.T, cfg map[string]string, sql string) {
	t.Helper()
	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), sql); err != nil {
		t.Fatalf("exec: %v", err)
	}
}

func TestPostgres_ForeignKeyToAnotherSchema(t *testing.T) {
	// cadabra doesn't create schemas, and auth.users isn't managed by this project.
	const setup = `CREATE SCHEMA app; CREATE SCHEMA auth; CREATE TABLE auth.users (id integer PRIMARY KEY);
	               CREATE TABLE public.orders (id integer PRIMARY KEY);`
	cfg := newPostgresDB(t)
	pgExec(t, cfg, setup)

	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, refSchemaHCL("auth"))
	applyAndConverge(t, dir)

	fresh := newPostgresDB(t)
	pgExec(t, fresh, setup)
	_, out := inspectRoundTrip(t, "postgres", cfg, fresh, []string{"app"})
	if !strings.Contains(out, `ref_schema  = "auth"`) || strings.Count(out, "ref_schema") != 1 {
		t.Errorf("expected ref_schema only on fk_orders_user:\n%s", out)
	}
}

func TestMySQL_ForeignKeyToAnotherDatabase(t *testing.T) {
	other := newMySQLDB(t)
	db := mysqlOpen(t, other)
	if _, err := db.Exec("CREATE TABLE users (id int PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, strings.ReplaceAll(refSchemaHCL(other["name"]), `schema = "app"`, ""))
	applyAndConverge(t, dir)

	_, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
	if !strings.Contains(out, `ref_schema  = "`+other["name"]+`"`) || strings.Count(out, "ref_schema") != 1 {
		t.Errorf("expected ref_schema only on fk_orders_user:\n%s", out)
	}
}

// on_delete and on_update = "no action" is the default, which both databases report as
// no action at all; it must not show up as a change.
const noActionHCL = `
table "users" {
  column "id" {
    type = integer
    primary_key = true
  }
}

table "posts" {
  column "user_id" {
    type = integer
  }
  foreign_key "fk_posts_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
    on_delete   = "no action"
    on_update   = "NO ACTION"
  }
}
`

func TestPostgres_ForeignKeyNoActionConverges(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, noActionHCL)
	applyAndConverge(t, dir)
}

func TestMySQL_ForeignKeyNoActionConverges(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, noActionHCL)
	applyAndConverge(t, dir)
}
