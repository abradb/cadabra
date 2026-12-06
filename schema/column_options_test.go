package schema

import "testing"

func TestNormalizeOnUpdate(t *testing.T) {
	for in, want := range map[string]string{
		"CURRENT_TIMESTAMP":       "CURRENT_TIMESTAMP",
		"current_timestamp()":     "CURRENT_TIMESTAMP",
		" now() ":                 "CURRENT_TIMESTAMP",
		"CURRENT_TIMESTAMP(3)":    "CURRENT_TIMESTAMP(3)",
		"localtimestamp( 6 )":     "CURRENT_TIMESTAMP(6)",
		"current_timestamp(0)":    "CURRENT_TIMESTAMP",
		"now":                     "",
		"CURRENT_TIMESTAMP(7)":    "",
		"CURRENT_TIMESTAMP; DROP": "",
		"1":                       "",
	} {
		got, ok := NormalizeOnUpdate(in)
		if got != want || ok != (want != "") {
			t.Errorf("NormalizeOnUpdate(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestCharsetsEqual(t *testing.T) {
	read := func(collation string) *Column { return &Column{IntrospectedCollation: collation} }
	for _, tc := range []struct {
		name     string
		declared *Column
		current  *Column
		want     bool
	}{
		{"nothing declared leaves it alone", &Column{}, read("latin1_bin"), true},
		{"charset declared", &Column{Charset: "utf8mb4"}, read("utf8mb4_0900_ai_ci"), true},
		{"charset declared, another charset", &Column{Charset: "utf8mb4"}, read("latin1_swedish_ci"), false},
		{"collation declared", &Column{Collation: "UTF8MB4_BIN"}, read("utf8mb4_bin"), true},
		{"collation declared, another one", &Column{Charset: "utf8mb4", Collation: "utf8mb4_bin"}, read("utf8mb4_0900_ai_ci"), false},
		{"not known, as from an older state file", &Column{Charset: "latin1"}, &Column{}, true},
		{"recorded in the state file", &Column{Collation: "latin1_bin"}, &Column{IntrospectedCollation: "latin1_swedish_ci"}, false},
		{"state file", &Column{Charset: "latin1"}, &Column{Charset: "latin1"}, true},
		{"state file, collation", &Column{Collation: "latin1_bin"}, &Column{Charset: "latin1"}, false},
	} {
		if got := charsetsEqual(tc.declared, tc.current); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestValidate_MySQLColumnOptions(t *testing.T) {
	cols := []*Column{
		{Name: "ok", Type: ColumnType{Generic: "timestamp"}, OnUpdate: str("now()"), Charset: "utf8mb4", Collation: "utf8mb4_bin"},
		{Name: "bad_on_update", Type: ColumnType{Generic: "timestamp"}, OnUpdate: str("CURRENT_DATE")},
		{Name: "bad_name", Type: ColumnType{Generic: "text"}, Collation: "x` y"},
		{Name: "mismatch", Type: ColumnType{Generic: "text"}, Charset: "latin1", Collation: "utf8mb4_bin"},
	}
	s := &Schema{Database: DatabaseConfig{Type: "mysql"}, Tables: []*Table{{Name: "t", SchemaName: "public", Columns: cols}}}
	requireProblems(t, validationErrors(t, s),
		`column "bad_on_update": on_update = "CURRENT_DATE" is not valid`,
		`column "bad_name": collation = "x`+"`"+` y" is not a valid name`,
		`column "mismatch": collation "utf8mb4_bin" is not a collation of character set "latin1"`)

	s.Database.Type = "postgres"
	s.Tables[0].Columns = cols[:1]
	requireProblems(t, validationErrors(t, s),
		`column "ok": on_update is MySQL's ON UPDATE CURRENT_TIMESTAMP`,
		`column "ok": charset is supported only on MySQL`,
		`column "ok": collation is supported only on MySQL`)
}

// A column that doesn't declare on_update leaves the database's alone; "none" removes it.
func TestOnUpdateEqual(t *testing.T) {
	col := func(v string) *Column {
		if v == "" {
			return &Column{}
		}
		return &Column{OnUpdate: &v}
	}
	for _, tc := range []struct {
		declared, current string
		want              bool
	}{
		{"", "CURRENT_TIMESTAMP", true},
		{"", "", true},
		{"now()", "CURRENT_TIMESTAMP", true},
		{"CURRENT_TIMESTAMP(3)", "CURRENT_TIMESTAMP", false},
		{"CURRENT_TIMESTAMP", "", false},
		{"none", "CURRENT_TIMESTAMP", false},
		{"NONE", "", true},
	} {
		if got := OnUpdateEqual(col(tc.declared), col(tc.current)); got != tc.want {
			t.Errorf("declared %q, current %q: %v, want %v", tc.declared, tc.current, got, tc.want)
		}
	}
}

// A table's default character set and collation follow the same rules as a column's:
// declaring neither leaves the database's alone.
func TestTableCharsetsEqual(t *testing.T) {
	read := func(collation string) *Table { return &Table{IntrospectedCollation: collation} }
	for _, tc := range []struct {
		name     string
		declared *Table
		current  *Table
		want     bool
	}{
		{"nothing declared leaves it alone", &Table{}, read("latin1_swedish_ci"), true},
		{"charset declared", &Table{Charset: "latin1"}, read("latin1_bin"), true},
		{"charset declared, another charset", &Table{Charset: "utf8mb4"}, read("latin1_swedish_ci"), false},
		{"collation declared", &Table{Collation: "LATIN1_BIN"}, read("latin1_bin"), true},
		{"collation declared, another one", &Table{Collation: "latin1_bin"}, read("latin1_swedish_ci"), false},
		{"state file", &Table{Charset: "latin1"}, &Table{Charset: "latin1"}, true},
		{"not known, as from an older state file", &Table{Collation: "latin1_bin"}, &Table{}, true},
		{"state file, charset only", &Table{Collation: "utf8mb4_bin"}, &Table{Charset: "latin1"}, false},
	} {
		if got := TableCharsetsEqual(tc.declared, tc.current); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A declared change of a table's default is planned before the columns added with it,
// which get the new default; an undeclared one plans nothing.
func TestDiff_TableCharset(t *testing.T) {
	col := func(name string) *Column { return &Column{Name: name, Type: ColumnType{Generic: "text"}} }
	current := &Schema{Tables: []*Table{{Name: "t", SchemaName: "public", Columns: []*Column{col("a")}, IntrospectedCollation: "utf8mb4_0900_ai_ci"}}}
	desired := &Schema{Database: DatabaseConfig{Type: "mysql"},
		Tables: []*Table{{Name: "t", SchemaName: "public", Columns: []*Column{col("a")}}}}
	if ops := Diff(desired, current); len(ops) != 0 {
		t.Fatalf("undeclared: %v", ops)
	}
	desired.Tables[0].Charset = "latin1"
	desired.Tables[0].Columns = append(desired.Tables[0].Columns, col("b"))
	ops := Diff(desired, current)
	if len(ops) != 2 || ops[0].Type != OpAlterTable || ops[0].OldTable != current.Tables[0] || ops[1].Type != OpAddColumn {
		t.Fatalf("got %v", ops)
	}
}

func TestValidate_MySQLTableOptions(t *testing.T) {
	tables := []*Table{
		{Name: "ok", SchemaName: "public", Charset: "utf8mb4", Collation: "utf8mb4_bin"},
		{Name: "bad_name", SchemaName: "public", Charset: "latin1; DROP"},
		{Name: "mismatch", SchemaName: "public", Charset: "latin1", Collation: "utf8mb4_bin"},
	}
	s := &Schema{Database: DatabaseConfig{Type: "mysql"}, Tables: tables}
	requireProblems(t, validationErrors(t, s),
		`table "bad_name": charset = "latin1; DROP" is not a valid name`,
		`table "mismatch": collation "utf8mb4_bin" is not a collation of character set "latin1"`)

	s.Database.Type = "postgres"
	s.Tables = tables[:1]
	requireProblems(t, validationErrors(t, s),
		`table "ok": charset is supported only on MySQL`,
		`table "ok": collation is supported only on MySQL`)
}
