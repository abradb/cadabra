package postgres

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestGenerateSQL_Views(t *testing.T) {
	v := &schema.View{Name: `we"ird`, SchemaName: "app", Definition: "SELECT 1 AS x -- one"}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropView, SchemaName: "app", View: v},
		{Type: schema.OpCreateView, SchemaName: "app", View: v},
		{Type: schema.OpReplaceView, SchemaName: "app", View: v},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`DROP VIEW IF EXISTS "app"."we""ird";`,
		"CREATE VIEW \"app\".\"we\"\"ird\" AS\nSELECT 1 AS x -- one;",
		"CREATE OR REPLACE VIEW \"app\".\"we\"\"ird\" AS\nSELECT 1 AS x -- one;",
	}
	if strings.Join(stmts, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(stmts, "\n"), strings.Join(want, "\n"))
	}
}
