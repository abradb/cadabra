package postgres

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestGenerateSQL_CreateTable(t *testing.T) {
	defaultNow := "now()"
	ops := []schema.Operation{{
		Type:       schema.OpCreateTable,
		Table:      "users",
		SchemaName: "public",
		TableDef: &schema.Table{
			Name:       "users",
			SchemaName: "public",
			Columns: []*schema.Column{
				{Name: "id", Type: schema.ColumnType{Generic: "serial"}, PrimaryKey: true},
				{Name: "email", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"255"}}, NotNull: true, Unique: true},
				{Name: "created_at", Type: schema.ColumnType{Generic: "timestamp"}, Default: &defaultNow},
			},
			PrimaryKey: []string{"id"},
			Indexes:    []*schema.Index{{Name: "idx_email", Columns: []string{"email"}, Unique: true}},
		},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}

	if len(stmts) < 2 {
		t.Fatalf("expected at least 2 statements, got %d", len(stmts))
	}

	// Check CREATE TABLE
	if !strings.Contains(stmts[0], "CREATE TABLE") {
		t.Errorf("expected CREATE TABLE, got: %s", stmts[0])
	}
	if !strings.Contains(stmts[0], "SERIAL") {
		t.Errorf("expected SERIAL type, got: %s", stmts[0])
	}
	if !strings.Contains(stmts[0], "VARCHAR(255)") {
		t.Errorf("expected VARCHAR(255), got: %s", stmts[0])
	}
	if !strings.Contains(stmts[0], "NOT NULL") {
		t.Errorf("expected NOT NULL, got: %s", stmts[0])
	}
	if !strings.Contains(stmts[0], "PRIMARY KEY") {
		t.Errorf("expected PRIMARY KEY, got: %s", stmts[0])
	}

	// Check CREATE INDEX
	if !strings.Contains(stmts[1], "CREATE UNIQUE INDEX") {
		t.Errorf("expected CREATE UNIQUE INDEX, got: %s", stmts[1])
	}
}

func TestGenerateSQL_AddColumn(t *testing.T) {
	ops := []schema.Operation{{
		Type:       schema.OpAddColumn,
		Table:      "users",
		SchemaName: "public",
		Column:     &schema.Column{Name: "phone", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"20"}}},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if len(stmts) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(stmts))
	}
	if !strings.Contains(stmts[0], "ADD COLUMN") {
		t.Errorf("expected ADD COLUMN, got: %s", stmts[0])
	}
}

func TestGenerateSQL_AlterColumnType(t *testing.T) {
	ops := []schema.Operation{{
		Type:       schema.OpAlterColumn,
		Table:      "users",
		SchemaName: "public",
		OldColumn:  &schema.Column{Name: "name", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"100"}}},
		NewColumn:  &schema.Column{Name: "name", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"255"}}},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if len(stmts) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(stmts))
	}
	if !strings.Contains(stmts[0], "ALTER COLUMN") && !strings.Contains(stmts[0], "TYPE") {
		t.Errorf("expected ALTER COLUMN TYPE, got: %s", stmts[0])
	}
}

func TestGenerateSQL_CreateEnum(t *testing.T) {
	ops := []schema.Operation{{
		Type:       schema.OpCreateEnum,
		SchemaName: "public",
		Enum:       &schema.Enum{Name: "status", SchemaName: "public", Values: []string{"active", "inactive"}},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if len(stmts) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(stmts))
	}
	if !strings.Contains(stmts[0], "CREATE TYPE") {
		t.Errorf("expected CREATE TYPE, got: %s", stmts[0])
	}
	if !strings.Contains(stmts[0], "ENUM") {
		t.Errorf("expected ENUM, got: %s", stmts[0])
	}
	if !strings.Contains(stmts[0], "'active'") {
		t.Errorf("expected 'active', got: %s", stmts[0])
	}
}

func TestGenerateSQL_AddCheck(t *testing.T) {
	ops := []schema.Operation{{
		Type:       schema.OpAddCheck,
		Table:      "products",
		SchemaName: "public",
		Check:      &schema.Check{Name: "price_positive", Expr: "price > 0"},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if len(stmts) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(stmts))
	}
	if !strings.Contains(stmts[0], "ADD CONSTRAINT") {
		t.Errorf("expected ADD CONSTRAINT, got: %s", stmts[0])
	}
	if !strings.Contains(stmts[0], "CHECK") {
		t.Errorf("expected CHECK, got: %s", stmts[0])
	}
}

func TestGenerateSQL_ColumnComment(t *testing.T) {
	comment := "User email"
	oldComment := "Old comment"
	ops := []schema.Operation{{
		Type:       schema.OpAlterColumn,
		Table:      "users",
		SchemaName: "public",
		OldColumn:  &schema.Column{Name: "email", Type: schema.ColumnType{Generic: "text"}, Comment: &oldComment},
		NewColumn:  &schema.Column{Name: "email", Type: schema.ColumnType{Generic: "text"}, Comment: &comment},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if len(stmts) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(stmts))
	}
	if !strings.Contains(stmts[0], "COMMENT ON COLUMN") {
		t.Errorf("expected COMMENT ON COLUMN, got: %s", stmts[0])
	}
}

func TestGenerateSQL_IdentityColumn(t *testing.T) {
	gen := "always"
	ops := []schema.Operation{{
		Type:       schema.OpCreateTable,
		Table:      "users",
		SchemaName: "public",
		TableDef: &schema.Table{
			Name:       "users",
			SchemaName: "public",
			Columns: []*schema.Column{
				{Name: "id", Type: schema.ColumnType{Generic: "bigint"}, Generated: &gen},
			},
		},
	}}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if !strings.Contains(stmts[0], "GENERATED ALWAYS AS IDENTITY") {
		t.Errorf("expected GENERATED ALWAYS AS IDENTITY, got: %s", stmts[0])
	}
}

func TestGenerateSQL_NewTableForeignKeysComeLast(t *testing.T) {
	// posts is created before users, so its foreign key can only be added once both exist.
	ops := []schema.Operation{
		{Type: schema.OpCreateTable, Table: "posts", SchemaName: "public", TableDef: &schema.Table{
			Name: "posts", SchemaName: "public",
			Columns:     []*schema.Column{{Name: "user_id", Type: schema.ColumnType{Generic: "integer"}}},
			ForeignKeys: []*schema.ForeignKey{{Name: "fk_posts_user", Columns: []string{"user_id"}, References: "users", RefColumns: []string{"id"}}},
		}},
		{Type: schema.OpCreateTable, Table: "users", SchemaName: "public", TableDef: &schema.Table{
			Name: "users", SchemaName: "public",
			Columns: []*schema.Column{{Name: "id", Type: schema.ColumnType{Generic: "serial"}, PrimaryKey: true}},
		}},
	}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	last := stmts[len(stmts)-1]
	if !strings.Contains(last, "FOREIGN KEY") {
		t.Fatalf("expected the foreign key last, got:\n%s", strings.Join(stmts, "\n"))
	}
	for _, s := range stmts[:len(stmts)-1] {
		if strings.Contains(s, "FOREIGN KEY") {
			t.Errorf("foreign key emitted before all tables exist:\n%s", strings.Join(stmts, "\n"))
		}
	}
}

func TestGenerateSQL_DropIndexQuotesSchemaSeparately(t *testing.T) {
	ops := []schema.Operation{
		{Type: schema.OpDropIndex, Table: "posts", SchemaName: "app", Index: &schema.Index{Name: "idx_title"}},
		{Type: schema.OpDropIndex, Table: "posts", SchemaName: "public", Index: &schema.Index{Name: "idx_title"}},
	}

	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if stmts[0] != `DROP INDEX IF EXISTS "app"."idx_title";` {
		t.Errorf("got %s", stmts[0])
	}
	if stmts[1] != `DROP INDEX IF EXISTS "idx_title";` {
		t.Errorf("got %s", stmts[1])
	}
}
