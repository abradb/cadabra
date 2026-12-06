package lang

import (
	"testing"
)

func TestParseBytes_BasicTable(t *testing.T) {
	src := []byte(`
table "users" {
  column "id" {
    type        = serial
    primary_key = true
  }
  column "email" {
    type     = "varchar(255)"
    not_null = true
    unique   = true
  }
}
`)
	s, err := ParseBytes(src, "test.cadabra")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(s.Tables) != 1 {
		t.Fatalf("expected 1 table, got %d", len(s.Tables))
	}
	if s.Tables[0].Name != "users" {
		t.Errorf("expected table name 'users', got %q", s.Tables[0].Name)
	}
	if len(s.Tables[0].Columns) != 2 {
		t.Fatalf("expected 2 columns, got %d", len(s.Tables[0].Columns))
	}
	if s.Tables[0].Columns[0].Type.Generic != "serial" {
		t.Errorf("expected type 'serial', got %q", s.Tables[0].Columns[0].Type.Generic)
	}
	if !s.Tables[0].Columns[1].NotNull {
		t.Error("expected email to be not_null")
	}
	if !s.Tables[0].Columns[1].Unique {
		t.Error("expected email to be unique")
	}
}

func TestParseBytes_EnumType(t *testing.T) {
	src := []byte(`
enum "status" {
  values = ["active", "inactive"]
}

table "users" {
  column "status" {
    type = "enum.status"
  }
}
`)
	s, err := ParseBytes(src, "test.cadabra")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(s.Enums) != 1 {
		t.Fatalf("expected 1 enum, got %d", len(s.Enums))
	}
	if s.Enums[0].Name != "status" {
		t.Errorf("expected enum name 'status', got %q", s.Enums[0].Name)
	}
	if len(s.Enums[0].Values) != 2 {
		t.Errorf("expected 2 enum values, got %d", len(s.Enums[0].Values))
	}
	if s.Tables[0].Columns[0].Type.Generic != "enum.status" {
		t.Errorf("expected type 'enum.status', got %q", s.Tables[0].Columns[0].Type.Generic)
	}
}

func TestParseBytes_CheckConstraint(t *testing.T) {
	src := []byte(`
table "products" {
  column "price" {
    type = "numeric(10,2)"
  }
  check "price_positive" {
    expr = "price > 0"
  }
}
`)
	s, err := ParseBytes(src, "test.cadabra")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(s.Tables[0].Checks) != 1 {
		t.Fatalf("expected 1 check, got %d", len(s.Tables[0].Checks))
	}
	if s.Tables[0].Checks[0].Name != "price_positive" {
		t.Errorf("expected check name 'price_positive', got %q", s.Tables[0].Checks[0].Name)
	}
	if s.Tables[0].Checks[0].Expr != "price > 0" {
		t.Errorf("expected expr 'price > 0', got %q", s.Tables[0].Checks[0].Expr)
	}
}

func TestParseBytes_ColumnComment(t *testing.T) {
	src := []byte(`
table "users" {
  column "email" {
    type    = text
    comment = "User's primary email"
  }
}
`)
	s, err := ParseBytes(src, "test.cadabra")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if s.Tables[0].Columns[0].Comment == nil {
		t.Fatal("expected comment, got nil")
	}
	if *s.Tables[0].Columns[0].Comment != "User's primary email" {
		t.Errorf("expected comment 'User's primary email', got %q", *s.Tables[0].Columns[0].Comment)
	}
}

func TestParseBytes_IdentityColumn(t *testing.T) {
	src := []byte(`
table "users" {
  column "id" {
    type      = bigint
    generated = "always"
  }
}
`)
	s, err := ParseBytes(src, "test.cadabra")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if s.Tables[0].Columns[0].Generated == nil {
		t.Fatal("expected generated, got nil")
	}
	if *s.Tables[0].Columns[0].Generated != "always" {
		t.Errorf("expected generated 'always', got %q", *s.Tables[0].Columns[0].Generated)
	}
}

func TestParseBytes_ForeignKey(t *testing.T) {
	src := []byte(`
table "posts" {
  column "user_id" {
    type = integer
  }
  foreign_key "fk_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
    on_delete   = "cascade"
    on_update   = "set null"
  }
}
`)
	s, err := ParseBytes(src, "test.cadabra")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	fk := s.Tables[0].ForeignKeys[0]
	if fk.OnDelete != "cascade" {
		t.Errorf("expected on_delete 'cascade', got %q", fk.OnDelete)
	}
	if fk.OnUpdate != "set null" {
		t.Errorf("expected on_update 'set null', got %q", fk.OnUpdate)
	}
}

func TestParseBytes_DatabaseBlock(t *testing.T) {
	src := []byte(`
db "postgres" {
  host = "localhost"
  port = 5432
  name = "mydb"
}
`)
	s, err := ParseBytes(src, "test.cadabra")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if s.Database.Type != "postgres" {
		t.Errorf("expected database type 'postgres', got %q", s.Database.Type)
	}
	if s.Database.Config["host"] != "localhost" {
		t.Errorf("expected host 'localhost', got %q", s.Database.Config["host"])
	}
	if s.Database.Config["port"] != "5432" {
		t.Errorf("expected port '5432', got %q", s.Database.Config["port"])
	}
}

func TestParseBytes_MultipleDatabaseBlocks(t *testing.T) {
	src := []byte(`
db "postgres" { host = "a" }
db "mysql" { host = "b" }
`)
	_, err := ParseBytes(src, "test.cadabra")
	if err == nil {
		t.Fatal("expected error for multiple database blocks")
	}
}

func TestParseBytes_ImplicitNotNull(t *testing.T) {
	src := []byte(`
table "t" {
  column "id" {
    type        = bigint
    primary_key = true
  }
  column "seq" {
    type = serial
  }
  column "ident" {
    type      = bigint
    generated = "always"
  }
  column "note" {
    type = text
  }
}
`)
	s, err := ParseBytes(src, "test.cadabra")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	// The database makes these NOT NULL, so the parsed schema must say so or every
	// plan shows a spurious change.
	want := map[string]bool{"id": true, "seq": true, "ident": true, "note": false}
	for _, col := range s.Tables[0].Columns {
		if col.NotNull != want[col.Name] {
			t.Errorf("column %q: NotNull = %v, want %v", col.Name, col.NotNull, want[col.Name])
		}
	}
}

func TestParseBytes_TablePrimaryKey(t *testing.T) {
	s, err := ParseBytes([]byte(`
table "memberships" {
  primary_key = ["user_id", "org_id"]
  column "org_id" {
    type = integer
  }
  column "user_id" {
    type = integer
  }
}
`), "test.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	tbl := s.Tables[0]
	if len(tbl.PrimaryKey) != 2 || tbl.PrimaryKey[0] != "user_id" || tbl.PrimaryKey[1] != "org_id" {
		t.Errorf("primary key = %v, want [user_id org_id]", tbl.PrimaryKey)
	}
	for _, c := range tbl.Columns {
		if !c.PrimaryKey || !c.NotNull {
			t.Errorf("column %s should be a NOT NULL primary key column", c.Name)
		}
	}
}

func TestParseBytes_TablePrimaryKeyErrors(t *testing.T) {
	cases := map[string]string{
		"both": `table "t" {
  primary_key = ["a"]
  column "a" {
    type = integer
    primary_key = true
  }
}`,
		"unknown column": `table "t" {
  primary_key = ["b"]
  column "a" {
    type = integer
  }
}`,
	}
	for name, src := range cases {
		if _, err := ParseBytes([]byte(src), "test.cadabra"); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestParseBytes_ForeignKeyRefSchema(t *testing.T) {
	s, err := ParseBytes([]byte(`
table "orders" {
  schema = "app"
  column "user_id" {
    type = integer
  }
  foreign_key "fk_auth" {
    columns     = ["user_id"]
    references  = "users"
    ref_schema  = "auth"
    ref_columns = ["id"]
  }
  foreign_key "fk_same" {
    columns     = ["user_id"]
    references  = "users"
    ref_schema  = "app"
    ref_columns = ["id"]
  }
}
`), "test.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	fks := s.Tables[0].ForeignKeys
	if fks[0].RefSchema != "auth" {
		t.Errorf("ref_schema = %q, want auth", fks[0].RefSchema)
	}
	// The table's own schema is the default, so it is stored as "".
	if fks[1].RefSchema != "" {
		t.Errorf("ref_schema = %q, want empty", fks[1].RefSchema)
	}
}

func TestParseBytes_IndexWhere(t *testing.T) {
	s, err := ParseBytes([]byte(`
table "users" {
  column "email" {
    type = text
  }
  index "idx_active_email" {
    columns = ["email"]
    unique  = true
    where   = "deleted_at IS NULL"
  }
}
`), "test.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Tables[0].Indexes[0].Where; got != "deleted_at IS NULL" {
		t.Errorf("where = %q", got)
	}
}

func TestParseBytes_RecordsSources(t *testing.T) {
	s, err := ParseBytes([]byte(`enum "status" {
  values = ["a"]
}

table "users" {
  column "id" {
    type = integer
  }
}

table "posts" {
  column "id" {
    type = integer
  }
}
`), "dir/schema.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Enums[0].Source; got != "schema.cadabra:1" {
		t.Errorf("enum source = %q", got)
	}
	if got := s.Tables[0].Source + " " + s.Tables[1].Source; got != "schema.cadabra:5 schema.cadabra:11" {
		t.Errorf("table sources = %q", got)
	}
}

func TestParseBytes_ForeignKeyNoAction(t *testing.T) {
	s, err := ParseBytes([]byte(`
table "posts" {
  column "user_id" {
    type = integer
  }
  foreign_key "fk" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
    on_delete   = "NO  ACTION"
    on_update   = "Set Null"
  }
}
`), "test.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	fk := s.Tables[0].ForeignKeys[0]
	// NO ACTION is the default, which databases report as no action at all.
	if fk.OnDelete != "" || fk.OnUpdate != "set null" {
		t.Errorf("on_delete = %q, on_update = %q", fk.OnDelete, fk.OnUpdate)
	}
}

// inspect before version 0.5 wrote 'low'.level for a default of an enum of another
// schema, which isn't valid SQL.
func TestParse_RepairsOlderInspectDefaults(t *testing.T) {
	s, err := ParseBytes([]byte(`
table "t" {
  column "level" {
    type    = native("app.level")
    default = "'low'.level"
  }
  check "c" {
    expr = "level <> 'high'.level"
  }
}
`), "old.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	if d := *s.Tables[0].Columns[0].Default; d != "'low'" {
		t.Errorf("default = %s", d)
	}
	if e := s.Tables[0].Checks[0].Expr; e != "level <> 'high'" {
		t.Errorf("check = %s", e)
	}
}
