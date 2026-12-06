//go:build integration

package integration

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/abradb/cadabra/planner"
	"github.com/abradb/cadabra/schema"
)

// On PostgreSQL, plan renders declared check expressions and index predicates that
// differ from the stored ones on a temporary table. Declared expressions are raw SQL,
// so one written to break out of its clause, or to make the server work, must not get
// further than a warning and a planned change.

const renderTargetSQL = `
CREATE TABLE other (x integer);
CREATE TABLE payments (
  a integer,
  CONSTRAINT c CHECK (a > 0)
);
CREATE INDEX idx_payments_a ON payments (a) WHERE a > 0;
`

func renderTargetHCL(expr, where string) string {
	return `
table "other" {
  column "x" {
    type = integer
  }
}

table "payments" {
  column "a" {
    type = integer
  }
  index "idx_payments_a" {
    columns = ["a"]
    where   = "` + where + `"
  }
  check "c" {
    expr = "` + expr + `"
  }
}
`
}

// planWithWarnings plans dir and returns the plan and its formatted output.
func planWithWarnings(t *testing.T, dir string) (*planner.Plan, string) {
	t.Helper()
	result := plan(t, dir)
	var out bytes.Buffer
	planner.FormatPlan(result, &out)
	return result, out.String()
}

func TestPostgres_RenderRefusesClauseBreakout(t *testing.T) {
	cfg := newPostgresDB(t)
	pgExec(t, cfg, renderTargetSQL)

	for _, expr := range []string{
		`a > 0), ADD COLUMN secret text, INHERIT public.other, ADD CONSTRAINT zz CHECK (true`,
		`a > 0), ADD CONSTRAINT zz2 CHECK (pg_sleep(3) IS NULL`,
	} {
		dir := t.TempDir()
		writeProject(t, dir, "postgres", cfg, renderTargetHCL(expr, "a > 0"))

		start := time.Now()
		result, out := planWithWarnings(t, dir)
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Errorf("plan took %s", elapsed)
		}
		requireOps(t, result, schema.OpDropCheck, schema.OpAddCheck)
		if !strings.Contains(out, "Warning:") || !strings.Contains(out, expr) {
			t.Errorf("expected a warning and the declared expression in the plan:\n%s", out)
		}
	}

	// Nothing reached the real tables.
	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	var columns, parents int
	if err := conn.QueryRow(context.Background(), `SELECT
		  (SELECT count(*) FROM pg_attribute WHERE attrelid = 'payments'::regclass AND attnum > 0 AND NOT attisdropped),
		  (SELECT count(*) FROM pg_inherits WHERE inhrelid = 'payments'::regclass OR inhparent = 'other'::regclass)`).
		Scan(&columns, &parents); err != nil {
		t.Fatal(err)
	}
	if columns != 1 || parents != 0 {
		t.Errorf("payments has %d columns and %d inheritance links, want 1 and 0", columns, parents)
	}
}

// PostgreSQL evaluates the constant parts of an expression when it stores it. One that
// makes the server work is stopped by a timeout and reported, and plan doesn't hang.
func TestPostgres_RenderTimesOut(t *testing.T) {
	cfg := newPostgresDB(t)
	pgExec(t, cfg, renderTargetSQL+`
CREATE FUNCTION cadabra_slow() RETURNS integer IMMUTABLE LANGUAGE plpgsql AS
  'BEGIN PERFORM pg_sleep(30); RETURN 1; END';
`)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, renderTargetHCL("a > 0 OR cadabra_slow() = 1", "a > 0"))

	start := time.Now()
	result, out := planWithWarnings(t, dir)
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Errorf("plan took %s", elapsed)
	}
	requireOps(t, result, schema.OpDropCheck, schema.OpAddCheck)
	if !strings.Contains(out, "Warning:") || !strings.Contains(out, "statement timeout") {
		t.Errorf("expected a warning about the timeout:\n%s", out)
	}
}
