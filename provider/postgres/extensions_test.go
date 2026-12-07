package postgres

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestGenerateSQL_Extensions(t *testing.T) {
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpCreateExtension, Extension: &schema.Extension{Name: "uuid-ossp", SchemaName: `e"x`, Version: "1.1'"}},
		{Type: schema.OpCreateExtension, Extension: &schema.Extension{Name: "citext"}},
		{Type: schema.OpAlterExtension, Extension: &schema.Extension{Name: "hstore", Version: "1.8", SchemaName: "ext"},
			OldExtension: &schema.Extension{Name: "hstore", Version: "1.7", SchemaName: "public"}},
		{Type: schema.OpDropExtension, Extension: &schema.Extension{Name: "cube"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`CREATE EXTENSION IF NOT EXISTS "uuid-ossp" SCHEMA "e""x" VERSION '1.1''';`,
		`CREATE EXTENSION IF NOT EXISTS "citext";`,
		`ALTER EXTENSION "hstore" UPDATE TO '1.8';`,
		`ALTER EXTENSION "hstore" SET SCHEMA "ext";`,
		`DROP EXTENSION IF EXISTS "cube";`,
	}
	if strings.Join(stmts, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(stmts, "\n"), strings.Join(want, "\n"))
	}
}
