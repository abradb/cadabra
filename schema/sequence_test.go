package schema

import (
	"strings"
	"testing"
)

func i64(n int64) *int64 { return &n }

func TestSequenceSettings(t *testing.T) {
	asc := (&Sequence{}).Settings()
	if asc != (SequenceSettings{Type: "bigint", Start: 1, Increment: 1, MinValue: 1, MaxValue: 9223372036854775807, Cache: 1}) {
		t.Errorf("ascending = %+v", asc)
	}
	desc := (&Sequence{Type: "int", Increment: i64(-2)}).Settings()
	if desc != (SequenceSettings{Type: "integer", Start: -1, Increment: -2, MinValue: -2147483648, MaxValue: -1, Cache: 1}) {
		t.Errorf("descending = %+v", desc)
	}
	// Defaults are left out, others kept.
	m := MinimalSequence(&Sequence{Name: "s", Type: "bigint", Start: i64(10), Increment: i64(1), MinValue: i64(10),
		MaxValue: i64(9223372036854775807), Cache: i64(1)})
	if m.Type != "" || m.Increment != nil || m.MaxValue != nil || m.Cache != nil || m.Start != nil || *m.MinValue != 10 {
		t.Errorf("minimal = %+v", m)
	}
}

func TestDiff_Sequences(t *testing.T) {
	current := &Schema{Sequences: []*Sequence{
		{Name: "kept", SchemaName: "public", Start: i64(1)},
		{Name: "changed", SchemaName: "public"},
		{Name: "extra", SchemaName: "public"},
		{Name: "other", SchemaName: "reports"},
	}}
	if ops := Diff(&Schema{}, current); len(ops) != 0 {
		t.Errorf("files without sequences manage none: %+v", ops)
	}
	desired := &Schema{Sequences: []*Sequence{
		{Name: "kept", SchemaName: "public"},
		{Name: "changed", SchemaName: "public", Increment: i64(5)},
		{Name: "new", SchemaName: "public"},
	}}
	var got []string
	for _, op := range Diff(desired, current) {
		got = append(got, op.Type.String()+" "+op.Sequence.Name)
	}
	if strings.Join(got, ", ") != "AlterSequence changed, CreateSequence new, DropSequence extra" {
		t.Errorf("ops = %v", got)
	}
}

// A column read with a default from a sequence it doesn't own matches a declaration as
// serial, as earlier versions read and inspect wrote such a column.
func TestDiff_SerialMatchesSharedSequenceDefault(t *testing.T) {
	def := "nextval('shared')"
	current := &Schema{Tables: []*Table{{Name: "t", SchemaName: "public", Columns: []*Column{
		{Name: "id", Type: ColumnType{Generic: "integer"}, NotNull: true, Default: &def}}}}}
	desired := &Schema{Tables: []*Table{{Name: "t", SchemaName: "public", Columns: []*Column{
		{Name: "id", Type: ColumnType{Generic: "serial"}, NotNull: true}}}}}
	if ops := Diff(desired, current); len(ops) != 0 {
		t.Errorf("ops = %+v", ops)
	}
	desired.Tables[0].Columns[0].Type = ColumnType{Generic: "bigserial"}
	if ops := Diff(desired, current); len(ops) != 1 {
		t.Errorf("bigserial is another type: ops = %+v", ops)
	}
}

func TestValidate_Sequences(t *testing.T) {
	def := "nextval('n')"
	s := &Schema{
		Database: DatabaseConfig{Type: "postgres"},
		Tables: []*Table{{Name: "t", SchemaName: "public", Source: "a:1", Columns: []*Column{
			{Name: "a", Type: ColumnType{Generic: "bigint"}, Default: &def}, {Name: "b", Type: ColumnType{Generic: "bigint"}}}}},
		Sequences: []*Sequence{
			{Name: "bad_type", SchemaName: "public", Type: "text", Source: "s:1"},
			{Name: "zero", SchemaName: "public", Increment: i64(0), Source: "s:2"},
			{Name: "bounds", SchemaName: "public", MinValue: i64(10), MaxValue: i64(5), Source: "s:3"},
			{Name: "start", SchemaName: "public", Start: i64(0), Source: "s:4"},
			{Name: "small", SchemaName: "public", Type: "smallint", MaxValue: i64(100000), Source: "s:5"},
			{Name: "t", SchemaName: "public", Source: "s:6"},
			{Name: "owner", SchemaName: "public", OwnedBy: "nope", Source: "s:7"},
			{Name: "owner2", SchemaName: "public", OwnedBy: "t.c", Source: "s:8"},
			{Name: "owner3", SchemaName: "public", OwnedBy: "u.c", Source: "s:9"},
			{Name: "n", SchemaName: "public", OwnedBy: "t.a", Source: "s:10"},
			{Name: "ok", SchemaName: "public", OwnedBy: "t.b", Start: i64(5), Source: "s:11"},
		},
	}
	err := Validate(s)
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{
		`s:1: sequence "bad_type": type = "text" is not a sequence type`,
		`s:2: sequence "zero": increment can't be 0`,
		`s:3: sequence "bounds": min_value (10) must be less than max_value (5)`,
		`s:4: sequence "start": start (0) must be between`,
		`s:5: sequence "small": min_value and max_value must be within the range of type smallint`,
		`s:6: sequence "t" has the name of a table or view`,
		`s:7: sequence "owner": owned_by = "nope" must name a column`,
		`s:8: sequence "owner2": owned_by names column "c"`,
		`s:9: sequence "owner3": owned_by names table "u", which is not declared`,
		`s:10: sequence "n" belongs to column "a" of table "t", whose default reads from it`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("errors lack %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), `"ok"`) {
		t.Errorf("ok is valid:\n%v", err)
	}
	s.Database.Type = "mysql"
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "MySQL has no sequences") {
		t.Errorf("mysql: %v", err)
	}
}

// A sequence owned by a column whose default reads from it is a serial column, unless
// another column's default reads from it too.
func TestValidate_SharedSequenceOwner(t *testing.T) {
	def := "nextval('a_id_seq')"
	s := &Schema{
		Database: DatabaseConfig{Type: "postgres"},
		Tables: []*Table{
			{Name: "a", SchemaName: "public", Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "integer"}, Default: &def}}},
			{Name: "b", SchemaName: "public", Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "integer"}, Default: &def}}},
		},
		Sequences: []*Sequence{{Name: "a_id_seq", SchemaName: "public", OwnedBy: "a.id"}},
	}
	if err := Validate(s); err != nil {
		t.Errorf("a shared sequence: %v", err)
	}
	s.Tables = s.Tables[:1]
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "which is what a serial column is") {
		t.Errorf("err = %v", err)
	}
}
