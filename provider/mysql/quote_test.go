package mysql

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestBacktick(t *testing.T) {
	cases := map[string]string{
		"users":      "`users`",
		"a`b":        "`a``b`",
		`a"b`:        "`a\"b`",
		"it's":       "`it's`",
		"a;b":        "`a;b`",
		"with space": "`with space`",
		`back\slash`: "`back\\slash`",
		"x` (id int); DROP TABLE victim; CREATE TABLE `y": "`x`` (id int); DROP TABLE victim; CREATE TABLE ``y`",
	}
	for in, want := range cases {
		if got := backtick(in); got != want {
			t.Errorf("backtick(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestQuoteString(t *testing.T) {
	cases := map[string]string{
		"plain":        `'plain'`,
		"it's":         `'it''s'`,
		`back\slash`:   `'back\\slash'`,
		`\'`:           `'\\'''`,
		`trailing\`:    `'trailing\\'`,
		`x\'; DROP --`: `'x\\''; DROP --'`,
	}
	for in, want := range cases {
		if got := quoteString(in); got != want {
			t.Errorf("quoteString(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestGenerateSQL_CommentEscaping(t *testing.T) {
	comment := `it's C:\path\`
	ops := []schema.Operation{{
		Type:   schema.OpAddColumn,
		Table:  "t",
		Column: &schema.Column{Name: "c", Type: schema.ColumnType{Generic: "text"}, Comment: &comment},
	}}
	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatal(err)
	}
	want := "ALTER TABLE `t` ADD COLUMN `c` TEXT COMMENT 'it''s C:\\\\path\\\\';"
	if stmts[0] != want {
		t.Errorf("got  %s\nwant %s", stmts[0], want)
	}
}

// Every identifier in every generated statement goes through backtick.
func TestGenerateSQL_QuotesAllIdentifiers(t *testing.T) {
	tbl := "t`1"
	col := "c`1"
	ops := []schema.Operation{
		{
			Type:  schema.OpCreateTable,
			Table: tbl,
			TableDef: &schema.Table{
				Name:        tbl,
				Columns:     []*schema.Column{{Name: col, Type: schema.ColumnType{Generic: "integer"}}},
				PrimaryKey:  []string{col},
				Indexes:     []*schema.Index{{Name: "i`1", Columns: []string{col}, Unique: true}},
				Checks:      []*schema.Check{{Name: "ck`1", Expr: "1 = 1"}},
				ForeignKeys: []*schema.ForeignKey{{Name: "fk`1", Columns: []string{col}, References: "r`1", RefColumns: []string{"rc`1"}, OnUpdate: "cascade"}},
			},
		},
		{Type: schema.OpDropIndex, Table: tbl, Index: &schema.Index{Name: "i`2"}},
		{Type: schema.OpDropForeignKey, Table: tbl, ForeignKey: &schema.ForeignKey{Name: "fk`2"}},
		{Type: schema.OpAddCheck, Table: tbl, Check: &schema.Check{Name: "ck`3", Expr: "2 = 2"}},
		{Type: schema.OpDropCheck, Table: tbl, Check: &schema.Check{Name: "ck`2"}},
		{Type: schema.OpDropColumn, Table: tbl, Column: &schema.Column{Name: "c`2"}},
		{Type: schema.OpAlterColumn, Table: tbl, OldColumn: &schema.Column{Name: col, Type: schema.ColumnType{Generic: "integer"}}, NewColumn: &schema.Column{Name: col, Type: schema.ColumnType{Generic: "bigint"}}},
		{Type: schema.OpDropTable, Table: tbl},
	}
	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatal(err)
	}
	sql := strings.Join(stmts, "\n")
	for _, want := range []string{
		"CREATE TABLE `t``1` (",
		"`c``1` INT",
		"PRIMARY KEY (`c``1`)",
		"CONSTRAINT `ck``1` CHECK (1 = 1)",
		"CREATE UNIQUE INDEX `i``1` ON `t``1` (`c``1`);",
		"ALTER TABLE `t``1` ADD CONSTRAINT `fk``1` FOREIGN KEY (`c``1`) REFERENCES `r``1` (`rc``1`) ON UPDATE CASCADE;",
		"DROP INDEX `i``2` ON `t``1`;",
		"ALTER TABLE `t``1` DROP FOREIGN KEY `fk``2`;",
		"ALTER TABLE `t``1` ADD CONSTRAINT `ck``3` CHECK (2 = 2);",
		"ALTER TABLE `t``1` DROP CHECK `ck``2`;",
		"ALTER TABLE `t``1` DROP COLUMN `c``2`;",
		"ALTER TABLE `t``1` MODIFY COLUMN `c``1` BIGINT;",
		"DROP TABLE IF EXISTS `t``1`;",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("missing %s in:\n%s", want, sql)
		}
	}
}

func TestGenerateSQL_RejectsUnknownFKAction(t *testing.T) {
	ops := []schema.Operation{{
		Type:       schema.OpAddForeignKey,
		Table:      "posts",
		ForeignKey: &schema.ForeignKey{Name: "fk", Columns: []string{"a"}, References: "users", RefColumns: []string{"id"}, OnUpdate: "cascade; DROP TABLE users"},
	}}
	if _, err := GenerateSQL(ops); err == nil {
		t.Fatal("expected an error for an unknown referential action")
	}
}

func TestMapType_RejectsNonNumericParameters(t *testing.T) {
	if _, err := MapType(schema.ColumnType{Generic: "varchar", Parameters: []string{"1); DROP TABLE users; --"}}); err == nil {
		t.Fatal("expected an error for a non-numeric type parameter")
	}
}

func TestMySQLDefault_EscapesLiteral(t *testing.T) {
	def := `it's a\b`
	got := mysqlDefault(&def, "varchar", "", false)
	if got == nil || *got != `'it''s a\\b'` {
		t.Fatalf("mysqlDefault = %v", got)
	}
	// With NO_BACKSLASH_ESCAPES a backslash is a backslash.
	if got := mysqlDefault(&def, "varchar", "", true); got == nil || *got != `'it''s a\b'` {
		t.Fatalf("mysqlDefault = %v", got)
	}
}

func TestRawLiterals(t *testing.T) {
	for in, want := range map[string]string{
		`x <> 'a\\' OR y = 'it''s'`:   `x <> 'a\' OR y = 'it''s'`,
		`y = 'a\nb' AND z LIKE 'a\%'`: "y = 'a\nb' AND z LIKE 'a\\%'",
		"`a\\b` = 'c'":                "`a\\b` = 'c'",
	} {
		if got := rawLiterals(in); got != want {
			t.Errorf("rawLiterals(%s) = %q, want %q", in, got, want)
		}
	}
}
