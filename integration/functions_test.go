//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/planner"
	"github.com/abradb/cadabra/schema"
)

func plannerFor(dir string) *planner.Planner {
	return &planner.Planner{SchemaDir: dir}
}

// pgFunctions declares functions of every form: used by a default, a check and a view
// before the table they read exists (check_function_bodies), overloads, a hostile body,
// OUT arguments, RETURNS TABLE and a row type of a declared table.
func pgFunctions(isPositive, codeReturns string) string {
	return `
table "items" {
  column "id" {
    type        = serial
    primary_key = true
  }
  column "code" {
    type    = text
    default = "next_code()"
  }
  column "qty" {
    type = integer
  }
  check "qty_ok" {
    expr = "is_positive(qty)"
  }
}

function "next_code" {
  language = "sql"
  returns  = "text"
  body     = "SELECT 'C' || count(*)::text FROM items"
}

function "label" {
  language = "sql"
  returns  = "` + codeReturns + `"
  body     = "SELECT 'L'::` + codeReturns + `"
}

function "is_positive" {
  language   = "sql"
  arg "n" {
    type = int
  }
  returns    = "boolean"
  volatility = "immutable"
  body       = "` + isPositive + `"
}

function "add" {
  language = "plpgsql"
  arg "a" {
    type = "int"
  }
  arg "b" {
    type    = "integer"
    default = "1"
  }
  returns  = "integer"
  strict   = true
  body     = <<-EOT
    BEGIN
      RETURN a + b;
    END;
  EOT
}

function "add" {
  language = "sql"
  arg "a" {
    type = "varchar(10)"
  }
  arg "b" {
    type    = "text"
    default = "'x'"
  }
  returns = "text"
  body    = "SELECT a || b"
}

function "hostile" {
  language = "plpgsql"
  returns  = "text"
  body     = <<-EOT
    DECLARE
      s text := $q$it's "quoted" $$ $${x} %%{y} \n$q$;
    BEGIN
      RETURN s; -- trailing spaces
    END;

  EOT
}

function "outs" {
  language = "sql"
  arg "q" {
    type = "integer"
    mode = "out"
  }
  arg "r" {
    type = "text"
    mode = "out"
  }
  body = "SELECT 1, 'a'"
}

function "out_rows" {
  language = "sql"
  arg "q" {
    type = "integer"
    mode = "out"
  }
  arg "label" {
    type = "text"
    mode = "out"
  }
  returns = "SETOF record"
  body    = "SELECT i, i::text FROM generate_series(1, 2) i"
}

function "pairs" {
  language = "sql"
  returns  = "TABLE(a int, b varchar)"
  parallel = "safe"
  body     = "SELECT 1, 'x'::varchar"
}

function "all_items" {
  language = "sql"
  returns  = "SETOF items"
  body     = "SELECT * FROM items"
}

function "secure" {
  language = "sql"
  returns  = "integer"
  security = "definer"
  set      = { search_path = "public, pg_temp", work_mem = "64MB" }
  body     = "SELECT count(*)::integer FROM items"
}

view "labels" {
  as = "SELECT label() AS l"
}
`
}

func TestPostgres_Functions(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgFunctions("SELECT n > 0", "text"))
	first := applyAndConverge(t, dir)
	if first.SQL[0] != "SET LOCAL check_function_bodies = off;" {
		t.Errorf("first statement: %s", first.SQL[0])
	}
	requireValue(t, cfg, "SELECT add(1)::text || add('a'::varchar) || hostile() || (SELECT count(*) FROM pairs())::text", "2axit's \"quoted\" $$ ${x} %{y} \\n1")
	requireValue(t, cfg, "INSERT INTO items (qty) VALUES (1) RETURNING code", "C0")
	requireValue(t, cfg, "SELECT count(*)::text FROM out_rows()", "2")

	// inspect writes them all, and applying its output to a fresh database plans no changes.
	_, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
	for _, want := range []string{`function "add"`, `type = "character varying"`, `returns = "TABLE(a integer, b character varying)"`,
		`returns = "SETOF items"`, "search_path = \"public, pg_temp\"", `mode = "out"`, `body = <<`} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect output is missing %q:\n%s", want, out)
		}
	}

	// A new body is replaced in place; a new result type drops and creates the function
	// again, with the declared view that uses it.
	writeProject(t, dir, "postgres", cfg, pgFunctions("SELECT n >= 0", "varchar"))
	result := plan(t, dir)
	requireOps(t, result, schema.OpReplaceFunction, schema.OpDropFunction, schema.OpCreateFunction, schema.OpDropView)
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))
	requireValue(t, cfg, "SELECT l FROM labels", "L")

	// A function that a view the files don't declare uses can't be dropped.
	pgExec(t, cfg, `CREATE SCHEMA other; CREATE VIEW other.hand_made AS SELECT public.label() AS l`)
	writeProject(t, dir, "postgres", cfg, pgFunctions("SELECT n >= 0", "text"))
	if err := planError(t, dir); !strings.Contains(err.Error(), `function "label()" is dropped and created again`) ||
		!strings.Contains(err.Error(), "view other.hand_made") {
		t.Errorf("err = %v", err)
	}
	pgExec(t, cfg, `DROP VIEW other.hand_made`)

	// Nor one a default uses, which cadabra doesn't drop and create around it.
	writeProject(t, dir, "postgres", cfg, strings.Replace(pgFunctions("SELECT n >= 0", "varchar"),
		`returns  = "text"
  body     = "SELECT 'C'`, `returns  = "varchar"
  body     = "SELECT 'C'`, 1))
	if err := planError(t, dir); !strings.Contains(err.Error(), "default value for column code of table items") {
		t.Errorf("err = %v", err)
	}

	// A body that doesn't compile fails the apply, which rolls back, although
	// check_function_bodies is off while the plan creates functions.
	writeProject(t, dir, "postgres", cfg, pgFunctions("SELECT n >= 0", "varchar")+`
function "broken" {
  language = "sql"
  returns  = "integer"
  body     = "SELECT count(*) FROM no_such_table"
}
`)
	result = plan(t, dir)
	p := plannerFor(dir)
	if err := p.ApplyPlan(result); err == nil || !strings.Contains(err.Error(), "no_such_table") {
		t.Fatalf("apply: %v", err)
	}
	requireOps(t, plan(t, dir), schema.OpCreateFunction)
}

// Overloads, functions of other schemas and extensions' functions are left alone where
// the files don't declare functions, and a function dropped from the files is dropped
// only where they declare others.
func TestPostgres_FunctionOwnership(t *testing.T) {
	cfg := newPostgresDB(t)
	pgExec(t, cfg, `CREATE EXTENSION pgcrypto;
		CREATE SCHEMA app;
		CREATE FUNCTION app.f(integer) RETURNS integer LANGUAGE sql AS 'SELECT $1';
		CREATE FUNCTION app.f(text) RETURNS text LANGUAGE sql AS 'SELECT $1';
		CREATE FUNCTION public.g() RETURNS integer LANGUAGE sql RETURN 1;
		CREATE FUNCTION public.h() RETURNS integer LANGUAGE sql AS 'SELECT 1'`)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
function "k" {
  language = "sql"
  returns  = "integer"
  body     = "SELECT 2"
}
`)
	result := plan(t, dir)
	// h is dropped; pgcrypto's functions, g (an SQL-standard body, skipped) and app's are not.
	var drops []string
	for _, op := range result.Operations {
		if op.Type == schema.OpDropFunction {
			drops = append(drops, op.Function.Label("postgres"))
		}
	}
	if strings.Join(drops, ",") != "h()" {
		t.Fatalf("drops = %v\n%s", drops, describeOps(result.Operations))
	}
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))

	// Declaring a skipped function is an error, rather than an apply that fails.
	writeProject(t, dir, "postgres", cfg, `
function "g" {
  language = "sql"
  returns  = "integer"
  body     = "SELECT 1"
}
`)
	if err := planError(t, dir); !strings.Contains(err.Error(), "SQL-standard body") {
		t.Errorf("err = %v", err)
	}
}

func mysqlFunctions(body, security string) string {
	return `
table "orders" {
  column "id" {
    type        = serial
    primary_key = true
  }
  column "total" {
    type = "decimal(10,2)"
  }
}

function "with_tax" {
  arg "amount" {
    type = "DECIMAL(10,2)"
  }
  arg "note" {
    type = "varchar(20) charset latin1"
  }
  returns       = "decimal(10,2)"
  deterministic = true
  data_access   = "no sql"` + security + `
  body = <<-EOT
    BEGIN
      -- it's "quoted" $$ $${x} %%{y} \n
      RETURN ` + body + `;
    END
  EOT
}

function "order_count" {
  returns     = "int"
  data_access = "reads sql data"
  body        = "RETURN (SELECT COUNT(*) FROM orders)"
}

view "taxed" {
  as = "select with_tax(orders.total,'x') AS t from orders"
}
`
}

func TestMySQL_Functions(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, mysqlFunctions("amount * 1.1", ""))
	applyAndConverge(t, dir)
	_, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
	if !strings.Contains(out, `type = "varchar(20) CHARSET latin1"`) || !strings.Contains(out, `data_access = "reads sql data"`) {
		t.Errorf("inspect output:\n%s", out)
	}

	// A changed function is dropped and created again, keeping its definer and SQL
	// SECURITY, which another account than cadabra's has.
	owner, _ := mysqlUser(t, cfg, "owner")
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec("DROP FUNCTION order_count"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE DEFINER = '" + owner + "'@'%' FUNCTION order_count() RETURNS int READS SQL DATA " +
		"SQL SECURITY INVOKER RETURN (SELECT COUNT(*) FROM orders)"); err != nil {
		t.Fatal(err)
	}
	requireNoChanges(t, plan(t, dir))
	writeProject(t, dir, "mysql", cfg, strings.Replace(mysqlFunctions("amount * 1.2", ""), "COUNT(*) FROM orders", "COUNT(id) FROM orders", 1))
	result := plan(t, dir)
	requireOps(t, result, schema.OpDropFunction, schema.OpCreateFunction)
	if len(result.PrivilegeChanges) != 0 {
		t.Errorf("privilege changes: %v", result.PrivilegeChanges)
	}
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))
	var definer, security string
	if err := db.QueryRow(`SELECT DEFINER, SECURITY_TYPE FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? AND ROUTINE_NAME = 'order_count'`,
		cfg["name"]).Scan(&definer, &security); err != nil || definer != owner+"@%" || security != "INVOKER" {
		t.Errorf("definer %s, security %s, %v", definer, security, err)
	}

	// A declared security change is a privilege change.
	writeProject(t, dir, "mysql", cfg, strings.Replace(mysqlFunctions("amount * 1.2", "\n  security = \"invoker\""),
		"COUNT(*) FROM orders", "COUNT(id) FROM orders", 1))
	result = plan(t, dir)
	if len(result.PrivilegeChanges) != 1 || !strings.Contains(result.PrivilegeChanges[0], `"with_tax"`) {
		t.Errorf("privilege changes: %v", result.PrivilegeChanges)
	}
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))
}

// A function MySQL refuses with binary logging on is explained at plan and apply.
func TestMySQL_FunctionBinlogHint(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	var logBin, trust int
	if err := db.QueryRow(`SELECT @@GLOBAL.log_bin, @@GLOBAL.log_bin_trust_function_creators`).Scan(&logBin, &trust); err != nil {
		t.Fatal(err)
	}
	if logBin != 1 || trust != 0 {
		t.Skip("the server doesn't refuse such functions")
	}
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
function "f" {
  returns = "int"
  body    = "RETURN 1"
}
`)
	result := plan(t, dir)
	if !strings.Contains(strings.Join(result.Warnings, "\n"), "MySQL refuses to create it") {
		t.Errorf("warnings: %v", result.Warnings)
	}
	if err := plannerFor(dir).ApplyPlan(result); err == nil || !strings.Contains(err.Error(), "log_bin_trust_function_creators") {
		t.Errorf("apply: %v", err)
	}
}

// A function that uses a table's row type is created after the tables and before the
// views, so a view over it applies; a table that calls it in the same plan is refused.
func TestPostgres_RowTypeFunctions(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	files := `
table "users" {
  column "id" {
    type = integer
  }
  column "email" {
    type = text
  }
}

function "recent" {
  language = "sql"
  returns  = "SETOF users"
  body     = "SELECT * FROM users ORDER BY id DESC LIMIT 10"
}

function "first_user" {
  language = "sql"
  returns  = "users"
  body     = "SELECT * FROM users ORDER BY id LIMIT 1"
}

view "v_recent" {
  as = "SELECT id FROM recent()"
}
`
	writeProject(t, dir, "postgres", cfg, files)
	applyAndConverge(t, dir)
	requireValue(t, cfg, "SELECT count(*)::text FROM v_recent", "0")

	withCopies := files + `
table "copies" {
  column "email" {
    type    = text
    default = "(first_user()).email"
  }
}
`
	// Once the function exists, a table can call it.
	writeProject(t, dir, "postgres", cfg, withCopies)
	applyAndConverge(t, dir)

	// Created in the same plan, it is refused rather than failing at apply.
	fresh := t.TempDir()
	writeProject(t, fresh, "postgres", newPostgresDB(t), withCopies)
	if err := planError(t, fresh); !strings.Contains(err.Error(), `the default of column "email" of table "copies" calls it`) {
		t.Errorf("err = %v", err)
	}
}

// An account that can see a routine but not read its body plans no change to the body,
// with a warning, rather than replace the routine on every plan.
func TestMySQL_FunctionBodyUnreadable(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec("CREATE FUNCTION answer() RETURNS int DETERMINISTIC RETURN 42"); err != nil {
		t.Fatal(err)
	}
	name, userCfg := mysqlUser(t, cfg, "reader")
	for _, stmt := range []string{
		"GRANT SELECT, SHOW VIEW ON `" + cfg["name"] + "`.* TO '" + name + "'@'%'",
		"GRANT EXECUTE ON FUNCTION `" + cfg["name"] + "`.answer TO '" + name + "'@'%'",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	writeProject(t, dir, "mysql", userCfg, `
function "answer" {
  returns       = "int"
  deterministic = true
  body          = "RETURN 43"
}
`)
	result := plan(t, dir)
	requireNoChanges(t, result)
	if !strings.Contains(strings.Join(result.Warnings, "\n"), `can't read the body of function "answer"`) {
		t.Errorf("warnings: %v", result.Warnings)
	}
}

// The apply checks the bodies it created also when the database turns
// check_function_bodies off by default.
func TestPostgres_FunctionBodiesCheckedWhenDefaultOff(t *testing.T) {
	cfg := newPostgresDB(t)
	pgExec(t, cfg, `ALTER DATABASE "`+cfg["name"]+`" SET check_function_bodies = off`)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
function "broken" {
  language = "plpgsql"
  returns  = "integer"
  body     = "BEGIN RETURN 1 END"
}
`)
	if err := plannerFor(dir).ApplyPlan(plan(t, dir)); err == nil || !strings.Contains(err.Error(), "syntax error") {
		t.Fatalf("apply: %v", err)
	}
	requireOps(t, plan(t, dir), schema.OpCreateFunction)
}
