//go:build integration

package integration

import (
	"strings"
	"testing"
)

const pgEnumSchemasHCL = `
enum "status" {
  values = ["active", "gone"]
}

enum "status" {
  schema = "app"
  values = ["on", "off"]
}

enum "level" {
  schema = "app"
  values = ["low", "high"]
}

table "users" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "status" {
    type    = "enum.status"
    default = "'active'"
  }
  column "level" {
    type = "enum.app.level"
  }
  column "app_status" {
    type = "enum.app.status"
  }
}

table "events" {
  schema = "app"
  column "id" {
    type        = integer
    primary_key = true
  }
  column "status" {
    type    = "enum.status"
    default = "'on'"
  }
  column "public_status" {
    type = "enum.public.status"
  }
  column "level" {
    type     = "enum.level"
    not_null = true
    default  = "'low'"
  }
}
`

// Enums of a schema other than public can be used from tables in any schema. The
// generated SQL qualifies their types, so it doesn't depend on the search_path, and
// inspect writes them back as enum references.
func TestPostgres_EnumsInAnotherSchema(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgEnumSchemasHCL)
	first := applyAndConverge(t, dir)
	sql := strings.Join(first.SQL, "\n")
	for _, want := range []string{
		`CREATE TYPE "app"."level" AS ENUM ('low', 'high');`,
		`"level" "app"."level"`,
		`"app_status" "app"."status"`,
		`"status" "app"."status" DEFAULT 'on'`,
		`"public_status" "status"`,
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("SQL lacks %s:\n%s", want, sql)
		}
	}

	_, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public", "app"})
	// enum.level finds app's level from any schema; status needs the schema from the
	// schema whose status it isn't.
	for _, want := range []string{`type = "enum.level"`, `type = "enum.public.status"`, `type = "enum.app.status"`} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect output lacks %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, "native(") {
		t.Errorf("enums should not be written as native types:\n%s", out)
	}

	// Earlier versions of inspect wrote an enum of another schema as a native type,
	// which still matches.
	writeProject(t, dir, "postgres", cfg, strings.Replace(pgEnumSchemasHCL,
		`type = "enum.app.level"`, `type = native("app.level")`, 1))
	requireNoChanges(t, plan(t, dir))

	// Changing a column to the other schema's enum of the same name is a type change.
	writeProject(t, dir, "postgres", cfg, strings.Replace(pgEnumSchemasHCL,
		`type = "enum.app.status"`, `type = "enum.public.status"`, 1))
	change := applyAndConverge(t, dir)
	if got := strings.Join(change.SQL, "\n"); !strings.Contains(got, `ALTER COLUMN "app_status" TYPE "status"`) {
		t.Errorf("expected a type change to public's status:\n%s", got)
	}
}
