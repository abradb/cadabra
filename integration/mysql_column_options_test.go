//go:build integration

package integration

import (
	"strings"
	"testing"
)

func mysqlColumnOptionsHCL(onUpdate, legacyCharset string) string {
	return `
table "docs" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "updated_at" {
    type      = timestamp
    default   = "CURRENT_TIMESTAMP"
` + onUpdate + `
  }
  column "precise" {
    type      = native("datetime(3)")
    default   = "CURRENT_TIMESTAMP(3)"
    on_update = "current_timestamp(3)"
  }
  column "name" {
    type      = "varchar(50)"
    collation = "utf8mb4_bin"
  }
  column "legacy" {
    type    = "varchar(50)"
    charset = "` + legacyCharset + `"
  }
  column "code" {
    type    = "char(3)"
    charset = "utf8"
  }
  column "body" {
    type = text
  }
}
`
}

// ON UPDATE CURRENT_TIMESTAMP and column character sets and collations are created,
// read back and changed.
func TestMySQL_OnUpdateAndCollations(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, mysqlColumnOptionsHCL(`    on_update = "CURRENT_TIMESTAMP"`, "latin1"))
	first := applyAndConverge(t, dir)
	sql := strings.Join(first.SQL, "\n")
	for _, want := range []string{
		"`updated_at` TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP",
		"`precise` datetime(3) DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)",
		"`name` VARCHAR(50) COLLATE `utf8mb4_bin`",
		"`legacy` VARCHAR(50) CHARACTER SET `latin1`",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("SQL lacks %s:\n%s", want, sql)
		}
	}

	_, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
	for _, want := range []string{`on_update = "CURRENT_TIMESTAMP"`, `on_update = "CURRENT_TIMESTAMP(3)"`,
		`collation = "utf8mb4_bin"`, `collation = "latin1_swedish_ci"`, `collation = "utf8mb3_general_ci"`} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect output lacks %s:\n%s", want, out)
		}
	}
	if strings.Count(out, "collation =") != 3 {
		t.Errorf("only the columns whose collation isn't the database's should have one:\n%s", out)
	}

	// Leaving on_update out leaves it alone.
	writeProject(t, dir, "mysql", cfg, mysqlColumnOptionsHCL("", "latin1"))
	requireNoChanges(t, plan(t, dir))

	// on_update = "none" removes it, and both that and a new character set are flagged.
	writeProject(t, dir, "mysql", cfg, mysqlColumnOptionsHCL(`    on_update = "none"`, "utf8mb4"))
	change := applyAndConverge(t, dir)
	if d := strings.Join(change.Destructive, "\n"); len(change.Destructive) != 2 ||
		!strings.Contains(d, `character set of column "legacy"`) || !strings.Contains(d, `removes ON UPDATE CURRENT_TIMESTAMP from column "updated_at"`) {
		t.Errorf("destructive = %v", change.Destructive)
	}
	if sql := strings.Join(change.SQL, "\n"); !strings.Contains(sql, "MODIFY COLUMN `updated_at` TIMESTAMP DEFAULT CURRENT_TIMESTAMP;") {
		t.Errorf("SQL:\n%s", sql)
	}
}

// A table whose default character set isn't the database's has columns in it. Those
// columns declare none, and plan no changes.
func TestMySQL_TableCharsetNeedsNoDeclaration(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	if _, err := db.Exec("CREATE TABLE notes (id int PRIMARY KEY, body varchar(100), tag varchar(10) COLLATE latin1_bin) DEFAULT CHARSET=latin1"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "notes" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "body" {
    type = "varchar(100)"
  }
  column "tag" {
    type      = "varchar(10)"
    collation = "latin1_bin"
  }
}
`)
	requireNoChanges(t, plan(t, dir))
}

func TestPostgres_RejectsMySQLColumnOptions(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
table "docs" {
  column "updated_at" {
    type      = timestamp
    on_update = "CURRENT_TIMESTAMP"
  }
  column "name" {
    type      = text
    collation = "C"
  }
}
`)
	err := planError(t, dir).Error()
	for _, want := range []string{"on_update is MySQL's ON UPDATE CURRENT_TIMESTAMP, which PostgreSQL doesn't have",
		"collation is supported only on MySQL"} {
		if !strings.Contains(err, want) {
			t.Errorf("error lacks %q:\n%s", want, err)
		}
	}
}
