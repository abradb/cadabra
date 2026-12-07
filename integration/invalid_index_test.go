//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

// A unique index built CONCURRENTLY by hand on rows with duplicates, as lint suggests,
// fails and leaves an INVALID index. plan doesn't take it for the declared index: it
// warns, naming it, and builds it again, which fails and changes nothing while the
// duplicates are there, and works once they are gone. An INVALID index the files don't
// declare is dropped. inspect warns about it.
func TestPostgres_InvalidIndexRebuilt(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	base := `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" { type = text }
  column "nick" { type = text }
}
`
	writeProject(t, dir, "postgres", cfg, base)
	apply(t, dir, plan(t, dir))

	ctx := context.Background()
	conn := pgConnect(t, cfg)
	defer conn.Close(ctx)
	for _, stmt := range []string{
		`INSERT INTO users VALUES (1, 'a@b.c', 'x'), (2, 'a@b.c', 'x')`,
		`CREATE UNIQUE INDEX CONCURRENTLY "idx_users_email" ON "public"."users" ("email")`,
		`CREATE UNIQUE INDEX CONCURRENTLY "idx_users_nick_ccnew" ON "public"."users" ("nick")`,
	} {
		if _, err := conn.Exec(ctx, stmt); err == nil && strings.Contains(stmt, "CONCURRENTLY") {
			t.Fatalf("%s should fail on the duplicates", stmt)
		}
	}

	inspected := introspect(t, "postgres", cfg, []string{"public"})
	if w := strings.Join(inspected.Warnings, "\n"); !strings.Contains(w, `index "idx_users_email" on table "users" is INVALID`) {
		t.Errorf("inspect should warn about the INVALID index:\n%s", w)
	}

	writeProject(t, dir, "postgres", cfg, strings.Replace(base, `column "nick" { type = text }`, `column "nick" { type = text }
  index "idx_users_email" {
    columns = ["email"]
    unique  = true
  }`, 1))
	change := plan(t, dir)
	requireOps(t, change, schema.OpDropIndex, schema.OpAddIndex)
	warnings := strings.Join(change.Warnings, "\n")
	for _, want := range []string{`index "idx_users_email" of table "users" is INVALID`, "builds it again",
		`index "idx_users_nick_ccnew" of table "users" is INVALID`, "as your files don't declare it"} {
		if !strings.Contains(warnings, want) {
			t.Errorf("warnings lack %q:\n%s", want, warnings)
		}
	}

	// The duplicates make the apply fail, and it changes nothing.
	if err := plannerFor(dir).ApplyPlan(change); err == nil || !strings.Contains(err.Error(), "could not create unique index") {
		t.Fatalf("apply should fail on the duplicates: %v", err)
	}
	var invalid int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_index WHERE indrelid = 'public.users'::regclass AND NOT indisvalid`).Scan(&invalid); err != nil || invalid != 2 {
		t.Fatalf("the failed apply should leave both INVALID indexes: %d, %v", invalid, err)
	}

	if _, err := conn.Exec(ctx, `DELETE FROM users WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	apply(t, dir, plan(t, dir))
	requireNoChanges(t, plan(t, dir))
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_index WHERE indrelid = 'public.users'::regclass AND NOT indisvalid`).Scan(&invalid); err != nil || invalid != 0 {
		t.Errorf("INVALID indexes left: %d, %v", invalid, err)
	}
}
