package mysql

import (
	"strconv"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestReverseMapType(t *testing.T) {
	cases := map[string]string{
		// Types with a generic equivalent stay generic.
		"int":           "integer",
		"bigint":        "bigint",
		"tinyint(1)":    "boolean",
		"varchar(255)":  "varchar(255)",
		"char(36)":      "char(36)",
		"decimal(10,2)": "numeric(10,2)",
		"timestamp":     "timestamp",
		"json":          "json",
		// Everything else is native, verbatim, keeping unsigned and display widths.
		"int unsigned":           `native("int unsigned")`,
		"bigint unsigned":        `native("bigint unsigned")`,
		"tinyint":                `native("tinyint")`,
		"int(11)":                `native("int(11)")`,
		"datetime":               `native("datetime")`,
		"datetime(3)":            `native("datetime(3)")`,
		"timestamp(6)":           `native("timestamp(6)")`,
		"enum('a','b')":          `native("enum('a','b')")`,
		"mediumtext":             `native("mediumtext")`,
		"decimal(10,2) unsigned": `native("decimal(10,2) unsigned")`,
	}
	for in, want := range cases {
		ct := ReverseMapType(in)
		got := ct.String()
		if ct.Native != nil {
			got = "native(" + strconv.Quote(*ct.Native) + ")"
		}
		if got != want {
			t.Errorf("ReverseMapType(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestNormalizeSchema(t *testing.T) {
	s := &schema.Schema{Tables: []*schema.Table{{Name: "t", Columns: []*schema.Column{
		{Name: "a", Type: schema.ColumnType{Generic: "uuid"}},
		{Name: "b", Type: schema.ColumnType{Generic: "jsonb"}},
		{Name: "c", Type: schema.ColumnType{Generic: "timestamptz"}},
		{Name: "d", Type: schema.ColumnType{Generic: "bytea"}},
		{Name: "e", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"10"}}},
	}}}}
	var before []string
	for _, c := range s.Tables[0].Columns {
		sql, _ := MapType(c.Type)
		before = append(before, sql)
	}

	NormalizeSchema(s)

	for i, want := range []string{"char(36)", "json", "timestamp", "blob", "varchar(10)"} {
		c := s.Tables[0].Columns[i]
		if got := c.Type.String(); got != want {
			t.Errorf("column %s: type %s, want %s", c.Name, got, want)
		}
		// The SQL must not change.
		if sql, _ := MapType(c.Type); sql != before[i] {
			t.Errorf("column %s: SQL changed from %s to %s", c.Name, before[i], sql)
		}
	}
}

func TestNormalizeSchema_GeneratedByDefault(t *testing.T) {
	byDefault := "by_default"
	unsigned := "bigint unsigned"
	s := &schema.Schema{Tables: []*schema.Table{{Name: "t", Columns: []*schema.Column{
		{Name: "a", Type: schema.ColumnType{Generic: "bigint"}, Generated: &byDefault},
		{Name: "b", Type: schema.ColumnType{Native: &unsigned}, Generated: &byDefault},
	}}}}
	NormalizeSchema(s)
	if c := s.Tables[0].Columns[0]; c.Type.Generic != "bigserial" || c.Generated != nil {
		t.Errorf("bigint by_default should compare as bigserial, got %s generated=%v", c.Type, c.Generated)
	}
	if c := s.Tables[0].Columns[1]; c.Type.Native == nil || c.Generated == nil {
		t.Errorf("native AUTO_INCREMENT columns keep generated, got %s generated=%v", c.Type, c.Generated)
	}
}

func TestNormalizeSchema_FoldsColumnUniqueIndex(t *testing.T) {
	s := &schema.Schema{Tables: []*schema.Table{{Name: "t",
		Columns: []*schema.Column{
			{Name: "email", Type: schema.ColumnType{Generic: "text"}},
			{Name: "code", Type: schema.ColumnType{Generic: "text"}},
		},
		Indexes: []*schema.Index{
			{Name: "email", Columns: []string{"email"}, Unique: true},
			{Name: "code", Columns: []string{"code"}},                   // not unique
			{Name: "idx_code", Columns: []string{"code"}, Unique: true}, // another name
		},
	}}}
	NormalizeSchema(s)
	tbl := s.Tables[0]
	if !tbl.Columns[0].Unique || tbl.Columns[1].Unique {
		t.Errorf("only email should become unique: %+v %+v", *tbl.Columns[0], *tbl.Columns[1])
	}
	if len(tbl.Indexes) != 2 || tbl.Indexes[0].Name != "code" || tbl.Indexes[1].Name != "idx_code" {
		t.Errorf("indexes = %+v", tbl.Indexes)
	}
}
