//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestPostgres_Extensions(t *testing.T) {
	cfg := newPostgresDB(t)
	conn := pgConnect(t, cfg)
	defer conn.Close(context.Background())
	var older, newer string
	if err := conn.QueryRow(context.Background(), `SELECT min(version), max(version) FROM pg_available_extension_versions
		WHERE name = 'hstore' AND version IN ('1.7', '1.8')`).Scan(&older, &newer); err != nil || older == newer {
		t.Skipf("hstore 1.7 and 1.8 are not both available: %v", err)
	}

	extensions := func(hstore string, more string) string {
		return `
extension "citext" {}

extension "uuid-ossp" {
  schema = "ext"
}

extension "hstore" {
  version = "` + hstore + `"
}
` + more
	}
	const users = `
table "users" {
  column "email" {
    type = native("citext")
  }
}
`
	earth := `
extension "cube" {}

extension "earthdistance" {}
`
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, extensions(older, earth)+users)
	first := applyAndConverge(t, dir)
	requireOps(t, first, schema.OpCreateSchema, schema.OpCreateExtension)
	for i, op := range first.Operations {
		if op.Type == schema.OpCreateTable && i > 0 && first.Operations[i-1].Type != schema.OpCreateExtension {
			t.Errorf("the table is created before the extensions:\n%s", describeOps(first.Operations))
		}
	}

	_, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
	if !strings.Contains(out, `extension "uuid-ossp"`) || strings.Contains(out, "plpgsql") {
		t.Errorf("inspect output:\n%s", out)
	}

	// A new version updates it in place.
	writeProject(t, dir, "postgres", cfg, extensions(newer, earth)+users)
	update := applyAndConverge(t, dir)
	if len(update.Operations) != 1 || !strings.Contains(strings.Join(update.SQL, "\n"), `ALTER EXTENSION "hstore" UPDATE TO '`+newer+`'`) {
		t.Errorf("ops:\n%s\nSQL:\n%s", describeOps(update.Operations), strings.Join(update.SQL, "\n"))
	}

	// Dropping an extension another needs drops that one first; both are flagged.
	writeProject(t, dir, "postgres", cfg, extensions(newer, "")+users)
	drop := applyAndConverge(t, dir)
	if sql := strings.Join(drop.SQL, "\n"); strings.Index(sql, `"earthdistance"`) > strings.Index(sql, `"cube"`) || strings.Contains(sql, "CASCADE") {
		t.Errorf("SQL:\n%s", sql)
	}
	if len(drop.Destructive) != 2 {
		t.Errorf("destructive = %q", drop.Destructive)
	}

	// An extension a column uses can't be dropped while the column stays.
	noCitext := strings.Replace(extensions(newer, ""), `extension "citext" {}`, "", 1)
	writeProject(t, dir, "postgres", cfg, noCitext+users)
	if err := planError(t, dir).Error(); !strings.Contains(err, `extension "citext" is dropped, but these use it: column email of table users`) ||
		!strings.Contains(err, "never drops an extension with CASCADE") {
		t.Errorf("error:\n%s", err)
	}
	// Dropped with the table that uses it, it can. (Files that declare no tables leave
	// the tables alone, so another one is declared.)
	writeProject(t, dir, "postgres", cfg, noCitext+`
table "other" {
  column "id" {
    type = integer
  }
}
`)
	requireOps(t, applyAndConverge(t, dir), schema.OpDropTable, schema.OpDropExtension)
}

func TestMySQL_ExtensionsRejected(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `extension "pgcrypto" {}`)
	if err := planError(t, dir).Error(); !strings.Contains(err, `extension "pgcrypto": MySQL has no extensions`) {
		t.Errorf("error:\n%s", err)
	}
}
