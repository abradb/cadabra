package schema

import (
	"strings"
	"testing"
)

func validationErrors(t *testing.T, s *Schema) string {
	t.Helper()
	err := Validate(s)
	if err == nil {
		return ""
	}
	return err.Error()
}

func requireProblems(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing problem %q in:\n%s", w, got)
		}
	}
	if n := strings.Count(got, "\n") + 1; got != "" && n != len(want) {
		t.Errorf("got %d problems, want %d:\n%s", n, len(want), got)
	}
}

func str(s string) *string { return &s }

func TestValidate_ValidSchema(t *testing.T) {
	s := &Schema{
		Database: DatabaseConfig{Type: "postgres"},
		Enums:    []*Enum{{Name: "status", SchemaName: "public", Values: []string{"a", "b"}}},
		Tables: []*Table{
			{Name: "users", SchemaName: "public", PrimaryKey: []string{"id"},
				Columns: []*Column{
					{Name: "id", Type: ColumnType{Generic: "bigint"}, Generated: str("always")},
					{Name: "status", Type: ColumnType{Generic: "enum.status"}},
				}},
			{Name: "posts", SchemaName: "public",
				Columns: []*Column{{Name: "user_id", Type: ColumnType{Generic: "bigint"}}},
				Indexes: []*Index{{Name: "idx_posts_user", Columns: []string{"user_id"}, Where: "user_id > 0"}},
				ForeignKeys: []*ForeignKey{
					{Name: "fk_user", Columns: []string{"user_id"}, References: "users", RefColumns: []string{"id"}, OnDelete: "cascade"},
					// Tables in schemas this project doesn't declare can't be checked.
					{Name: "fk_auth", Columns: []string{"user_id"}, References: "accounts", RefSchema: "auth", RefColumns: []string{"id"}},
				},
				Checks: []*Check{{Name: "positive", Expr: "user_id > 0"}}},
		},
	}
	if err := Validate(s); err != nil {
		t.Errorf("unexpected problems:\n%v", err)
	}
}

func TestValidate_ReportsEveryProblem(t *testing.T) {
	s := &Schema{
		Database: DatabaseConfig{Type: "postgres"},
		Enums: []*Enum{
			{Name: "status", SchemaName: "public", Values: []string{"a", "a"}, Source: "s.cadabra:1"},
		},
		Tables: []*Table{
			{Name: "users", SchemaName: "public", Source: "s.cadabra:5", PrimaryKey: []string{"id", "nope"},
				Columns: []*Column{
					{Name: "id", Type: ColumnType{Generic: "bigint"}, Generated: str("ALWAYS")},
					{Name: "id", Type: ColumnType{Generic: "bigint"}},
					{Name: "kind", Type: ColumnType{Generic: "enum.kind"}},
					{Name: "n", Type: ColumnType{Generic: "integer"}, Generated: str("by_default"), Default: str("0")},
				},
				Indexes: []*Index{
					{Name: "idx", Columns: []string{"missing"}},
				},
				Checks: []*Check{{Name: "c", Expr: " "}},
			},
			{Name: "posts", SchemaName: "public", Source: "s.cadabra:30",
				Columns: []*Column{{Name: "user_id", Type: ColumnType{Generic: "bigint"}}},
				Indexes: []*Index{{Name: "idx", Columns: []string{"user_id"}}},
				ForeignKeys: []*ForeignKey{
					{Name: "fk", Columns: []string{"user_id"}, References: "users", RefColumns: []string{"id", "x"}, OnDelete: "explode"},
					{Name: "fk", Columns: []string{"user_id"}, References: "people", RefColumns: []string{"id"}},
				},
			},
			{Name: "posts", SchemaName: "public", Source: "s.cadabra:50"},
		},
	}
	requireProblems(t, validationErrors(t, s),
		`s.cadabra:1: enum "status": value "a" is listed more than once`,
		`s.cadabra:50: table "posts" is declared more than once (also at s.cadabra:30)`,
		`s.cadabra:5: table "users": column "id": generated = "ALWAYS" is not valid. Use "always" or "by_default"`,
		`s.cadabra:5: table "users": column "id" is declared more than once`,
		`s.cadabra:5: table "users": column "kind": type = "enum.kind" refers to an enum that is not declared. Add an enum "kind" block`,
		`s.cadabra:5: table "users": column "n": an identity column (generated) can't also have a default`,
		`s.cadabra:5: table "users": primary key column "nope" is not a column of the table`,
		`s.cadabra:5: table "users": index "idx": column "missing" is not a column of table "users"`,
		`s.cadabra:5: table "users": check "c" has an empty expr`,
		`s.cadabra:30: table "posts": index "idx": the name is already used by index "idx" of table "users". Index names must be unique per schema`,
		`s.cadabra:30: table "posts": foreign key "fk" has 1 columns but 2 ref_columns`,
		`s.cadabra:30: table "posts": foreign key "fk": on_delete = "explode" is not a referential action`,
		`s.cadabra:30: table "posts": foreign key "fk": ref_columns has "x", which is not a column of table "users"`,
		`s.cadabra:30: table "posts": foreign key "fk": the name is already used by another constraint of the table`,
		`s.cadabra:30: table "posts": foreign key "fk" references table "people", which is not declared`,
	)
}

func TestValidate_MySQLUnsupportedFeatures(t *testing.T) {
	s := &Schema{
		Database: DatabaseConfig{Type: "mysql"},
		Enums:    []*Enum{{Name: "status", SchemaName: "public", Values: []string{"a"}}},
		Tables: []*Table{
			{Name: "users", SchemaName: "public",
				Columns: []*Column{
					{Name: "id", Type: ColumnType{Generic: "bigint"}, Generated: str("always")},
					{Name: "status", Type: ColumnType{Generic: "enum.status"}},
				},
				Indexes: []*Index{{Name: "idx", Columns: []string{"id"}, Where: "id > 0"}},
				Checks:  []*Check{{Name: "chk", Expr: "id > 0"}}},
			// MySQL constraint names are unique per database, not per table.
			{Name: "posts", SchemaName: "public",
				Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "bigint"}}},
				Checks:  []*Check{{Name: "chk", Expr: "id > 0"}}},
		},
	}
	// Enums are supported: they become ENUM column types.
	requireProblems(t, validationErrors(t, s),
		`column "id": generated = "always" is not supported on MySQL`,
		`index "idx": MySQL has no partial indexes`,
		`table "posts": check "chk": the name is already used by a constraint of table "users". MySQL constraint names must be unique per database`,
	)
}

func TestValidate_ForeignKeyToAnotherSchemaNeedsRefSchema(t *testing.T) {
	users := &Table{Name: "users", SchemaName: "public", PrimaryKey: []string{"id"},
		Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "integer"}}}}
	orders := func(refSchema string) *Table {
		return &Table{Name: "orders", SchemaName: "app", Source: "s.cadabra:9",
			Columns: []*Column{{Name: "user_id", Type: ColumnType{Generic: "integer"}}},
			ForeignKeys: []*ForeignKey{{Name: "fk", Columns: []string{"user_id"}, References: "users",
				RefSchema: refSchema, RefColumns: []string{"id"}}}}
	}

	// Before ref_schema, an unqualified reference resolved through the search_path.
	requireProblems(t, validationErrors(t, &Schema{Tables: []*Table{users, orders("")}}),
		`s.cadabra:9: table "app.orders": foreign key "fk" references table "users", which is not declared in schema "app". `+
			`A foreign key references a table in its own table's schema unless ref_schema says otherwise: add ref_schema = "public"`)
	if err := Validate(&Schema{Tables: []*Table{users, orders("public")}}); err != nil {
		t.Errorf("unexpected problems: %v", err)
	}
	requireProblems(t, validationErrors(t, &Schema{Tables: []*Table{orders("")}}),
		`foreign key "fk" references table "app.users", which is not declared. Declare it, fix references, or set ref_schema`)
}

func TestValidate_MySQLAutoIncrementMustStartAKey(t *testing.T) {
	serial := func(name string) *Column { return &Column{Name: name, Type: ColumnType{Generic: "serial"}} }
	plain := func(name string) *Column { return &Column{Name: name, Type: ColumnType{Generic: "integer"}} }
	mysql := func(tables ...*Table) *Schema {
		return &Schema{Database: DatabaseConfig{Type: "mysql"}, Tables: tables}
	}

	ok := []*Table{
		{Name: "a", SchemaName: "public", PrimaryKey: []string{"id", "tenant_id"}, Columns: []*Column{serial("id"), plain("tenant_id")}},
		{Name: "b", SchemaName: "public", PrimaryKey: []string{"tenant_id", "id"}, Columns: []*Column{serial("id"), plain("tenant_id")},
			Indexes: []*Index{{Name: "idx_b_id", Columns: []string{"id"}}}},
		{Name: "c", SchemaName: "public", Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "serial"}, Unique: true}}},
	}
	for _, tbl := range ok {
		if err := Validate(mysql(tbl)); err != nil {
			t.Errorf("table %s: unexpected problems: %v", tbl.Name, err)
		}
	}

	byDefault := "by_default"
	requireProblems(t, validationErrors(t, mysql(
		&Table{Name: "orders", SchemaName: "public", PrimaryKey: []string{"tenant_id", "id"},
			Columns: []*Column{serial("id"), plain("tenant_id")}},
		&Table{Name: "events", SchemaName: "public", PrimaryKey: []string{"id"},
			Columns: []*Column{plain("id"), {Name: "seq", Type: ColumnType{Generic: "bigint"}, Generated: &byDefault}}},
		&Table{Name: "two", SchemaName: "public", PrimaryKey: []string{"a"}, Columns: []*Column{serial("a"), serial("b")},
			Indexes: []*Index{{Name: "idx_b", Columns: []string{"b"}}}},
	)),
		`table "orders": column "id" is AUTO_INCREMENT (serial, bigserial or generated = "by_default"), and MySQL requires it to be the first column of a key`,
		`table "events": column "seq" is AUTO_INCREMENT`,
		`table "two": columns "a" and "b" are both AUTO_INCREMENT`,
	)

	// PostgreSQL has no such rule.
	pg := &Schema{Database: DatabaseConfig{Type: "postgres"}, Tables: []*Table{{Name: "orders", SchemaName: "public",
		PrimaryKey: []string{"tenant_id", "id"}, Columns: []*Column{serial("id"), plain("tenant_id")}}}}
	if err := Validate(pg); err != nil {
		t.Errorf("unexpected problems on PostgreSQL: %v", err)
	}
}

func TestValidate_ForeignKeyMustReferenceAUniqueKey(t *testing.T) {
	// users(id, tenant, email) keyed by users; posts(cid, ctenant, cemail) references refCols.
	build := func(dbType string, refCols []string, users *Table) *Schema {
		users.Name, users.SchemaName = "users", "public"
		users.Columns = []*Column{
			{Name: "id", Type: ColumnType{Generic: "integer"}},
			{Name: "tenant", Type: ColumnType{Generic: "integer"}},
			{Name: "email", Type: ColumnType{Generic: "text"}},
		}
		cols := make([]string, len(refCols))
		for i := range refCols {
			cols[i] = "c" + refCols[i]
		}
		posts := &Table{Name: "posts", SchemaName: "public", Source: "s.cadabra:20",
			Columns: []*Column{
				{Name: "cid", Type: ColumnType{Generic: "integer"}},
				{Name: "ctenant", Type: ColumnType{Generic: "integer"}},
				{Name: "cemail", Type: ColumnType{Generic: "text"}},
			},
			ForeignKeys: []*ForeignKey{{Name: "fk", Columns: cols, References: "users", RefColumns: refCols}}}
		return &Schema{Database: DatabaseConfig{Type: dbType}, Tables: []*Table{users, posts}}
	}
	uniqueEmail := build("postgres", []string{"email"}, &Table{})
	uniqueEmail.Tables[0].Columns[2].Unique = true

	valid := map[string]*Schema{
		"primary key":                build("postgres", []string{"id"}, &Table{PrimaryKey: []string{"id"}}),
		"composite key in any order": build("postgres", []string{"id", "tenant"}, &Table{PrimaryKey: []string{"tenant", "id"}}),
		"unique column":              uniqueEmail,
		"unique index": build("mysql", []string{"tenant", "id"}, &Table{
			Indexes: []*Index{{Name: "u", Columns: []string{"tenant", "id"}, Unique: true}}}),
	}
	for name, s := range valid {
		if err := Validate(s); err != nil {
			t.Errorf("%s: unexpected problems: %v", name, err)
		}
	}

	invalid := map[string]*Schema{
		"no key":                       build("postgres", []string{"id"}, &Table{}),
		"plain index":                  build("postgres", []string{"id"}, &Table{Indexes: []*Index{{Name: "i", Columns: []string{"id"}}}}),
		"partial unique index":         build("postgres", []string{"id"}, &Table{Indexes: []*Index{{Name: "i", Columns: []string{"id"}, Unique: true, Where: "id > 0"}}}),
		"part of the primary key":      build("postgres", []string{"id"}, &Table{PrimaryKey: []string{"id", "tenant"}}),
		"key in another order (MySQL)": build("mysql", []string{"id", "tenant"}, &Table{PrimaryKey: []string{"tenant", "id"}}),
	}
	for name, s := range invalid {
		got := validationErrors(t, s)
		if !strings.Contains(got, `s.cadabra:20: table "posts": foreign key "fk": ref_columns (`) ||
			!strings.Contains(got, `are not the primary key or a unique column or index of table "users"`) {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestValidate_MySQLIndexNamedAfterUniqueColumn(t *testing.T) {
	s := &Schema{Database: DatabaseConfig{Type: "mysql"}, Tables: []*Table{{Name: "users", SchemaName: "public",
		Columns: []*Column{{Name: "email", Type: ColumnType{Generic: "text"}, Unique: true}},
		Indexes: []*Index{{Name: "email", Columns: []string{"email"}, Unique: true}}}}}
	requireProblems(t, validationErrors(t, s),
		`table "users": index "email": column "email" has unique = true, which MySQL implements as a unique index named "email"`)
}

// MySQL creates the index of a foreign key named after it. An index block with the same
// name and columns would be created again on every plan.
func TestValidate_MySQLIndexOfForeignKey(t *testing.T) {
	s := &Schema{Database: DatabaseConfig{Type: "mysql"}, Tables: []*Table{{
		Name: "t", SchemaName: "public", PrimaryKey: []string{"id"},
		Columns: []*Column{{Name: "id", Type: ColumnType{Generic: "integer"}, PrimaryKey: true}, {Name: "p", Type: ColumnType{Generic: "integer"}}},
		Indexes: []*Index{{Name: "fk_t_p", Columns: []string{"p"}}, {Name: "fk_other", Columns: []string{"p"}}},
		ForeignKeys: []*ForeignKey{{Name: "fk_t_p", Columns: []string{"p"}, References: "t", RefColumns: []string{"id"}},
			{Name: "fk_other", Columns: []string{"id"}, References: "t", RefColumns: []string{"id"}}},
	}}}
	requireProblems(t, validationErrors(t, s), `index "fk_t_p" has the name and columns of foreign key "fk_t_p"`)
}
