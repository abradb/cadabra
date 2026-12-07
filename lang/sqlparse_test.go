package lang

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func stmtSources(sql string, mysql bool) []string {
	var out []string
	for _, st := range lexStatements(sql, mysql) {
		out = append(out, strings.TrimSpace(st.src))
	}
	return out
}

func TestLexStatements_Splitting(t *testing.T) {
	sql := `\restrict abc123
CREATE TABLE a (x text DEFAULT 'a;b', y text DEFAULT E'it\'s; here');
-- a comment; with a semicolon
/* a block; /* nested; */ comment */
CREATE FUNCTION f() RETURNS int AS $$ SELECT 1; $$ LANGUAGE sql;
CREATE FUNCTION g() RETURNS int AS $body$ SELECT ';'; $body$ LANGUAGE sql;
CREATE TABLE "semi;colon" (id int);
\unrestrict abc123
`
	got := stmtSources(sql, false)
	want := []string{
		`CREATE TABLE a (x text DEFAULT 'a;b', y text DEFAULT E'it\'s; here')`,
		`CREATE FUNCTION f() RETURNS int AS $$ SELECT 1; $$ LANGUAGE sql`,
		`CREATE FUNCTION g() RETURNS int AS $body$ SELECT ';'; $body$ LANGUAGE sql`,
		`CREATE TABLE "semi;colon" (id int)`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("statements:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestLexStatements_MySQL(t *testing.T) {
	sql := "# comment; here\nCREATE TABLE `a;b` (x varchar(10) DEFAULT 'it\\'s;', y varchar(10) DEFAULT \"q;\");\nCREATE TABLE c (id int);"
	got := stmtSources(sql, true)
	if len(got) != 2 || !strings.HasPrefix(got[0], "CREATE TABLE `a;b`") || got[1] != "CREATE TABLE c (id int)" {
		t.Errorf("statements: %q", got)
	}
}

func TestParseSQL_Types(t *testing.T) {
	native := func(s string) schema.ColumnType { return schema.ColumnType{Native: &s} }
	g := func(generic string, params ...string) schema.ColumnType {
		return schema.ColumnType{Generic: generic, Parameters: params}
	}
	tests := []struct {
		sqlType string
		want    schema.ColumnType
	}{
		{"character varying(255)", g("varchar", "255")},
		{"CHARACTER VARYING (40)", g("varchar", "40")},
		{"character varying", g("varchar")},
		{"varchar(10)", g("varchar", "10")},
		{"character(3)", g("char", "3")},
		{"char", g("char")},
		{"double precision", g("double")},
		{"real", g("float")},
		{"float", g("double")},
		{"float8", g("double")},
		{"timestamp without time zone", g("timestamp")},
		{"timestamp with time zone", g("timestamptz")},
		{"timestamptz", g("timestamptz")},
		{"timestamp(3) without time zone", native("timestamp(3) without time zone")},
		{"time without time zone", g("time")},
		{"time with time zone", native("time with time zone")},
		{"numeric(10, 2)", g("numeric", "10", "2")},
		{"decimal", g("numeric")},
		{"int4", g("integer")},
		{"int8", g("bigint")},
		{"bool", g("boolean")},
		{"integer[]", native("integer[]")},
		{"inet", native("inet")},
		{"geometry(Point, 4326)", native("geometry(Point, 4326)")},
		{"public.order_status", g("enum.order_status")},
		{"order_status", g("enum.order_status")},
		{"public.other_type", native("public.other_type")},
	}
	for _, tt := range tests {
		sql := "CREATE TYPE public.order_status AS ENUM ('a');\nCREATE TABLE t (c " + tt.sqlType + " NOT NULL);"
		s, err := ParseSQL(sql)
		if err != nil {
			t.Fatalf("%s: %v", tt.sqlType, err)
		}
		col := s.Tables[0].Columns[0]
		if !col.Type.Equal(tt.want) || (tt.want.Native != nil) != (col.Type.Native != nil) {
			t.Errorf("%s: got %s (native %v), want %s", tt.sqlType, col.Type.String(), col.Type.Native != nil, tt.want.String())
		}
		if !col.NotNull {
			t.Errorf("%s: NOT NULL after the type was lost", tt.sqlType)
		}
	}
}

func TestParseSQL_MySQLTypes(t *testing.T) {
	s, err := ParseSQL("CREATE TABLE `t` (`a` tinyint(1), `b` tinyint, `c` int(11) unsigned, `d` int(11), " +
		"`e` enum('x','y') NOT NULL, `f` float, `g` datetime, `h` int NOT NULL AUTO_INCREMENT PRIMARY KEY) ENGINE=InnoDB;")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a": "boolean", "b": "tinyint", "c": "int(11) unsigned", "d": "integer",
		"e": "enum('x','y')", "f": "float", "g": "datetime", "h": "serial"}
	for _, col := range s.Tables[0].Columns {
		if got := col.Type.String(); got != want[col.Name] {
			t.Errorf("column %s: type %s, want %s", col.Name, got, want[col.Name])
		}
	}
}

func TestParseSQL_AlterTableConstraints(t *testing.T) {
	s, err := ParseSQL(`
CREATE TABLE public.users (id integer NOT NULL, email text, org_id integer, CONSTRAINT "Email Set" CHECK ((email <> ''::text)));
CREATE TABLE public.orgs (id integer NOT NULL);
ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);
ALTER TABLE ONLY public.orgs ADD CONSTRAINT orgs_pkey PRIMARY KEY (id);
ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_email_key UNIQUE (email),
    ADD CONSTRAINT users_org_fk FOREIGN KEY (org_id) REFERENCES public.orgs(id) ON DELETE SET NULL ON UPDATE CASCADE,
    ADD CONSTRAINT id_positive CHECK ((id > 0)) NOT VALID;
ALTER TABLE users ADD COLUMN note text DEFAULT 'a, b';
`)
	if err != nil {
		t.Fatal(err)
	}
	users := s.Tables[0]
	if strings.Join(users.PrimaryKey, ",") != "id" || !findColumn(users, "id").PrimaryKey {
		t.Errorf("primary key = %v", users.PrimaryKey)
	}
	if !findColumn(users, "email").Unique {
		t.Error("email should be unique")
	}
	if len(users.ForeignKeys) != 1 {
		t.Fatalf("foreign keys = %+v", users.ForeignKeys)
	}
	fk := users.ForeignKeys[0]
	if fk.Name != "users_org_fk" || fk.References != "orgs" || fk.RefSchema != "" || fk.RefColumns[0] != "id" ||
		fk.OnDelete != "set null" || fk.OnUpdate != "cascade" {
		t.Errorf("foreign key = %+v", fk)
	}
	if len(users.Checks) != 2 || users.Checks[0].Name != "Email Set" || users.Checks[1].Expr != "(id > 0)" {
		t.Errorf("checks = %+v %+v", users.Checks[0], users.Checks[1])
	}
	note := findColumn(users, "note")
	if note == nil || note.Default == nil || *note.Default != "'a, b'" {
		t.Errorf("note = %+v", note)
	}
}

func TestParseSQL_InlineConstraintsAndIndexes(t *testing.T) {
	s, err := ParseSQL(`
CREATE TABLE parents (id serial PRIMARY KEY);
CREATE TABLE kids (
  id bigint GENERATED BY DEFAULT AS IDENTITY,
  parent_id integer NOT NULL REFERENCES parents ON DELETE CASCADE,
  age integer CHECK (age > 0),
  code text UNIQUE,
  "Mixed Case" text,
  total numeric(10,2) DEFAULT 0 NOT NULL,
  PRIMARY KEY (id),
  UNIQUE (parent_id, code),
  FOREIGN KEY (parent_id) REFERENCES parents (id)
);
CREATE INDEX idx_kids_age ON kids (age) WHERE (age > 10);
CREATE INDEX idx_kids_lower ON kids (lower(code));
CREATE INDEX idx_kids_desc ON kids (age DESC);
CREATE INDEX idx_kids_gin ON kids USING gin (code);
CREATE UNIQUE INDEX IF NOT EXISTS idx_kids_mixed ON kids ("Mixed Case");
`)
	if err != nil {
		t.Fatal(err)
	}
	kids := s.Tables[1]
	id := findColumn(kids, "id")
	if id.Generated == nil || *id.Generated != "by_default" || !id.PrimaryKey {
		t.Errorf("id = %+v", id)
	}
	if total := findColumn(kids, "total"); total.Default == nil || *total.Default != "0" || !total.NotNull {
		t.Errorf("total = %+v", total)
	}
	if findColumn(kids, "Mixed Case") == nil {
		t.Error("quoted column name was lost")
	}
	if len(kids.ForeignKeys) != 2 || kids.ForeignKeys[0].Name != "kids_parent_id_fkey" ||
		kids.ForeignKeys[0].RefColumns[0] != "id" || kids.ForeignKeys[0].OnDelete != "cascade" {
		t.Errorf("foreign keys = %+v", kids.ForeignKeys[0])
	}
	if len(kids.Checks) != 1 || kids.Checks[0].Name != "kids_age_check" || kids.Checks[0].Expr != "age > 0" {
		t.Errorf("checks = %+v", kids.Checks)
	}
	var names []string
	for _, idx := range kids.Indexes {
		names = append(names, idx.Name)
	}
	if strings.Join(names, ",") != "kids_parent_id_code_key,idx_kids_age,idx_kids_mixed" {
		t.Errorf("indexes = %v", names)
	}
	if kids.Indexes[1].Where != "(age > 10)" {
		t.Errorf("where = %q", kids.Indexes[1].Where)
	}
	if len(s.Warnings) != 3 {
		t.Errorf("expected 3 warnings for the skipped indexes, got %q", s.Warnings)
	}
}

func TestParseSQL_PgDump(t *testing.T) {
	src, err := os.ReadFile("testdata/pg_dump.sql")
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSQL(string(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Enums) != 2 || strings.Join(s.Enums[1].Values, "|") != "pending|paid|shipped|it's; odd" ||
		s.Enums[0].SchemaName != "billing" || s.Enums[0].Name != "invoice_state" {
		t.Errorf("enums = %+v", s.Enums)
	}
	tables := map[string]*schema.Table{}
	for _, tbl := range s.Tables {
		tables[tbl.SchemaName+"."+tbl.Name] = tbl
	}
	if len(tables) != 4 {
		t.Fatalf("tables = %v", tables)
	}
	customers, orders, invoices := tables["public.customers"], tables["public.orders"], tables["billing.invoices"]
	if typ := findColumn(customers, "id").Type.String(); typ != "serial" {
		t.Errorf("customers.id = %s, want serial", typ)
	}
	if typ := findColumn(invoices, "id").Type.String(); typ != "bigserial" {
		t.Errorf("billing.invoices.id = %s, want bigserial", typ)
	}
	if g := findColumn(orders, "id").Generated; g == nil || *g != "always" {
		t.Error("orders.id should be an identity column")
	}
	status := findColumn(orders, "status")
	if status.Type.Generic != "enum.order_status" || *status.Default != "'pending'" {
		t.Errorf("orders.status = %s default %v", status.Type.String(), *status.Default)
	}
	// An enum of another schema keeps its schema, from the table's schema or another.
	for _, col := range []*schema.Column{findColumn(invoices, "state"), findColumn(orders, "billing_state")} {
		if col.Type.Generic != "enum.invoice_state" || col.Type.EnumSchema != "billing" {
			t.Errorf("%s = %+v, want billing's invoice_state", col.Name, col.Type)
		}
	}
	if c := findColumn(customers, "email").Comment; c == nil || *c != "Login email; unique" {
		t.Errorf("comment = %v", c)
	}
	if d := findColumn(customers, "display_name").Default; d == nil || *d != "'it''s; me'" {
		t.Errorf("display_name default = %v", d)
	}
	if !findColumn(customers, "username").Unique {
		t.Error("customers.username should be unique")
	}
	if fk := invoices.ForeignKeys; len(fk) != 1 || fk[0].RefSchema != "public" || fk[0].References != "orders" {
		t.Errorf("invoices foreign keys = %+v", fk)
	}
	if strings.Join(tables["public.order_items"].PrimaryKey, ",") != "line,order_id" {
		t.Errorf("order_items primary key = %v", tables["public.order_items"].PrimaryKey)
	}
	if len(s.Views) != 3 || s.Views[0].Name != "active_customers" || s.Views[1].Name != "customer_orders" ||
		!strings.HasPrefix(s.Views[1].Definition, "SELECT c.id AS customer_id,") ||
		!strings.HasSuffix(s.Views[1].Definition, "WHERE (o.status <> 'it''s; odd'::public.order_status)") {
		t.Errorf("views = %+v", s.Views)
	}
	if m := s.Views[2]; !m.Materialized || m.WithNoData || m.Definition != "SELECT customer_id,\n    sum(total) AS total\n   FROM public.orders\n  GROUP BY customer_id" ||
		len(m.Indexes) != 1 || !m.Indexes[0].Unique || m.Indexes[0].Columns[0] != "customer_id" {
		t.Errorf("materialized view = %+v", m)
	}
	// Serial columns' sequences become serial; another sequence stays, and so does the
	// default that reads from it.
	if len(s.Sequences) != 1 || s.Sequences[0].Name != "order_number" || *s.Sequences[0].Start != 1000 ||
		*s.Sequences[0].MaxValue != 999999 || s.Sequences[0].MinValue != nil {
		t.Errorf("sequences = %+v", s.Sequences)
	}
	if d := findColumn(orders, "number").Default; d == nil || *d != "nextval('order_number')" || findColumn(orders, "number").Type.Generic != "bigint" {
		t.Errorf("orders.number = %+v", findColumn(orders, "number"))
	}
	if len(s.Extensions) != 1 || s.Extensions[0].Name != "pgcrypto" || s.Extensions[0].SchemaName != "public" {
		t.Errorf("extensions = %+v", s.Extensions)
	}
	var warnings = strings.Join(s.Warnings, "\n")
	for _, want := range []string{"CREATE FUNCTION public.touch_updated_at", "idx_customers_lower_email", "CREATE TRIGGER customers_touch"} {
		if !strings.Contains(warnings, want) {
			t.Errorf("warnings lack %q:\n%s", want, warnings)
		}
	}

	// The output parses back to the same schema.
	var out bytes.Buffer
	if err := WriteSchema(s, &out); err != nil {
		t.Fatal(err)
	}
	back, err := ParseBytes(out.Bytes(), "schema.cadabra")
	if err != nil {
		t.Fatalf("converted output does not parse: %v\n%s", err, out.String())
	}
	if ops := schema.Diff(back, s); len(ops) != 0 {
		t.Errorf("parsed output differs from the conversion in %d operations", len(ops))
	}
}

func TestParseSQL_ErrorNamesStatement(t *testing.T) {
	_, err := ParseSQL("CREATE TABLE ok (id int);\nCREATE TABLE broken;")
	if err == nil || !strings.Contains(err.Error(), "CREATE TABLE broken") {
		t.Errorf("expected an error naming the statement, got %v", err)
	}
}

func TestParseSQL_ComputedColumns(t *testing.T) {
	s, err := ParseSQL(`CREATE TABLE t (
  price integer,
  total integer GENERATED ALWAYS AS (price * 2) STORED NOT NULL,
  label text GENERATED ALWAYS AS (lower(name))
);
CREATE TABLE m (
  ` + "`a`" + ` int,
  ` + "`b`" + ` int AS (` + "`a`" + ` + 1) VIRTUAL,
  ` + "`c`" + ` int GENERATED ALWAYS AS (` + "`a`" + ` * 2) STORED COMMENT 'x'
) ENGINE=InnoDB;`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		table, column, expr string
		stored, notNull     bool
	}{
		{"t", "total", "price * 2", true, true},
		{"t", "label", "lower(name)", false, false},
		{"m", "b", "`a` + 1", false, false},
		{"m", "c", "`a` * 2", true, false},
	} {
		var col *schema.Column
		for _, tbl := range s.Tables {
			if tbl.Name == tc.table {
				col = findColumn(tbl, tc.column)
			}
		}
		if col == nil || col.Computed == nil || *col.Computed != tc.expr || col.Stored != tc.stored || col.NotNull != tc.notNull {
			t.Errorf("%s.%s = %+v", tc.table, tc.column, col)
		}
	}
	if len(s.Warnings) != 0 {
		t.Errorf("warnings: %v", s.Warnings)
	}
}

func TestParseSQL_MySQLColumnOptions(t *testing.T) {
	s, err := ParseSQL("CREATE TABLE `t` (\n" +
		"  `at` timestamp NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,\n" +
		"  `precise` datetime(3) DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) NOT NULL,\n" +
		"  `name` varchar(10) CHARACTER SET latin1 COLLATE latin1_bin DEFAULT NULL,\n" +
		"  `tag` varchar(10) COLLATE utf8mb4_bin NOT NULL\n" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;")
	if err != nil {
		t.Fatal(err)
	}
	tbl := s.Tables[0]
	at, precise, name, tag := findColumn(tbl, "at"), findColumn(tbl, "precise"), findColumn(tbl, "name"), findColumn(tbl, "tag")
	if at.OnUpdate == nil || *at.OnUpdate != "CURRENT_TIMESTAMP" || precise.OnUpdate == nil || *precise.OnUpdate != "CURRENT_TIMESTAMP(3)" || !precise.NotNull {
		t.Errorf("at = %+v, precise = %+v", at, precise)
	}
	if name.Charset != "latin1" || name.Collation != "latin1_bin" || tag.Collation != "utf8mb4_bin" || !tag.NotNull {
		t.Errorf("name = %+v, tag = %+v", name, tag)
	}
	if tbl.Charset != "utf8mb4" || tbl.Collation != "utf8mb4_0900_ai_ci" {
		t.Errorf("table charset = %q, collation = %q", tbl.Charset, tbl.Collation)
	}
	if len(s.Warnings) != 0 {
		t.Errorf("warnings: %v", s.Warnings)
	}
}

// Column constraints after an inline REFERENCES belong to the column, not to the
// foreign key: NOT NULL after ON DELETE SET NULL, and DEFAULT after SET DEFAULT.
func TestParseSQL_ConstraintsAfterReferences(t *testing.T) {
	s, err := ParseSQL(`CREATE TABLE p (id integer PRIMARY KEY);
CREATE TABLE c (
  a integer REFERENCES p ON DELETE SET NULL NOT NULL,
  b integer REFERENCES p (id) ON DELETE SET DEFAULT DEFAULT 0 NOT NULL,
  c integer REFERENCES p (id) ON UPDATE CASCADE ON DELETE CASCADE NOT DEFERRABLE INITIALLY IMMEDIATE NOT NULL UNIQUE,
  d integer REFERENCES p (id) MATCH FULL DEFAULT 7 CHECK (d > 0),
  e integer REFERENCES p (id) DEFERRABLE INITIALLY DEFERRED NULL,
  f integer NOT NULL REFERENCES p (id) ON DELETE SET NULL
);`)
	if err != nil {
		t.Fatal(err)
	}
	c := s.Tables[1]
	fks := map[string]*schema.ForeignKey{}
	for _, fk := range c.ForeignKeys {
		fks[fk.Columns[0]] = fk
	}
	for _, tc := range []struct {
		col, onDelete, onUpdate, def string
		notNull, unique              bool
	}{
		{"a", "set null", "", "", true, false},
		{"b", "set default", "", "0", true, false},
		{"c", "cascade", "cascade", "", true, true},
		{"d", "", "", "7", false, false},
		{"e", "", "", "", false, false},
		{"f", "set null", "", "", true, false},
	} {
		col, fk := findColumn(c, tc.col), fks[tc.col]
		if fk == nil || fk.OnDelete != tc.onDelete || fk.OnUpdate != tc.onUpdate || fk.References != "p" {
			t.Errorf("%s: foreign key %+v", tc.col, fk)
		}
		if col.NotNull != tc.notNull || col.Unique != tc.unique || (col.Default == nil) != (tc.def == "") ||
			(col.Default != nil && *col.Default != tc.def) {
			t.Errorf("%s: column %+v (default %v)", tc.col, col, ptr(col.Default))
		}
	}
	if len(c.Checks) != 1 || c.Checks[0].Expr != "d > 0" {
		t.Errorf("checks = %+v", c.Checks)
	}
}

// mysqldump output differs from what MySQL reports in a few ways convert evens out:
// quoted numeric defaults, the index MySQL made for a foreign key, and string
// literals with a character set introducer and backslash-escaped quotes.
func TestParseSQL_MysqldumpForms(t *testing.T) {
	s, err := ParseSQL("CREATE TABLE `t` (\n" +
		"  `id` int NOT NULL,\n" +
		"  `p` int DEFAULT NULL,\n" +
		"  `score` double NOT NULL DEFAULT '0',\n" +
		"  `price` decimal(10,2) DEFAULT '-1.50',\n" +
		"  `code` varchar(5) DEFAULT '0',\n" +
		"  `label` varchar(50) GENERATED ALWAYS AS (concat(_utf8mb4'it\\'s ',`code`,_latin1'\\\\')) VIRTUAL,\n" +
		"  PRIMARY KEY (`id`),\n" +
		"  KEY `fk_t_p` (`p`),\n" +
		"  KEY `idx_t_p` (`p`),\n" +
		"  FULLTEXT KEY `ft_t_code` (`code`),\n" +
		"  CONSTRAINT `fk_t_p` FOREIGN KEY (`p`) REFERENCES `t` (`id`),\n" +
		"  CONSTRAINT `c1` CHECK ((`code` <> _utf8mb4'a''b _x\\'y'))\n" +
		") ENGINE=InnoDB;")
	if err != nil {
		t.Fatal(err)
	}
	tbl := s.Tables[0]
	for col, want := range map[string]string{"score": "0", "price": "-1.50", "code": "'0'"} {
		if d := findColumn(tbl, col).Default; d == nil || *d != want {
			t.Errorf("%s default = %v, want %s", col, ptr(d), want)
		}
	}
	if got := *findColumn(tbl, "label").Computed; got != "concat('it''s ',`code`,'\\\\')" {
		t.Errorf("computed = %s", got)
	}
	if got := tbl.Checks[0].Expr; got != "(`code` <> 'a''b _x''y')" {
		t.Errorf("check = %s", got)
	}
	if len(tbl.Indexes) != 1 || tbl.Indexes[0].Name != "idx_t_p" {
		t.Errorf("indexes = %+v, want only idx_t_p", tbl.Indexes)
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], `FULLTEXT index "ft_t_code" of table "t"`) {
		t.Errorf("warnings = %v", s.Warnings)
	}
}

// Table options other than the character set and collation are left out, and a COLLATE
// inside a table comment is not read as one.
func TestParseSQL_MySQLTableOptions(t *testing.T) {
	s, err := ParseSQL("CREATE TABLE `t` (`id` int) ENGINE=InnoDB AUTO_INCREMENT=5 DEFAULT CHARACTER SET = 'latin1' COMMENT='COLLATE=x';\n" +
		"CREATE TABLE `u` (`id` int) ENGINE=InnoDB COLLATE utf8mb4_bin;")
	if err != nil {
		t.Fatal(err)
	}
	if tbl := s.Tables[0]; tbl.Charset != "latin1" || tbl.Collation != "" {
		t.Errorf("t: charset = %q, collation = %q", tbl.Charset, tbl.Collation)
	}
	if tbl := s.Tables[1]; tbl.Charset != "" || tbl.Collation != "utf8mb4_bin" {
		t.Errorf("u: charset = %q, collation = %q", tbl.Charset, tbl.Collation)
	}
}
