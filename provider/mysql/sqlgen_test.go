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

func TestGenerateSQL_EnumBlockRejected(t *testing.T) {
	// MySQL has no enum types. Silently skipping the operation would plan it forever.
	ops := []schema.Operation{{
		Type:       schema.OpCreateEnum,
		SchemaName: "public",
		Enum:       &schema.Enum{Name: "status", Values: []string{"a", "b"}},
	}}

	_, err := GenerateSQL(ops)
	if err == nil || !strings.Contains(err.Error(), "native(") {
		t.Fatalf("expected an error suggesting native(...), got %v", err)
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

func alterColumnSQL(t *testing.T, old, new *schema.Column) []string {
	t.Helper()
	stmts, err := GenerateSQL([]schema.Operation{{
		Type: schema.OpAlterColumn, Table: "users", OldColumn: old, NewColumn: new,
	}})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	return stmts
}

func requireStmts(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("statements:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestGenerateSQL_AlterColumnUnique(t *testing.T) {
	plain := &schema.Column{Name: "email", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"100"}}}
	unique := &schema.Column{Name: "email", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"100"}}, Unique: true}

	requireStmts(t, alterColumnSQL(t, plain, unique),
		"ALTER TABLE `users` ADD UNIQUE INDEX `email` (`email`);")
	requireStmts(t, alterColumnSQL(t, unique, plain),
		"DROP INDEX `email` ON `users`;")

	// Changing another attribute of a unique column must not add a second unique index.
	wider := *unique
	wider.Type = schema.ColumnType{Generic: "varchar", Parameters: []string{"200"}}
	requireStmts(t, alterColumnSQL(t, unique, &wider),
		"ALTER TABLE `users` MODIFY COLUMN `email` VARCHAR(200);")
}

func TestGenerateSQL_Identity(t *testing.T) {
	addColumn := func(generated string) ([]string, error) {
		return GenerateSQL([]schema.Operation{{
			Type: schema.OpAddColumn, Table: "users",
			Column: &schema.Column{Name: "id", Type: schema.ColumnType{Generic: "bigint"}, NotNull: true, Generated: &generated},
		}})
	}

	stmts, err := addColumn("by_default")
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts, "ALTER TABLE `users` ADD COLUMN `id` BIGINT NOT NULL AUTO_INCREMENT;")

	if _, err := addColumn("always"); err == nil || !strings.Contains(err.Error(), "by_default") {
		t.Errorf("expected generated = always to be rejected with a hint, got %v", err)
	}
}

func TestGenerateSQL_RejectsOperationWithoutSQL(t *testing.T) {
	col := &schema.Column{Name: "email", Type: schema.ColumnType{Generic: "text"}}
	_, err := GenerateSQL([]schema.Operation{{
		Type: schema.OpAlterColumn, Table: "users", OldColumn: col, NewColumn: col,
	}})
	if err == nil || !strings.Contains(err.Error(), `AlterColumn on column "email" of table "users"`) {
		t.Errorf("expected an error naming the operation, got %v", err)
	}
}

func TestGenerateSQL_PrimaryKey(t *testing.T) {
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropPrimaryKey, Table: "t", PrimaryKey: []string{"a"}, TableDef: &schema.Table{Name: "t"}},
		{Type: schema.OpAddPrimaryKey, Table: "t", PrimaryKey: []string{"b", "a"}, TableDef: &schema.Table{Name: "t"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// One statement: MySQL rejects a table whose AUTO_INCREMENT column starts no key
	// after any statement, which a separate DROP PRIMARY KEY can cause.
	requireStmts(t, stmts, "ALTER TABLE `t`\n  DROP PRIMARY KEY,\n  ADD PRIMARY KEY (`b`, `a`);")

	drop, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropPrimaryKey, Table: "t", PrimaryKey: []string{"a"}, TableDef: &schema.Table{Name: "t"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, drop, "ALTER TABLE `t` DROP PRIMARY KEY;")
}

func TestGenerateSQL_KeyChangesAroundAutoIncrementAreCombined(t *testing.T) {
	serial := &schema.Column{Name: "id", Type: schema.ColumnType{Generic: "serial"}, NotNull: true}
	tenant := &schema.Column{Name: "tenant_id", Type: schema.ColumnType{Generic: "integer"}, NotNull: true}
	table := &schema.Table{Name: "orders", PrimaryKey: []string{"id"}, Columns: []*schema.Column{serial}}

	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropPrimaryKey, Table: "orders", PrimaryKey: []string{"id"}, TableDef: table},
		{Type: schema.OpAddColumn, Table: "orders", Column: tenant},
		{Type: schema.OpAddColumn, Table: "orders", Column: &schema.Column{Name: "note", Type: schema.ColumnType{Generic: "text"}}},
		{Type: schema.OpAddPrimaryKey, Table: "orders", PrimaryKey: []string{"tenant_id", "id"}, TableDef: table},
		{Type: schema.OpAddIndex, Table: "orders", Index: &schema.Index{Name: "idx_orders_id", Columns: []string{"id"}}},
		{Type: schema.OpAddCheck, Table: "orders", Check: &schema.Check{Name: "c", Expr: "tenant_id > 0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts,
		"ALTER TABLE `orders`\n"+
			"  DROP PRIMARY KEY,\n"+
			"  ADD COLUMN `tenant_id` INT NOT NULL,\n"+
			"  ADD COLUMN `note` TEXT,\n"+
			"  ADD PRIMARY KEY (`tenant_id`, `id`),\n"+
			"  ADD INDEX `idx_orders_id` (`id`);",
		"ALTER TABLE `orders` ADD CONSTRAINT `c` CHECK (tenant_id > 0);")
}

func TestGenerateSQL_DropPrimaryKeyWithItsColumns(t *testing.T) {
	table := &schema.Table{Name: "t", PrimaryKey: []string{"a"}}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropPrimaryKey, Table: "t", PrimaryKey: []string{"a"}, TableDef: table},
		{Type: schema.OpDropColumn, Table: "t", Column: &schema.Column{Name: "a"}},
		{Type: schema.OpAddPrimaryKey, Table: "t", PrimaryKey: []string{"b"}, TableDef: table},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Dropping column a drops the primary key with it, so DROP PRIMARY KEY would fail.
	requireStmts(t, stmts,
		"ALTER TABLE `t` DROP COLUMN `a`;",
		"ALTER TABLE `t` ADD PRIMARY KEY (`b`);")
}

func TestGenerateSQL_UniqueIndexName(t *testing.T) {
	plain := &schema.Column{Name: "email", Type: schema.ColumnType{Generic: "text"}}
	introspected := &schema.Column{Name: "email", Type: schema.ColumnType{Generic: "text"}, Unique: true, UniqueName: "email_2"}
	declared := &schema.Column{Name: "email", Type: schema.ColumnType{Generic: "text"}, Unique: true}

	// The introspected index name is used to drop it...
	requireStmts(t, alterColumnSQL(t, introspected, plain), "DROP INDEX `email_2` ON `users`;")
	// ...falling back to the column name, which MySQL gives a column's unique index.
	requireStmts(t, alterColumnSQL(t, declared, plain), "DROP INDEX `email` ON `users`;")
}

func TestGenerateSQL_ForeignKeyRefSchema(t *testing.T) {
	stmts, err := GenerateSQL([]schema.Operation{{Type: schema.OpAddForeignKey, Table: "orders",
		ForeignKey: &schema.ForeignKey{Name: "fk", Columns: []string{"user_id"}, References: "users",
			RefSchema: "auth", RefColumns: []string{"id"}}}})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts,
		"ALTER TABLE `orders` ADD CONSTRAINT `fk` FOREIGN KEY (`user_id`) REFERENCES `auth`.`users` (`id`);")
}

func TestGenerateSQL_PartialIndexRejected(t *testing.T) {
	_, err := GenerateSQL([]schema.Operation{{Type: schema.OpAddIndex, Table: "users",
		Index: &schema.Index{Name: "idx", Columns: []string{"email"}, Where: "deleted_at IS NULL"}}})
	if err == nil || !strings.Contains(err.Error(), "partial") {
		t.Errorf("expected where to be rejected on MySQL, got %v", err)
	}
}

func fkIndexTable(indexes ...*schema.Index) *schema.Table {
	return &schema.Table{
		Name:       "posts",
		PrimaryKey: []string{"id"},
		Columns: []*schema.Column{
			{Name: "id", Type: schema.ColumnType{Generic: "integer"}},
			{Name: "user_id", Type: schema.ColumnType{Generic: "integer"}},
		},
		Indexes: indexes,
		ForeignKeys: []*schema.ForeignKey{
			{Name: "fk_user", Columns: []string{"user_id"}, References: "users", RefColumns: []string{"id"}},
		},
	}
}

func TestGenerateSQL_DropIndexUsedByForeignKey(t *testing.T) {
	idx := &schema.Index{Name: "idx_user", Columns: []string{"user_id", "id"}}
	table := fkIndexTable(idx)
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropIndex, Table: "posts", Index: idx, TableDef: table},
		{Type: schema.OpAddColumn, Table: "posts", Column: &schema.Column{Name: "x", Type: schema.ColumnType{Generic: "text"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The key is added back last, after any new index exists.
	requireStmts(t, stmts,
		"ALTER TABLE `posts` DROP FOREIGN KEY `fk_user`;",
		"DROP INDEX `idx_user` ON `posts`;",
		"ALTER TABLE `posts` ADD COLUMN `x` TEXT;",
		"ALTER TABLE `posts` ADD CONSTRAINT `fk_user` FOREIGN KEY (`user_id`) REFERENCES `users` (`id`);")
}

func TestGenerateSQL_DropIndexNotNeededByForeignKey(t *testing.T) {
	idx := &schema.Index{Name: "idx_user", Columns: []string{"user_id"}}
	other := &schema.Index{Name: "idx_user_id", Columns: []string{"user_id", "id"}}
	unrelated := &schema.Index{Name: "idx_id_user", Columns: []string{"id", "user_id"}}

	cases := map[string][]schema.Operation{
		"another index covers the key": {
			{Type: schema.OpDropIndex, Table: "posts", Index: idx, TableDef: fkIndexTable(idx, other)},
		},
		"the key is dropped too": {
			{Type: schema.OpDropForeignKey, Table: "posts", ForeignKey: fkIndexTable().ForeignKeys[0]},
			{Type: schema.OpDropIndex, Table: "posts", Index: idx, TableDef: fkIndexTable(idx)},
		},
		"the index doesn't start with the key's columns": {
			{Type: schema.OpDropIndex, Table: "posts", Index: unrelated, TableDef: fkIndexTable(unrelated)},
		},
	}
	for name, ops := range cases {
		stmts, err := GenerateSQL(ops)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(strings.Join(stmts, "\n"), "FOREIGN KEY `fk_user`") > 1 ||
			strings.Contains(strings.Join(stmts, "\n"), "ADD CONSTRAINT") {
			t.Errorf("%s: the foreign key should not be dropped and re-added:\n%s", name, strings.Join(stmts, "\n"))
		}
	}
}
