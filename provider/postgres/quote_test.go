package postgres

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestQuoteIdent(t *testing.T) {
	cases := map[string]string{
		"users":      `"users"`,
		`a"b`:        `"a""b"`,
		"a`b":        "\"a`b\"",
		"it's":       `"it's"`,
		"a;b":        `"a;b"`,
		"with space": `"with space"`,
		`x" (id int); DROP TABLE victim; CREATE TABLE "y`: `"x"" (id int); DROP TABLE victim; CREATE TABLE ""y"`,
	}
	for in, want := range cases {
		if got := quoteIdent(in); got != want {
			t.Errorf("quoteIdent(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestQuoteLiteral(t *testing.T) {
	cases := map[string]string{
		"plain":      `'plain'`,
		"it's":       `'it''s'`,
		`back\slash`: `'back\slash'`,
	}
	for in, want := range cases {
		if got := quoteLiteral(in); got != want {
			t.Errorf("quoteLiteral(%q) = %s, want %s", in, got, want)
		}
	}
}

// Every identifier in every generated statement goes through quoteIdent.
func TestGenerateSQL_QuotesAllIdentifiers(t *testing.T) {
	tbl := `t"1`
	col := `c"1`
	comment := `it's a \ comment`
	ops := []schema.Operation{
		{Type: schema.OpCreateEnum, SchemaName: `s"1`, Enum: &schema.Enum{Name: `e"1`, Values: []string{"a'b"}}},
		{
			Type:       schema.OpCreateTable,
			Table:      tbl,
			SchemaName: `s"1`,
			TableDef: &schema.Table{
				Name: tbl,
				Columns: []*schema.Column{
					{Name: col, Type: schema.ColumnType{Generic: "integer"}, Comment: &comment},
					{Name: `k"1`, Type: schema.ColumnType{Generic: `enum.e"1`}},
				},
				PrimaryKey:  []string{col},
				Indexes:     []*schema.Index{{Name: `i"1`, Columns: []string{col}}},
				Checks:      []*schema.Check{{Name: `ck"1`, Expr: "1 = 1"}},
				ForeignKeys: []*schema.ForeignKey{{Name: `fk"1`, Columns: []string{col}, References: `r"1`, RefColumns: []string{`rc"1`}, OnDelete: "set null"}},
			},
		},
		{Type: schema.OpDropIndex, Table: tbl, SchemaName: `s"1`, Index: &schema.Index{Name: `i"2`}},
		{Type: schema.OpDropForeignKey, Table: tbl, ForeignKey: &schema.ForeignKey{Name: `fk"2`}},
		{Type: schema.OpDropCheck, Table: tbl, Check: &schema.Check{Name: `ck"2`}},
		{Type: schema.OpDropColumn, Table: tbl, Column: &schema.Column{Name: `c"2`}},
		{Type: schema.OpAlterEnum, Enum: &schema.Enum{Name: `e"1`, Values: []string{"a'b", "c'd"}}, OldEnum: &schema.Enum{Name: `e"1`, Values: []string{"a'b"}}},
		{Type: schema.OpDropEnum, Enum: &schema.Enum{Name: `e"1`}},
		{Type: schema.OpDropTable, Table: tbl},
	}
	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatal(err)
	}
	sql := strings.Join(stmts, "\n")
	for _, want := range []string{
		`CREATE TYPE "s""1"."e""1" AS ENUM ('a''b');`,
		`CREATE TABLE "s""1"."t""1" (`,
		`"c""1" INTEGER`,
		`"k""1" "e""1"`,
		`PRIMARY KEY ("c""1")`,
		`CREATE INDEX "i""1" ON "s""1"."t""1" ("c""1");`,
		`ALTER TABLE "s""1"."t""1" ADD CONSTRAINT "ck""1" CHECK (1 = 1);`,
		`COMMENT ON COLUMN "s""1"."t""1"."c""1" IS 'it''s a \ comment';`,
		`ADD CONSTRAINT "fk""1" FOREIGN KEY ("c""1") REFERENCES "s""1"."r""1" ("rc""1") ON DELETE SET NULL;`,
		`DROP INDEX IF EXISTS "s""1"."i""2";`,
		`ALTER TABLE "t""1" DROP CONSTRAINT IF EXISTS "fk""2";`,
		`ALTER TABLE "t""1" DROP CONSTRAINT IF EXISTS "ck""2";`,
		`ALTER TABLE "t""1" DROP COLUMN "c""2";`,
		`ALTER TYPE "e""1" ADD VALUE 'c''d' AFTER 'a''b';`,
		`DROP TYPE IF EXISTS "e""1";`,
		`DROP TABLE IF EXISTS "t""1";`,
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
		ForeignKey: &schema.ForeignKey{Name: "fk", Columns: []string{"a"}, References: "users", RefColumns: []string{"id"}, OnDelete: "cascade; DROP TABLE users"},
	}}
	if _, err := GenerateSQL(ops); err == nil {
		t.Fatal("expected an error for an unknown referential action")
	}
}

func TestMapType_RejectsNonNumericParameters(t *testing.T) {
	if _, err := MapType(schema.ColumnType{Generic: "varchar", Parameters: []string{"1); DROP TABLE users; --"}}); err == nil {
		t.Fatal("expected an error for a non-numeric type parameter")
	}
	if got, err := MapType(schema.ColumnType{Generic: "numeric", Parameters: []string{"10", "2"}}); err != nil || got != "NUMERIC(10, 2)" {
		t.Fatalf("MapType(numeric(10,2)) = %q, %v", got, err)
	}
}
