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

func TestGenerateSQL_MaterializedViews(t *testing.T) {
	m := &schema.View{Name: "m", SchemaName: "public", Definition: "SELECT a FROM t", Materialized: true,
		Indexes: []*schema.Index{{Name: "m_a", Columns: []string{"a"}, Unique: true}}}
	empty := &schema.View{Name: "e", SchemaName: "public", Definition: "SELECT a FROM t", Materialized: true, WithNoData: true}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropView, View: m},
		{Type: schema.OpCreateView, View: m},
		{Type: schema.OpCreateView, View: empty},
		{Type: schema.OpAddIndex, View: m, Table: "m", Index: &schema.Index{Name: "m_b", Columns: []string{"b"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`DROP MATERIALIZED VIEW IF EXISTS "m";`,
		"CREATE MATERIALIZED VIEW \"m\" AS\nSELECT a FROM t\nWITH DATA;",
		`CREATE UNIQUE INDEX "m_a" ON "m" ("a");`,
		"CREATE MATERIALIZED VIEW \"e\" AS\nSELECT a FROM t\nWITH NO DATA;",
		`CREATE INDEX "m_b" ON "m" ("b");`,
	}
	if strings.Join(stmts, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(stmts, "\n"), strings.Join(want, "\n"))
	}
	if _, err := GenerateSQL([]schema.Operation{{Type: schema.OpReplaceView, View: m}}); err == nil {
		t.Error("a materialized view can't be replaced in place")
	}
}
