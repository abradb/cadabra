//go:build integration

package integration

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

// A fresh PostgreSQL database gets the schemas its declared tables and enums are in.
func TestPostgres_CreatesMissingSchemas(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
enum "level" {
  schema = "types"
  values = ["low", "high"]
}

table "events" {
  schema = "app"
  column "id" {
    type        = integer
    primary_key = true
  }
}

table "My Table" {
  schema = "odd \"schema\""
  column "id" {
    type = integer
  }
}
`)
	first := applyAndConverge(t, dir)
	sql := strings.Join(first.SQL, "\n")
	for _, want := range []string{`CREATE SCHEMA IF NOT EXISTS "app";`, `CREATE SCHEMA IF NOT EXISTS "odd ""schema""";`,
		`CREATE SCHEMA IF NOT EXISTS "types";`} {
		if !strings.Contains(sql, want) {
			t.Errorf("plan should contain %s:\n%s", want, sql)
		}
	}
	if first.Summary.SchemasToCreate != 3 {
		t.Errorf("summary = %+v, want 3 schemas to create", first.Summary)
	}

	// Removing the tables leaves the schemas: cadabra never drops one.
	writeProject(t, dir, "postgres", cfg, `
table "users" {
  column "id" {
    type = integer
  }
}
`)
	for _, op := range applyAndConverge(t, dir).Operations {
		if op.Type == schema.OpCreateSchema {
			t.Errorf("unexpected %s", op.Describe())
		}
	}
	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	var n int
	if err := conn.QueryRow(context.Background(),
		`SELECT count(*) FROM pg_namespace WHERE nspname IN ('app', 'types', 'odd "schema"')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("%d of the 3 schemas are left, want all of them", n)
	}
}

// On MySQL a schema other than "public" is another database, which apply creates when
// it doesn't exist.
func TestMySQL_CreatesMissingDatabase(t *testing.T) {
	cfg := newMySQLDB(t)
	other := uniqueDBName() + "_other"
	t.Cleanup(func() {
		db := mysqlOpen(t, withName(cfg, ""))
		defer db.Close()
		db.Exec(fmt.Sprintf("DROP DATABASE IF EXISTS `%s`", other))
	})
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, fmt.Sprintf(`
table "users" {
  column "id" {
    type        = integer
    primary_key = true
  }
}

table "events" {
  schema = %q
  column "id" {
    type        = integer
    primary_key = true
  }
  column "user_id" {
    type = integer
  }
  foreign_key "fk_events_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_schema  = "public"
    ref_columns = ["id"]
  }
}
`, other))
	first := applyAndConverge(t, dir)
	requireOps(t, first, schema.OpCreateSchema)
	if want := fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s`;", other); first.SQL[0] != want {
		t.Errorf("first statement = %s, want %s", first.SQL[0], want)
	}
}
