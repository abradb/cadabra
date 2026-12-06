//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

// A column whose name needs quotes, such as Status, appears in the database's rendering
// of an expression in parentheses: ("Status")::text. The declared text matches it
// without asking the database.
func TestPostgres_QuotedNameInExpressions(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
table "orders" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "Status" {
    type = "varchar(20)"
  }
  index "idx_orders_open" {
    columns = ["id"]
    where   = "\"Status\" <> 'closed'"
  }
  check "status_known" {
    expr = "\"Status\" IN ('open', 'closed')"
  }
}
`)
	declared := applyAndConverge(t, dir).Desired.Tables[0]
	current := introspect(t, "postgres", cfg, []string{"public"}).Tables[0]
	if !schema.ExprEqual(declared.Checks[0].Expr, current.Checks[0].Expr) {
		t.Errorf("check %s doesn't match the stored %s", declared.Checks[0].Expr, current.Checks[0].Expr)
	}
	if !schema.ExprEqual(declared.Indexes[0].Where, current.Indexes[0].Where) {
		t.Errorf("predicate %s doesn't match the stored %s", declared.Indexes[0].Where, current.Indexes[0].Where)
	}
	inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
}

// A quoted name with a quote in it is a name, not the start of a literal: the literal
// after it is kept as declared, and the plan converges.
func TestPostgres_QuoteInQuotedName(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
table "notes" {
  column "it's" {
    type = integer
  }
  column "label" {
    type = text
  }
  check "label_ok" {
    expr = "\"it's\" > 0 AND label <> '.x'"
  }
}
`)
	applyAndConverge(t, dir)
	requireValue(t, cfg, `SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'label_ok'`,
		`CHECK ((("it's" > 0) AND (label <> '.x'::text)))`)
	inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
}

// On MySQL, double quotes delimit a string. Checks and defaults written with them
// match what MySQL reports, in single quotes, and so does a name in backticks with a
// quote in it.
func TestMySQL_DoubleQuotedStrings(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "notes" {
  column "status" {
    type    = "varchar(20)"
    default = "\"it's\""
  }
  column "it's" {
    type = integer
  }
  check "status_known" {
    expr = "status IN (\"active\", \"it's\", 'say \\\"hi\\\"')"
  }
  check "quoted_name" {
    expr = "`+"`it's`"+` > 0 AND status <> 'it\\'s not'"
  }
}
`)
	applyAndConverge(t, dir)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec("INSERT INTO notes (`it's`) VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM notes`).Scan(&status); err != nil || status != "it's" {
		t.Errorf("default = %q, %v", status, err)
	}
	if _, err := db.Exec(`INSERT INTO notes (status, ` + "`it's`" + `) VALUES ('say "hi"', 1)`); err != nil {
		t.Errorf("the check should accept say \"hi\": %v", err)
	}
	if _, err := db.Exec(`INSERT INTO notes (status, ` + "`it's`" + `) VALUES ('status', 1)`); err == nil {
		t.Error("the check should reject status")
	}
	inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
}

// withGlobalSQLMode adds modes to the MySQL server's global sql_mode, which the
// connections cadabra opens use, for the rest of the test.
func withGlobalSQLMode(t *testing.T, cfg map[string]string, modes string) {
	t.Helper()
	db := mysqlOpen(t, cfg)
	defer db.Close()
	var old string
	if err := db.QueryRow(`SELECT @@GLOBAL.sql_mode`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SET GLOBAL sql_mode = CONCAT_WS(',', NULLIF(@@GLOBAL.sql_mode, ''), ?)`, modes); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db := mysqlOpen(t, cfg)
		defer db.Close()
		if _, err := db.Exec(`SET GLOBAL sql_mode = ?`, old); err != nil {
			t.Errorf("restoring sql_mode: %v", err)
		}
	})
}

// With ANSI_QUOTES, double quotes delimit a name, in any case, as backticks do.
func TestMySQL_ANSIQuotesNames(t *testing.T) {
	cfg := newMySQLDB(t)
	withGlobalSQLMode(t, cfg, "ANSI_QUOTES")
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "notes" {
  column "status" {
    type = "varchar(20)"
  }
  column "My Label" {
    type = "varchar(20)"
  }
  check "status_known" {
    expr = "\"Status\" IN ('a', 'b') AND \"my label\" <> 'x'"
  }
}
`)
	applyAndConverge(t, dir)
}

// With NO_BACKSLASH_ESCAPES a backslash in a string is a backslash: checks and defaults
// with one match what MySQL reports, and inspect writes them so.
func TestMySQL_NoBackslashEscapes(t *testing.T) {
	cfg := newMySQLDB(t)
	withGlobalSQLMode(t, cfg, "NO_BACKSLASH_ESCAPES")
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "paths" {
  column "x" {
    type    = "varchar(20)"
    default = "'d\\e'"
  }
  column "y" {
    type = "varchar(20)"
  }
  check "not_root" {
    expr = "x <> 'a\\' OR y IN ('b', 'c\\')"
  }
}
`)
	applyAndConverge(t, dir)
	_, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
	if !strings.Contains(out, `"'d\\e'"`) {
		t.Errorf("inspect output:\n%s", out)
	}
}
