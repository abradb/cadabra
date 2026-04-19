package lang

import (
	"testing"
)

func TestParseColumnType_BareKeywords(t *testing.T) {
	keywords := []string{
		"serial", "bigserial", "integer", "int", "bigint", "smallint",
		"text", "boolean", "bool", "float", "double",
		"timestamp", "timestamptz", "date", "time",
		"uuid", "json", "jsonb", "bytea", "blob",
	}
	for _, kw := range keywords {
		ct, err := ParseColumnType(kw)
		if err != nil {
			t.Errorf("ParseColumnType(%q) error: %v", kw, err)
			continue
		}
		if ct.Generic == "" {
			t.Errorf("ParseColumnType(%q) returned empty generic", kw)
		}
	}
}

func TestParseColumnType_Parameterized(t *testing.T) {
	tests := []struct {
		input  string
		name   string
		params []string
	}{
		{"varchar(255)", "varchar", []string{"255"}},
		{"char(2)", "char", []string{"2"}},
		{"numeric(10,2)", "numeric", []string{"10", "2"}},
		{"decimal(5,3)", "decimal", []string{"5", "3"}},
	}
	for _, tt := range tests {
		ct, err := ParseColumnType(tt.input)
		if err != nil {
			t.Errorf("ParseColumnType(%q) error: %v", tt.input, err)
			continue
		}
		if ct.Generic != tt.name {
			t.Errorf("ParseColumnType(%q).Generic = %q, want %q", tt.input, ct.Generic, tt.name)
		}
		if len(ct.Parameters) != len(tt.params) {
			t.Errorf("ParseColumnType(%q) params = %v, want %v", tt.input, ct.Parameters, tt.params)
		}
	}
}

func TestParseColumnType_Native(t *testing.T) {
	ct, err := ParseColumnType("__native__:GEOMETRY(Point, 4326)")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if ct.Native == nil {
		t.Fatal("expected native type, got nil")
	}
	if *ct.Native != "GEOMETRY(Point, 4326)" {
		t.Errorf("expected 'GEOMETRY(Point, 4326)', got %q", *ct.Native)
	}
}

func TestParseColumnType_EnumRef(t *testing.T) {
	ct, err := ParseColumnType("enum.user_status")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if ct.Generic != "enum.user_status" {
		t.Errorf("expected 'enum.user_status', got %q", ct.Generic)
	}
}

func TestParseColumnType_UnknownType(t *testing.T) {
	_, err := ParseColumnType("faketype")
	if err == nil {
		t.Error("expected error for unknown type 'faketype'")
	}
}

func TestParseColumnType_BadSyntax(t *testing.T) {
	_, err := ParseColumnType("varchar(255")
	if err == nil {
		t.Error("expected error for missing closing paren")
	}
}
