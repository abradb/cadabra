//go:build integration

package integration

import (
	"fmt"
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
		if !strings.Contains(out, unaligned(want)) {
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

const pgUnmanagedIndexSQL = `
CREATE TABLE users (
  id    integer PRIMARY KEY,
  email text NOT NULL,
  org   integer,
  team  integer,
  doc   jsonb,
  CONSTRAINT users_org_team_key UNIQUE (org, team)
);
CREATE INDEX idx_users_lower_email ON users (lower(email));
CREATE INDEX idx_users_doc ON users USING gin (doc);
CREATE INDEX idx_users_org_incl ON users (org) INCLUDE (email);
CREATE INDEX idx_users_team_desc ON users (team DESC);
CREATE INDEX idx_users_email_pattern ON users (email text_pattern_ops);
CREATE INDEX idx_users_email ON users (email);
`

const pgUnmanagedIndexHCL = `
table "users" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "email" {
    type = text
    not_null = true
  }
  column "org" {
    type = integer
  }
  column "team" {
    type = integer
  }
  column "doc" {
    type = jsonb
  }
%s
}
`

func TestPostgres_IndexesCadabraCannotRepresent(t *testing.T) {
	cfg := newPostgresDB(t)
	pgExec(t, cfg, pgUnmanagedIndexSQL)

	inspected, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
	if len(inspected.Warnings) != 5 {
		t.Errorf("expected 5 warnings, got %d:\n%s", len(inspected.Warnings), strings.Join(inspected.Warnings, "\n"))
	}
	for _, name := range []string{"idx_users_lower_email", "idx_users_doc", "idx_users_org_incl", "idx_users_team_desc", "idx_users_email_pattern"} {
		if strings.Contains(out, name) {
			t.Errorf("inspect wrote %s, which it can't represent:\n%s", name, out)
		}
	}
	for _, name := range []string{"users_org_team_key", "idx_users_email"} {
		if !strings.Contains(out, name) {
			t.Errorf("inspect lost %s:\n%s", name, out)
		}
	}

	// A schema without any of these indexes drops only the ones cadabra manages: the
	// plain index and the UNIQUE constraint.
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, fmt.Sprintf(pgUnmanagedIndexHCL, ""))
	result := applyAndConverge(t, dir)
	if got := describeOps(result.Operations); strings.Count(got, "DropIndex") != 2 ||
		!strings.Contains(got, "users_org_team_key") || !strings.Contains(got, "idx_users_email\n") {
		t.Errorf("expected to drop only idx_users_email and users_org_team_key, got:\n%s", got)
	}
	again := inspectInto(t, "postgres", cfg, []string{"public"}, t.TempDir())
	if len(again.Warnings) != 5 {
		t.Errorf("the unmanaged indexes should still exist, got warnings:\n%s", strings.Join(again.Warnings, "\n"))
	}

	// Declaring an index under the name of an unmanaged one is an error, not a
	// CREATE INDEX that fails on apply.
	writeProject(t, dir, "postgres", cfg, fmt.Sprintf(pgUnmanagedIndexHCL, `  index "idx_users_lower_email" {
    columns = ["email"]
  }`))
	if err := planError(t, dir); !strings.Contains(err.Error(), "indexes an expression") {
		t.Errorf("unexpected error: %v", err)
	}
}

var mysqlUnmanagedIndexSQL = []string{
	`CREATE TABLE users (
	   id    int PRIMARY KEY,
	   email varchar(255) NOT NULL,
	   bio   text,
	   score int,
	   INDEX idx_users_lower_email ((lower(email))),
	   INDEX idx_users_bio_prefix (bio(20)),
	   FULLTEXT INDEX idx_users_bio_ft (bio),
	   INDEX idx_users_score_desc (score DESC),
	   INDEX idx_users_email (email)
	 )`,
}

func TestMySQL_IndexesCadabraCannotRepresent(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	for _, stmt := range mysqlUnmanagedIndexSQL {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	db.Close()

	inspected, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
	if len(inspected.Warnings) != 4 {
		t.Errorf("expected 4 warnings, got %d:\n%s", len(inspected.Warnings), strings.Join(inspected.Warnings, "\n"))
	}
	if !strings.Contains(out, "idx_users_email") || strings.Contains(out, "idx_users_bio") {
		t.Errorf("unexpected indexes in inspect output:\n%s", out)
	}
}

// On MySQL a unique index named after its only column is what unique = true on the
// column creates, and inspect reports it that way. Declaring it as an index must not
// show up as a change.
func TestMySQL_UniqueIndexNamedAfterItsColumn(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "users" {
  column "id" {
    type = serial
    primary_key = true
  }
  column "email" {
    type = "varchar(255)"
  }
  index "email" {
    columns = ["email"]
    unique  = true
  }
}
`)
	applyAndConverge(t, dir)
}
