//go:build integration

package integration

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abradb/cadabra/planner"
)

// mysqlUser creates an account for one test, dropped afterwards, and returns its name
// and a connection config for it.
func mysqlUser(t *testing.T, cfg map[string]string, prefix string) (string, map[string]string) {
	t.Helper()
	name := fmt.Sprintf("%s_%s", prefix, strings.TrimPrefix(cfg["name"], "cadabra_it_"))
	if len(name) > 32 {
		name = name[:32]
	}
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec(fmt.Sprintf("CREATE USER '%s'@'%%' IDENTIFIED BY 'pw-%s'", name, name)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db := mysqlOpen(t, cfg)
		defer db.Close()
		db.Exec(fmt.Sprintf("DROP USER IF EXISTS '%s'@'%%'", name))
	})
	user := withName(cfg, cfg["name"])
	user["user"], user["password"] = name, "pw-"+name
	return name, user
}

func viewSecurity(t *testing.T, cfg map[string]string, view string) (definer, security string) {
	t.Helper()
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if err := db.QueryRow(`SELECT DEFINER, SECURITY_TYPE FROM information_schema.VIEWS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`,
		cfg["name"], view).Scan(&definer, &security); err != nil {
		t.Fatal(err)
	}
	return definer, security
}

// Replacing a view keeps its definer and SQL SECURITY: MySQL would otherwise make the
// user cadabra connects as the definer, with SQL SECURITY DEFINER, and a user allowed to
// read an INVOKER view could then read the table behind it. A declared sql_security
// change is applied and flagged.
func TestMySQL_ViewSecurityKeptOnReplace(t *testing.T) {
	cfg := newMySQLDB(t)
	low, lowCfg := mysqlUser(t, cfg, "low")
	owner, _ := mysqlUser(t, cfg, "owner")
	admin, adminCfg := mysqlUser(t, cfg, "admin")

	tables := `
table "secrets" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "secret" {
    type = "varchar(50)"
  }
}
`
	views := func(query, security string) string {
		return `
view "v_invoker" {
  as = "` + query + `"` + security + `
}

view "v_owned" {
  as = "` + query + `"
}
`
	}
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, tables)
	applyAndConverge(t, dir)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	for _, stmt := range []string{
		"INSERT INTO secrets VALUES (1, 'hidden')",
		"CREATE SQL SECURITY INVOKER VIEW v_invoker AS select id from secrets",
		fmt.Sprintf("CREATE DEFINER = '%s'@'%%' SQL SECURITY DEFINER VIEW v_owned AS select id from secrets", owner),
		fmt.Sprintf("GRANT SELECT ON `%s`.v_invoker TO '%s'@'%%'", cfg["name"], low),
		fmt.Sprintf("GRANT SELECT ON `%s`.secrets TO '%s'@'%%'", cfg["name"], owner),
		fmt.Sprintf("GRANT ALL ON `%s`.* TO '%s'@'%%'", cfg["name"], admin),
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	lowDB := mysqlOpen(t, lowCfg)
	defer lowDB.Close()
	readable := func() bool {
		var id int
		return lowDB.QueryRow("SELECT id FROM v_invoker").Scan(&id) == nil
	}
	if readable() {
		t.Fatal("the low user can read the INVOKER view's table before any change")
	}
	invokerDefiner, _ := viewSecurity(t, cfg, "v_invoker")

	// The views are declared and their queries change: both are replaced, and keep
	// their definer and SQL SECURITY.
	writeProject(t, dir, "mysql", cfg, tables+views("select secrets.id AS id,1 AS one from secrets", ""))
	result := plan(t, dir)
	if w := strings.Join(result.Warnings, "\n"); !strings.Contains(w, `replacing view "v_owned" keeps its definer `+owner+`@%`) ||
		!strings.Contains(w, "SET_ANY_DEFINER") {
		t.Errorf("warnings = %q", result.Warnings)
	}
	if len(result.PrivilegeChanges) != 0 {
		t.Errorf("privilege changes = %q", result.PrivilegeChanges)
	}
	apply(t, dir, result)
	if definer, security := viewSecurity(t, cfg, "v_invoker"); security != "INVOKER" || definer != invokerDefiner {
		t.Errorf("v_invoker is now %s, SQL SECURITY %s", definer, security)
	}
	if definer, security := viewSecurity(t, cfg, "v_owned"); definer != owner+"@%" || security != "DEFINER" {
		t.Errorf("v_owned is now %s, SQL SECURITY %s", definer, security)
	}
	if readable() {
		t.Error("after the replace, the low user can read the table behind the INVOKER view")
	}

	// A user without SET_ANY_DEFINER can't keep another account as definer: apply fails,
	// saying why, rather than make itself the definer.
	adminDir := t.TempDir()
	writeProject(t, adminDir, "mysql", adminCfg, tables+views("select secrets.id AS id,2 AS two from secrets", ""))
	adminPlan := plan(t, adminDir)
	err := (&planner.Planner{SchemaDir: adminDir}).ApplyPlan(adminPlan)
	if err == nil || !strings.Contains(err.Error(), "SET_ANY_DEFINER") {
		t.Errorf("apply as %s: %v", admin, err)
	}
	if definer, _ := viewSecurity(t, cfg, "v_owned"); definer != owner+"@%" {
		t.Errorf("v_owned is now defined by %s", definer)
	}

	// inspect writes the INVOKER view's sql_security.
	inspectDir := t.TempDir()
	inspectInto(t, "mysql", cfg, []string{cfg["name"]}, inspectDir)
	if out := unaligned(readFile(t, filepath.Join(inspectDir, "main.cadabra"))); !strings.Contains(out, `sql_security = "invoker"`) {
		t.Errorf("inspect output:\n%s", out)
	}

	// A declared change of SQL SECURITY is applied, and flagged as a privilege change.
	writeProject(t, dir, "mysql", cfg, tables+views("select secrets.id AS id,1 AS one from secrets", "\n  sql_security = \"definer\""))
	change := plan(t, dir)
	if p := strings.Join(change.PrivilegeChanges, "\n"); !strings.Contains(p, `changes the SQL SECURITY of view "v_invoker" from invoker to definer`) {
		t.Errorf("privilege changes = %q", change.PrivilegeChanges)
	}
	apply(t, dir, change)
	requireNoChanges(t, plan(t, dir))
	if _, security := viewSecurity(t, cfg, "v_invoker"); security != "DEFINER" {
		t.Errorf("v_invoker is SQL SECURITY %s", security)
	}
}
