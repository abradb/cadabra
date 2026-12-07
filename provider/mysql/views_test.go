package mysql

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestGenerateSQL_Views(t *testing.T) {
	v := &schema.View{Name: "we`ird", SchemaName: "public", Definition: "select 1 AS x"}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropView, SchemaName: "public", View: v},
		{Type: schema.OpCreateView, SchemaName: "public", View: v},
		{Type: schema.OpReplaceView, SchemaName: "analytics", View: v},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"DROP VIEW IF EXISTS `we``ird`;",
		"CREATE VIEW `we``ird` AS\nselect 1 AS x;",
		"CREATE OR REPLACE VIEW `analytics`.`we``ird` AS\nselect 1 AS x;",
	}
	if strings.Join(stmts, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(stmts, "\n"), strings.Join(want, "\n"))
	}
	if _, err := GenerateSQL([]schema.Operation{{Type: schema.OpCreateView, View: &schema.View{Name: "m", Materialized: true}}}); err == nil {
		t.Error("a materialized view should be refused")
	}
}

func TestCleanViewDefinition(t *testing.T) {
	reserved := map[string]bool{"ORDER": true}
	got := cleanViewDefinition("select `app`.`users`.`id` AS `id`,`app`.`users`.`order` AS `order`,`other`.`t`.`My Col` AS `x`,"+
		"_utf8mb4'it\\'s' AS `q` from (`app`.`users` join `other`.`t`) where (`app`.`a`.`id` = 1)", "app", reserved)
	want := "select users.id AS id,users.`order` AS `order`,other.t.`My Col` AS x,'it''s' AS q from (users join other.t) where (a.id = 1)"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A replaced view keeps its definer and SQL SECURITY unless it declares another; a new
// view gets only what it declares.
func TestGenerateSQL_ViewSecurity(t *testing.T) {
	old := &schema.View{Name: "v", Definer: "o'brien@%", SQLSecurity: "invoker"}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpReplaceView, View: &schema.View{Name: "v", Definition: "select 1 AS x"}, OldView: old},
		{Type: schema.OpReplaceView, View: &schema.View{Name: "v", Definition: "select 1 AS x", SQLSecurity: "definer"}, OldView: old},
		{Type: schema.OpCreateView, View: &schema.View{Name: "n", Definition: "select 1 AS x", SQLSecurity: "invoker"}},
		{Type: schema.OpCreateView, View: &schema.View{Name: "m", Definition: "select 1 AS x"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"CREATE OR REPLACE DEFINER = 'o''brien'@'%' SQL SECURITY INVOKER VIEW `v` AS\nselect 1 AS x;",
		"CREATE OR REPLACE DEFINER = 'o''brien'@'%' SQL SECURITY DEFINER VIEW `v` AS\nselect 1 AS x;",
		"CREATE SQL SECURITY INVOKER VIEW `n` AS\nselect 1 AS x;",
		"CREATE VIEW `m` AS\nselect 1 AS x;",
	}
	if strings.Join(stmts, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(stmts, "\n"), strings.Join(want, "\n"))
	}
	if _, err := GenerateSQL([]schema.Operation{{Type: schema.OpReplaceView, View: &schema.View{Name: "v"},
		OldView: &schema.View{Definer: "nobody"}}}); err == nil {
		t.Error("a definer that isn't user@host should be refused")
	}
}
