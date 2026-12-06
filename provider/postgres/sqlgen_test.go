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

func strPtr(s string) *string { return &s }

func alterColumnSQL(t *testing.T, old, new *schema.Column) []string {
	t.Helper()
	stmts, err := GenerateSQL([]schema.Operation{{
		Type: schema.OpAlterColumn, Table: "users", SchemaName: "public",
		OldColumn: old, NewColumn: new,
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
	plain := &schema.Column{Name: "email", Type: schema.ColumnType{Generic: "text"}}
	unique := &schema.Column{Name: "email", Type: schema.ColumnType{Generic: "text"}, Unique: true}

	requireStmts(t, alterColumnSQL(t, plain, unique),
		`ALTER TABLE "users" ADD UNIQUE ("email");`)

	// The introspected constraint name is used to drop it...
	introspected := *unique
	introspected.UniqueName = "users_email_uq"
	requireStmts(t, alterColumnSQL(t, &introspected, plain),
		`ALTER TABLE "users" DROP CONSTRAINT "users_email_uq";`)

	// ...falling back to PostgreSQL's default name when it isn't known.
	requireStmts(t, alterColumnSQL(t, unique, plain),
		`ALTER TABLE "users" DROP CONSTRAINT "users_email_key";`)
}

func TestGenerateSQL_AlterColumnIdentity(t *testing.T) {
	plain := &schema.Column{Name: "id", Type: schema.ColumnType{Generic: "bigint"}}
	always := &schema.Column{Name: "id", Type: schema.ColumnType{Generic: "bigint"}, NotNull: true, Generated: strPtr("always")}
	byDefault := &schema.Column{Name: "id", Type: schema.ColumnType{Generic: "bigint"}, NotNull: true, Generated: strPtr("by_default")}

	// NOT NULL must be set before the identity is added.
	requireStmts(t, alterColumnSQL(t, plain, always),
		`ALTER TABLE "users" ALTER COLUMN "id" SET NOT NULL;`,
		`ALTER TABLE "users" ALTER COLUMN "id" ADD GENERATED ALWAYS AS IDENTITY;`)

	requireStmts(t, alterColumnSQL(t, always, byDefault),
		`ALTER TABLE "users" ALTER COLUMN "id" SET GENERATED BY DEFAULT;`)

	// The identity must be dropped before NOT NULL can be.
	requireStmts(t, alterColumnSQL(t, byDefault, plain),
		`ALTER TABLE "users" ALTER COLUMN "id" DROP IDENTITY;`,
		`ALTER TABLE "users" ALTER COLUMN "id" DROP NOT NULL;`)

	// A default must be dropped before the identity is added.
	withDefault := &schema.Column{Name: "id", Type: schema.ColumnType{Generic: "bigint"}, NotNull: true, Default: strPtr("0")}
	requireStmts(t, alterColumnSQL(t, withDefault, always),
		`ALTER TABLE "users" ALTER COLUMN "id" DROP DEFAULT;`,
		`ALTER TABLE "users" ALTER COLUMN "id" ADD GENERATED ALWAYS AS IDENTITY;`)
}

func TestGenerateSQL_AlterColumnSerial(t *testing.T) {
	serial := &schema.Column{Name: "id", Type: schema.ColumnType{Generic: "serial"}, NotNull: true}
	integer := &schema.Column{Name: "id", Type: schema.ColumnType{Generic: "integer"}, NotNull: true}

	requireStmts(t, alterColumnSQL(t, serial, integer),
		`ALTER TABLE "users" ALTER COLUMN "id" TYPE INTEGER;`,
		`ALTER TABLE "users" ALTER COLUMN "id" DROP DEFAULT;`)

	_, err := GenerateSQL([]schema.Operation{{
		Type: schema.OpAlterColumn, Table: "users", OldColumn: integer, NewColumn: serial,
	}})
	if err == nil || !strings.Contains(err.Error(), "generated") {
		t.Errorf("changing to serial should fail and suggest generated, got %v", err)
	}
}

func TestGenerateSQL_AddColumnWithComment(t *testing.T) {
	stmts, err := GenerateSQL([]schema.Operation{{
		Type: schema.OpAddColumn, Table: "users", SchemaName: "public",
		Column: &schema.Column{Name: "bio", Type: schema.ColumnType{Generic: "text"}, Comment: strPtr("About me")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts,
		`ALTER TABLE "users" ADD COLUMN "bio" TEXT;`,
		`COMMENT ON COLUMN "users"."bio" IS 'About me';`)
}

func alterEnum(old, new []string) ([]string, error) {
	return GenerateSQL([]schema.Operation{{
		Type: schema.OpAlterEnum, SchemaName: "public",
		Enum:    &schema.Enum{Name: "status", Values: new},
		OldEnum: &schema.Enum{Name: "status", Values: old},
	}})
}

func TestGenerateSQL_AlterEnumAddsValuesInPlace(t *testing.T) {
	stmts, err := alterEnum([]string{"b", "d"}, []string{"a", "b", "c", "d", "e"})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts,
		`ALTER TYPE "status" ADD VALUE 'a' BEFORE 'b';`,
		`ALTER TYPE "status" ADD VALUE 'c' AFTER 'b';`,
		`ALTER TYPE "status" ADD VALUE 'e' AFTER 'd';`)
}

func TestGenerateSQL_AlterEnumRejectsRemovalAndReorder(t *testing.T) {
	if _, err := alterEnum([]string{"a", "b", "c"}, []string{"a", "c"}); err == nil ||
		!strings.Contains(err.Error(), `removing values ('b')`) || !strings.Contains(err.Error(), "new enum") {
		t.Errorf("removal: got %v", err)
	}
	if _, err := alterEnum([]string{"a", "b"}, []string{"b", "a"}); err == nil ||
		!strings.Contains(err.Error(), "reordering") {
		t.Errorf("reorder: got %v", err)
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
		{Type: schema.OpDropPrimaryKey, Table: "t", SchemaName: "app", PrimaryKey: []string{"a"},
			TableDef: &schema.Table{Name: "t", PrimaryKeyName: "t_pk"}},
		{Type: schema.OpDropPrimaryKey, Table: "u", SchemaName: "public", PrimaryKey: []string{"a"},
			TableDef: &schema.Table{Name: "u"}},
		{Type: schema.OpAddPrimaryKey, Table: "t", SchemaName: "app", PrimaryKey: []string{"b", "a"},
			TableDef: &schema.Table{Name: "t"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts,
		`ALTER TABLE "app"."t" DROP CONSTRAINT "t_pk";`,
		`ALTER TABLE "u" DROP CONSTRAINT "u_pkey";`,
		`ALTER TABLE "app"."t" ADD PRIMARY KEY ("b", "a");`)
}

func TestGenerateSQL_AlterColumnToEnumCasts(t *testing.T) {
	requireStmts(t, alterColumnSQL(t,
		&schema.Column{Name: "status", Type: schema.ColumnType{Generic: "text"}},
		&schema.Column{Name: "status", Type: schema.ColumnType{Generic: "enum.status"}}),
		`ALTER TABLE "users" ALTER COLUMN "status" TYPE "status" USING "status"::"status";`)
	// There is no cast from one enum to another, so that goes through text.
	requireStmts(t, alterColumnSQL(t,
		&schema.Column{Name: "status", Type: schema.ColumnType{Generic: "enum.status", EnumSchema: "app"}},
		&schema.Column{Name: "status", Type: schema.ColumnType{Generic: "enum.status"}}),
		`ALTER TABLE "users" ALTER COLUMN "status" TYPE "status" USING "status"::text::"status";`)
}

func TestGenerateSQL_ForeignKeyRefSchema(t *testing.T) {
	fk := func(refSchema string) schema.Operation {
		return schema.Operation{Type: schema.OpAddForeignKey, Table: "orders", SchemaName: "app",
			ForeignKey: &schema.ForeignKey{Name: "fk", Columns: []string{"user_id"}, References: "users",
				RefSchema: refSchema, RefColumns: []string{"id"}}}
	}
	stmts, err := GenerateSQL([]schema.Operation{fk(""), fk("auth"), fk("public")})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts,
		// Without ref_schema the referenced table is in the table's own schema.
		`ALTER TABLE "app"."orders" ADD CONSTRAINT "fk" FOREIGN KEY ("user_id") REFERENCES "app"."users" ("id");`,
		`ALTER TABLE "app"."orders" ADD CONSTRAINT "fk" FOREIGN KEY ("user_id") REFERENCES "auth"."users" ("id");`,
		`ALTER TABLE "app"."orders" ADD CONSTRAINT "fk" FOREIGN KEY ("user_id") REFERENCES "users" ("id");`)
}

func TestGenerateSQL_PartialIndex(t *testing.T) {
	stmts, err := GenerateSQL([]schema.Operation{{Type: schema.OpAddIndex, Table: "users", SchemaName: "public",
		Index: &schema.Index{Name: "idx_active_email", Columns: []string{"email"}, Unique: true, Where: "deleted_at IS NULL"}}})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts, `CREATE UNIQUE INDEX "idx_active_email" ON "users" ("email") WHERE (deleted_at IS NULL);`)
}

func TestGenerateSQL_DropConstraintBackedIndex(t *testing.T) {
	stmts, err := GenerateSQL([]schema.Operation{{Type: schema.OpDropIndex, Table: "users", SchemaName: "public",
		Index: &schema.Index{Name: "users_a_b_key", Columns: []string{"a", "b"}, Unique: true, Constraint: true}}})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts, `ALTER TABLE "users" DROP CONSTRAINT IF EXISTS "users_a_b_key";`)
}

// Enum values are added first, so Execute can commit them before statements that use them.
func TestGenerateSQL_AddEnumValuesFirst(t *testing.T) {
	stmts, err := GenerateSQL([]schema.Operation{
		{Type: schema.OpDropColumn, Table: "t", SchemaName: "public", Column: &schema.Column{Name: "old"}},
		{Type: schema.OpAlterEnum, SchemaName: "public",
			Enum: &schema.Enum{Name: "s", Values: []string{"a", "b"}}, OldEnum: &schema.Enum{Name: "s", Values: []string{"a"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(stmts) != 2 || !IsAddEnumValue(stmts[0]) || IsAddEnumValue(stmts[1]) {
		t.Errorf("statements = %q", stmts)
	}
}

func TestGenerateSQL_TypeChangeUsing(t *testing.T) {
	g := func(generic string, params ...string) schema.ColumnType {
		return schema.ColumnType{Generic: generic, Parameters: params}
	}
	n := func(native string) schema.ColumnType { return schema.ColumnType{Native: &native} }
	const refused = "refused"
	tests := []struct {
		from, to schema.ColumnType
		want     string // the statement's suffix, or refused
	}{
		// Strict conversions get USING: invalid input fails the apply.
		{g("text"), g("integer"), `TYPE INTEGER USING "c"::INTEGER;`},
		{g("varchar", "20"), g("bigint"), `TYPE BIGINT USING "c"::BIGINT;`},
		{g("char", "3"), g("smallint"), `TYPE SMALLINT USING "c"::SMALLINT;`},
		{g("text"), g("numeric"), `TYPE NUMERIC USING "c"::NUMERIC;`},
		{g("text"), g("boolean"), `TYPE BOOLEAN USING "c"::BOOLEAN;`},
		{g("varchar", "36"), g("uuid"), `TYPE UUID USING "c"::UUID;`},
		{g("text"), g("json"), `TYPE JSON USING "c"::JSON;`},
		{g("text"), n("inet"), `TYPE inet USING "c"::inet;`},
		{g("text"), n("CIDR"), `TYPE CIDR USING "c"::CIDR;`},
		{g("text"), g("enum.status"), `TYPE "status" USING "c"::"status";`},
		// Conversions that can round or reinterpret values are refused at plan time.
		{g("text"), g("numeric", "8", "2"), refused},
		{g("varchar", "10"), g("decimal", "3"), refused},
		{g("text"), g("float"), refused},
		{g("text"), g("double"), refused},
		{g("text"), g("date"), refused},
		{g("text"), g("time"), refused},
		{g("text"), g("timestamp"), refused},
		{g("text"), g("timestamptz"), refused},
		{g("text"), g("jsonb"), refused},
		{g("text"), g("bytea"), refused},
		{g("integer"), g("boolean"), refused},
		{g("boolean"), g("smallint"), refused},
		// PostgreSQL converts these itself, rejecting values that don't fit.
		{g("varchar", "255"), g("varchar", "50"), `TYPE VARCHAR(50);`},
		{g("integer"), g("bigint"), `TYPE BIGINT;`},
		{g("integer"), g("text"), `TYPE TEXT;`},
		{g("integer"), g("numeric", "10", "2"), `TYPE NUMERIC(10, 2);`},
		{g("json"), g("jsonb"), `TYPE JSONB;`},
		{g("text"), n("citext"), `TYPE citext;`},
	}
	for _, tt := range tests {
		stmts, err := GenerateSQL([]schema.Operation{{Type: schema.OpAlterColumn, Table: "t", SchemaName: "public",
			OldColumn: &schema.Column{Name: "c", Type: tt.from}, NewColumn: &schema.Column{Name: "c", Type: tt.to}}})
		if tt.want == refused {
			if err == nil || !strings.Contains(err.Error(), `column "c" of table "t" from `+tt.from.String()+" to "+tt.to.String()) ||
				!strings.Contains(err.Error(), "Migrate it by hand") {
				t.Errorf("%s -> %s: expected a refusal, got %q, %v", tt.from.String(), tt.to.String(), stmts, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s -> %s: %v", tt.from.String(), tt.to.String(), err)
			continue
		}
		if len(stmts) != 1 || !strings.HasSuffix(stmts[0], tt.want) {
			t.Errorf("%s -> %s: got %q, want suffix %q", tt.from.String(), tt.to.String(), stmts, tt.want)
		}
	}
}

func TestGenerateSQL_CreateSchema(t *testing.T) {
	stmts, err := GenerateSQL([]schema.Operation{{Type: schema.OpCreateSchema, SchemaName: `odd"name`}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `CREATE SCHEMA IF NOT EXISTS "odd""name";`; len(stmts) != 1 || stmts[0] != want {
		t.Errorf("got %q, want %q", stmts, want)
	}
}

func TestMapType_EnumIsQualifiedWithItsSchema(t *testing.T) {
	for _, tc := range []struct {
		ct   schema.ColumnType
		want string
	}{
		{schema.ColumnType{Generic: "enum.status"}, `"status"`},
		{schema.ColumnType{Generic: "enum.status", EnumSchema: "public"}, `"status"`},
		{schema.ColumnType{Generic: "enum.level", EnumSchema: `my"app`}, `"my""app"."level"`},
		{schema.ColumnType{Generic: "enum.level", EnumSchema: "analytics"}, `"analytics"."level"`},
	} {
		if got, err := MapType(tc.ct); err != nil || got != tc.want {
			t.Errorf("MapType(%+v) = %s, %v; want %s", tc.ct, got, err, tc.want)
		}
	}
}

func TestGenerateSQL_ComputedColumns(t *testing.T) {
	expr := "price * 2"
	stored := &schema.Column{Name: "total", Type: schema.ColumnType{Generic: "integer"}, Computed: &expr, Stored: true, NotNull: true}
	stmts, err := GenerateSQL([]schema.Operation{{Type: schema.OpAddColumn, Table: "users", Column: stored}})
	if err != nil {
		t.Fatal(err)
	}
	requireStmts(t, stmts, `ALTER TABLE "users" ADD COLUMN "total" INTEGER GENERATED ALWAYS AS (price * 2) STORED NOT NULL;`)

	// Computed to plain keeps the values.
	plain := &schema.Column{Name: "total", Type: schema.ColumnType{Generic: "integer"}, NotNull: true}
	requireStmts(t, alterColumnSQL(t, stored, plain), `ALTER TABLE "users" ALTER COLUMN "total" DROP EXPRESSION;`)

	// Virtual computed columns and in-place expression changes are refused.
	virtual := *stored
	virtual.Stored = false
	if _, err := GenerateSQL([]schema.Operation{{Type: schema.OpAddColumn, Table: "users", Column: &virtual}}); err == nil {
		t.Error("expected an error for a virtual computed column")
	}
	if _, err := GenerateSQL([]schema.Operation{{Type: schema.OpAlterColumn, Table: "users", OldColumn: plain, NewColumn: stored}}); err == nil {
		t.Error("expected an error for making a column computed in place")
	}
}
