//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

// These tests change one column attribute at a time and require that applying the
// change and planning again shows no changes.

func pgColumnSchema(email, id, extra string) string {
	return `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
` + id + `
  }
  column "email" {
    type = text
` + email + `
  }
` + extra + `
}
`
}

func TestPostgres_ColumnChangesConverge(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()

	steps := []struct {
		name, email, id, extra string
	}{
		{"initial", "", "", ""},
		{"add unique, identity and a column with a comment", "unique = true", `generated = "always"`,
			`column "bio" {
    type = text
    comment = "About the user"
  }`},
		{"change identity mode", "unique = true", `generated = "by_default"`, ""},
		{"drop unique and identity, add a default", "", `default = "0"`, ""},
		{"replace the default with an identity", "", `generated = "always"`, ""},
	}
	for _, step := range steps {
		writeProject(t, dir, "postgres", cfg, pgColumnSchema(step.email, step.id, step.extra))
		result := applyAndConverge(t, dir)
		if step.name != "initial" && len(result.Operations) == 0 {
			t.Fatalf("%s: expected changes", step.name)
		}
	}

	inspected := inspectInto(t, "postgres", cfg, []string{"public"}, t.TempDir())
	requireInspected(t, inspected, inspectExpect{
		identities: map[string]string{"users.id": "always"},
	})
}

func TestPostgres_AddColumnWithComment(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgColumnSchema("", "", ""))
	applyAndConverge(t, dir)

	writeProject(t, dir, "postgres", cfg, pgColumnSchema("", "", `column "bio" {
    type = text
    comment = "About the user"
  }`))
	applyAndConverge(t, dir)

	inspected := inspectInto(t, "postgres", cfg, []string{"public"}, t.TempDir())
	requireInspected(t, inspected, inspectExpect{
		comments: map[string]string{"users.bio": "About the user"},
	})
}

func pgEnumSchema(values string) string {
	return `
enum "status" {
  values = [` + values + `]
}

table "items" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "status" {
    type = "enum.status"
  }
}
`
}

func TestPostgres_EnumChanges(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgEnumSchema(`"b", "d"`))
	applyAndConverge(t, dir)

	// New values before, between and after the existing ones keep the declared order.
	writeProject(t, dir, "postgres", cfg, pgEnumSchema(`"a", "b", "c", "d", "e"`))
	result := applyAndConverge(t, dir)
	requireOps(t, result, schema.OpAlterEnum)

	// Removing or reordering values can't be done in place, so plan must say so.
	for _, values := range []string{`"a", "b", "d", "e"`, `"b", "a", "c", "d", "e"`} {
		writeProject(t, dir, "postgres", cfg, pgEnumSchema(values))
		err := planError(t, dir)
		if !strings.Contains(err.Error(), `enum "status"`) || !strings.Contains(err.Error(), "can only add values") {
			t.Errorf("unexpected error for values %s: %v", values, err)
		}
	}
}

func mysqlColumnSchema(emailType, email string) string {
	return `
table "users" {
  column "id" {
    type = serial
    primary_key = true
  }
  column "email" {
    type = "` + emailType + `"
` + email + `
  }
}
`
}

func TestMySQL_ColumnChangesConverge(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()

	steps := []struct{ emailType, email string }{
		{"varchar(100)", ""},
		{"varchar(100)", "unique = true"},
		// A type change on a unique column must not add a second unique index.
		{"varchar(200)", "unique = true"},
		{"varchar(200)", `unique = true
    comment = "Login"`},
		{"varchar(200)", ""},
	}
	for _, step := range steps {
		writeProject(t, dir, "mysql", cfg, mysqlColumnSchema(step.emailType, step.email))
		applyAndConverge(t, dir)
	}

	inspected := inspectInto(t, "mysql", cfg, []string{cfg["name"]}, t.TempDir())
	for _, tbl := range inspected.Tables {
		if len(tbl.Indexes) != 0 {
			t.Errorf("table %s has leftover indexes: %+v", tbl.Name, tbl.Indexes[0])
		}
	}
}

func TestMySQL_UnsupportedFeaturesFailPlan(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()

	writeProject(t, dir, "mysql", cfg, `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
    generated = "always"
  }
}
`)
	if err := planError(t, dir); !strings.Contains(err.Error(), "by_default") {
		t.Errorf("identity: unexpected error: %v", err)
	}

	writeProject(t, dir, "mysql", cfg, `
enum "status" {
  values = ["a", "b"]
}

table "users" {
  column "id" {
    type = serial
    primary_key = true
  }
}
`)
	if err := planError(t, dir); !strings.Contains(err.Error(), "native(") {
		t.Errorf("enum block: unexpected error: %v", err)
	}
}

// Dropping an enum together with the table or column that uses it must drop the enum
// last, and moving a column onto or off an enum must work.
func TestPostgres_DropEnumWithItsUsers(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	const withEnum = `
enum "status" {
  values = ["a", "b"]
}

table "orders" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "status" {
    type = "enum.status"
  }
}

table "users" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "status" {
    type = "enum.status"
  }
  column "kind" {
    type = text
  }
}
`
	const withoutEnum = `
table "users" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "kind" {
    type = text
  }
}
`
	const movedOffEnum = `
enum "kind" {
  values = ["x", "y"]
}

table "users" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "status" {
    type = text
  }
  column "kind" {
    type = "enum.kind"
  }
}
`
	writeProject(t, dir, "postgres", cfg, withEnum)
	applyAndConverge(t, dir)

	// Drops table orders and column users.status, then the enum.
	writeProject(t, dir, "postgres", cfg, withoutEnum)
	requireOps(t, applyAndConverge(t, dir), schema.OpDropTable, schema.OpDropColumn, schema.OpDropEnum)

	writeProject(t, dir, "postgres", cfg, withEnum)
	applyAndConverge(t, dir)

	// Changes users.status off the enum and users.kind onto a new one, then drops the old enum.
	writeProject(t, dir, "postgres", cfg, movedOffEnum)
	requireOps(t, applyAndConverge(t, dir), schema.OpAlterColumn, schema.OpCreateEnum, schema.OpDropEnum)
}

// Generic types that MySQL stores as another type must not show up as changes.
func TestMySQL_TypeAliasesConverge(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "things" {
  column "id" {
    type = uuid
    primary_key = true
  }
  column "doc" {
    type = jsonb
  }
  column "at" {
    type = timestamptz
    default = "now()"
  }
  column "data" {
    type = bytea
  }
}
`)
	applyAndConverge(t, dir)
}

func TestMySQL_GeneratedByDefaultIsAutoIncrement(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "a" {
  column "id" {
    type = bigint
    primary_key = true
    generated = "by_default"
  }
}

table "b" {
  column "id" {
    type = native("bigint unsigned")
    primary_key = true
    generated = "by_default"
  }
}
`)
	applyAndConverge(t, dir)

	_, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
	if !strings.Contains(out, `type = native("bigint unsigned")`) || !strings.Contains(out, `generated = "by_default"`) {
		t.Errorf("unsigned AUTO_INCREMENT column was not inspected as generated:\n%s", out)
	}
}

// Check constraints that combine conditions or call functions must match the form the
// database reports, and survive inspect.
const checksHCL = `
table "users" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "email" {
    type = "varchar(255)"
  }
  column "age" {
    type = integer
  }
  check "age_range" {
    expr = "age > 0 AND age < 200"
  }
  check "email_lower" {
    expr = "lower(email) = email OR email IS NULL"
  }
}
`

func testChecksConverge(t *testing.T, providerType string, cfg, fresh map[string]string, schemaNames []string) {
	dir := t.TempDir()
	writeProject(t, dir, providerType, cfg, checksHCL)
	applyAndConverge(t, dir)
	_, out := inspectRoundTrip(t, providerType, cfg, fresh, schemaNames)
	if !strings.Contains(out, "lower(email) = email") {
		t.Errorf("check expression mangled by inspect:\n%s", out)
	}
}

func TestPostgres_ChecksConverge(t *testing.T) {
	testChecksConverge(t, "postgres", newPostgresDB(t), newPostgresDB(t), []string{"public"})
}

func TestMySQL_ChecksConverge(t *testing.T) {
	cfg := newMySQLDB(t)
	testChecksConverge(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
}

// plan validates the schema before connecting, naming the file and line.
func TestPostgres_PlanValidatesSchema(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
table "posts" {
  column "user_id" {
    type = integer
  }
  foreign_key "fk_posts_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
    on_delete   = "explode"
  }
}
`)
	err := planError(t, dir)
	for _, want := range []string{
		`schema.cadabra:2: table "posts": foreign key "fk_posts_user": on_delete = "explode"`,
		`schema.cadabra:2: table "posts": foreign key "fk_posts_user" references table "users", which is not declared`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
}

// MySQL rejects an AUTO_INCREMENT column that starts no key; plan says so first.
func TestMySQL_GeneratedByDefaultOutsideAKeyIsRejected(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "events" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "seq" {
    type = bigint
    generated = "by_default"
  }
}
`)
	if err := planError(t, dir); !strings.Contains(err.Error(), `column "seq" is AUTO_INCREMENT`) {
		t.Errorf("unexpected error: %v", err)
	}
}
