package lang

import (
	"bytes"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func readTestdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func findFunction(s *schema.Schema, label string) *schema.Function {
	for _, f := range s.Functions {
		if f.Label(s.Database.Type) == label {
			return f
		}
	}
	return nil
}

func findTrigger(triggers []*schema.Trigger, name string) *schema.Trigger {
	for _, t := range triggers {
		if t.Name == name {
			return t
		}
	}
	return nil
}

// routinesJSON is the functions and triggers of s, for comparing round trips.
func routinesJSON(t *testing.T, s *schema.Schema) string {
	t.Helper()
	type triggers struct {
		Owner    string
		Triggers []*schema.Trigger
	}
	var all []triggers
	for _, o := range schema.TriggerOwners(s) {
		var trs []*schema.Trigger
		for _, tr := range o.Triggers {
			c := *tr
			c.Body = strings.TrimRight(tr.Body, "\n")
			trs = append(trs, &c)
		}
		all = append(all, triggers{o.SchemaName + "." + o.Name, trs})
	}
	// The parser reads functions before procedures, so compare them sorted.
	fns := make([]schema.Function, len(s.Functions))
	for i, f := range s.Functions {
		fns[i] = *f
		fns[i].Body = strings.TrimRight(f.Body, "\n")
	}
	sort.SliceStable(fns, func(i, j int) bool { return !fns[i].Procedure && fns[j].Procedure })
	b, err := json.Marshal(struct {
		F []schema.Function
		T []triggers
	}{fns, all})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// requireRoundTrip writes s and reads it back, requiring the same functions and triggers.
func requireRoundTrip(t *testing.T, s *schema.Schema) {
	t.Helper()
	var b bytes.Buffer
	if err := WriteSchema(s, &b); err != nil {
		t.Fatal(err)
	}
	back, err := ParseBytes(b.Bytes(), "x.cadabra")
	if err != nil {
		t.Fatalf("%v\n%s", err, b.String())
	}
	back.Database.Type = s.Database.Type
	if got, want := routinesJSON(t, back), routinesJSON(t, s); got != want {
		t.Errorf("round trip:\n got %s\nwant %s\n%s", got, want, b.String())
	}
}

func TestParseSQL_PgDumpRoutines(t *testing.T) {
	s, err := ParseSQL(readTestdata(t, "pg_dump_routines.sql"))
	if err != nil {
		t.Fatal(err)
	}
	s.Database.Type = "postgres"
	touch := findFunction(s, "app.touch()")
	if touch == nil || touch.Language != "plpgsql" || touch.Returns != "trigger" ||
		!strings.Contains(touch.Body, `-- it's "quoted"; $$ ${x} %{y}`) || !strings.HasPrefix(touch.Body, "\nBEGIN") {
		t.Fatalf("touch = %+v", touch)
	}
	add := findFunction(s, "app.add(integer, integer)")
	if add == nil || add.Volatility != "immutable" || !add.Strict || add.Parallel != "safe" || add.Body != "SELECT a + b" ||
		add.Args[1].Default == nil || *add.Args[1].Default != "1" || add.Args[0].Name != "a" {
		t.Errorf("add(integer, integer) = %+v", add)
	}
	if v := findFunction(s, "app.add(character varying, text[])"); v == nil || v.Args[1].Mode != "variadic" || v.Args[1].Type != "text[]" {
		t.Errorf("add(varchar, text[]) = %+v", v)
	}
	secure := findFunction(s, "app.secure()")
	if secure == nil || secure.Security != "definer" || !secure.Leakproof || secure.Volatility != "stable" ||
		secure.Set["search_path"] != `"$user", app, pg_temp` || secure.Set["work_mem"] != "64MB" {
		t.Errorf("secure = %+v", secure)
	}
	if outs := findFunction(s, "app.outs()"); outs == nil || outs.Returns != "" || outs.Args[1].Mode != "out" {
		t.Errorf("outs = %+v", outs)
	}
	pairs := findFunction(s, "app.pairs(double precision, timestamp with time zone)")
	if pairs == nil || pairs.Args[0].Name != "" || pairs.Returns != "TABLE(x integer, y character varying)" {
		t.Errorf("pairs = %+v", pairs)
	}
	if p := findFunction(s, "app.cleanup(bigint, integer)"); p == nil || !p.Procedure || p.Args[0].Mode != "inout" ||
		p.Args[1].Mode != "" || p.Args[1].Name != "keep" {
		t.Errorf("cleanup = %+v", p)
	}
	if costly := findFunction(s, "app.costly()"); costly == nil || costly.Returns != "SETOF app.items" {
		t.Errorf("costly = %+v", costly)
	}
	if findFunction(s, "app.answer()") != nil {
		t.Error("a function with an SQL-standard body is left out")
	}
	warnings := strings.Join(s.Warnings, "\n")
	for _, want := range []string{"skipped CREATE FUNCTION app.answer: it has an SQL-standard body", `function "costly": COST`,
		`function "costly": ROWS`} {
		if !strings.Contains(warnings, want) {
			t.Errorf("warnings lack %q:\n%s", want, warnings)
		}
	}

	items := s.Tables[0]
	touchTrigger := findTrigger(items.Triggers, "items_touch")
	if touchTrigger == nil || touchTrigger.Timing != "before" || strings.Join(touchTrigger.Events, ",") != "insert,update" ||
		strings.Join(touchTrigger.Columns, ",") != "email,status" || touchTrigger.ForEach != "row" ||
		touchTrigger.When != "(new.email IS NOT NULL)" || touchTrigger.Function() != "app.touch" ||
		strings.Join(touchTrigger.Args, "|") != "it's|x" {
		t.Errorf("items_touch = %+v", touchTrigger)
	}
	if d := findTrigger(items.Triggers, "items_deleted"); d == nil || d.OldTable != "gone" || d.ForEach != "statement" {
		t.Errorf("items_deleted = %+v", d)
	}
	if len(s.Views) != 1 || len(s.Views[0].Triggers) != 1 || s.Views[0].Triggers[0].Timing != "instead of" {
		t.Errorf("view triggers = %+v", s.Views)
	}
	requireRoundTrip(t, s)
}

func TestParseSQL_MysqldumpRoutines(t *testing.T) {
	s, err := ParseSQL(readTestdata(t, "mysqldump_routines.sql"))
	if err != nil {
		t.Fatal(err)
	}
	s.Database.Type = "mysql"
	if len(s.Warnings) != 0 {
		t.Errorf("warnings = %q", s.Warnings)
	}
	tax := findFunction(s, "with_tax")
	if tax == nil || !tax.Deterministic || tax.DataAccess != "no sql" || tax.Security != "invoker" || tax.Returns != "decimal(10,2)" ||
		tax.Args[1].Name != "note" || tax.Args[1].Type != "VARCHAR(20) CHARSET latin1" || !strings.HasPrefix(tax.Body, "BEGIN\n") ||
		!strings.Contains(tax.Body, `$$ ${x} %{y} */ not a comment end`) || !strings.HasSuffix(tax.Body, "END") {
		t.Fatalf("with_tax = %+v", tax)
	}
	if c := findFunction(s, "order_count"); c == nil || c.DataAccess != "reads sql data" || c.Body != "RETURN (SELECT COUNT(*) FROM orders)" {
		t.Errorf("order_count = %+v", c)
	}
	archive := findFunction(s, "archive")
	if archive == nil || !archive.Procedure || archive.DataAccess != "modifies sql data" || archive.Args[0].Mode != "" ||
		archive.Args[1].Mode != "out" || archive.Args[2].Mode != "inout" || archive.Args[2].Type != "BIGINT UNSIGNED" ||
		!strings.Contains(archive.Body, "# hash comment;") {
		t.Errorf("archive = %+v", archive)
	}
	orders := s.Tables[0]
	var names []string
	for _, tr := range orders.Triggers {
		names = append(names, tr.Name)
	}
	if strings.Join(names, ",") != "orders_bi,orders_bi2,orders_au" {
		t.Fatalf("triggers = %v", names)
	}
	if bi2 := orders.Triggers[1]; bi2.Body != "BEGIN\n  SET NEW.n = 1; -- x; y\nEND" || bi2.Timing != "before" ||
		bi2.Events[0] != "insert" || bi2.ForEach != "row" {
		t.Errorf("orders_bi2 = %+v", bi2)
	}
	if au := orders.Triggers[2]; au.Body != "SET @changed = OLD.email <> NEW.email" || au.Timing != "after" || au.Events[0] != "update" {
		t.Errorf("orders_au = %+v", au)
	}
	requireRoundTrip(t, s)
}

// Routines and triggers written by hand: other delimiters, OR REPLACE, string bodies,
// and unsupported forms, which are left out with a warning.
func TestParseSQL_RoutinesByHand(t *testing.T) {
	s, err := ParseSQL("CREATE TABLE `t` (id int);\nDELIMITER $$\n" +
		"CREATE DEFINER = CURRENT_USER FUNCTION f(a INT) RETURNS INT DETERMINISTIC RETURN a $$\n" +
		"CREATE TRIGGER `t_bi` BEFORE INSERT ON t FOR EACH ROW FOLLOWS other SET NEW.id = 1$$\n" +
		"DELIMITER ;\nCREATE PROCEDURE p() SELECT 1;\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Functions) != 2 || s.Functions[0].Body != "RETURN a" || s.Functions[1].Body != "SELECT 1" ||
		len(s.Tables[0].Triggers) != 1 || s.Tables[0].Triggers[0].Body != "SET NEW.id = 1" {
		t.Errorf("functions = %+v, triggers = %+v", s.Functions, s.Tables[0].Triggers)
	}

	s, err = ParseSQL(`CREATE TABLE t (id int);
CREATE OR REPLACE FUNCTION f() RETURNS int AS 'SELECT ''it''''s''' LANGUAGE sql;
CREATE OR REPLACE FUNCTION f() RETURNS int LANGUAGE sql AS E'SELECT 2\n';
CREATE FUNCTION c_fn() RETURNS int LANGUAGE c AS 'lib', 'sym';
CREATE FUNCTION w() RETURNS int LANGUAGE plpgsql WINDOW AS $$x$$;
CREATE FUNCTION atomic() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END;
CREATE CONSTRAINT TRIGGER ct AFTER INSERT ON t FOR EACH ROW EXECUTE FUNCTION f();
CREATE TRIGGER lost AFTER INSERT ON missing FOR EACH ROW EXECUTE PROCEDURE f();
CREATE TRIGGER stmt AFTER TRUNCATE ON t EXECUTE PROCEDURE f();`)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Functions) != 1 || s.Functions[0].Body != "SELECT 2\n" {
		t.Errorf("functions = %+v", s.Functions)
	}
	if trs := s.Tables[0].Triggers; len(trs) != 1 || trs[0].ForEach != "statement" || trs[0].Events[0] != "truncate" {
		t.Errorf("triggers = %+v", trs)
	}
	warnings := strings.Join(s.Warnings, "\n")
	for _, want := range []string{"CREATE FUNCTION c_fn: its body names compiled code", "CREATE FUNCTION w: cadabra can't declare window",
		"CREATE FUNCTION atomic: it has an SQL-standard body", "constraint trigger", `CREATE TRIGGER lost: its table "public.missing"`} {
		if !strings.Contains(warnings, want) {
			t.Errorf("warnings lack %q:\n%s", want, warnings)
		}
	}
}
