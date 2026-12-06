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

// serialPKSchema declares orders with an AUTO_INCREMENT (serial) id, keyed as given.
func serialPKSchema(tableAttrs, idAttrs, extra string) string {
	return `
table "orders" {
  ` + tableAttrs + `
  column "id" {
    type = serial
    ` + idAttrs + `
  }
  column "tenant_id" {
    type = integer
    not_null = true
  }
` + extra + `
}
`
}

// Changing the key of a table with a serial (AUTO_INCREMENT on MySQL) column: MySQL
// rejects any statement after which that column starts no key, so these changes must
// not be split into a separate DROP PRIMARY KEY and ADD PRIMARY KEY.
func testSerialPrimaryKeyChanges(t *testing.T, providerType string, cfg map[string]string) {
	dir := t.TempDir()
	idIndex := `  index "idx_orders_id" {
    columns = ["id"]
  }`
	steps := []struct {
		name, tableAttrs, idAttrs, extra string
		wantOps                          []schema.OperationType
	}{
		{"serial primary key", "", "primary_key = true", "", nil},
		{"composite key starting with id", `primary_key = ["id", "tenant_id"]`, "", "",
			[]schema.OperationType{schema.OpDropPrimaryKey, schema.OpAddPrimaryKey}},
		{"composite key with id second, and an index on id", `primary_key = ["tenant_id", "id"]`, "", idIndex,
			[]schema.OperationType{schema.OpDropPrimaryKey, schema.OpAddPrimaryKey, schema.OpAddIndex}},
		{"back to id alone, dropping the index", "", "primary_key = true", "",
			[]schema.OperationType{schema.OpDropPrimaryKey, schema.OpAddPrimaryKey, schema.OpDropIndex}},
		{"no primary key, id unique", "", "unique = true", "",
			[]schema.OperationType{schema.OpDropPrimaryKey, schema.OpAlterColumn}},
	}
	for _, step := range steps {
		writeProject(t, dir, providerType, cfg, serialPKSchema(step.tableAttrs, step.idAttrs, step.extra))
		result := applyAndConverge(t, dir)
		if step.wantOps != nil {
			requireOps(t, result, step.wantOps...)
		}
	}
}

func TestPostgres_SerialPrimaryKeyChanges(t *testing.T) {
	testSerialPrimaryKeyChanges(t, "postgres", newPostgresDB(t))
}

func TestMySQL_SerialPrimaryKeyChanges(t *testing.T) {
	testSerialPrimaryKeyChanges(t, "mysql", newMySQLDB(t))
}

// Adding a serial primary key column to an existing table.
func TestMySQL_AddSerialPrimaryKeyColumn(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "events" {
  column "name" {
    type = text
  }
}
`)
	applyAndConverge(t, dir)
	writeProject(t, dir, "mysql", cfg, `
table "events" {
  column "id" {
    type = bigserial
    primary_key = true
  }
  column "name" {
    type = text
  }
}
`)
	requireOps(t, applyAndConverge(t, dir), schema.OpAddColumn, schema.OpAddPrimaryKey)
}

// A key MySQL can't accept fails validation with a hint instead of failing on apply.
func TestMySQL_SerialNotFirstInAnyKeyIsRejected(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, serialPKSchema("", "primary_key = true", ""))
	applyAndConverge(t, dir)

	writeProject(t, dir, "mysql", cfg, serialPKSchema(`primary_key = ["tenant_id", "id"]`, "", ""))
	if err := planError(t, dir); !strings.Contains(err.Error(), "first column of a key") {
		t.Errorf("unexpected error: %v", err)
	}
	writeProject(t, dir, "mysql", cfg, serialPKSchema("", "", ""))
	if err := planError(t, dir); !strings.Contains(err.Error(), "first column of a key") {
		t.Errorf("unexpected error: %v", err)
	}
}

// Dropping the key a foreign key references must fail at plan time. On MySQL, apply
// used to get as far as dropping the foreign key and primary key before failing.
func testDropReferencedKeyIsRejected(t *testing.T, providerType string, cfg map[string]string) {
	dir := t.TempDir()
	writeProject(t, dir, providerType, cfg, pkSchema("primary_key = true", "", true))
	applyAndConverge(t, dir)

	writeProject(t, dir, providerType, cfg, pkSchema("", "", true))
	if err := planError(t, dir); !strings.Contains(err.Error(), "are not the primary key or a unique column or index") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestPostgres_DropReferencedKeyIsRejected(t *testing.T) {
	testDropReferencedKeyIsRejected(t, "postgres", newPostgresDB(t))
}

func TestMySQL_DropReferencedKeyIsRejected(t *testing.T) {
	testDropReferencedKeyIsRejected(t, "mysql", newMySQLDB(t))
}
