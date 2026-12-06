//go:build integration

package integration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/schema"
)

// A schema converted from pg_dump output plans no changes against the database the
// dump came from, and applied to an empty database, converges.
func TestPostgres_ConvertPgDump(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "lang", "testdata", "pg_dump.sql"))
	if err != nil {
		t.Fatal(err)
	}

	// Load the dump, without psql's meta-commands and session settings (the dump is
	// from PostgreSQL 19, whose settings older versions don't all have).
	cfg := newPostgresDB(t)
	var dump []string
	for _, line := range strings.Split(string(src), "\n") {
		if !strings.HasPrefix(line, `\`) && !strings.HasPrefix(line, "SET ") {
			dump = append(dump, line)
		}
	}
	conn := pgConnect(t, cfg)
	if _, err := conn.PgConn().Exec(context.Background(), strings.Join(dump, "\n")).ReadAll(); err != nil {
		t.Fatalf("loading the dump: %v", err)
	}
	conn.Close(context.Background())

	converted, err := lang.ParseSQL(string(src))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := lang.WriteSchema(converted, &out); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, out.String())
	if result := plan(t, dir); len(result.Operations) > 0 {
		t.Fatalf("expected no changes against the dumped database, got:\n%s\nSQL:\n%s\nconverted:\n%s",
			describeOps(result.Operations), strings.Join(result.SQL, "\n"), out.String())
	}

	// The fresh database has no billing schema: apply creates it.
	fresh := newPostgresDB(t)
	freshDir := t.TempDir()
	writeProject(t, freshDir, "postgres", fresh, out.String())
	requireOps(t, applyAndConverge(t, freshDir), schema.OpCreateSchema)
}
