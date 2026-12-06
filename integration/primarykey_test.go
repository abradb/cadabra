//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

// pkSchema builds a users table whose primary key and unique columns vary, and a posts
// table whose foreign key references users.id when fk is set.
func pkSchema(idAttrs, refAttrs string, fk bool) string {
	s := `
table "users" {
  column "id" {
    type = integer
    not_null = true
` + idAttrs + `
  }
  column "ref" {
    type = "varchar(36)"
    not_null = true
` + refAttrs + `
  }
}

table "posts" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "user_id" {
    type = integer
  }
`
	if fk {
		s += `  foreign_key "fk_posts_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
  }
`
	}
	return s + "}\n"
}

func testPrimaryKeyChanges(t *testing.T, providerType string, cfg map[string]string) {
	dir := t.TempDir()
	steps := []struct {
		name    string
		schema  string
		wantOps []schema.OperationType
	}{
		{"no primary key", pkSchema("", "", false), nil},
		{"add a primary key and a foreign key to it",
			pkSchema("primary_key = true", "", true),
			[]schema.OperationType{schema.OpAddPrimaryKey, schema.OpAddForeignKey}},
		{"move the primary key while a foreign key references the old one",
			pkSchema("unique = true", "primary_key = true", true),
			[]schema.OperationType{schema.OpDropForeignKey, schema.OpDropPrimaryKey, schema.OpAddPrimaryKey, schema.OpAddForeignKey}},
		{"drop the primary key", pkSchema("unique = true", "", true),
			[]schema.OperationType{schema.OpDropPrimaryKey}},
	}
	for _, step := range steps {
		writeProject(t, dir, providerType, cfg, step.schema)
		result := applyAndConverge(t, dir)
		if step.wantOps != nil {
			requireOps(t, result, step.wantOps...)
		}
	}
}

func TestPostgres_PrimaryKeyChanges(t *testing.T) {
	testPrimaryKeyChanges(t, "postgres", newPostgresDB(t))
}

func TestMySQL_PrimaryKeyChanges(t *testing.T) {
	testPrimaryKeyChanges(t, "mysql", newMySQLDB(t))
}

// compositePKSchema declares a composite key through primary_key on the columns.
const compositePKSchema = `
table "memberships" {
  column "org_id" {
    type = integer
    primary_key = true
  }
  column "user_id" {
    type = integer
    primary_key = true
  }
}
`

func testCompositePrimaryKey(t *testing.T, providerType string, cfg map[string]string, schemaNames []string) {
	dir := t.TempDir()
	writeProject(t, dir, providerType, cfg, compositePKSchema)
	applyAndConverge(t, dir)

	inspected := inspectInto(t, providerType, cfg, schemaNames, t.TempDir())
	if got := strings.Join(inspected.Tables[0].PrimaryKey, ","); got != "org_id,user_id" {
		t.Errorf("primary key = %s, want org_id,user_id", got)
	}
}

func TestPostgres_CompositePrimaryKey(t *testing.T) {
	testCompositePrimaryKey(t, "postgres", newPostgresDB(t), []string{"public"})
}

func TestMySQL_CompositePrimaryKey(t *testing.T) {
	cfg := newMySQLDB(t)
	testCompositePrimaryKey(t, "mysql", cfg, []string{cfg["name"]})
}

// A composite key whose order differs from the column order must survive inspect.
const reorderedPKSchema = `
table "memberships" {
  primary_key = ["user_id", "org_id"]
  column "org_id" {
    type = integer
  }
  column "user_id" {
    type = integer
  }
}
`

func testReorderedPrimaryKey(t *testing.T, providerType string, cfg map[string]string, schemaNames []string) {
	dir := t.TempDir()
	writeProject(t, dir, providerType, cfg, reorderedPKSchema)
	applyAndConverge(t, dir)

	inspectDir := t.TempDir()
	inspected := inspectInto(t, providerType, cfg, schemaNames, inspectDir)
	if got := strings.Join(inspected.Tables[0].PrimaryKey, ","); got != "user_id,org_id" {
		t.Errorf("primary key = %s, want user_id,org_id", got)
	}
	requireNoChanges(t, plan(t, inspectDir))
}

func TestPostgres_ReorderedPrimaryKey(t *testing.T) {
	testReorderedPrimaryKey(t, "postgres", newPostgresDB(t), []string{"public"})
}

func TestMySQL_ReorderedPrimaryKey(t *testing.T) {
	cfg := newMySQLDB(t)
	testReorderedPrimaryKey(t, "mysql", cfg, []string{cfg["name"]})
}
