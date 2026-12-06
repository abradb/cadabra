//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func mysqlFKIndexSchema(indexes string) string {
	return `
table "users" {
  column "id" {
    type = integer
    primary_key = true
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
  column "created_at" {
    type = timestamp
  }
` + indexes + `
  foreign_key "fk_posts_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
  }
}
`
}

// MySQL uses a declared index for a foreign key. Dropping it while the key stays must
// work, and leave MySQL's own index for the key, which isn't reported.
func TestMySQL_DropIndexUsedByForeignKey(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()

	steps := []struct {
		indexes   string
		wantDrop  bool
		wantIndex []string // indexes on posts afterwards, besides PRIMARY
	}{
		{`  index "idx_posts_user" {
    columns = ["user_id"]
  }`, false, []string{"idx_posts_user"}},
		// The key keeps working through an index MySQL creates for it.
		{"", true, []string{"fk_posts_user"}},
		// MySQL drops the index it created for a key once another index can serve it.
		{`  index "idx_posts_user_created" {
    columns = ["user_id", "created_at"]
  }`, false, []string{"idx_posts_user_created"}},
		{"", true, []string{"fk_posts_user"}},
		{`  index "idx_posts_user_created" {
    columns = ["user_id", "created_at"]
  }`, false, []string{"idx_posts_user_created"}},
	}
	for i, step := range steps {
		writeProject(t, dir, "mysql", cfg, mysqlFKIndexSchema(step.indexes))
		result := applyAndConverge(t, dir)
		if step.wantDrop {
			requireOps(t, result, schema.OpDropIndex)
		}
		if got := mysqlIndexNames(t, cfg, "posts"); strings.Join(got, ",") != strings.Join(step.wantIndex, ",") {
			t.Errorf("step %d: indexes on posts = %v, want %v", i, got, step.wantIndex)
		}
	}
}

// Replacing the index a foreign key uses with another that covers it must not leave a
// redundant index behind: the key is added back after the new index exists.
func TestMySQL_ReplaceIndexUsedByForeignKey(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, mysqlFKIndexSchema(`  index "idx_old" {
    columns = ["user_id", "created_at"]
  }`))
	applyAndConverge(t, dir)

	writeProject(t, dir, "mysql", cfg, mysqlFKIndexSchema(`  index "idx_new" {
    columns = ["user_id"]
  }`))
	requireOps(t, applyAndConverge(t, dir), schema.OpDropIndex, schema.OpAddIndex)
	if got := mysqlIndexNames(t, cfg, "posts"); strings.Join(got, ",") != "idx_new" {
		t.Errorf("indexes on posts = %v, want [idx_new]", got)
	}
}

func mysqlIndexNames(t *testing.T, cfg map[string]string, table string) []string {
	t.Helper()
	db := mysqlOpen(t, cfg)
	defer db.Close()
	rows, err := db.Query(`SELECT DISTINCT INDEX_NAME FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND INDEX_NAME <> 'PRIMARY' ORDER BY INDEX_NAME`, cfg["name"], table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	return names
}

// The same for a composite primary key whose first column has a foreign key.
func TestMySQL_DropPrimaryKeyUsedByForeignKey(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	hcl := func(pk string) string {
		return `
table "orgs" {
  column "id" {
    type = integer
    primary_key = true
  }
}

table "members" {
  ` + pk + `
  column "org_id" {
    type = integer
  }
  column "user_id" {
    type = integer
  }
  foreign_key "fk_members_org" {
    columns     = ["org_id"]
    references  = "orgs"
    ref_columns = ["id"]
  }
}
`
	}
	writeProject(t, dir, "mysql", cfg, hcl(`primary_key = ["org_id", "user_id"]`))
	applyAndConverge(t, dir)
	writeProject(t, dir, "mysql", cfg, hcl(`primary_key = ["user_id", "org_id"]`))
	requireOps(t, applyAndConverge(t, dir), schema.OpDropPrimaryKey)
}
