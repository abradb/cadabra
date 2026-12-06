//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

// Schema files written for, or by inspect of, cadabra 0.4.0 don't declare MySQL's
// on_update, charset and collation, and wrote computed columns as plain columns and
// enums of another schema as native types with defaults like 'low'.level. Against an
// unchanged database they plan no changes, except that a computed column declared as a
// plain one is flagged, with a warning.

func TestMySQL_UpgradeFromOlderSchemaFiles(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	for _, stmt := range []string{
		`CREATE TABLE legacy (
		   id int NOT NULL PRIMARY KEY,
		   updated_at timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
		   precise datetime(3) DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP(3),
		   name varchar(50) COLLATE latin1_bin,
		   body varchar(100),
		   modern varchar(50) COLLATE utf8mb4_0900_ai_ci
		 ) DEFAULT CHARSET=latin1`,
		`CREATE TABLE modern (
		   id int NOT NULL PRIMARY KEY,
		   old varchar(50) CHARACTER SET latin1,
		   exact varchar(20) COLLATE utf8mb4_bin
		 ) DEFAULT CHARSET=utf8mb4`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	const older = `
table "legacy" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "updated_at" {
    type     = timestamp
    not_null = true
    default  = "now()"
  }
  column "precise" {
    type = native("datetime(3)")
  }
  column "name" {
    type = "varchar(50)"
  }
  column "body" {
    type = "varchar(100)"
  }
  column "modern" {
    type = "varchar(50)"
  }
COMPUTED
}

table "modern" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "old" {
    type = "varchar(50)"
  }
  column "exact" {
    type = "varchar(20)"
  }
}
`
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, strings.Replace(older, "COMPUTED", "", 1))
	requireNoChanges(t, plan(t, dir))

	// A change for another reason keeps ON UPDATE and the collation.
	writeProject(t, dir, "mysql", cfg, strings.Replace(strings.Replace(older, "COMPUTED", "", 1),
		`type = "varchar(50)"
  }
  column "body"`, `type = "varchar(60)"
  }
  column "body"`, 1))
	apply(t, dir, plan(t, dir))
	var extra, collation string
	if err := db.QueryRow(`SELECT (SELECT EXTRA FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'legacy' AND COLUMN_NAME = 'updated_at'),
		(SELECT COLLATION_NAME FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'legacy' AND COLUMN_NAME = 'name')`).Scan(&extra, &collation); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(extra, "on update CURRENT_TIMESTAMP") || collation != "latin1_bin" {
		t.Errorf("after an unrelated change: EXTRA %q, collation %q", extra, collation)
	}

	// Computed columns written as plain ones are flagged.
	for _, stmt := range []string{
		"ALTER TABLE legacy ADD COLUMN total int AS (id * 2) STORED, ADD COLUMN next_id int AS (id + 1) VIRTUAL",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	writeProject(t, dir, "mysql", cfg, strings.Replace(strings.Replace(older, `type = "varchar(50)"
  }
  column "body"`, `type = "varchar(60)"
  }
  column "body"`, 1), "COMPUTED", `
  column "total" {
    type = integer
  }
  column "next_id" {
    type = integer
  }`, 1))
	result := plan(t, dir)
	d := strings.Join(result.Destructive, "\n")
	if len(result.Destructive) != 2 || !strings.Contains(d, `makes column "total" of table "legacy" stop being computed`) ||
		!strings.Contains(d, `drops virtual computed column "next_id"`) {
		t.Errorf("destructive = %v\nops:\n%s", result.Destructive, describeOps(result.Operations))
	}
	if w := strings.Join(result.Warnings, "\n"); strings.Count(w, "run cadabra inspect again") != 2 {
		t.Errorf("warnings = %s", w)
	}
}

func TestPostgres_UpgradeFromOlderSchemaFiles(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
enum "level" {
  schema = "app"
  values = ["low", "high"]
}

table "items" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "level" {
    type    = "enum.app.level"
    default = "'low'"
  }
  column "price" {
    type = integer
  }
  column "total" {
    type     = integer
    computed = "price * 2"
    stored   = true
  }
}
`)
	applyAndConverge(t, dir)

	// As cadabra 0.4.0 inspect wrote it.
	const older = `
enum "level" {
  schema = "app"
  values = ["low", "high"]
}

table "items" {
  column "id" {
    type        = integer
    primary_key = true
    not_null    = true
  }
  column "level" {
    type    = native("app.level")
    default = "'low'.level"
  }
  column "price" {
    type = integer
  }
TOTAL
}
`
	writeProject(t, dir, "postgres", cfg, strings.Replace(older, "TOTAL", "", 1))
	result := plan(t, dir)
	// Without total, the only change is dropping it.
	if len(result.Operations) != 1 || result.Operations[0].Type != schema.OpDropColumn {
		t.Errorf("expected only total to be dropped, got:\n%s\nSQL:\n%s", describeOps(result.Operations), strings.Join(result.SQL, "\n"))
	}

	writeProject(t, dir, "postgres", cfg, strings.Replace(older, "TOTAL", `
  column "total" {
    type = integer
  }`, 1))
	result = plan(t, dir)
	if len(result.Operations) != 1 || len(result.Destructive) != 1 || !strings.Contains(result.Destructive[0], "stop being computed") {
		t.Errorf("expected total to be flagged as no longer computed, got:\n%s\ndestructive: %v", describeOps(result.Operations), result.Destructive)
	}
	if w := strings.Join(result.Warnings, "\n"); !strings.Contains(w, "run cadabra inspect again") {
		t.Errorf("warnings = %s", w)
	}
}
