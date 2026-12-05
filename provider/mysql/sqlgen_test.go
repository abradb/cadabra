package mysql

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestGenerateSQL_CreateTable(t *testing.T) {
	ops := []schema.Operation{{
		Type:       schema.OpCreateTable,
		Table:      "users",
		SchemaName: "",
		TableDef: &schema.Table{
			Name: "users",
			Columns: []*schema.Column{
				{Name: "id", Type: schema.ColumnType{Generic: "serial"}, PrimaryKey: true},
				{Name: "email", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"255"}}, NotNull: true, Unique: true},
			},
			PrimaryKey: []string{"id"},
		},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if len(stmts) < 1 {
		t.Fatal("expected at least 1 statement")
	}
	if !strings.Contains(stmts[0], "CREATE TABLE") {
		t.Errorf("expected CREATE TABLE, got: %s", stmts[0])
	}
	if !strings.Contains(stmts[0], "AUTO_INCREMENT") {
		t.Errorf("expected AUTO_INCREMENT for serial, got: %s", stmts[0])
	}
	// MySQL uses backticks
	if !strings.Contains(stmts[0], "`users`") {
		t.Errorf("expected backtick quoting, got: %s", stmts[0])
	}
}

func TestGenerateSQL_AddColumn(t *testing.T) {
	ops := []schema.Operation{{
		Type:  schema.OpAddColumn,
		Table: "users",
		Column: &schema.Column{
			Name: "phone",
			Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"20"}},
		},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if !strings.Contains(stmts[0], "ADD COLUMN") {
		t.Errorf("expected ADD COLUMN, got: %s", stmts[0])
	}
}

func TestGenerateSQL_AlterColumn(t *testing.T) {
	ops := []schema.Operation{{
		Type:      schema.OpAlterColumn,
		Table:     "users",
		OldColumn: &schema.Column{Name: "name", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"100"}}},
		NewColumn: &schema.Column{Name: "name", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"255"}}, NotNull: true},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if !strings.Contains(stmts[0], "MODIFY COLUMN") {
		t.Errorf("expected MODIFY COLUMN, got: %s", stmts[0])
	}
}

func TestGenerateSQL_AddCheck(t *testing.T) {
	ops := []schema.Operation{{
		Type:  schema.OpAddCheck,
		Table: "products",
		Check: &schema.Check{Name: "price_positive", Expr: "price > 0"},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if !strings.Contains(stmts[0], "ADD CONSTRAINT") {
		t.Errorf("expected ADD CONSTRAINT, got: %s", stmts[0])
	}
	if !strings.Contains(stmts[0], "CHECK") {
		t.Errorf("expected CHECK, got: %s", stmts[0])
	}
}

func TestGenerateSQL_ColumnComment(t *testing.T) {
	comment := "User email address"
	ops := []schema.Operation{{
		Type:       schema.OpCreateTable,
		Table:      "users",
		SchemaName: "",
		TableDef: &schema.Table{
			Name: "users",
			Columns: []*schema.Column{
				{Name: "email", Type: schema.ColumnType{Generic: "text"}, Comment: &comment},
			},
		},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if !strings.Contains(stmts[0], "COMMENT 'User email address'") {
		t.Errorf("expected COMMENT in column def, got: %s", stmts[0])
	}
}

func TestGenerateSQL_EnumOpsNoop(t *testing.T) {
	// MySQL handles enums inline, enum ops should return nil
	ops := []schema.Operation{{
		Type:       schema.OpCreateEnum,
		SchemaName: "public",
		Enum:       &schema.Enum{Name: "status", Values: []string{"a", "b"}},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if len(stmts) != 0 {
		t.Errorf("expected 0 statements for MySQL enum ops, got %d", len(stmts))
	}
}

func TestGenerateSQL_CreateTableIncludesChecks(t *testing.T) {
	ops := []schema.Operation{{
		Type: schema.OpCreateTable, Table: "users",
		TableDef: &schema.Table{
			Name:    "users",
			Columns: []*schema.Column{{Name: "age", Type: schema.ColumnType{Generic: "integer"}}},
			Checks:  []*schema.Check{{Name: "age_positive", Expr: "age > 0"}},
		},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if !strings.Contains(stmts[0], "CONSTRAINT `age_positive` CHECK (age > 0)") {
		t.Errorf("expected inline check constraint, got: %s", stmts[0])
	}
}

func TestGenerateSQL_NewTableForeignKeysComeLast(t *testing.T) {
	ops := []schema.Operation{
		{Type: schema.OpCreateTable, Table: "posts", TableDef: &schema.Table{
			Name:        "posts",
			Columns:     []*schema.Column{{Name: "user_id", Type: schema.ColumnType{Generic: "integer"}}},
			ForeignKeys: []*schema.ForeignKey{{Name: "fk_posts_user", Columns: []string{"user_id"}, References: "users", RefColumns: []string{"id"}}},
		}},
		{Type: schema.OpCreateTable, Table: "users", TableDef: &schema.Table{
			Name:    "users",
			Columns: []*schema.Column{{Name: "id", Type: schema.ColumnType{Generic: "serial"}, PrimaryKey: true}},
		}},
	}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if !strings.Contains(stmts[len(stmts)-1], "FOREIGN KEY") || strings.Count(strings.Join(stmts, "\n"), "FOREIGN KEY") != 1 {
		t.Errorf("expected the foreign key once, last:\n%s", strings.Join(stmts, "\n"))
	}
}
