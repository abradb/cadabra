//go:build integration

package integration

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// On MySQL, a schema other than "public" is another database on the same server. plan
// and apply manage tables in both, and inspect reads every database it is given.
func TestMySQL_TablesInAnotherDatabase(t *testing.T) {
	cfg := newMySQLDB(t)
	other := newMySQLDB(t)["name"]
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, fmt.Sprintf(`
table "users" {
  column "id" {
    type        = integer
    primary_key = true
  }
}

table "events" {
  schema = %[1]q
  column "id" {
    type        = integer
    primary_key = true
  }
  column "user_id" {
    type = integer
  }
  column "parent_id" {
    type = integer
  }
  index "idx_events_user" {
    columns = ["user_id"]
  }
  foreign_key "fk_events_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_schema  = "public"
    ref_columns = ["id"]
  }
  foreign_key "fk_events_parent" {
    columns     = ["parent_id"]
    references  = "events"
    ref_columns = ["id"]
  }
}
`, other))
	first := applyAndConverge(t, dir)
	if !strings.Contains(strings.Join(first.SQL, "\n"), fmt.Sprintf("CREATE TABLE `%s`.`events`", other)) {
		t.Errorf("events should be created in database %s:\n%s", other, strings.Join(first.SQL, "\n"))
	}

	// inspect reads both databases, and its output plans no changes.
	inspectDir := t.TempDir()
	inspected := inspectInto(t, "mysql", cfg, []string{"public", other}, inspectDir)
	if len(inspected.Tables) != 2 {
		t.Fatalf("inspect read %d tables, want 2", len(inspected.Tables))
	}
	if result := plan(t, inspectDir); len(result.Operations) > 0 {
		t.Fatalf("expected no changes, got:\n%s\n%s", describeOps(result.Operations),
			readFile(t, filepath.Join(inspectDir, "main.cadabra")))
	}
}
