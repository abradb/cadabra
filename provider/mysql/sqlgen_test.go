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
	// MySQL has no enum types, and NormalizeSchema turns enum blocks into ENUM column
	// types, so an enum operation can't reach GenerateSQL. Silently skipping one would
	// plan it forever.
	ops := []schema.Operation{{
		Type:       schema.OpCreateEnum,
		SchemaName: "public",
		Enum:       &schema.Enum{Name: "status", Values: []string{"a", "b"}},
	}}

	_, err := GenerateSQL(ops)
	if err == nil || !strings.Contains(err.Error(), "no standalone enum types") {
		t.Fatalf("expected an error, got %v", err)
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

// Tables in a schema other than "public" are in another database on the same server, so
// their names are qualified with it.
func TestGenerateSQL_OtherDatabaseIsQualified(t *testing.T) {
	events := &schema.Table{
		Name: "events", SchemaName: "analytics", PrimaryKey: []string{"id"},
		Columns: []*schema.Column{
			{Name: "id", Type: schema.ColumnType{Generic: "integer"}, NotNull: true, PrimaryKey: true},
			{Name: "user_id", Type: schema.ColumnType{Generic: "integer"}},
		},
		Indexes: []*schema.Index{{Name: "idx_user", Columns: []string{"user_id"}}},
		ForeignKeys: []*schema.ForeignKey{
			{Name: "fk_events_user", Columns: []string{"user_id"}, References: "users", RefSchema: "app", RefColumns: []string{"id"}},
			{Name: "fk_events_parent", Columns: []string{"id"}, References: "parents", RefColumns: []string{"id"}},
		},
	}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpCreateTable, Table: "events", SchemaName: "analytics", TableDef: events},
		{Type: schema.OpAddColumn, Table: "events", SchemaName: "analytics", Column: &schema.Column{Name: "x", Type: schema.ColumnType{Generic: "text"}}},
		{Type: schema.OpDropIndex, Table: "events", SchemaName: "analytics", Index: &schema.Index{Name: "old"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(stmts, "\n")
	for _, want := range []string{
		"CREATE TABLE `analytics`.`events` (",
		"CREATE INDEX `idx_user` ON `analytics`.`events` (`user_id`);",
		"ALTER TABLE `analytics`.`events` ADD COLUMN `x` TEXT;",
		"DROP INDEX `old` ON `analytics`.`events`;",
		// NormalizeSchema turns ref_schema = "public" into the db block's database name.
		"ALTER TABLE `analytics`.`events` ADD CONSTRAINT `fk_events_user` FOREIGN KEY (`user_id`) REFERENCES `app`.`users` (`id`);",
		// Without ref_schema, the referenced table is in the table's own database.
		"REFERENCES `analytics`.`parents` (`id`);",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestNormalizeSchema_DatabaseNameIsPublic(t *testing.T) {
	s := &schema.Schema{
		Database: schema.DatabaseConfig{Type: "mysql", Config: map[string]string{"name": "app"}},
		Tables: []*schema.Table{
			{Name: "users", SchemaName: "app"},
			{Name: "events", SchemaName: "analytics", ForeignKeys: []*schema.ForeignKey{{Name: "fk", RefSchema: "public"}}},
			{Name: "orders", SchemaName: "public", ForeignKeys: []*schema.ForeignKey{{Name: "fk", RefSchema: "app"}}},
		},
	}
	NormalizeSchema(s)
	if s.Tables[0].SchemaName != "public" {
		t.Errorf("users schema = %q", s.Tables[0].SchemaName)
	}
	if got := s.Tables[1].ForeignKeys[0].RefSchema; got != "app" {
		t.Errorf("events fk ref_schema = %q, want app", got)
	}
	if got := s.Tables[2].ForeignKeys[0].RefSchema; got != "" {
		t.Errorf("orders fk ref_schema = %q, want empty (its own database)", got)
	}
}

// GenerateSQL puts the combined ALTER TABLE at the position of the table's last column,
// index or key operation, which relies on the order schema.Diff produces: foreign keys
// and checks it drops come before the combined statement, and those it adds after it.
// This pins that order, starting from schema.Diff rather than hand-written operations.
func TestGenerateSQL_CombinedAlterPlacementFromDiff(t *testing.T) {
	col := func(name, generic string) *schema.Column {
		return &schema.Column{Name: name, Type: schema.ColumnType{Generic: generic}, NotNull: true}
	}
	parent := &schema.Table{Name: "parents", SchemaName: "public", PrimaryKey: []string{"id"},
		Columns: []*schema.Column{{Name: "id", Type: schema.ColumnType{Generic: "integer"}, NotNull: true, PrimaryKey: true}}}
	current := &schema.Table{Name: "orders", SchemaName: "public", PrimaryKey: []string{"id"},
		Columns: []*schema.Column{col("id", "serial"), col("parent_id", "integer"), col("old", "text")},
		Indexes: []*schema.Index{{Name: "idx_old", Columns: []string{"old"}}},
		ForeignKeys: []*schema.ForeignKey{{Name: "fk_old", Columns: []string{"parent_id"}, References: "parents",
			RefColumns: []string{"id"}}},
		Checks: []*schema.Check{{Name: "ck_old", Expr: "id > 0"}},
	}
	desired := &schema.Table{Name: "orders", SchemaName: "public", PrimaryKey: []string{"tenant_id", "id"},
		Columns:     []*schema.Column{col("id", "serial"), col("parent_id", "integer"), col("tenant_id", "integer")},
		Indexes:     []*schema.Index{{Name: "idx_id", Columns: []string{"id"}}},
		ForeignKeys: []*schema.ForeignKey{{Name: "fk_new", Columns: []string{"parent_id"}, References: "parents", RefColumns: []string{"id"}}},
		Checks:      []*schema.Check{{Name: "ck_new", Expr: "tenant_id > 0"}},
	}
	ops := schema.Diff(&schema.Schema{Tables: []*schema.Table{parent, desired}}, &schema.Schema{Tables: []*schema.Table{parent, current}})
	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatal(err)
	}
	pos := func(substr string) int {
		for i, s := range stmts {
			if strings.Contains(s, substr) {
				return i
			}
		}
		t.Fatalf("no statement contains %q:\n%s", substr, strings.Join(stmts, "\n"))
		return -1
	}
	combined := pos("DROP PRIMARY KEY")
	for _, part := range []string{"ADD COLUMN `tenant_id`", "ADD PRIMARY KEY (`tenant_id`, `id`)", "ADD INDEX `idx_id`"} {
		if pos(part) != combined {
			t.Errorf("%q should be part of the combined ALTER TABLE:\n%s", part, strings.Join(stmts, "\n"))
		}
	}
	if !(pos("DROP FOREIGN KEY `fk_old`") < combined && pos("DROP CHECK `ck_old`") < combined && pos("DROP COLUMN `old`") < combined) {
		t.Errorf("dropped foreign keys, checks and columns must come before the combined statement:\n%s", strings.Join(stmts, "\n"))
	}
	if !(combined < pos("ADD CONSTRAINT `fk_new`") && combined < pos("ADD CONSTRAINT `ck_new`")) {
		t.Errorf("added foreign keys and checks must come after the combined statement:\n%s", strings.Join(stmts, "\n"))
	}
}

func TestGenerateSQL_CreateSchemaCreatesDatabase(t *testing.T) {
	stmts, err := GenerateSQL([]schema.Operation{{Type: schema.OpCreateSchema, SchemaName: "odd`name"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "CREATE DATABASE IF NOT EXISTS `odd``name`;"; len(stmts) != 1 || stmts[0] != want {
		t.Errorf("got %q, want %q", stmts, want)
	}
}

func TestGenerateSQL_ComputedColumns(t *testing.T) {
	expr, comment := "price * 2", "x"
	virtual := &schema.Column{Name: "total", Type: schema.ColumnType{Generic: "integer"}, Computed: &expr, NotNull: true, Comment: &comment}
	stmts, err := GenerateSQL([]schema.Operation{{Type: schema.OpAddColumn, Table: "users", Column: virtual}})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts, "ALTER TABLE `users` ADD COLUMN `total` INT GENERATED ALWAYS AS (price * 2) VIRTUAL NOT NULL COMMENT 'x';")

	// MySQL changes a stored computed column's expression in place, and turns it into a
	// plain column.
	stored := &schema.Column{Name: "total", Type: schema.ColumnType{Generic: "integer"}, Computed: &expr, Stored: true}
	newExpr := "price * 3"
	changed := *stored
	changed.Computed = &newExpr
	requireStmts(t, alterColumnSQL(t, stored, &changed), "ALTER TABLE `users` MODIFY COLUMN `total` INT GENERATED ALWAYS AS (price * 3) STORED;")
	plain := &schema.Column{Name: "total", Type: schema.ColumnType{Generic: "integer"}}
	requireStmts(t, alterColumnSQL(t, stored, plain), "ALTER TABLE `users` MODIFY COLUMN `total` INT;")
}

func TestGenerateSQL_OnUpdateAndCollation(t *testing.T) {
	onUpdate, def := "now()", "CURRENT_TIMESTAMP"
	col := &schema.Column{Name: "at", Type: schema.ColumnType{Generic: "timestamp"}, Default: &def, OnUpdate: &onUpdate}
	text := &schema.Column{Name: "name", Type: schema.ColumnType{Generic: "text"}, Charset: "latin1", Collation: "latin1_bin"}
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpAddColumn, Table: "users", Column: col},
		{Type: schema.OpAddColumn, Table: "users", Column: text},
	})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts,
		"ALTER TABLE `users` ADD COLUMN `at` TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP;",
		"ALTER TABLE `users` ADD COLUMN `name` TEXT CHARACTER SET `latin1` COLLATE `latin1_bin`;")

	// An on_update that isn't CURRENT_TIMESTAMP is never written into SQL.
	bad := "CURRENT_TIMESTAMP; DROP TABLE users"
	col.OnUpdate = &bad
	if _, err := GenerateSQL([]schema.Operation{{Type: schema.OpAddColumn, Table: "users", Column: col}}); err == nil {
		t.Error("expected an error")
	}
}

func TestNormalizeSchema_Utf8IsUtf8mb3(t *testing.T) {
	onUpdate := "now()"
	s := &schema.Schema{Tables: []*schema.Table{{Name: "t", Columns: []*schema.Column{
		{Name: "a", Type: schema.ColumnType{Generic: "text"}, Charset: "UTF8", Collation: "utf8_bin"},
		{Name: "b", Type: schema.ColumnType{Generic: "timestamp"}, OnUpdate: &onUpdate},
	}}}}
	s.Tables[0].Charset, s.Tables[0].Collation = "utf8", "UTF8_general_ci"
	NormalizeSchema(s)
	a, b := s.Tables[0].Columns[0], s.Tables[0].Columns[1]
	if a.Charset != "utf8mb3" || a.Collation != "utf8mb3_bin" || *b.OnUpdate != "CURRENT_TIMESTAMP" {
		t.Errorf("got %+v, %+v", a, *b.OnUpdate)
	}
	if tbl := s.Tables[0]; tbl.Charset != "utf8mb3" || tbl.Collation != "utf8mb3_general_ci" {
		t.Errorf("table: %q, %q", tbl.Charset, tbl.Collation)
	}
}

// MODIFY COLUMN replaces the whole definition, so it keeps an ON UPDATE the column
// doesn't declare, and on_update = "none" removes it.
func TestGenerateSQL_ModifyKeepsOnUpdate(t *testing.T) {
	onUpdate, none, comment := "CURRENT_TIMESTAMP", "none", "changed"
	current := &schema.Column{Name: "at", Type: schema.ColumnType{Generic: "timestamp"}, OnUpdate: &onUpdate}
	declared := &schema.Column{Name: "at", Type: schema.ColumnType{Generic: "timestamp"}, Comment: &comment}
	requireStmts(t, alterColumnSQL(t, current, declared),
		"ALTER TABLE `users` MODIFY COLUMN `at` TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT 'changed';")
	declared.OnUpdate = &none
	requireStmts(t, alterColumnSQL(t, current, declared),
		"ALTER TABLE `users` MODIFY COLUMN `at` TIMESTAMP COMMENT 'changed';")
}

// A column that declares no character set or collation keeps the one it has when a
// MODIFY COLUMN changes it for another reason.
func TestGenerateSQL_ModifyKeepsCollation(t *testing.T) {
	comment := "changed"
	current := &schema.Column{Name: "name", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"10"}}, IntrospectedCollation: "latin1_bin"}
	declared := &schema.Column{Name: "name", Type: schema.ColumnType{Generic: "varchar", Parameters: []string{"10"}}, Comment: &comment}
	requireStmts(t, alterColumnSQL(t, current, declared),
		"ALTER TABLE `users` MODIFY COLUMN `name` VARCHAR(10) COLLATE `latin1_bin` COMMENT 'changed';")

	// Changing to a type without a character set doesn't carry it.
	declared.Type = schema.ColumnType{Generic: "integer"}
	requireStmts(t, alterColumnSQL(t, current, declared),
		"ALTER TABLE `users` MODIFY COLUMN `name` INT COMMENT 'changed';")
}

// A table's default character set and collation are table options of CREATE TABLE, and
// a change of them changes only the default.
func TestGenerateSQL_TableOptions(t *testing.T) {
	id := &schema.Column{Name: "id", Type: schema.ColumnType{Generic: "integer"}}
	table := &schema.Table{Name: "t", SchemaName: "public", Charset: "latin1", Collation: "latin1_bin", Columns: []*schema.Column{id}}
	stmts, err := GenerateSQL([]schema.Operation{{Type: schema.OpCreateTable, Table: "t", SchemaName: "public", TableDef: table}})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts, "CREATE TABLE `t` (\n  `id` INT\n) DEFAULT CHARACTER SET `latin1` DEFAULT COLLATE `latin1_bin`;")

	old := &schema.Table{Name: "t", SchemaName: "app", IntrospectedCollation: "utf8mb4_0900_ai_ci"}
	table.SchemaName, table.Charset, table.Collation = "app", "", "utf8mb4_bin"
	stmts, err = GenerateSQL([]schema.Operation{{Type: schema.OpAlterTable, Table: "t", SchemaName: "app", TableDef: table, OldTable: old}})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts, "ALTER TABLE `app`.`t` DEFAULT COLLATE `utf8mb4_bin`;")
}

// A column whose own character set isn't known, as from a state file, keeps the old
// table default when the plan changes the default, so MODIFY doesn't convert it.
func TestGenerateSQL_ModifyKeepsOldTableDefault(t *testing.T) {
	varchar := schema.ColumnType{Generic: "varchar", Parameters: []string{"100"}}
	old := &schema.Column{Name: "body", Type: varchar}
	new := &schema.Column{Name: "body", Type: varchar, NotNull: true}
	modify := func(table *schema.Table) ([]string, error) {
		return GenerateSQL([]schema.Operation{{Type: schema.OpAlterColumn, Table: "legacy", OldColumn: old, NewColumn: new, OldTable: table}})
	}
	for _, tc := range []struct {
		table *schema.Table
		want  string
	}{
		{nil, "ALTER TABLE `legacy` MODIFY COLUMN `body` VARCHAR(100) NOT NULL;"},
		{&schema.Table{Collation: "latin1_swedish_ci"}, "ALTER TABLE `legacy` MODIFY COLUMN `body` VARCHAR(100) COLLATE `latin1_swedish_ci` NOT NULL;"},
		{&schema.Table{Charset: "latin1"}, "ALTER TABLE `legacy` MODIFY COLUMN `body` VARCHAR(100) CHARACTER SET `latin1` NOT NULL;"},
	} {
		stmts, err := modify(tc.table)
		if err != nil {
			t.Fatal(err)
		}
		requireStmts(t, stmts, tc.want)
	}
	if _, err := modify(&schema.Table{}); err == nil || !strings.Contains(err.Error(), "doesn't know the column's own") {
		t.Errorf("err = %v", err)
	}
}

// Diff gives the column changes of a table whose default changes the current table.
func TestDiff_AlterColumnCarriesOldTable(t *testing.T) {
	varchar := schema.ColumnType{Generic: "varchar", Parameters: []string{"100"}}
	current := &schema.Table{Name: "legacy", SchemaName: "public", Collation: "latin1_swedish_ci",
		Columns: []*schema.Column{{Name: "body", Type: varchar}}}
	desired := &schema.Table{Name: "legacy", SchemaName: "public", Charset: "utf8mb4",
		Columns: []*schema.Column{{Name: "body", Type: varchar, NotNull: true}}}
	ops := schema.Diff(&schema.Schema{Database: schema.DatabaseConfig{Type: "mysql"}, Tables: []*schema.Table{desired}},
		&schema.Schema{Tables: []*schema.Table{current}})
	stmts, err := GenerateSQL(ops)
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts, "ALTER TABLE `legacy` DEFAULT CHARACTER SET `utf8mb4`;",
		"ALTER TABLE `legacy` MODIFY COLUMN `body` VARCHAR(100) COLLATE `latin1_swedish_ci` NOT NULL;")
}
