//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

const seqSchema = `
sequence "order_number" {
  start     = 1000
  max_value = 999999
}

sequence "countdown" {
  type      = integer
  increment = -1
  cache     = 5
  cycle     = true
}

sequence "ticket" {
  schema   = "app"
  owned_by = "tickets.number"
}

table "orders" {
  column "id" {
    type        = serial
    primary_key = true
  }
  column "public_id" {
    type      = bigint
    generated = "always"
  }
  column "number" {
    type    = bigint
    default = "nextval('order_number')"
  }
}

table "tickets" {
  schema = "app"
  column "number" {
    type = bigint
  }
}
`

func TestPostgres_Sequences(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, seqSchema)
	first := applyAndConverge(t, dir)
	requireOps(t, first, schema.OpCreateSequence)

	// The serial and identity columns' sequences aren't read as sequences.
	s := introspect(t, "postgres", cfg, []string{"public", "app"})
	var names []string
	for _, seq := range s.Sequences {
		names = append(names, seq.Label())
	}
	if strings.Join(names, ",") != "countdown,order_number,app.ticket" {
		t.Errorf("sequences = %v", names)
	}
	_, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public", "app"})
	if !strings.Contains(out, `owned_by = "tickets.number"`) || !strings.Contains(out, `default = "nextval('order_number')"`) {
		t.Errorf("inspect output:\n%s", out)
	}

	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	nextval := func() int64 {
		var n int64
		if err := conn.QueryRow(context.Background(), "SELECT nextval('order_number')").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	nextval()
	if n := nextval(); n != 1001 {
		t.Fatalf("nextval = %d", n)
	}

	// New settings keep the current value, with a warning.
	writeProject(t, dir, "postgres", cfg, strings.Replace(seqSchema, "  start     = 1000\n  max_value = 999999",
		"  start     = 5000\n  increment = 10\n  max_value = 9999999", 1))
	change := applyAndConverge(t, dir)
	if len(change.Operations) != 1 || change.Operations[0].Type != schema.OpAlterSequence {
		t.Errorf("ops:\n%s", describeOps(change.Operations))
	}
	if w := strings.Join(change.Warnings, "\n"); !strings.Contains(w, `sequence "order_number" changes how it numbers, but keeps its current value`) {
		t.Errorf("warnings = %q", change.Warnings)
	}
	if strings.Contains(strings.Join(change.SQL, "\n"), "RESTART") {
		t.Errorf("SQL restarts the sequence:\n%s", strings.Join(change.SQL, "\n"))
	}
	if n := nextval(); n != 1011 {
		t.Errorf("after the change nextval = %d, want 1011", n)
	}

	// An owner can be removed and added again; dropping a sequence is flagged.
	writeProject(t, dir, "postgres", cfg, strings.Replace(strings.Replace(seqSchema, `  owned_by = "tickets.number"`, "", 1),
		`sequence "countdown" {
  type      = integer
  increment = -1
  cache     = 5
  cycle     = true
}`, "", 1))
	drop := applyAndConverge(t, dir)
	if d := strings.Join(drop.Destructive, "\n"); !strings.Contains(d, `drops sequence "countdown" and its current value`) {
		t.Errorf("destructive = %q", drop.Destructive)
	}
	writeProject(t, dir, "postgres", cfg, seqSchema)
	applyAndConverge(t, dir)

	// A sequence the files don't declare is dropped only in a schema where they declare
	// one: app declares ticket, so app.extra is dropped; reports has none.
	pgExec(t, cfg, "CREATE SEQUENCE app.extra")
	pgExec(t, cfg, "CREATE SCHEMA reports; CREATE SEQUENCE reports.kept")
	result := plan(t, dir)
	if len(result.Operations) != 1 || result.Operations[0].Type != schema.OpDropSequence || result.Operations[0].Sequence.Name != "extra" {
		t.Errorf("ops:\n%s", describeOps(result.Operations))
	}
}

func TestMySQL_SequencesRejected(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
sequence "n" {}
`)
	if err := planError(t, dir).Error(); !strings.Contains(err, `sequence "n": MySQL has no sequences. Use an AUTO_INCREMENT column`) {
		t.Errorf("error:\n%s", err)
	}
}

// A serial column's sequence that another column's default reads too is a sequence of
// its own: inspect writes it, with both defaults, and the output applies to an empty
// database and plans no changes. A file declaring the first column serial, as 0.6
// inspect wrote it, still matches.
func TestPostgres_SharedSerialSequence(t *testing.T) {
	cfg := newPostgresDB(t)
	pgExec(t, cfg, `CREATE TABLE a (id serial PRIMARY KEY);
		CREATE TABLE b (id integer NOT NULL DEFAULT nextval('a_id_seq'))`)
	_, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
	for _, want := range []string{`sequence "a_id_seq"`, `owned_by = "a.id"`, `default = "nextval('a_id_seq')"`} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect output lacks %s:\n%s", want, out)
		}
	}
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
table "a" {
  column "id" {
    type        = serial
    primary_key = true
  }
}

table "b" {
  column "id" {
    type        = serial
  }
}
`)
	requireNoChanges(t, plan(t, dir))
}
