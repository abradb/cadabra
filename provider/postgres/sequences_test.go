package postgres

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func i64(n int64) *int64 { return &n }

func TestGenerateSQL_Sequences(t *testing.T) {
	created := &schema.Sequence{Name: "n", SchemaName: "app", Type: "integer", Start: i64(100), Cycle: true, OwnedBy: "t.c"}
	old := &schema.Sequence{Name: "m", SchemaName: "public", Start: i64(1), OwnedBy: "t.a"}
	new := &schema.Sequence{Name: "m", SchemaName: "public", Start: i64(1), Increment: i64(5), MaxValue: i64(1000), OwnedBy: "u.b"}
	ownerOnly := &schema.Sequence{Name: "o", SchemaName: "public", OwnedBy: "t.x"}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpCreateSequence, SchemaName: "app", Sequence: created},
		{Type: schema.OpAlterSequence, SchemaName: "public", Sequence: new, OldSequence: old},
		{Type: schema.OpAlterSequence, SchemaName: "public", Sequence: ownerOnly, OldSequence: &schema.Sequence{Name: "o"}},
		{Type: schema.OpDropSequence, SchemaName: "public", Sequence: &schema.Sequence{Name: `we"ird`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`CREATE SEQUENCE "app"."n" AS integer START WITH 100 CYCLE;`,
		`ALTER SEQUENCE "m" INCREMENT BY 5 MAXVALUE 1000 OWNED BY NONE;`,
		`DROP SEQUENCE IF EXISTS "we""ird";`,
		`ALTER SEQUENCE "app"."n" OWNED BY "app"."t"."c";`,
		`ALTER SEQUENCE "m" OWNED BY "u"."b";`,
		`ALTER SEQUENCE "o" OWNED BY "t"."x";`,
	}
	if strings.Join(stmts, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(stmts, "\n"), strings.Join(want, "\n"))
	}
	// A type change states the new bounds.
	stmts, _ = GenerateSQL([]schema.Operation{{Type: schema.OpAlterSequence, Sequence: &schema.Sequence{Name: "s", Type: "integer"},
		OldSequence: &schema.Sequence{Name: "s"}}})
	if stmts[0] != `ALTER SEQUENCE "s" AS integer MINVALUE 1 MAXVALUE 2147483647;` {
		t.Errorf("got %s", stmts[0])
	}
}

func TestGenerateSQL_SequenceTypeIsChecked(t *testing.T) {
	_, err := GenerateSQL([]schema.Operation{{Type: schema.OpCreateSequence,
		Sequence: &schema.Sequence{Name: "s", Type: "bigint; DROP TABLE users"}}})
	if err == nil {
		t.Error("an unknown type is written into the statement and must be refused")
	}
}
