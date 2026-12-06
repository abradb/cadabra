//go:build integration

package integration

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/provider"
)

// Names that need escaping in SQL: both quote characters, a single quote, a semicolon
// and spaces. injectionName closes the identifier early if quotes are not escaped.
const (
	pgInjectionName    = `x" (id int); DROP TABLE victim; CREATE TABLE "y`
	mysqlInjectionName = "x` (id int); DROP TABLE victim; CREATE TABLE `y"
	trickyComment      = `it's a \ "comment" \' with \\ backslashes`
)

// escapingSchema declares tables, columns, an index, a check and a foreign key whose
// names contain " ` ' ; and spaces, plus a comment with ' and \. Strings are written
// with %q, which produces valid HCL for these characters.
func escapingSchema(injectionName string) string {
	parent := "pa\"r `en't; t"
	child := "ch\"i `ld't; t"
	id := "i\"d `x'; y"
	label := "la\"b `el'; z"
	parentID := "pa\"rent `id'; w"
	return fmt.Sprintf(`
table %[1]q {
  column %[3]q {
    type        = integer
    primary_key = true
  }
  column %[4]q {
    type     = "varchar(50)"
    not_null = true
    comment  = %[6]q
  }
  column "qty" {
    type = integer
  }
  index %[7]q {
    columns = [%[4]q]
    unique  = true
  }
  check %[8]q {
    expr = "qty > 0"
  }
}

table %[2]q {
  column "id" {
    type        = integer
    primary_key = true
  }
  column %[5]q {
    type = integer
  }
  foreign_key %[9]q {
    columns     = [%[5]q]
    references  = %[1]q
    ref_columns = [%[3]q]
    on_delete   = "cascade"
  }
}

table %[10]q {
  column "id" {
    type = integer
  }
}
`, parent, child, id, label, parentID, trickyComment,
		"id\"x `ix'; v", "ck\"x `ck'; v", "fk\"x `fk'; v", injectionName)
}

// requireEscapingRoundTrip applies the escaping schema, checks that a second plan is
// empty, then inspects the database and checks that the output parses and plans empty.
func requireEscapingRoundTrip(t *testing.T, providerType string, cfg map[string]string, schemaHCL string, schemaNames []string) {
	t.Helper()
	dir := t.TempDir()
	writeProject(t, dir, providerType, cfg, schemaHCL)
	apply(t, dir, plan(t, dir))
	requireNoChanges(t, plan(t, dir))

	inspectDir := t.TempDir()
	inspected := inspectInto(t, providerType, cfg, schemaNames, inspectDir)
	parentName := "pa\"r `en't; t"
	requireInspected(t, inspected, inspectExpect{
		comments:    map[string]string{parentName + ".la\"b `el'; z": trickyComment},
		checks:      []string{parentName + ".ck\"x `ck'; v"},
		indexes:     []string{parentName + ".id\"x `ix'; v"},
		foreignKeys: []string{"ch\"i `ld't; t.fk\"x `fk'; v"},
	})
	if _, err := lang.ParseDir(inspectDir); err != nil {
		t.Fatalf("inspected output does not parse: %v\n%s", err, readFile(t, filepath.Join(inspectDir, "main.cadabra")))
	}
	result := plan(t, inspectDir)
	if len(result.Operations) > 0 {
		t.Logf("inspected output:\n%s", readFile(t, filepath.Join(inspectDir, "main.cadabra")))
	}
	requireNoChanges(t, result)
}

func TestPostgres_EscapesIdentifiersAndComments(t *testing.T) {
	cfg := newPostgresDB(t)
	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), "CREATE TABLE victim (id int)"); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// The schema declares every table, so the unrelated victim table is the only one
	// a plan may want to drop; declare it too so apply leaves it alone.
	schemaHCL := escapingSchema(pgInjectionName) + `
table "victim" {
  column "id" {
    type = integer
  }
}
`
	requireEscapingRoundTrip(t, "postgres", cfg, schemaHCL, []string{"public"})

	var n int
	if err := conn.QueryRow(context.Background(), "SELECT count(*) FROM victim").Scan(&n); err != nil {
		t.Fatalf("victim table is gone: %v", err)
	}
	var injected int
	conn.QueryRow(context.Background(), `SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename = $1`, pgInjectionName).Scan(&injected)
	if injected != 1 {
		t.Fatalf("table %q was not created under its exact name", pgInjectionName)
	}
}

func TestMySQL_EscapesIdentifiersAndComments(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE victim (id int)"); err != nil {
		t.Fatalf("seed: %v", err)
	}

	schemaHCL := escapingSchema(mysqlInjectionName) + `
table "victim" {
  column "id" {
    type = integer
  }
}
`
	requireEscapingRoundTrip(t, "mysql", cfg, schemaHCL, []string{cfg["name"]})

	var n int
	if err := db.QueryRow("SELECT count(*) FROM victim").Scan(&n); err != nil {
		t.Fatalf("victim table is gone: %v", err)
	}
	var injected int
	db.QueryRow(`SELECT count(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`, cfg["name"], mysqlInjectionName).Scan(&injected)
	if injected != 1 {
		t.Fatalf("table %q was not created under its exact name", mysqlInjectionName)
	}
}

// Each generated statement is executed on its own; a string holding several statements
// is rejected instead of running all of them.
func TestPostgres_ExecuteRejectsMultipleStatements(t *testing.T) {
	cfg := newPostgresDB(t)
	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), "CREATE TABLE victim (id int)"); err != nil {
		t.Fatalf("seed: %v", err)
	}

	prov, err := provider.Get("postgres")
	if err != nil {
		t.Fatal(err)
	}
	if err := prov.Connect(cfg); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer prov.Close()

	if err := prov.Execute([]string{`CREATE TABLE "a" (id int); DROP TABLE victim;`}, nil); err == nil {
		t.Fatal("expected a multi-statement string to be rejected")
	}
	var n int
	if err := conn.QueryRow(context.Background(), "SELECT count(*) FROM victim").Scan(&n); err != nil {
		t.Fatalf("victim table is gone: %v", err)
	}
}

// reservedPassword contains every character that has a meaning in a connection URL or
// a MySQL DSN.
const reservedPassword = `p@ss:w/rd?x=1#frag%20&)(tcp(evil:1)/'"\`

func TestPostgres_ConnectWithReservedCharactersInPassword(t *testing.T) {
	cfg := newPostgresDB(t)
	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())

	role := fmt.Sprintf("cadabra it@%d:/?#", time.Now().UnixNano())
	quotedRole := `"` + strings.ReplaceAll(role, `"`, `""`) + `"`
	quotedPW := "'" + strings.ReplaceAll(reservedPassword, "'", "''") + "'"
	if _, err := conn.Exec(context.Background(), "CREATE ROLE "+quotedRole+" LOGIN PASSWORD "+quotedPW); err != nil {
		t.Fatalf("create role: %v", err)
	}
	t.Cleanup(func() {
		conn := pgConnect(t, cfg)
		defer conn.Close(context.Background())
		conn.Exec(context.Background(), "DROP ROLE IF EXISTS "+quotedRole)
	})

	userCfg := withName(cfg, cfg["name"])
	userCfg["user"] = role
	userCfg["password"] = reservedPassword
	requireConnects(t, "postgres", userCfg)
}

func TestMySQL_ConnectWithReservedCharactersInPassword(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	defer db.Close()

	user := fmt.Sprintf("it@%d:/?", time.Now().UnixNano()%1e9)
	if _, err := db.Exec("CREATE USER " + mysqlString(user) + "@'%' IDENTIFIED BY " + mysqlString(reservedPassword)); err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() {
		db := mysqlOpen(t, cfg)
		defer db.Close()
		db.Exec("DROP USER IF EXISTS " + mysqlString(user) + "@'%'")
	})

	userCfg := withName(cfg, "")
	userCfg["user"] = user
	userCfg["password"] = reservedPassword
	requireConnects(t, "mysql", userCfg)
}

func requireConnects(t *testing.T, providerType string, cfg map[string]string) {
	t.Helper()
	prov, err := provider.Get(providerType)
	if err != nil {
		t.Fatal(err)
	}
	if err := prov.Connect(cfg); err != nil {
		t.Fatalf("connect as %q: %v", cfg["user"], err)
	}
	prov.Close()
}

// mysqlString quotes a MySQL string literal (CREATE USER takes no placeholders).
func mysqlString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
