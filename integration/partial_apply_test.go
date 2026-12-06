//go:build integration

package integration

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/abradb/cadabra/planner"
)

const partialV1 = `
table "items" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "code" {
    type = "varchar(20)"
  }
}
`

// The second statement fails: the rows already have duplicate codes.
const partialV2 = `
table "items" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "code" {
    type = "varchar(20)"
  }
  column "note" {
    type = text
  }
  index "uq_items_code" {
    columns = ["code"]
    unique  = true
  }
}
`

func applyExpectingError(t *testing.T, dir string) (*planner.Plan, *planner.ApplyError) {
	t.Helper()
	result := plan(t, dir)
	if len(result.SQL) != 2 {
		t.Fatalf("expected 2 statements, got:\n%s", strings.Join(result.SQL, "\n"))
	}
	err := (&planner.Planner{SchemaDir: dir}).ApplyPlan(result)
	var applyErr *planner.ApplyError
	if !errors.As(err, &applyErr) {
		t.Fatalf("expected an ApplyError, got %v", err)
	}
	return result, applyErr
}

// MySQL can't roll back DDL, so apply runs one statement at a time and reports which
// statements stayed applied when a later one fails.
func TestMySQL_PartialApplyReportsAppliedStatements(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, partialV1)
	applyAndConverge(t, dir)

	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec("INSERT INTO items (id, code) VALUES (1, 'x'), (2, 'x')"); err != nil {
		t.Fatal(err)
	}

	writeProject(t, dir, "mysql", cfg, partialV2)
	result, applyErr := applyExpectingError(t, dir)
	if result.Transactional {
		t.Error("a MySQL plan must not be marked transactional")
	}
	if len(planner.ApplyWarnings(result)) == 0 {
		t.Error("expected a warning before applying on MySQL")
	}
	if applyErr.Failed != 1 || len(applyErr.Applied()) != 1 || !strings.Contains(applyErr.Applied()[0], "ADD COLUMN `note`") {
		t.Fatalf("failed = %d, applied = %q\n%v", applyErr.Failed, applyErr.Applied(), applyErr)
	}
	if !strings.Contains(applyErr.Error(), "Applied (1 of 2)") {
		t.Errorf("message:\n%v", applyErr)
	}

	// The column is there; only the index is left to do.
	again := plan(t, dir)
	if len(again.SQL) != 1 || !strings.Contains(again.SQL[0], "uq_items_code") {
		t.Fatalf("expected only the index to be left, got:\n%s", strings.Join(again.SQL, "\n"))
	}

	if _, err := db.Exec("UPDATE items SET code = 'y' WHERE id = 2"); err != nil {
		t.Fatal(err)
	}
	applyAndConverge(t, dir)
}

// PostgreSQL runs the plan in one transaction, so the failure changes nothing.
func TestPostgres_FailedApplyRollsBack(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, partialV1)
	applyAndConverge(t, dir)

	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), "INSERT INTO items (id, code) VALUES (1, 'x'), (2, 'x')"); err != nil {
		t.Fatal(err)
	}

	writeProject(t, dir, "postgres", cfg, partialV2)
	result, applyErr := applyExpectingError(t, dir)
	if !result.Transactional || len(planner.ApplyWarnings(result)) != 0 {
		t.Error("a PostgreSQL plan is transactional and needs no warning")
	}
	if applyErr.Failed != 1 || len(applyErr.Applied()) != 0 || !strings.Contains(applyErr.Error(), "rolled back") {
		t.Fatalf("failed = %d, applied = %q\n%v", applyErr.Failed, applyErr.Applied(), applyErr)
	}
	if again := plan(t, dir); len(again.SQL) != 2 {
		t.Fatalf("expected both statements to be left, got:\n%s", strings.Join(again.SQL, "\n"))
	}
}

// --verbose logs the database and each statement as it runs. TestConnectionSummary
// checks that the password is left out.
func TestPostgres_VerboseLogsStatements(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, partialV1)

	var log strings.Builder
	p := &planner.Planner{SchemaDir: dir, Log: &log}
	result, err := p.GeneratePlan()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ApplyPlan(result); err != nil {
		t.Fatal(err)
	}
	out := log.String()
	for _, want := range []string{"Connecting to postgres database", "Reading schemas: public", "Running statement 1 of 1:\n  CREATE TABLE"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}
