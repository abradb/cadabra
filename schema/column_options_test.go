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
	// Read from a table whose default collation is latin1_swedish_ci.
	read := func(collation string) *Column {
		return &Column{IntrospectedCollation: collation, TableCollation: "latin1_swedish_ci"}
	}
	for _, tc := range []struct {
		name     string
		declared *Column
		current  *Column
		want     bool
	}{
		{"nothing declared, table's collation", &Column{}, read("latin1_swedish_ci"), true},
		{"nothing declared, another collation", &Column{}, read("latin1_bin"), false},
		{"charset declared", &Column{Charset: "utf8mb4"}, read("utf8mb4_0900_ai_ci"), true},
		{"charset declared, another charset", &Column{Charset: "utf8mb4"}, read("latin1_swedish_ci"), false},
		{"collation declared", &Column{Collation: "UTF8MB4_BIN"}, read("utf8mb4_bin"), true},
		{"collation declared, another one", &Column{Charset: "utf8mb4", Collation: "utf8mb4_bin"}, read("utf8mb4_0900_ai_ci"), false},
		{"not a text column", &Column{}, &Column{}, true},
		{"state file", &Column{Charset: "latin1"}, &Column{Charset: "latin1"}, true},
	} {
		if got := charsetsEqual(tc.declared, tc.current); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
		if got := charsetsEqual(tc.current, tc.declared); got != tc.want {
			t.Errorf("%s, reversed: %v, want %v", tc.name, got, tc.want)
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
