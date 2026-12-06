package planner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
	"github.com/abradb/cadabra/state"
)

func TestBuildSummary(t *testing.T) {
	ops := []schema.Operation{
		{Type: schema.OpCreateSchema, SchemaName: "app"},
		{Type: schema.OpCreateEnum},
		{Type: schema.OpAlterEnum},
		{Type: schema.OpDropEnum},
		{Type: schema.OpCreateTable, Table: "a"},
		{Type: schema.OpAddCheck, Table: "b", SchemaName: "public"},
		{Type: schema.OpDropCheck, Table: "b", SchemaName: "public"},
		{Type: schema.OpDropTable, Table: "c"},
	}
	got := buildSummary(ops)
	want := PlanSummary{
		SchemasToCreate: 1,
		TablesToCreate:  1, TablesToModify: 1, TablesToDestroy: 1,
		EnumsToCreate: 1, EnumsToModify: 1, EnumsToDestroy: 1,
	}
	if got != want {
		t.Errorf("summary = %+v, want %+v", got, want)
	}
}

// unreachableProject writes a project whose database refuses connections, with a state
// file from an earlier apply.
func unreachableProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Port 1 on localhost refuses connections.
	write("db.cadabra", `db "postgres" {
  host     = "127.0.0.1"
  port     = 1
  user     = "app"
  password = "hunter2"
  name     = "app"
  sslmode  = "disable"
}
`)
	write("schema.cadabra", `table "users" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "email" {
    type = text
  }
}
`)
	fs := &state.FileState{Path: filepath.Join(dir, ".dbstate", "state.json")}
	if err := fs.WriteState(&schema.Schema{Tables: []*schema.Table{{
		Name: "users", SchemaName: "public", PrimaryKey: []string{"id"},
		Columns: []*schema.Column{{Name: "id", Type: schema.ColumnType{Generic: "integer"}, NotNull: true, PrimaryKey: true}},
	}}}); err != nil {
		t.Fatal(err)
	}
	return dir
}

// An unreachable database is an error, even when a state file exists: planning against
// an old state file without being asked to could plan the wrong changes.
func TestGeneratePlan_UnreachableDatabaseFails(t *testing.T) {
	dir := unreachableProject(t)
	_, err := (&Planner{SchemaDir: dir}).GeneratePlan()
	if err == nil {
		t.Fatal("expected an error")
	}
	var connErr *ConnectError
	if !errors.As(err, &connErr) {
		t.Errorf("expected a ConnectError, got %T: %v", err, err)
	}
	for _, want := range []string{
		`could not connect to postgres database "app" on 127.0.0.1:1 as user "app" (sslmode disable)`,
		"Check that the database server is running",
		"--state-file-fallback",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error leaks the password: %v", err)
	}
}

func TestGeneratePlan_StateFileFallbackWhenAsked(t *testing.T) {
	dir := unreachableProject(t)
	result, err := (&Planner{SchemaDir: dir, StateFileFallback: true}).GeneratePlan()
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "Planning against the state file") {
		t.Errorf("warnings = %q", result.Warnings)
	}
	if len(result.Operations) != 1 || result.Operations[0].Type != schema.OpAddColumn {
		t.Errorf("expected only the email column to be added, got %+v", result.Operations)
	}
}

func TestCollectSchemaNames(t *testing.T) {
	s := &schema.Schema{Tables: []*schema.Table{{SchemaName: "public"}, {SchemaName: "billing"}, {SchemaName: "public"}, {SchemaName: "app"}}}
	if got := strings.Join(collectSchemaNames(s), ","); got != "app,billing,public" {
		t.Errorf("got %s, want sorted and without duplicates", got)
	}
	// An enum's schema is read too, so plan sees the enums that exist there.
	s.Enums = []*schema.Enum{{Name: "status", SchemaName: "types"}}
	if got := strings.Join(collectSchemaNames(s), ","); got != "app,billing,public,types" {
		t.Errorf("got %s, want the enum's schema too", got)
	}
	if got := collectSchemaNames(&schema.Schema{}); len(got) != 1 || got[0] != "public" {
		t.Errorf("empty schema: got %v", got)
	}
}

func TestSavePlanAndFormatJSON(t *testing.T) {
	ops := []schema.Operation{{Type: schema.OpDropTable, Table: "old", SchemaName: "public"}}
	plan := &Plan{Operations: ops, SQL: []string{`DROP TABLE IF EXISTS "old";`}, Summary: buildSummary(ops),
		Destructive: destructiveChanges(ops, ""), Transactional: true}

	path := filepath.Join(t.TempDir(), "plan.json")
	if err := SavePlan(plan, path); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := FormatJSON(plan, &out); err != nil {
		t.Fatal(err)
	}
	for _, doc := range []string{string(saved), out.String()} {
		for _, want := range []string{`"tables_to_destroy": 1`, `"transactional": true`, `"destructive": [`, `drops table \"old\" and all its rows`} {
			if !strings.Contains(doc, want) {
				t.Errorf("JSON lacks %s:\n%s", want, doc)
			}
		}
	}
}

func TestConstraintNameWarnings(t *testing.T) {
	tbl := &schema.Table{Name: "users"}
	unique := &schema.Column{Name: "email", Unique: true}
	ops := []schema.Operation{
		{Type: schema.OpDropPrimaryKey, Table: "users", TableDef: tbl},
		{Type: schema.OpAlterColumn, Table: "users", OldColumn: unique, NewColumn: &schema.Column{Name: "email"}},
	}
	got := strings.Join(constraintNameWarnings(ops, "postgres"), "\n")
	for _, want := range []string{`primary key of table "users" is not known`, `assumes the default name "users_pkey"`,
		`unique constraint on column "email" of table "users" is not known`, `"users_email_key"`} {
		if !strings.Contains(got, want) {
			t.Errorf("warnings lack %q:\n%s", want, got)
		}
	}
	// MySQL drops a primary key without its name.
	if got := constraintNameWarnings(ops, "mysql"); len(got) != 1 || !strings.Contains(got[0], `default name "email"`) {
		t.Errorf("mysql: %q", got)
	}
	// Known names need no warning.
	tbl.PrimaryKeyName, unique.UniqueName = "users_pk", "users_email_uq"
	if got := constraintNameWarnings(ops, "postgres"); len(got) != 0 {
		t.Errorf("unexpected warnings %q", got)
	}
}
