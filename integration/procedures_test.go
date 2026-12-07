//go:build integration

package integration

import (
	"testing"

	"github.com/abradb/cadabra/schema"
)

func pgProcedures(body string) string {
	return `
table "sessions" {
  column "id" {
    type        = serial
    primary_key = true
  }
}

procedure "cleanup" {
  language = "plpgsql"
  arg "removed" {
    type = "bigint"
    mode = "inout"
  }
  arg "keep" {
    type    = "int"
    default = "10"
  }
  body = <<-EOT
    BEGIN
      ` + body + `
    END
  EOT
}

procedure "noop" {
  language = "sql"
  arg "out_value" {
    type = "text"
    mode = "out"
  }
  security = "definer"
  set      = { search_path = "pg_catalog, pg_temp" }
  body     = "SELECT 'done'"
}

function "count_sessions" {
  language = "sql"
  returns  = "bigint"
  body     = "SELECT count(*) FROM sessions"
}
`
}

func TestPostgres_Procedures(t *testing.T) {
	cfg := newPostgresDB(t)
	// A procedure made by hand in a schema where the files declare only functions stays.
	pgExec(t, cfg, `CREATE PROCEDURE hand_made() LANGUAGE sql AS 'SELECT 1'`)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgProcedures("removed := 0;"))
	result := plan(t, dir)
	for _, op := range result.Operations {
		if op.Type == schema.OpDropFunction && op.Function.Name != "hand_made" {
			t.Errorf("unexpected drop: %s", op.Describe())
		}
	}
	apply(t, dir, result) // drops hand_made: the files declare procedures in public now
	requireNoChanges(t, plan(t, dir))
	requireValue(t, cfg, "SELECT count(*)::text FROM pg_proc WHERE proname = 'hand_made'", "0")
	inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})

	writeProject(t, dir, "postgres", cfg, pgProcedures("DELETE FROM sessions; removed := 1;"))
	result = plan(t, dir)
	requireOps(t, result, schema.OpReplaceFunction)
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))
}

func TestMySQL_Procedures(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	// A function of the same name is another routine, and a procedure made by hand stays
	// until the files declare procedures.
	if _, err := db.Exec("CREATE FUNCTION archive() RETURNS int DETERMINISTIC RETURN 1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE PROCEDURE hand_made() SELECT 1"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	schemaHCL := func(body string) string {
		return `
table "orders" {
  column "id" {
    type        = serial
    primary_key = true
  }
}

procedure "archive" {
  arg "days" {
    type = "int"
  }
  arg "moved" {
    type = "int"
    mode = "out"
  }
  arg "batch" {
    type = "bigint unsigned"
    mode = "inout"
  }
  data_access = "modifies sql data"
  security    = "invoker"
  body = <<-EOT
    BEGIN
      ` + body + `
    END
  EOT
}

function "archive" {
  returns       = "int"
  deterministic = true
  body          = "RETURN 1"
}
`
	}
	writeProject(t, dir, "mysql", cfg, schemaHCL("SET moved = 0;"))
	result := plan(t, dir)
	requireOps(t, result, schema.OpCreateFunction, schema.OpDropFunction)
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))
	inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})

	writeProject(t, dir, "mysql", cfg, schemaHCL("DELETE FROM orders; SET moved = 1;"))
	result = plan(t, dir)
	requireOps(t, result, schema.OpDropFunction, schema.OpCreateFunction)
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ?`, cfg["name"]).Scan(&n); err != nil || n != 2 {
		t.Errorf("routines = %d, %v", n, err)
	}
}
