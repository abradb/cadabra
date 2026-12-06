//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/planner"
)

func mysqlColumnOptionsHCL(onUpdate, legacyCharset string) string {
	return `
table "docs" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "updated_at" {
    type      = timestamp
    default   = "CURRENT_TIMESTAMP"
` + onUpdate + `
  }
  column "precise" {
    type      = native("datetime(3)")
    default   = "CURRENT_TIMESTAMP(3)"
    on_update = "current_timestamp(3)"
  }
  column "name" {
    type      = "varchar(50)"
    collation = "utf8mb4_bin"
  }
  column "legacy" {
    type    = "varchar(50)"
    charset = "` + legacyCharset + `"
  }
  column "code" {
    type    = "char(3)"
    charset = "utf8"
  }
  column "body" {
    type = text
  }
}
`
}

// ON UPDATE CURRENT_TIMESTAMP and column character sets and collations are created,
// read back and changed.
func TestMySQL_OnUpdateAndCollations(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, mysqlColumnOptionsHCL(`    on_update = "CURRENT_TIMESTAMP"`, "latin1"))
	first := applyAndConverge(t, dir)
	sql := strings.Join(first.SQL, "\n")
	for _, want := range []string{
		"`updated_at` TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP",
		"`precise` datetime(3) DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)",
		"`name` VARCHAR(50) COLLATE `utf8mb4_bin`",
		"`legacy` VARCHAR(50) CHARACTER SET `latin1`",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("SQL lacks %s:\n%s", want, sql)
		}
	}

	_, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
	for _, want := range []string{`on_update = "CURRENT_TIMESTAMP"`, `on_update = "CURRENT_TIMESTAMP(3)"`,
		`collation = "utf8mb4_bin"`, `collation = "latin1_swedish_ci"`, `collation = "utf8mb3_general_ci"`} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect output lacks %s:\n%s", want, out)
		}
	}
	if strings.Count(out, "collation =") != 3 {
		t.Errorf("only the columns whose collation isn't the database's should have one:\n%s", out)
	}

	// Leaving on_update out leaves it alone.
	writeProject(t, dir, "mysql", cfg, mysqlColumnOptionsHCL("", "latin1"))
	requireNoChanges(t, plan(t, dir))

	// on_update = "none" removes it, and both that and a new character set are flagged.
	writeProject(t, dir, "mysql", cfg, mysqlColumnOptionsHCL(`    on_update = "none"`, "utf8mb4"))
	change := applyAndConverge(t, dir)
	if d := strings.Join(change.Destructive, "\n"); len(change.Destructive) != 2 ||
		!strings.Contains(d, `character set of column "legacy"`) || !strings.Contains(d, `removes ON UPDATE CURRENT_TIMESTAMP from column "updated_at"`) {
		t.Errorf("destructive = %v", change.Destructive)
	}
	if sql := strings.Join(change.SQL, "\n"); !strings.Contains(sql, "MODIFY COLUMN `updated_at` TIMESTAMP DEFAULT CURRENT_TIMESTAMP;") {
		t.Errorf("SQL:\n%s", sql)
	}
}

// A table whose default character set isn't the database's has columns in it. Those
// columns declare none, and plan no changes.
func TestMySQL_TableCharsetNeedsNoDeclaration(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	if _, err := db.Exec("CREATE TABLE notes (id int PRIMARY KEY, body varchar(100), tag varchar(10) COLLATE latin1_bin) DEFAULT CHARSET=latin1"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "notes" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "body" {
    type = "varchar(100)"
  }
  column "tag" {
    type      = "varchar(10)"
    collation = "latin1_bin"
  }
}
`)
	requireNoChanges(t, plan(t, dir))
}

func TestPostgres_RejectsMySQLColumnOptions(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
table "docs" {
  column "updated_at" {
    type      = timestamp
    on_update = "CURRENT_TIMESTAMP"
  }
  column "name" {
    type      = text
    collation = "C"
  }
}
`)
	err := planError(t, dir).Error()
	for _, want := range []string{"on_update is MySQL's ON UPDATE CURRENT_TIMESTAMP, which PostgreSQL doesn't have",
		"collation is supported only on MySQL"} {
		if !strings.Contains(err, want) {
			t.Errorf("error lacks %q:\n%s", want, err)
		}
	}
}

// Tables whose default character set isn't the database's, and columns whose collation
// isn't their table's: inspect's output plans no changes against the same database, and
// a column change for another reason keeps each column's collation.
func TestMySQL_MixedCharsetsInspectIsAFixpoint(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	for _, stmt := range []string{
		"CREATE TABLE legacy (id int PRIMARY KEY, body varchar(100), modern varchar(50) COLLATE utf8mb4_0900_ai_ci, bin varchar(20) COLLATE latin1_bin) DEFAULT CHARSET=latin1",
		"CREATE TABLE modern (id int PRIMARY KEY, name varchar(100), old varchar(50) CHARACTER SET latin1, exact varchar(20) COLLATE utf8mb4_bin) DEFAULT CHARSET=utf8mb4",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	_, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})

	// A comment on every column: each MODIFY keeps the column's collation.
	dir := t.TempDir()
	inspectInto(t, "mysql", cfg, []string{cfg["name"]}, dir)
	withComments := strings.ReplaceAll(readFile(t, filepath.Join(dir, "main.cadabra")), "    type", "    comment = \"c\"\n    type")
	if err := os.WriteFile(filepath.Join(dir, "main.cadabra"), []byte(withComments), 0o644); err != nil {
		t.Fatal(err)
	}
	change := applyAndConverge(t, dir)
	if len(change.Destructive) != 0 {
		t.Errorf("destructive = %v", change.Destructive)
	}
	var collations string
	if err := db.QueryRow(`SELECT GROUP_CONCAT(CONCAT(TABLE_NAME, '.', COLUMN_NAME, '=', COLLATION_NAME) ORDER BY TABLE_NAME, COLUMN_NAME)
		FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND COLLATION_NAME IS NOT NULL`, cfg["name"]).Scan(&collations); err != nil {
		t.Fatal(err)
	}
	want := "legacy.bin=latin1_bin,legacy.body=latin1_swedish_ci,legacy.modern=utf8mb4_0900_ai_ci," +
		"modern.exact=utf8mb4_bin,modern.name=utf8mb4_0900_ai_ci,modern.old=latin1_swedish_ci"
	if collations != want {
		t.Errorf("collations after the change:\n%s\nwant:\n%s\ninspect output:\n%s", collations, want, out)
	}
}

// A new collation of the same character set is flagged: it changes how values compare.
func TestMySQL_CollationChangeIsFlagged(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	table := func(collation string) string {
		return `
table "tags" {
  column "name" {
    type      = "varchar(20)"
    collation = "` + collation + `"
    unique    = true
  }
}
`
	}
	writeProject(t, dir, "mysql", cfg, table("utf8mb4_bin"))
	applyAndConverge(t, dir)
	writeProject(t, dir, "mysql", cfg, table("utf8mb4_0900_ai_ci"))
	change := applyAndConverge(t, dir)
	if len(change.Destructive) != 1 || !strings.Contains(change.Destructive[0], `changes the collation of column "name"`) {
		t.Errorf("destructive = %v", change.Destructive)
	}
}

// collationsOf returns a table's default collation and its columns' collations in one
// string, e.g. "t=latin1_bin a=latin1_bin b=utf8mb4_bin".
func collationsOf(t *testing.T, cfg map[string]string, table string) string {
	t.Helper()
	db := mysqlOpen(t, cfg)
	defer db.Close()
	var tableCollation, columns string
	if err := db.QueryRow(`SELECT TABLE_COLLATION FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`,
		cfg["name"], table).Scan(&tableCollation); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT GROUP_CONCAT(CONCAT(COLUMN_NAME, '=', COLLATION_NAME) ORDER BY ORDINAL_POSITION SEPARATOR ' ')
		FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND COLLATION_NAME IS NOT NULL`,
		cfg["name"], table).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	return table + "=" + tableCollation + " " + columns
}

// A table whose default character set and collation aren't the database's: inspect
// writes them, and its output plans no changes against the same database and builds the
// same table in an empty one. So does convert's output of SHOW CREATE TABLE. A declared
// change changes only the default, which a column added with it gets.
func TestMySQL_TableCharsetAndCollation(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE legacy (id int PRIMARY KEY, body varchar(100), modern varchar(50) COLLATE utf8mb4_0900_ai_ci) " +
		"DEFAULT CHARSET=latin1 COLLATE=latin1_bin"); err != nil {
		t.Fatal(err)
	}
	want := "legacy=latin1_bin body=latin1_bin modern=utf8mb4_0900_ai_ci"
	if got := collationsOf(t, cfg, "legacy"); got != want {
		t.Fatalf("collations = %s", got)
	}

	// inspect writes the table's collation, and a column's only where it differs from
	// the table's.
	fresh := newMySQLDB(t)
	_, out := inspectRoundTrip(t, "mysql", cfg, fresh, []string{cfg["name"]})
	if !strings.Contains(out, "table \"legacy\" {\n  collation = \"latin1_bin\"\n") ||
		!strings.Contains(out, `collation = "utf8mb4_0900_ai_ci"`) || strings.Count(out, "collation =") != 2 {
		t.Errorf("inspect output:\n%s", out)
	}
	if got := collationsOf(t, fresh, "legacy"); got != want {
		t.Errorf("built from the inspect output: %s, want %s", got, want)
	}

	// convert reads the table options of SHOW CREATE TABLE.
	var name, ddl string
	if err := db.QueryRow("SHOW CREATE TABLE legacy").Scan(&name, &ddl); err != nil {
		t.Fatal(err)
	}
	converted, err := lang.ParseSQL(ddl)
	if err != nil {
		t.Fatal(err)
	}
	var hcl strings.Builder
	if err := lang.WriteSchema(converted, &hcl); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hcl.String(), `charset   = "latin1"`) || !strings.Contains(hcl.String(), `collation = "latin1_bin"`) {
		t.Errorf("converted output:\n%s", hcl.String())
	}
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, hcl.String())
	requireNoChanges(t, plan(t, dir))
	convertedDB := newMySQLDB(t)
	writeProject(t, dir, "mysql", convertedDB, hcl.String())
	applyAndConverge(t, dir)
	if got := collationsOf(t, convertedDB, "legacy"); got != want {
		t.Errorf("built from the converted DDL: %s, want %s\nconverted:\n%s", got, want, hcl.String())
	}

	// A new default: existing columns keep theirs, a column added with it gets it, and
	// nothing is flagged, since no value changes.
	writeProject(t, dir, "mysql", cfg, `
table "legacy" {
  charset   = "utf8mb4"
  collation = "utf8mb4_bin"

  column "id" {
    type        = integer
    primary_key = true
  }
  column "body" {
    type = "varchar(100)"
  }
  column "modern" {
    type = "varchar(50)"
  }
  column "added" {
    type = "varchar(10)"
  }
}
`)
	change := applyAndConverge(t, dir)
	if len(change.Destructive) != 0 {
		t.Errorf("destructive = %v", change.Destructive)
	}
	sql := strings.Join(change.SQL, "\n")
	if !strings.Contains(sql, "ALTER TABLE `legacy` DEFAULT CHARACTER SET `utf8mb4` DEFAULT COLLATE `utf8mb4_bin`;\nALTER TABLE `legacy` ADD COLUMN `added` VARCHAR(10);") {
		t.Errorf("SQL:\n%s", sql)
	}
	if got, want := collationsOf(t, cfg, "legacy"), "legacy=utf8mb4_bin body=latin1_bin modern=utf8mb4_0900_ai_ci added=utf8mb4_bin"; got != want {
		t.Errorf("after the change: %s, want %s", got, want)
	}
}

func TestPostgres_RejectsTableCharset(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
table "docs" {
  collation = "C"
  column "id" {
    type = integer
  }
}
`)
	if err := planError(t, dir).Error(); !strings.Contains(err, `table "docs": collation is supported only on MySQL`) {
		t.Errorf("error: %s", err)
	}
}

// With --state-file, which doesn't know a column's own character set, a plan that
// changes a table's default and changes a column for another reason keeps the column's
// character set, in both directions: its values are not converted, and characters the
// new default can't hold are kept.
func TestMySQL_StateFileTableDefaultChangeKeepsColumns(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "state.json")
	schemaHCL := func(legacy, modern, notNull string) string {
		table := func(name, options string) string {
			return `
table "` + name + `" {
  ` + options + `

  column "id" {
    type        = integer
    primary_key = true
  }
  column "body" {
    type = "varchar(100)"
    ` + notNull + `
  }
}
`
		}
		return table("legacy", legacy) + table("modern", modern)
	}
	p := &planner.Planner{SchemaDir: dir, StateFile: stateFile}
	applyState := func() *planner.Plan {
		t.Helper()
		result, err := p.GeneratePlan()
		if err != nil {
			t.Fatal(err)
		}
		if err := p.ApplyPlan(result); err != nil {
			t.Fatalf("apply: %v\nSQL:\n%s", err, strings.Join(result.SQL, "\n"))
		}
		return result
	}
	writeProject(t, dir, "mysql", cfg, schemaHCL(`collation = "latin1_swedish_ci"`, `charset = "utf8mb4"`, ""))
	applyState()
	// The collations the apply recorded are left out, as in a state file from an
	// earlier version, which knows only the declared table defaults.
	var state map[string]any
	if err := json.Unmarshal([]byte(readFile(t, stateFile)), &state); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range state["tables"].([]any) {
		delete(tbl.(map[string]any), "IntrospectedCollation")
		for _, col := range tbl.(map[string]any)["Columns"].([]any) {
			delete(col.(map[string]any), "IntrospectedCollation")
		}
	}
	stripped, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, stripped, 0o644); err != nil {
		t.Fatal(err)
	}

	db := mysqlOpen(t, cfg)
	defer db.Close()
	for _, stmt := range []string{"INSERT INTO legacy VALUES (1, 'café')", "INSERT INTO modern VALUES (1, 'ok 🙂')"} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	hexOf := func(table string) string {
		var h string
		if err := db.QueryRow("SELECT HEX(body) FROM " + table).Scan(&h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	legacyBytes, modernBytes := hexOf("legacy"), hexOf("modern")

	writeProject(t, dir, "mysql", cfg, schemaHCL(`charset = "utf8mb4"`, `charset = "latin1"`, "not_null = true"))
	change := applyState()
	sql := strings.Join(change.SQL, "\n")
	for _, want := range []string{"MODIFY COLUMN `body` VARCHAR(100) COLLATE `latin1_swedish_ci` NOT NULL",
		"MODIFY COLUMN `body` VARCHAR(100) CHARACTER SET `utf8mb4` NOT NULL"} {
		if !strings.Contains(sql, want) {
			t.Errorf("SQL lacks %s:\n%s", want, sql)
		}
	}
	if len(change.Destructive) != 0 {
		t.Errorf("destructive = %v", change.Destructive)
	}
	if got := hexOf("legacy"); got != legacyBytes {
		t.Errorf("legacy body was converted: %s, was %s", got, legacyBytes)
	}
	if got := hexOf("modern"); got != modernBytes {
		t.Errorf("modern body changed: %s, was %s", got, modernBytes)
	}
	if got, want := collationsOf(t, cfg, "legacy"), "legacy=utf8mb4_0900_ai_ci body=latin1_swedish_ci"; got != want {
		t.Errorf("collations: %s, want %s", got, want)
	}
	if got, want := collationsOf(t, cfg, "modern"), "modern=latin1_swedish_ci body=utf8mb4_0900_ai_ci"; got != want {
		t.Errorf("collations: %s, want %s", got, want)
	}
	requireNoChanges(t, plan(t, dir))
}

// A state file written by 0.5, which records no table character sets and no column
// collations it wasn't declared with, plans no changes for the files this version's
// inspect writes, and the next apply records the character sets.
func TestMySQL_OlderStateFileMatchesTableCharsets(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE legacy (id int PRIMARY KEY, body varchar(100), modern varchar(50) COLLATE utf8mb4_0900_ai_ci) DEFAULT CHARSET=latin1"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	inspectInto(t, "mysql", cfg, []string{cfg["name"]}, dir)

	// What 0.5 recorded: its inspect wrote body's collation, which isn't the
	// database's, and nothing for the table or for modern.
	stateFile := filepath.Join(t.TempDir(), "state.json")
	old := `{"version": 3, "provider": "mysql", "tables": [{"Name": "legacy", "SchemaName": "public", "PrimaryKey": ["id"],
	  "Columns": [{"Name": "id", "Type": {"Generic": "integer"}, "NotNull": true, "PrimaryKey": true},
	    {"Name": "body", "Type": {"Generic": "varchar", "Parameters": ["100"]}, "Collation": "latin1_swedish_ci"},
	    {"Name": "modern", "Type": {"Generic": "varchar", "Parameters": ["50"]}}]}]}`
	if err := os.WriteFile(stateFile, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &planner.Planner{SchemaDir: dir, StateFile: stateFile}
	result, err := p.GeneratePlan()
	if err != nil {
		t.Fatal(err)
	}
	requireNoChanges(t, result)

	// An apply that changes something records them.
	main := filepath.Join(dir, "main.cadabra")
	withColumn := strings.Replace(readFile(t, main), `  column "modern" {`, "  column \"added\" {\n    type = integer\n  }\n  column \"modern\" {", 1)
	if err := os.WriteFile(main, []byte(withColumn), 0o644); err != nil {
		t.Fatal(err)
	}
	change, err := p.GeneratePlan()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ApplyPlan(change); err != nil {
		t.Fatal(err)
	}
	recorded := readFile(t, stateFile)
	for _, want := range []string{`"IntrospectedCollation": "latin1_swedish_ci"`, `"IntrospectedCollation": "utf8mb4_0900_ai_ci"`} {
		if !strings.Contains(recorded, want) {
			t.Errorf("state file lacks %s:\n%s", want, recorded)
		}
	}
	again, err := p.GeneratePlan()
	if err != nil {
		t.Fatal(err)
	}
	requireNoChanges(t, again)
}
