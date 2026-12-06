//go:build integration

package integration

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"

	"github.com/abradb/cadabra/lang"
	mysqlprovider "github.com/abradb/cadabra/provider/mysql"
	"github.com/abradb/cadabra/schema"
)

// A schema converted from mysqldump output validates, plans no changes against the
// database the dump came from, and applied to an empty database, converges.
func TestMySQL_ConvertMysqldump(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "lang", "testdata", "mysqldump.sql"))
	if err != nil {
		t.Fatal(err)
	}

	// Load the dump as the mysql client would: it is a script of many statements.
	cfg := newMySQLDB(t)
	mc, err := mysqlprovider.BuildConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mc.MultiStatements = true
	connector, err := mysql.NewConnector(mc)
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(connector)
	if _, err := db.Exec(string(src)); err != nil {
		t.Fatalf("loading the dump: %v", err)
	}
	db.Close()

	converted, err := lang.ParseSQL(string(src))
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(converted.Warnings, "\n"); !strings.Contains(w, "ft_customers_name") || len(converted.Warnings) != 1 {
		t.Errorf("expected one warning, about the FULLTEXT index, got:\n%s", w)
	}
	var out strings.Builder
	if err := lang.WriteSchema(converted, &out); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, out.String())
	parsed, err := lang.ParseDir(dir)
	if err != nil {
		t.Fatalf("converted output does not parse: %v\n%s", err, out.String())
	}
	if err := schema.Validate(parsed); err != nil {
		t.Fatalf("converted output does not validate: %v\n%s", err, out.String())
	}
	if result := plan(t, dir); len(result.Operations) > 0 {
		t.Fatalf("expected no changes against the dumped database, got:\n%s\nSQL:\n%s\nconverted:\n%s",
			describeOps(result.Operations), strings.Join(result.SQL, "\n"), out.String())
	}

	fresh := newMySQLDB(t)
	freshDir := t.TempDir()
	writeProject(t, freshDir, "mysql", fresh, out.String())
	applyAndConverge(t, freshDir)

	// The fresh database's tables match the dumped ones.
	first := schemaText(t, introspect(t, "mysql", cfg, []string{cfg["name"]}))
	second := schemaText(t, introspect(t, "mysql", fresh, []string{fresh["name"]}))
	if first != second {
		t.Errorf("the database built from the converted dump differs from the dumped one.\ndumped:\n%s\nbuilt:\n%s", first, second)
	}
}
