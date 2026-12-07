package schema

import (
	"strings"
	"testing"
)

func TestDiff_EmptyToTable(t *testing.T) {
	desired := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns: []*Column{
				{Name: "id", Type: ColumnType{Generic: "serial"}, PrimaryKey: true},
				{Name: "email", Type: ColumnType{Generic: "varchar", Parameters: []string{"255"}}, NotNull: true},
			},
			PrimaryKey: []string{"id"},
		}},
	}
	current := &Schema{}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpCreateTable {
		t.Errorf("expected CreateTable, got %s", ops[0].Type)
	}
}

func TestDiff_TableToEmpty(t *testing.T) {
	current := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "id", Type: ColumnType{Generic: "serial"}}},
		}},
	}
	desired := &Schema{}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpDropTable {
		t.Errorf("expected DropTable, got %s", ops[0].Type)
	}
}

func TestDiff_AddColumn(t *testing.T) {
	current := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "id", Type: ColumnType{Generic: "serial"}}},
		}},
	}
	desired := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns: []*Column{
				{Name: "id", Type: ColumnType{Generic: "serial"}},
				{Name: "email", Type: ColumnType{Generic: "varchar", Parameters: []string{"255"}}},
			},
		}},
	}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpAddColumn {
		t.Errorf("expected AddColumn, got %s", ops[0].Type)
	}
	if ops[0].Column.Name != "email" {
		t.Errorf("expected column name 'email', got %q", ops[0].Column.Name)
	}
}

func TestDiff_DropColumn(t *testing.T) {
	current := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns: []*Column{
				{Name: "id", Type: ColumnType{Generic: "serial"}},
				{Name: "old_field", Type: ColumnType{Generic: "text"}},
			},
		}},
	}
	desired := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "id", Type: ColumnType{Generic: "serial"}}},
		}},
	}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpDropColumn {
		t.Errorf("expected DropColumn, got %s", ops[0].Type)
	}
}

func TestDiff_AlterColumnType(t *testing.T) {
	current := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "name", Type: ColumnType{Generic: "varchar", Parameters: []string{"100"}}}},
		}},
	}
	desired := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "name", Type: ColumnType{Generic: "varchar", Parameters: []string{"255"}}}},
		}},
	}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpAlterColumn {
		t.Errorf("expected AlterColumn, got %s", ops[0].Type)
	}
}

func TestDiff_AlterColumnNullability(t *testing.T) {
	current := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "email", Type: ColumnType{Generic: "text"}, NotNull: false}},
		}},
	}
	desired := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "email", Type: ColumnType{Generic: "text"}, NotNull: true}},
		}},
	}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpAlterColumn {
		t.Errorf("expected AlterColumn, got %s", ops[0].Type)
	}
}

func TestDiff_AddDropIndex(t *testing.T) {
	current := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "email", Type: ColumnType{Generic: "text"}}},
		}},
	}
	desired := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "email", Type: ColumnType{Generic: "text"}}},
			Indexes:    []*Index{{Name: "idx_email", Columns: []string{"email"}, Unique: true}},
		}},
	}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpAddIndex {
		t.Errorf("expected AddIndex, got %s", ops[0].Type)
	}
}

func TestDiff_AddDropForeignKey(t *testing.T) {
	current := &Schema{
		Tables: []*Table{
			{Name: "users", SchemaName: "public", Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "serial"}}}},
			{Name: "posts", SchemaName: "public", Columns: []*Column{{Name: "user_id", Type: ColumnType{Generic: "integer"}}}},
		},
	}
	desired := &Schema{
		Tables: []*Table{
			{Name: "users", SchemaName: "public", Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "serial"}}}},
			{Name: "posts", SchemaName: "public",
				Columns:     []*Column{{Name: "user_id", Type: ColumnType{Generic: "integer"}}},
				ForeignKeys: []*ForeignKey{{Name: "fk_user", Columns: []string{"user_id"}, References: "users", RefColumns: []string{"id"}, OnDelete: "cascade"}},
			},
		},
	}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpAddForeignKey {
		t.Errorf("expected AddForeignKey, got %s", ops[0].Type)
	}
}

func TestDiff_AddDropCheck(t *testing.T) {
	current := &Schema{
		Tables: []*Table{{
			Name:       "products",
			SchemaName: "public",
			Columns:    []*Column{{Name: "price", Type: ColumnType{Generic: "numeric", Parameters: []string{"10", "2"}}}},
		}},
	}
	desired := &Schema{
		Tables: []*Table{{
			Name:       "products",
			SchemaName: "public",
			Columns:    []*Column{{Name: "price", Type: ColumnType{Generic: "numeric", Parameters: []string{"10", "2"}}}},
			Checks:     []*Check{{Name: "price_positive", Expr: "price > 0"}},
		}},
	}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpAddCheck {
		t.Errorf("expected AddCheck, got %s", ops[0].Type)
	}
}

func TestDiff_CreateDropEnum(t *testing.T) {
	current := &Schema{}
	desired := &Schema{
		Enums: []*Enum{{Name: "status", SchemaName: "public", Values: []string{"active", "inactive"}}},
	}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpCreateEnum {
		t.Errorf("expected CreateEnum, got %s", ops[0].Type)
	}
}

func TestDiff_AlterEnum(t *testing.T) {
	current := &Schema{
		Enums: []*Enum{{Name: "status", SchemaName: "public", Values: []string{"active", "inactive"}}},
	}
	desired := &Schema{
		Enums: []*Enum{{Name: "status", SchemaName: "public", Values: []string{"active", "inactive", "suspended"}}},
	}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpAlterEnum {
		t.Errorf("expected AlterEnum, got %s", ops[0].Type)
	}
}

func TestDiff_CommentChange(t *testing.T) {
	oldComment := "old comment"
	newComment := "new comment"
	current := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "email", Type: ColumnType{Generic: "text"}, Comment: &oldComment}},
		}},
	}
	desired := &Schema{
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "email", Type: ColumnType{Generic: "text"}, Comment: &newComment}},
		}},
	}

	ops := Diff(desired, current)
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].Type != OpAlterColumn {
		t.Errorf("expected AlterColumn, got %s", ops[0].Type)
	}
}

func TestDiff_IdenticalSchemas(t *testing.T) {
	s := &Schema{
		Enums: []*Enum{{Name: "status", SchemaName: "public", Values: []string{"a", "b"}}},
		Tables: []*Table{{
			Name:       "users",
			SchemaName: "public",
			Columns:    []*Column{{Name: "id", Type: ColumnType{Generic: "serial"}}},
			Indexes:    []*Index{{Name: "idx", Columns: []string{"id"}, Unique: true}},
		}},
	}

	ops := Diff(s, s)
	if len(ops) != 0 {
		t.Errorf("expected 0 operations for identical schemas, got %d", len(ops))
	}
}

func TestDiff_DependencyOrdering(t *testing.T) {
	// Drop a table that has FKs referencing it. FKs should be dropped first
	current := &Schema{
		Tables: []*Table{
			{Name: "users", SchemaName: "public", Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "serial"}}}},
			{Name: "posts", SchemaName: "public",
				Columns:     []*Column{{Name: "user_id", Type: ColumnType{Generic: "integer"}}},
				ForeignKeys: []*ForeignKey{{Name: "fk_user", Columns: []string{"user_id"}, References: "users", RefColumns: []string{"id"}}},
			},
		},
	}
	desired := &Schema{
		Tables: []*Table{
			{Name: "posts", SchemaName: "public",
				Columns: []*Column{{Name: "user_id", Type: ColumnType{Generic: "integer"}}},
			},
		},
	}

	ops := Diff(desired, current)

	// Should have: DropForeignKey, then DropTable
	if len(ops) < 2 {
		t.Fatalf("expected at least 2 operations, got %d", len(ops))
	}

	// DropFK must come before DropTable due to priority ordering
	foundDropFK := false
	foundDropTable := false
	for _, op := range ops {
		if op.Type == OpDropForeignKey {
			if foundDropTable {
				t.Error("DropForeignKey should come before DropTable")
			}
			foundDropFK = true
		}
		if op.Type == OpDropTable {
			foundDropTable = true
		}
	}
	if !foundDropFK {
		t.Error("expected DropForeignKey operation")
	}
	if !foundDropTable {
		t.Error("expected DropTable operation")
	}
}

func TestColumnType_Equal(t *testing.T) {
	tests := []struct {
		a, b  ColumnType
		equal bool
	}{
		{ColumnType{Generic: "int"}, ColumnType{Generic: "integer"}, true},
		{ColumnType{Generic: "bool"}, ColumnType{Generic: "boolean"}, true},
		{ColumnType{Generic: "varchar", Parameters: []string{"255"}}, ColumnType{Generic: "varchar", Parameters: []string{"255"}}, true},
		{ColumnType{Generic: "varchar", Parameters: []string{"100"}}, ColumnType{Generic: "varchar", Parameters: []string{"255"}}, false},
		{ColumnType{Generic: "text"}, ColumnType{Generic: "integer"}, false},
	}

	for _, tt := range tests {
		if got := tt.a.Equal(tt.b); got != tt.equal {
			t.Errorf("ColumnType(%s).Equal(%s) = %v, want %v", tt.a.String(), tt.b.String(), got, tt.equal)
		}
	}
}

func TestDiff_EmptyCommentIsNoComment(t *testing.T) {
	empty := ""
	table := func(comment *string) *Schema {
		return &Schema{Tables: []*Table{{
			Name: "users", SchemaName: "public",
			Columns: []*Column{{Name: "bio", Type: ColumnType{Generic: "text"}, Comment: comment}},
		}}}
	}
	if ops := Diff(table(&empty), table(nil)); len(ops) != 0 {
		t.Errorf("an empty comment should match no comment, got %d operations", len(ops))
	}
}

func opTypes(ops []Operation) string {
	var out []string
	for _, op := range ops {
		s := op.Type.String() + " " + op.Table
		if op.ForeignKey != nil {
			s += "." + op.ForeignKey.Name
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func TestDiff_AddPrimaryKeyToExistingColumn(t *testing.T) {
	current := &Schema{Tables: []*Table{{
		Name: "users", SchemaName: "public",
		Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "integer"}}},
	}}}
	desired := &Schema{Tables: []*Table{{
		Name: "users", SchemaName: "public",
		Columns:    []*Column{{Name: "id", Type: ColumnType{Generic: "integer"}, NotNull: true, PrimaryKey: true}},
		PrimaryKey: []string{"id"},
	}}}

	if got, want := opTypes(Diff(desired, current)), "AlterColumn users, AddPrimaryKey users"; got != want {
		t.Errorf("ops = %s, want %s", got, want)
	}
	if ops := Diff(desired, desired); len(ops) != 0 {
		t.Errorf("same primary key should have no changes, got %s", opTypes(ops))
	}
}

func TestDiff_PrimaryKeyColumnOrderMatters(t *testing.T) {
	table := func(pk ...string) *Schema {
		return &Schema{Tables: []*Table{{
			Name: "t", SchemaName: "public",
			Columns: []*Column{
				{Name: "a", Type: ColumnType{Generic: "integer"}, NotNull: true, PrimaryKey: true},
				{Name: "b", Type: ColumnType{Generic: "integer"}, NotNull: true, PrimaryKey: true},
			},
			PrimaryKey: pk,
		}}}
	}
	if got, want := opTypes(Diff(table("b", "a"), table("a", "b"))), "DropPrimaryKey t, AddPrimaryKey t"; got != want {
		t.Errorf("ops = %s, want %s", got, want)
	}
}

func TestDiff_ChangePrimaryKeyRebuildsDependentForeignKeys(t *testing.T) {
	build := func(pk string) *Schema {
		return &Schema{Tables: []*Table{
			{
				Name: "users", SchemaName: "public",
				Columns: []*Column{
					{Name: "id", Type: ColumnType{Generic: "integer"}, NotNull: true},
					{Name: "uuid", Type: ColumnType{Generic: "uuid"}, NotNull: true, Unique: true},
				},
				PrimaryKey: []string{pk},
			},
			{
				Name: "posts", SchemaName: "public",
				Columns: []*Column{{Name: "user_id", Type: ColumnType{Generic: "integer"}}},
				ForeignKeys: []*ForeignKey{
					{Name: "fk_posts_user", Columns: []string{"user_id"}, References: "users", RefColumns: []string{"id"}},
				},
			},
		}}
	}
	current, desired := build("id"), build("uuid")

	got := opTypes(Diff(desired, current))
	want := "DropForeignKey posts.fk_posts_user, DropPrimaryKey users, AddPrimaryKey users, AddForeignKey posts.fk_posts_user"
	if got != want {
		t.Errorf("ops = %s\nwant %s", got, want)
	}
}

func TestDiff_DropPrimaryKey(t *testing.T) {
	current := &Schema{Tables: []*Table{{
		Name: "t", SchemaName: "public",
		Columns:    []*Column{{Name: "id", Type: ColumnType{Generic: "integer"}, NotNull: true, PrimaryKey: true}},
		PrimaryKey: []string{"id"},
	}}}
	desired := &Schema{Tables: []*Table{{
		Name: "t", SchemaName: "public",
		Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "integer"}, NotNull: true}},
	}}}
	if got, want := opTypes(Diff(desired, current)), "DropPrimaryKey t"; got != want {
		t.Errorf("ops = %s, want %s", got, want)
	}
}

func TestDiff_DropEnumAfterTablesAndColumnsUsingIt(t *testing.T) {
	enum := &Enum{Name: "status", SchemaName: "public", Values: []string{"a"}}
	current := &Schema{
		Enums: []*Enum{enum},
		Tables: []*Table{
			{Name: "orders", SchemaName: "public", Columns: []*Column{{Name: "status", Type: ColumnType{Generic: "enum.status"}}}},
			{Name: "items", SchemaName: "public", Columns: []*Column{{Name: "status", Type: ColumnType{Generic: "enum.status"}}}},
			{Name: "users", SchemaName: "public", Columns: []*Column{
				{Name: "id", Type: ColumnType{Generic: "integer"}},
				{Name: "status", Type: ColumnType{Generic: "enum.status"}},
			}},
		},
	}
	desired := &Schema{Tables: []*Table{
		{Name: "items", SchemaName: "public", Columns: []*Column{{Name: "status", Type: ColumnType{Generic: "text"}}}},
		{Name: "users", SchemaName: "public", Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "integer"}}}},
	}}

	ops := Diff(desired, current)
	if last := ops[len(ops)-1]; last.Type != OpDropEnum {
		t.Errorf("DropEnum should run last, got %s", opTypes(ops))
	}
}

func TestDiff_BooleanDefaultSpellings(t *testing.T) {
	table := func(def string) *Schema {
		return &Schema{Tables: []*Table{{
			Name: "users", SchemaName: "public",
			Columns: []*Column{{Name: "active", Type: ColumnType{Generic: "boolean"}, Default: &def}},
		}}}
	}
	for _, pair := range [][2]string{{"true", "1"}, {"FALSE", "0"}, {"true", "true"}} {
		if ops := Diff(table(pair[0]), table(pair[1])); len(ops) != 0 {
			t.Errorf("default %s should match %s", pair[0], pair[1])
		}
	}
	if ops := Diff(table("true"), table("0")); len(ops) != 1 {
		t.Errorf("default true should differ from 0")
	}
}

func TestDiff_ForeignKeyRefSchema(t *testing.T) {
	build := func(refSchema string) *Schema {
		return &Schema{Tables: []*Table{{
			Name: "orders", SchemaName: "public",
			Columns: []*Column{{Name: "user_id", Type: ColumnType{Generic: "integer"}}},
			ForeignKeys: []*ForeignKey{{Name: "fk", Columns: []string{"user_id"}, References: "users",
				RefSchema: refSchema, RefColumns: []string{"id"}}},
		}}}
	}
	if got, want := opTypes(Diff(build("auth"), build(""))), "DropForeignKey orders.fk, AddForeignKey orders.fk"; got != want {
		t.Errorf("ops = %s, want %s", got, want)
	}
	if ops := Diff(build("auth"), build("auth")); len(ops) != 0 {
		t.Errorf("same ref_schema should have no changes, got %s", opTypes(ops))
	}
}

func TestDiff_IndexWhere(t *testing.T) {
	build := func(where string) *Schema {
		return &Schema{Tables: []*Table{{
			Name: "users", SchemaName: "public",
			Columns: []*Column{{Name: "email", Type: ColumnType{Generic: "text"}}},
			Indexes: []*Index{{Name: "idx", Columns: []string{"email"}, Where: where}},
		}}}
	}
	// The database's form of the predicate matches the declared one.
	if ops := Diff(build("status <> 'archived'"), build("((status)::text <> 'archived'::text)")); len(ops) != 0 {
		t.Errorf("equivalent predicates should have no changes, got %s", opTypes(ops))
	}
	if got, want := opTypes(Diff(build("deleted_at IS NULL"), build(""))), "DropIndex users, AddIndex users"; got != want {
		t.Errorf("ops = %s, want %s", got, want)
	}
}

func TestCheckSkippedIndexes(t *testing.T) {
	current := &Schema{Tables: []*Table{{
		Name: "users", SchemaName: "public",
		SkippedIndexes: map[string]string{"idx_lower_email": "it indexes an expression"},
	}}}
	ok := &Schema{Tables: []*Table{{Name: "users", SchemaName: "public",
		Indexes: []*Index{{Name: "idx_email", Columns: []string{"email"}}}}}}
	clash := &Schema{Tables: []*Table{{Name: "users", SchemaName: "public",
		Indexes: []*Index{{Name: "idx_lower_email", Columns: []string{"email"}}}}}}

	if err := CheckSkippedIndexes(ok, current); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if err := CheckSkippedIndexes(clash, current); err == nil || !strings.Contains(err.Error(), "expression") {
		t.Errorf("expected an error naming the reason, got %v", err)
	}
}

// A unique index another table's foreign key references can't be dropped under it, so
// renaming the index drops the foreign key first and adds it back afterwards.
func TestDiff_RenamedReferencedUniqueIndexRebuildsForeignKey(t *testing.T) {
	parent := func(index string) *Table {
		return &Table{Name: "parents", SchemaName: "public",
			Columns: []*Column{{Name: "code", Type: ColumnType{Generic: "text"}}},
			Indexes: []*Index{{Name: index, Columns: []string{"code"}, Unique: true}}}
	}
	child := &Table{Name: "children", SchemaName: "public",
		Columns: []*Column{{Name: "parent_code", Type: ColumnType{Generic: "text"}}},
		ForeignKeys: []*ForeignKey{{Name: "fk", Columns: []string{"parent_code"}, References: "parents",
			RefColumns: []string{"code"}}}}

	ops := Diff(&Schema{Tables: []*Table{parent("uq_new"), child}}, &Schema{Tables: []*Table{parent("uq_old"), child}})
	var order []string
	for _, op := range ops {
		name := ""
		switch {
		case op.Index != nil:
			name = op.Index.Name
		case op.ForeignKey != nil:
			name = op.ForeignKey.Name
		}
		order = append(order, op.Type.String()+" "+name)
	}
	want := "DropForeignKey fk,DropIndex uq_old,AddIndex uq_new,AddForeignKey fk"
	if strings.Join(order, ",") != want {
		t.Errorf("operations = %s, want %s", strings.Join(order, ","), want)
	}

	// A unique column that stops being unique (here, replaced by a unique index).
	before := &Table{Name: "parents", SchemaName: "public",
		Columns: []*Column{{Name: "code", Type: ColumnType{Generic: "text"}, Unique: true}}}
	ops = Diff(&Schema{Tables: []*Table{parent("uq_code"), child}}, &Schema{Tables: []*Table{before, child}})
	rebuilt := 0
	for _, op := range ops {
		if op.ForeignKey != nil && op.ForeignKey.Name == "fk" {
			rebuilt++
		}
	}
	if rebuilt != 2 {
		t.Errorf("expected the foreign key to be dropped and added back, got %d operations on it", rebuilt)
	}
}

func TestDiff_CreatesMissingSchemas(t *testing.T) {
	desired := &Schema{
		Enums: []*Enum{{Name: "status", SchemaName: "billing", Values: []string{"a"}}},
		Tables: []*Table{
			{Name: "users", SchemaName: "public"},
			{Name: "events", SchemaName: "app"},
			{Name: "invoices", SchemaName: "billing"},
			{Name: "logs", SchemaName: "audit"},
			{Name: "sessions", SchemaName: "auth"},
		},
	}
	// audit exists (introspection found it), and auth holds a current table.
	current := &Schema{
		Schemas: []string{"public", "audit"},
		Tables:  []*Table{{Name: "sessions", SchemaName: "auth"}},
	}

	ops := Diff(desired, current)
	var created []string
	for i, op := range ops {
		if op.Type != OpCreateSchema {
			continue
		}
		created = append(created, op.SchemaName)
		if i >= 2 {
			t.Errorf("CreateSchema %q is operation %d; schemas must be created before anything else", op.SchemaName, i)
		}
	}
	if got := strings.Join(created, ","); got != "app,billing" {
		t.Errorf("created schemas %q, want app,billing", got)
	}

	// Nothing is created when every schema exists, and schemas are never dropped.
	for _, op := range Diff(&Schema{}, &Schema{Schemas: []string{"app"}, Tables: []*Table{{Name: "t", SchemaName: "app"}}}) {
		if op.Type == OpCreateSchema {
			t.Errorf("unexpected %s", op.Describe())
		}
	}
}

func TestCopyConstraintNames(t *testing.T) {
	declared := &Schema{Tables: []*Table{{Name: "t", SchemaName: "public", PrimaryKey: []string{"id"},
		Columns: []*Column{{Name: "id"}, {Name: "email", Unique: true}, {Name: "name"}},
		Indexes: []*Index{{Name: "uq"}}}}}
	read := &Schema{Tables: []*Table{{Name: "t", SchemaName: "public", PrimaryKey: []string{"id"}, PrimaryKeyName: "t_pk", IntrospectedCollation: "latin1_bin",
		Columns: []*Column{{Name: "id"}, {Name: "email", Unique: true, UniqueName: "t_email_uq"}, {Name: "name", Unique: true, UniqueName: "x", IntrospectedCollation: "utf8mb4_bin"}},
		Indexes: []*Index{{Name: "uq", Constraint: true}}}}}
	CopyConstraintNames(declared, read)
	tbl := declared.Tables[0]
	if tbl.PrimaryKeyName != "t_pk" || tbl.Columns[1].UniqueName != "t_email_uq" || tbl.Columns[2].UniqueName != "" || !tbl.Indexes[0].Constraint {
		t.Errorf("got %+v %+v %+v %+v", tbl, tbl.Columns[1], tbl.Columns[2], tbl.Indexes[0])
	}
	if tbl.IntrospectedCollation != "latin1_bin" || tbl.Columns[2].IntrospectedCollation != "utf8mb4_bin" {
		t.Errorf("collations not recorded: %q, %q", tbl.IntrospectedCollation, tbl.Columns[2].IntrospectedCollation)
	}
}

// An INVALID index is built again, even when it is declared as it is.
func TestDiff_InvalidIndexRebuilt(t *testing.T) {
	cols := []*Column{{Name: "email", Type: ColumnType{Generic: "text"}}}
	desired := &Schema{Database: DatabaseConfig{Type: "postgres"}, Tables: []*Table{{Name: "users", SchemaName: "public",
		Columns: cols, Indexes: []*Index{{Name: "idx_email", Columns: []string{"email"}, Unique: true}}}}}
	current := &Schema{Tables: []*Table{{Name: "users", SchemaName: "public", Columns: cols,
		Indexes: []*Index{{Name: "idx_email", Columns: []string{"email"}, Unique: true, Invalid: true}}}}}
	ops := Diff(desired, current)
	if len(ops) != 2 || ops[0].Type != OpDropIndex || !ops[0].Index.Invalid || ops[1].Type != OpAddIndex {
		t.Fatalf("ops: %+v", ops)
	}
	current.Tables[0].Indexes[0].Invalid = false
	if ops := Diff(desired, current); len(ops) != 0 {
		t.Errorf("a valid index planned changes: %+v", ops)
	}
}
