package lang

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

// trickyStrings exercise every escape the writer needs: quotes, backslashes, HCL
// template introducers (and already-escaped ones), newlines, tabs, control and other
// non-printable characters, and unicode.
var trickyStrings = []string{
	`plain`,
	`q"uote`,
	`back\slash`,
	`trailing\`,
	`${var}`,
	`%{ if true }x%{ endif }`,
	`$${lit}`,
	`%%{lit}`,
	`$$${x}`,
	`\${x}`,
	`$`, `%`, `$$`, `{`, `${`, `%{`, `$ {`, `100%`,
	"line1\nline2",
	"cr\r\nlf",
	"tab\there",
	"ctrl\x00\x01\x07\x08\x0b\x0c\x1b\x7f",
	"ünïcødé 日本語 😀",
	"zero​width ‮RLO  nbsp \U000e0001tag",
	`it's`,
	`a" (x); DROP TABLE victim; --`,
	"code LIKE '%{%'",
}

func trickySchema() *schema.Schema {
	s := &schema.Schema{}
	for i, str := range trickyStrings {
		comment := "comment " + str
		def := "'" + strings.ReplaceAll(str, "'", "''") + "'"
		generated := "by_default"
		colA := fmt.Sprintf("col_a_%d %s", i, str)
		colB := fmt.Sprintf("col_b_%d %s", i, str)

		s.Enums = append(s.Enums, &schema.Enum{
			Name:       fmt.Sprintf("enum_%d %s", i, str),
			SchemaName: "public",
			Values:     []string{str, "other " + str},
		})
		s.Tables = append(s.Tables, &schema.Table{
			Name:       fmt.Sprintf("table_%d %s", i, str),
			SchemaName: fmt.Sprintf("schema_%d %s", i, str),
			Columns: []*schema.Column{
				{Name: colA, Type: schema.ColumnType{Generic: "bigint"}, PrimaryKey: true, NotNull: true, Generated: &generated},
				{Name: colB, Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"255"}}, Unique: true, Default: &def, Comment: &comment},
			},
			PrimaryKey: []string{colA},
			Indexes: []*schema.Index{
				{Name: fmt.Sprintf("idx_%d %s", i, str), Columns: []string{colB, colA}, Unique: true},
			},
			ForeignKeys: []*schema.ForeignKey{{
				Name:       fmt.Sprintf("fk_%d %s", i, str),
				Columns:    []string{colA},
				References: fmt.Sprintf("ref_%d %s", i, str),
				RefColumns: []string{fmt.Sprintf("ref_col_%d %s", i, str)},
				OnDelete:   "cascade",
			}},
			Checks: []*schema.Check{{
				Name: fmt.Sprintf("check_%d %s", i, str),
				Expr: fmt.Sprintf("%s <> %s", strings.ReplaceAll(str, "'", "''"), def),
			}},
		})
	}
	return s
}

func TestWriteSchema_RoundTripsTrickyStrings(t *testing.T) {
	want := trickySchema()

	var buf bytes.Buffer
	if err := WriteSchema(want, &buf); err != nil {
		t.Fatalf("WriteSchema: %v", err)
	}
	got, err := ParseBytes(buf.Bytes(), "roundtrip.cadabra")
	if err != nil {
		t.Fatalf("ParseBytes: %v\n%s", err, buf.String())
	}
	// Where each block was declared isn't part of the schema.
	for _, tbl := range got.Tables {
		tbl.Source = ""
	}
	for _, e := range got.Enums {
		e.Source = ""
	}

	if !reflect.DeepEqual(got.Enums, want.Enums) {
		t.Errorf("enums differ after round trip")
		for i := range want.Enums {
			if i < len(got.Enums) && !reflect.DeepEqual(got.Enums[i], want.Enums[i]) {
				t.Errorf("  got %+v\n  want %+v", *got.Enums[i], *want.Enums[i])
			}
		}
	}
	if len(got.Tables) != len(want.Tables) {
		t.Fatalf("got %d tables, want %d", len(got.Tables), len(want.Tables))
	}
	for i := range want.Tables {
		if !reflect.DeepEqual(got.Tables[i], want.Tables[i]) {
			t.Errorf("table %d differs after round trip:\n got  %s\n want %s", i, dumpTable(got.Tables[i]), dumpTable(want.Tables[i]))
		}
	}
}

func dumpTable(t *schema.Table) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q schema=%q pk=%q", t.Name, t.SchemaName, t.PrimaryKey)
	for _, c := range t.Columns {
		fmt.Fprintf(&b, " col{%q %v default=%v comment=%v}", c.Name, c.Type, ptr(c.Default), ptr(c.Comment))
	}
	for _, x := range t.Indexes {
		fmt.Fprintf(&b, " idx{%q %q}", x.Name, x.Columns)
	}
	for _, x := range t.ForeignKeys {
		fmt.Fprintf(&b, " fk{%q %q %q %q}", x.Name, x.Columns, x.References, x.RefColumns)
	}
	for _, x := range t.Checks {
		fmt.Fprintf(&b, " check{%q %q}", x.Name, x.Expr)
	}
	return b.String()
}

func ptr(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return fmt.Sprintf("%q", *p)
}

func TestHCLString_Escapes(t *testing.T) {
	cases := map[string]string{
		`a"b`:          `"a\"b"`,
		`a\b`:          `"a\\b"`,
		"a\nb\tc\rd":   `"a\nb\tc\rd"`,
		"${x}":         `"$${x}"`,
		"%{x}":         `"%%{x}"`,
		"$${x}":        `"$$${x}"`,
		"$ {x}":        `"$ {x}"`,
		"\x00\x07\x7f": `"\u0000\u0007\u007f"`,
		"日本":           `"日本"`,
	}
	for in, want := range cases {
		if got := hclString(in); got != want {
			t.Errorf("hclString(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestWriteSchema_DBBlock(t *testing.T) {
	s := &schema.Schema{Database: schema.DatabaseConfig{
		Type: "postgres",
		Config: map[string]string{
			"sslmode":     "disable",
			"name":        "app${x}",
			"password":    "hunter2",
			"sslpassword": "keypass",
			"bad key\n":   "x",
			"user":        "u",
			"host":        "localhost",
			"port":        "5432",
			"application": "cadabra",
		},
	}}
	// Map iteration order is random; the output must not be.
	var first string
	for i := 0; i < 20; i++ {
		var buf bytes.Buffer
		if err := WriteSchema(s, &buf); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = buf.String()
		} else if buf.String() != first {
			t.Fatalf("output is not deterministic:\n%s\nvs\n%s", first, buf.String())
		}
	}
	want := `db "postgres" {
  host        = "localhost"
  port        = "5432"
  user        = "u"
  password    = env("DB_PASSWORD")
  name        = "app$${x}"
  application = "cadabra"
  sslmode     = "disable"
}
`
	if first != want {
		t.Errorf("got:\n%s\nwant:\n%s", first, want)
	}

	t.Setenv("DB_PASSWORD", "from-env")
	parsed, err := ParseBytes([]byte(first), "db.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Database.Config["password"] != "from-env" || parsed.Database.Config["name"] != "app${x}" {
		t.Errorf("parsed config = %v", parsed.Database.Config)
	}
}

func TestWriteSchema_PrimaryKeyOrder(t *testing.T) {
	table := func(pk ...string) *schema.Schema {
		return &schema.Schema{Tables: []*schema.Table{{
			Name: "memberships", SchemaName: "public",
			Columns: []*schema.Column{
				{Name: "org_id", Type: schema.ColumnType{Generic: "integer"}, NotNull: true, PrimaryKey: true},
				{Name: "user_id", Type: schema.ColumnType{Generic: "integer"}, NotNull: true, PrimaryKey: true},
			},
			PrimaryKey: pk,
		}}}
	}
	for _, pk := range [][]string{{"org_id", "user_id"}, {"user_id", "org_id"}} {
		var buf bytes.Buffer
		if err := WriteSchema(table(pk...), &buf); err != nil {
			t.Fatal(err)
		}
		got, err := ParseBytes(buf.Bytes(), "roundtrip.cadabra")
		if err != nil {
			t.Fatalf("ParseBytes: %v\n%s", err, buf.String())
		}
		if !reflect.DeepEqual(got.Tables[0].PrimaryKey, pk) {
			t.Errorf("primary key %v came back as %v:\n%s", pk, got.Tables[0].PrimaryKey, buf.String())
		}
	}
}

func TestWriteSchema_NativeTypes(t *testing.T) {
	native := func(s string) schema.ColumnType { return schema.ColumnType{Native: &s} }
	want := &schema.Schema{Tables: []*schema.Table{{
		Name: "t", SchemaName: "public",
		Columns: []*schema.Column{
			{Name: "tags", Type: native("integer[]")},
			{Name: "span", Type: native("interval")},
			{Name: "kind", Type: native(`enum('a','b')`)},
			{Name: "quoted", Type: native(`"MyType"`)},
		},
	}}}

	var buf bytes.Buffer
	if err := WriteSchema(want, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `type = native("integer[]")`) {
		t.Errorf("native types should be written with native():\n%s", buf.String())
	}
	got, err := ParseBytes(buf.Bytes(), "native.cadabra")
	if err != nil {
		t.Fatalf("ParseBytes: %v\n%s", err, buf.String())
	}
	if !reflect.DeepEqual(got.Tables[0].Columns, want.Tables[0].Columns) {
		t.Errorf("columns differ after round trip:\n%s", buf.String())
	}
}

// Enum references are written so that they find the same enum when parsed back: with
// the enum's schema when enum.<name> alone would find another enum, or none.
func TestWriteSchema_EnumReferencesKeepTheirSchema(t *testing.T) {
	s := &schema.Schema{
		Enums: []*schema.Enum{
			{Name: "status", SchemaName: "public", Values: []string{"a"}},
			{Name: "status", SchemaName: "app", Values: []string{"b"}},
			{Name: "level", SchemaName: "app", Values: []string{"c"}},
		},
		Tables: []*schema.Table{{Name: "t", SchemaName: "app", Columns: []*schema.Column{
			{Name: "own", Type: schema.ColumnType{Generic: "enum.status", EnumSchema: "app"}},
			{Name: "public", Type: schema.ColumnType{Generic: "enum.status"}},
			{Name: "level", Type: schema.ColumnType{Generic: "enum.level", EnumSchema: "app"}},
		}}},
	}
	var buf bytes.Buffer
	if err := WriteSchema(s, &buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{`"enum.status"`, `"enum.public.status"`, `"enum.level"`} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %s:\n%s", want, out)
		}
	}
	got, err := ParseBytes(buf.Bytes(), "enums.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(got); err != nil {
		t.Fatal(err)
	}
	if ops := schema.Diff(got, s); len(ops) != 0 {
		t.Errorf("parsed output differs in %d operations:\n%s", len(ops), out)
	}
}

func TestWriteSchema_ComputedColumns(t *testing.T) {
	expr, virtualExpr := `concat(name, '"${x}"')`, "price * 2"
	s := &schema.Schema{Tables: []*schema.Table{{Name: "t", SchemaName: "public", Columns: []*schema.Column{
		{Name: "label", Type: schema.ColumnType{Generic: "text"}, Computed: &expr, Stored: true},
		{Name: "double", Type: schema.ColumnType{Generic: "integer"}, Computed: &virtualExpr},
	}}}}
	var buf bytes.Buffer
	if err := WriteSchema(s, &buf); err != nil {
		t.Fatal(err)
	}
	got, err := ParseBytes(buf.Bytes(), "computed.cadabra")
	if err != nil {
		t.Fatalf("%v\n%s", err, buf.String())
	}
	cols := got.Tables[0].Columns
	if *cols[0].Computed != expr || !cols[0].Stored || *cols[1].Computed != virtualExpr || cols[1].Stored {
		t.Errorf("parsed back as %+v %+v\n%s", cols[0], cols[1], buf.String())
	}
	if strings.Count(buf.String(), "stored") != 1 {
		t.Errorf("stored should be written only when set:\n%s", buf.String())
	}
}

func TestWriteSchema_MySQLColumnOptions(t *testing.T) {
	onUpdate := "CURRENT_TIMESTAMP(3)"
	s := &schema.Schema{Tables: []*schema.Table{{Name: "t", SchemaName: "public", Columns: []*schema.Column{
		{Name: "at", Type: schema.ColumnType{Generic: "timestamp"}, OnUpdate: &onUpdate},
		{Name: "name", Type: schema.ColumnType{Generic: "text"}, Charset: "latin1", Collation: "latin1_bin"},
	}}}}
	var buf bytes.Buffer
	if err := WriteSchema(s, &buf); err != nil {
		t.Fatal(err)
	}
	got, err := ParseBytes(buf.Bytes(), "options.cadabra")
	if err != nil {
		t.Fatalf("%v\n%s", err, buf.String())
	}
	if ops := schema.Diff(got, s); len(ops) != 0 {
		t.Errorf("parsed output differs in %d operations:\n%s", len(ops), buf.String())
	}
}

// A table's charset and collation are written and parsed back.
func TestWriteSchema_MySQLTableOptions(t *testing.T) {
	s := &schema.Schema{Tables: []*schema.Table{
		{Name: "t", SchemaName: "app", Charset: "latin1", Collation: "latin1_bin\"x", Columns: []*schema.Column{
			{Name: "id", Type: schema.ColumnType{Generic: "integer"}},
		}},
		{Name: "plain", SchemaName: "public", Columns: []*schema.Column{{Name: "id", Type: schema.ColumnType{Generic: "integer"}}}},
	}}
	var buf bytes.Buffer
	if err := WriteSchema(s, &buf); err != nil {
		t.Fatal(err)
	}
	got, err := ParseBytes(buf.Bytes(), "options.cadabra")
	if err != nil {
		t.Fatalf("%v\n%s", err, buf.String())
	}
	if tbl := got.Tables[0]; tbl.Charset != "latin1" || tbl.Collation != "latin1_bin\"x" || got.Tables[1].Charset != "" {
		t.Errorf("parsed back as %+v\n%s", tbl, buf.String())
	}
	if strings.Count(buf.String(), "charset") != 1 {
		t.Errorf("charset should be written only when set:\n%s", buf.String())
	}
}
