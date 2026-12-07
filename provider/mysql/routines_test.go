package mysql

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestGenerateSQL_Routines(t *testing.T) {
	old := &schema.Function{Name: "f", SchemaName: "app", Returns: "int", Body: "RETURN 1", Definer: "o'k@%",
		Security: "invoker", Comment: "it's"}
	f := &schema.Function{Name: "f`x", SchemaName: "app", Returns: "decimal(10,2)", Deterministic: true, DataAccess: "no sql",
		Args: []schema.FunctionArg{{Name: "a", Type: "int"}}, Body: "BEGIN\n  RETURN a; -- done\nEND -- end"}
	p := &schema.Function{Name: "p", SchemaName: "public", Procedure: true, Security: "definer",
		Args: []schema.FunctionArg{{Name: "a", Type: "int"}, {Name: "b", Type: "text", Mode: "out"}}, Body: "SET b = 'x'"}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropFunction, Function: old, Rebuild: true},
		{Type: schema.OpCreateFunction, Function: f, OldFunction: old, Rebuild: true},
		{Type: schema.OpCreateFunction, Function: p},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"DROP FUNCTION IF EXISTS `app`.`f`;",
		"CREATE DEFINER = 'o''k'@'%' FUNCTION `app`.`f``x`(`a` int) RETURNS decimal(10,2)\nDETERMINISTIC\nNO SQL\n" +
			"SQL SECURITY INVOKER\nCOMMENT 'it''s'\nBEGIN\n  RETURN a; -- done\nEND -- end\n;",
		"CREATE PROCEDURE `p`(IN `a` int, OUT `b` text)\nSQL SECURITY DEFINER\nSET b = 'x';",
	}
	if got := strings.Join(stmts, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
	if _, err := GenerateSQL([]schema.Operation{{Type: schema.OpReplaceFunction, Function: f}}); err == nil {
		t.Error("MySQL can't replace a routine in place")
	}
}

func TestGenerateSQL_Triggers(t *testing.T) {
	old := &schema.Trigger{Name: "t", Timing: "before", Events: []string{"insert"}, Body: "SET NEW.a = 1", Definer: "app@%"}
	trig := &schema.Trigger{Name: "t`x", Timing: "before", Events: []string{"insert"}, Body: "BEGIN\n  SET NEW.a = 'it''s'; # done\nEND"}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpReplaceTrigger, SchemaName: "app", Table: "users", Trigger: trig, OldTrigger: old},
		{Type: schema.OpCreateTrigger, SchemaName: "public", Table: "users", Trigger: old},
		{Type: schema.OpDropTrigger, SchemaName: "public", Table: "users", Trigger: old},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"DROP TRIGGER IF EXISTS `app`.`t``x`;",
		"CREATE DEFINER = 'app'@'%' TRIGGER `app`.`t``x` BEFORE INSERT ON `app`.`users` FOR EACH ROW\nBEGIN\n  SET NEW.a = 'it''s'; # done\nEND;",
		"CREATE TRIGGER `t` BEFORE INSERT ON `users` FOR EACH ROW\nSET NEW.a = 1;",
		"DROP TRIGGER IF EXISTS `t`;",
	}
	if got := strings.Join(stmts, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}
