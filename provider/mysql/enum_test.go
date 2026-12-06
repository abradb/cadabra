package mysql

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func enumSchema() *schema.Schema {
	return &schema.Schema{
		Database: schema.DatabaseConfig{Type: "mysql", Config: map[string]string{"name": "app"}},
		Enums: []*schema.Enum{
			{Name: "status", SchemaName: "public", Values: []string{"Active", "it's", `back\slash`}},
			{Name: "unused", SchemaName: "public", Values: []string{"x"}},
		},
		Tables: []*schema.Table{{Name: "users", SchemaName: "public", Columns: []*schema.Column{
			{Name: "status", Type: schema.ColumnType{Generic: "enum.status"}},
			{Name: "previous", Type: schema.ColumnType{Generic: "enum.status"}},
		}}},
	}
}

func TestNormalizeSchema_InlinesEnums(t *testing.T) {
	s := enumSchema()
	NormalizeSchema(s)
	if len(s.Enums) != 0 {
		t.Errorf("enum blocks should be removed, got %+v", s.Enums)
	}
	want := `enum('Active','it''s','back\\slash')`
	for _, c := range s.Tables[0].Columns {
		if c.Type.Native == nil || *c.Type.Native != want {
			t.Errorf("column %s type = %s, want native %s", c.Name, c.Type.String(), want)
		}
	}

	stmts, err := GenerateSQL([]schema.Operation{{Type: schema.OpCreateTable, Table: "users", SchemaName: "public", TableDef: s.Tables[0]}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stmts[0], "`status` "+want) {
		t.Errorf("CREATE TABLE lacks the ENUM type:\n%s", stmts[0])
	}
}

// What MySQL reports compares equal to the declared enum, including the case of values.
func TestInlineEnum_ComparesWithIntrospected(t *testing.T) {
	s := enumSchema()
	NormalizeSchema(s)
	declared := s.Tables[0].Columns[0].Type
	if reported := ReverseMapType(`enum('Active','it''s','back\\slash')`); !declared.Equal(reported) {
		t.Errorf("declared %s should equal reported %s", declared.String(), reported.String())
	}
	if other := ReverseMapType(`enum('active','it''s','back\\slash')`); declared.Equal(other) {
		t.Error("a change in the case of a value must be a change")
	}
}

func TestLiftEnums(t *testing.T) {
	s := enumSchema()
	NormalizeSchema(s)
	s.Tables = append(s.Tables, &schema.Table{Name: "orders", SchemaName: "public", Columns: []*schema.Column{
		{Name: "status", Type: ReverseMapType("enum('a','b')")},
		{Name: "size", Type: ReverseMapType("ENUM('s', 'm')")}, // not as MySQL reports it: left native
	}})
	LiftEnums(s)

	if len(s.Enums) != 2 {
		t.Fatalf("enums = %+v", s.Enums)
	}
	if s.Enums[0].Name != "status" || strings.Join(s.Enums[0].Values, "|") != `Active|it's|back\slash` {
		t.Errorf("first enum = %+v", s.Enums[0])
	}
	if s.Enums[1].Name != "orders_status" {
		t.Errorf("second enum should be renamed to avoid the clash, got %q", s.Enums[1].Name)
	}
	if got := s.Tables[0].Columns[1].Type.Generic; got != "enum.status" {
		t.Errorf("users.previous shares the status enum, got %q", got)
	}
	if got := s.Tables[1].Columns[1].Type; got.Native == nil {
		t.Errorf("orders.size should stay native, got %s", got.String())
	}

	// Normalizing the lifted schema gives the column types back.
	NormalizeSchema(s)
	if got := s.Tables[1].Columns[0].Type.String(); got != "enum('a','b')" {
		t.Errorf("orders.status = %s", got)
	}
}

func TestParseInlineEnumType(t *testing.T) {
	for in, want := range map[string]string{
		"enum('a','b')":                  "a|b",
		`enum('it''s','back\\slash','')`: `it's|back\slash|`,
		"enum('a,b')":                    "a,b",
	} {
		got, ok := schema.ParseInlineEnumType(in)
		if !ok || strings.Join(got, "|") != want {
			t.Errorf("ParseInlineEnumType(%q) = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"enum()", "enum('a'", "set('a')", "enum(a)"} {
		if _, ok := schema.ParseInlineEnumType(in); ok {
			t.Errorf("ParseInlineEnumType(%q) should fail", in)
		}
	}
}
