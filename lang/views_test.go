package lang

import (
	"bytes"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestParseBytes_Views(t *testing.T) {
	s, err := ParseBytes([]byte(`
view "active_users" {
  as = <<-EOT
    SELECT id FROM users WHERE active;
  EOT
}

view "report" {
  schema = "reports"
  as     = "SELECT 1"
}
`), "views.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Views) != 2 {
		t.Fatalf("views = %+v", s.Views)
	}
	v := s.Views[0]
	if v.Name != "active_users" || v.SchemaName != "public" || v.Definition != "SELECT id FROM users WHERE active" || v.Source != "views.cadabra:2" {
		t.Errorf("view = %+v (the trailing semicolon and spacing go)", v)
	}
	if s.Views[1].SchemaName != "reports" || s.Views[1].Source != "views.cadabra:8" {
		t.Errorf("view = %+v", s.Views[1])
	}
	if _, err := ParseBytes([]byte(`view "v" {}`), "x.cadabra"); err == nil || !strings.Contains(err.Error(), `"as" is required`) {
		t.Errorf("a view without as: %v", err)
	}
}

// A view's name, schema and query are written so they parse back exactly, whatever
// characters they hold.
func TestWriteSchema_Views(t *testing.T) {
	s := &schema.Schema{Views: []*schema.View{{
		Name:       `odd "name" ${x}`,
		SchemaName: "re%{ports}",
		Definition: "SELECT '${not a template}' AS \"a\\b\", 'line\nbreak' FROM t",
	}}}
	var b bytes.Buffer
	if err := WriteSchema(s, &b); err != nil {
		t.Fatal(err)
	}
	back, err := ParseBytes(b.Bytes(), "out.cadabra")
	if err != nil {
		t.Fatalf("output does not parse: %v\n%s", err, b.String())
	}
	got, want := back.Views[0], s.Views[0]
	if got.Name != want.Name || got.SchemaName != want.SchemaName || got.Definition != want.Definition {
		t.Errorf("round trip:\n got %+v\nwant %+v\n%s", got, want, b.String())
	}
}

// mysqldump writes a placeholder view, then the real one inside versioned comments
// (/*!50001 ... */), with options cadabra doesn't declare. pg_dump writes plain CREATE
// VIEW statements. Views with a check option or a column list are left out, with a
// warning.
func TestParseSQL_Views(t *testing.T) {
	s, err := ParseSQL("/*!50001 DROP VIEW IF EXISTS `v`*/;\n" +
		"/*!50001 CREATE VIEW `v` AS SELECT \n 1 AS `id`*/;\n" +
		"CREATE TABLE `t` (`id` int, `a` int) ENGINE=InnoDB;\n" +
		"/*!40101 SET character_set_client = @saved_cs_client */;\n" +
		"/*!50001 CREATE ALGORITHM=UNDEFINED */\n" +
		"/*!50013 DEFINER=`root`@`localhost` SQL SECURITY DEFINER */\n" +
		"/*!50001 VIEW `v` AS select `t`.`id` AS `id` from `t` where (`t`.`a` = 'x;y') */;\n" +
		"/*!50003 CREATE*/ /*!50017 DEFINER=`root`@`localhost`*/ /*!50003 TRIGGER `trg` BEFORE INSERT ON `t` FOR EACH ROW SET NEW.a = 1 */;\n" +
		"CREATE VIEW `checked` AS select 1 AS `x` WITH CASCADED CHECK OPTION;\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Views) != 1 || s.Views[0].Name != "v" || s.Views[0].Definition != "select `t`.`id` AS `id` from `t` where (`t`.`a` = 'x;y')" {
		t.Errorf("views = %+v", s.Views)
	}
	if len(s.Tables) != 1 {
		t.Errorf("tables = %+v", s.Tables)
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "check option") {
		t.Errorf("warnings = %q", s.Warnings)
	}

	s, err = ParseSQL(`CREATE OR REPLACE VIEW app.v (a, b) AS SELECT 1, 2;
CREATE VIEW app.w AS SELECT 1 AS a;
CREATE TEMP VIEW scratch AS SELECT 1;`)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Views) != 1 || s.Views[0].SchemaName != "app" || s.Views[0].Name != "w" {
		t.Errorf("views = %+v", s.Views)
	}
	if w := strings.Join(s.Warnings, "\n"); !strings.Contains(w, "column list") || !strings.Contains(w, "temporary view") {
		t.Errorf("warnings = %q", s.Warnings)
	}
}

func TestParseAndWrite_MaterializedViews(t *testing.T) {
	src := `
materialized_view "totals" {
  schema    = "reports"
  as        = "SELECT user_id, count(*) AS n FROM orders GROUP BY user_id"
  with_data = false

  index "totals_user" {
    columns = ["user_id"]
    unique  = true
  }
}
`
	s, err := ParseBytes([]byte(src), "m.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	v := s.Views[0]
	if !v.Materialized || !v.WithNoData || v.SchemaName != "reports" || len(v.Indexes) != 1 || !v.Indexes[0].Unique || v.Source != "m.cadabra:2" {
		t.Fatalf("view = %+v", v)
	}
	var b bytes.Buffer
	if err := WriteSchema(s, &b); err != nil {
		t.Fatal(err)
	}
	back, err := ParseBytes(b.Bytes(), "out.cadabra")
	if err != nil {
		t.Fatalf("%v\n%s", err, b.String())
	}
	if ops := schema.Diff(back, s); len(ops) != 0 || !back.Views[0].WithNoData {
		t.Errorf("round trip differs:\n%s", b.String())
	}
	if !strings.Contains(b.String(), "with_data = false") {
		t.Errorf("output:\n%s", b.String())
	}
}

func TestParseAndWrite_Sequences(t *testing.T) {
	s, err := ParseBytes([]byte(`
sequence "order_number" {
  schema    = "app"
  type      = integer
  start     = 1000
  increment = 1
  max_value = 999999
  cycle     = true
  owned_by  = "orders.number"
}
`), "s.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	seq := s.Sequences[0]
	if seq.SchemaName != "app" || seq.Type != "integer" || *seq.Start != 1000 || !seq.Cycle || seq.OwnedBy != "orders.number" || seq.Source != "s.cadabra:2" {
		t.Errorf("sequence = %+v", seq)
	}
	var b bytes.Buffer
	if err := WriteSchema(s, &b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "increment") {
		t.Errorf("the default increment is left out:\n%s", b.String())
	}
	back, err := ParseBytes(b.Bytes(), "out.cadabra")
	if err != nil {
		t.Fatalf("%v\n%s", err, b.String())
	}
	if ops := schema.Diff(back, s); len(ops) != 0 {
		t.Errorf("round trip differs:\n%s", b.String())
	}
}

func TestParseAndWrite_Extensions(t *testing.T) {
	s, err := ParseBytes([]byte(`
extension "uuid-ossp" {
  schema  = "ext"
  version = "1.1"
}

extension "pgcrypto" {}
`), "e.cadabra")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Extensions) != 2 || s.Extensions[0].SchemaName != "ext" || s.Extensions[0].Version != "1.1" ||
		s.Extensions[1].SchemaName != "" || s.Extensions[1].Source != "e.cadabra:7" {
		t.Errorf("extensions = %+v", s.Extensions)
	}
	var b bytes.Buffer
	if err := WriteSchema(s, &b); err != nil {
		t.Fatal(err)
	}
	back, err := ParseBytes(b.Bytes(), "out.cadabra")
	if err != nil || len(back.Extensions) != 2 || back.Extensions[0].Name != "uuid-ossp" {
		t.Errorf("round trip: %v\n%s", err, b.String())
	}
}

// A view whose query has a comment terminator in a string is read whole, and the part
// of a view statement found without the rest of it is skipped with a warning.
func TestParseSQL_VersionedCommentEdges(t *testing.T) {
	s, err := ParseSQL("CREATE TABLE `t` (`id` int) ENGINE=InnoDB;\n" +
		"/*!50001 CREATE ALGORITHM=UNDEFINED */\n" +
		"/*!50001 VIEW `v` AS select 'a*/b' AS `x`, \"c*/d\" AS `y` from `t` */;\n" +
		"/*!50001 VIEW `orphan` AS select 1 AS `one` */;\n" +
		"CREATE TABLE `after` (`id` int) ENGINE=InnoDB;\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Views) != 1 || s.Views[0].Definition != "select 'a*/b' AS `x`, \"c*/d\" AS `y` from `t`" {
		t.Errorf("views = %+v", s.Views)
	}
	if len(s.Tables) != 2 {
		t.Errorf("tables = %d, the statement after the comments is read too", len(s.Tables))
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "skipped VIEW `orphan`, read from a MySQL versioned comment") {
		t.Errorf("warnings = %q", s.Warnings)
	}
}

func TestParseAndWrite_ViewSQLSecurity(t *testing.T) {
	s, err := ParseBytes([]byte(`
view "v" {
  as           = "select 1 AS x"
  sql_security = "INVOKER"
}
`), "v.cadabra")
	if err != nil || s.Views[0].SQLSecurity != "invoker" {
		t.Fatalf("%v %+v", err, s.Views)
	}
	var b bytes.Buffer
	WriteSchema(s, &b)
	if !strings.Contains(b.String(), `sql_security = "invoker"`) {
		t.Errorf("output:\n%s", b.String())
	}
	s.Views[0].SQLSecurity = "definer"
	b.Reset()
	WriteSchema(s, &b)
	if strings.Contains(b.String(), "sql_security") {
		t.Errorf("the default is left out:\n%s", b.String())
	}
}
