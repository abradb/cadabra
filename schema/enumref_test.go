package schema

import (
	"strings"
	"testing"
)

func enumSchema() *Schema {
	return &Schema{Enums: []*Enum{
		{Name: "status", SchemaName: "public", Values: []string{"a"}},
		{Name: "status", SchemaName: "app", Values: []string{"b"}},
		{Name: "level", SchemaName: "app", Values: []string{"c"}},
		{Name: "kind", SchemaName: "x", Values: []string{"d"}},
		{Name: "kind", SchemaName: "y", Values: []string{"e"}},
	}}
}

func TestResolveEnum(t *testing.T) {
	s := enumSchema()
	for _, tc := range []struct{ ref, tableSchema, wantSchema, wantErr string }{
		{ref: "status", tableSchema: "app", wantSchema: "app"},       // the table's own schema first
		{ref: "status", tableSchema: "public", wantSchema: "public"}, // then public
		{ref: "status", tableSchema: "other", wantSchema: "public"},
		{ref: "level", tableSchema: "public", wantSchema: "app"}, // then the only one of that name
		{ref: "app.status", tableSchema: "public", wantSchema: "app"},
		{ref: "public.status", tableSchema: "app", wantSchema: "public"},
		{ref: "kind", tableSchema: "public", wantErr: `could be the enum "kind" of schema "x" or "y". Name the schema, e.g. type = "enum.x.kind"`},
		{ref: "kind", tableSchema: "y", wantSchema: "y"},
		{ref: "missing", tableSchema: "public", wantErr: `refers to an enum that is not declared`},
		{ref: "app.missing", tableSchema: "public", wantErr: `refers to enum "missing" of schema "app", which is not declared`},
	} {
		e, err := s.ResolveEnum(tc.ref, tc.tableSchema)
		switch {
		case tc.wantErr != "":
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s from %s: error %v, want %q", tc.ref, tc.tableSchema, err, tc.wantErr)
			}
		case err != nil:
			t.Errorf("%s from %s: %v", tc.ref, tc.tableSchema, err)
		case e.SchemaName != tc.wantSchema:
			t.Errorf("%s from %s: found the enum of schema %s, want %s", tc.ref, tc.tableSchema, e.SchemaName, tc.wantSchema)
		}
	}
}

func TestResolveEnumTypesAndEnumRef(t *testing.T) {
	s := enumSchema()
	s.Tables = []*Table{{Name: "t", SchemaName: "app", Columns: []*Column{
		{Name: "a", Type: ColumnType{Generic: "enum.status"}},
		{Name: "b", Type: ColumnType{Generic: "enum.public.status"}},
		{Name: "c", Type: ColumnType{Generic: "enum.kind"}}, // ambiguous: left for Validate
	}}}
	ResolveEnumTypes(s)
	cols := s.Tables[0].Columns
	if got := cols[0].Type; got.Generic != "enum.status" || got.EnumSchema != "app" {
		t.Errorf("a: %+v", got)
	}
	if got := cols[1].Type; got.Generic != "enum.status" || got.EnumSchema != "" {
		t.Errorf("b: %+v", got)
	}
	if got := cols[2].Type; got.Generic != "enum.kind" || got.EnumSchema != "" {
		t.Errorf("c: %+v", got)
	}
	if cols[0].Type.Equal(cols[1].Type) {
		t.Error("enums of different schemas must not be equal")
	}

	// The reference written for each finds the same enum again.
	if got := s.EnumRef(cols[0].Type, "app"); got != "enum.status" {
		t.Errorf("a written as %s", got)
	}
	if got := s.EnumRef(cols[1].Type, "app"); got != "enum.public.status" {
		t.Errorf("b written as %s, want the schema, since enum.status is app's", got)
	}
	if got := s.EnumRef(cols[1].Type, "public"); got != "enum.status" {
		t.Errorf("b from public written as %s", got)
	}
	if got := s.EnumRef(ColumnType{Generic: "enum.level", EnumSchema: "app"}, "public"); got != "enum.level" {
		t.Errorf("level written as %s", got)
	}
	if got := (ColumnType{Generic: "enum.level", EnumSchema: "app"}).String(); got != "enum.app.level" {
		t.Errorf("String() = %s", got)
	}
}

func TestValidate_EnumReferences(t *testing.T) {
	s := enumSchema()
	s.Database.Type = "postgres"
	s.Tables = []*Table{{Name: "t", SchemaName: "public", Columns: []*Column{
		{Name: "a", Type: ColumnType{Generic: "enum.kind"}},
		{Name: "b", Type: ColumnType{Generic: "enum.x.kind"}},
		{Name: "c", Type: ColumnType{Generic: "enum.nope.kind"}},
	}}}
	requireProblems(t, validationErrors(t, s),
		`column "a": type = "enum.kind" could be the enum "kind" of schema "x" or "y"`,
		`column "c": type = "enum.nope.kind" refers to enum "kind" of schema "nope", which is not declared`)
}

// Earlier versions of inspect wrote an enum of another schema as native("app.level"),
// which must still match it.
func TestColumnTypeEqual_NativeSpellingOfEnum(t *testing.T) {
	native := func(s string) ColumnType { return ColumnType{Native: &s} }
	level := ColumnType{Generic: "enum.level", EnumSchema: "app"}
	status := ColumnType{Generic: "enum.status"}
	for _, tc := range []struct {
		a, b ColumnType
		want bool
	}{
		{native("app.level"), level, true},
		{level, native(`"app"."level"`), true},
		{native("other.level"), level, false},
		{native("status"), status, true},
		{native("public.status"), status, true},
		{native("level"), level, false},
	} {
		if got := tc.a.Equal(tc.b); got != tc.want {
			t.Errorf("%s vs %s: %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
