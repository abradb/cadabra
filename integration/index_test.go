//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

const pgPartialIndexSQL = `
CREATE TABLE users (
  id         integer PRIMARY KEY,
  email      varchar(255) NOT NULL,
  status     varchar(20) NOT NULL,
  deleted_at timestamp
);
CREATE UNIQUE INDEX idx_users_active_email ON users (email) WHERE deleted_at IS NULL;
CREATE INDEX idx_users_live ON users (status, email) WHERE status <> 'archived' AND deleted_at IS NULL;
`

func TestPostgres_PartialIndexes(t *testing.T) {
	cfg := newPostgresDB(t)
	pgExec(t, cfg, pgPartialIndexSQL)

	_, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
	for _, want := range []string{
		`where = "deleted_at IS NULL"`,
		`where = "status <> 'archived' AND deleted_at IS NULL"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect output is missing %s:\n%s", want, out)
		}
	}

	// Changing the predicate recreates the index.
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
table "users" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "email" {
    type = "varchar(255)"
    not_null = true
  }
  column "status" {
    type = "varchar(20)"
    not_null = true
  }
  column "deleted_at" {
    type = timestamp
  }
  index "idx_users_active_email" {
    columns = ["email"]
    unique  = true
    where   = "deleted_at IS NULL AND status = 'active'"
  }
  index "idx_users_live" {
    columns = ["status", "email"]
    where   = "status <> 'archived' AND deleted_at IS NULL"
  }
}
`)
	requireOps(t, applyAndConverge(t, dir), schema.OpDropIndex, schema.OpAddIndex)
}
