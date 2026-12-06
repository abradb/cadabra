//go:build integration

package integration

import (
	"strings"
	"testing"
)

func parentKeySchema(parentKey string) string {
	return `
table "parents" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "code" {
    type     = "varchar(20)"
    not_null = true
` + parentKey + `
}

table "children" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "parent_code" {
    type = "varchar(20)"
  }
  foreign_key "fk_children_parent" {
    columns     = ["parent_code"]
    references  = "parents"
    ref_columns = ["code"]
  }
}
`
}

// Replacing the unique key another table's foreign key references drops that foreign
// key first and adds it back afterwards, as for a primary key.
func testReplaceReferencedUniqueKey(t *testing.T, providerType string, cfg map[string]string) {
	dir := t.TempDir()
	steps := []struct{ name, key string }{
		{"unique column", "    unique = true\n  }"},
		{"unique index", "  }\n  index \"uq_parents_code\" {\n    columns = [\"code\"]\n    unique  = true\n  }"},
		{"renamed unique index", "  }\n  index \"uq_code\" {\n    columns = [\"code\"]\n    unique  = true\n  }"},
		{"unique column again", "    unique = true\n  }"},
	}
	for i, step := range steps {
		writeProject(t, dir, providerType, cfg, parentKeySchema(step.key))
		result := plan(t, dir)
		if i > 0 && !strings.Contains(strings.Join(result.SQL, "\n"), "fk_children_parent") {
			t.Errorf("%s: expected the foreign key to be rebuilt:\n%s", step.name, strings.Join(result.SQL, "\n"))
		}
		apply(t, dir, result)
		requireNoChanges(t, plan(t, dir))
	}
}

func TestPostgres_ReplaceReferencedUniqueKey(t *testing.T) {
	testReplaceReferencedUniqueKey(t, "postgres", newPostgresDB(t))
}

func TestMySQL_ReplaceReferencedUniqueKey(t *testing.T) {
	testReplaceReferencedUniqueKey(t, "mysql", newMySQLDB(t))
}
