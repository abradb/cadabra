package schema

import (
	"strings"
	"testing"
)

func trig(name string, mods ...func(*Trigger)) *Trigger {
	t := &Trigger{Name: name, Timing: "before", Events: []string{"update"}, ForEach: "row", FunctionName: "stamp"}
	for _, m := range mods {
		m(t)
	}
	return t
}

func triggerOps(ops []Operation) string {
	var out []string
	for _, op := range ops {
		if op.Trigger == nil {
			continue
		}
		s := op.Type.String() + " " + op.Table + "." + op.Trigger.Name
		if op.Rebuild {
			s += " (rebuild)"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func TestDiff_Triggers(t *testing.T) {
	pg := DatabaseConfig{Type: "postgres"}
	stamp := &Function{Name: "stamp", SchemaName: "public", Language: "plpgsql", Returns: "trigger", Body: "x"}
	col := func(name, typ string) *Column { return &Column{Name: name, Type: ColumnType{Generic: typ}} }
	current := &Schema{
		Functions: []*Function{stamp},
		Tables: []*Table{
			{Name: "users", SchemaName: "public", Columns: []*Column{col("email", "text"), col("n", "integer")}, Triggers: []*Trigger{
				trig("kept", func(t *Trigger) { t.FunctionSchema = "public"; t.When = "(old.n IS DISTINCT FROM new.n)" }),
				trig("changed", func(t *Trigger) { t.FunctionSchema = "public" }),
				trig("undeclared", func(t *Trigger) { t.FunctionSchema = "public" }),
				trig("typed", func(t *Trigger) { t.FunctionSchema = "public"; t.Columns = []string{"email"} }),
			}},
			{Name: "other", SchemaName: "app", Triggers: []*Trigger{trig("hand_made")}},
		},
	}
	// Files without triggers manage none.
	none := &Schema{Database: pg, Functions: []*Function{stamp}, Tables: []*Table{
		{Name: "users", SchemaName: "public", Columns: []*Column{col("email", "text"), col("n", "integer")}},
		{Name: "other", SchemaName: "app"}}}
	if got := triggerOps(Diff(none, current)); got != "" {
		t.Fatalf("files without triggers: %s", got)
	}

	desired := &Schema{Database: pg, Functions: []*Function{stamp}, Tables: []*Table{
		{Name: "users", SchemaName: "public", Columns: []*Column{col("email", "varchar(10)"), col("n", "integer")}, Triggers: []*Trigger{
			trig("kept", func(t *Trigger) { t.When = "OLD.n IS DISTINCT FROM NEW.n" }),
			trig("changed", func(t *Trigger) { t.Timing = "after" }),
			trig("typed", func(t *Trigger) { t.Columns = []string{"email"} }),
			trig("added"),
		}},
		{Name: "other", SchemaName: "app"},
		{Name: "fresh", SchemaName: "public", Triggers: []*Trigger{trig("new_table")}},
	}}
	got := triggerOps(Diff(desired, current))
	want := "DropTrigger users.typed (rebuild), DropTrigger users.undeclared, ReplaceTrigger users.changed, " +
		"CreateTrigger users.typed (rebuild), CreateTrigger users.added, CreateTrigger fresh.new_table"
	if got != want {
		t.Errorf("ops = %s\nwant  %s", got, want)
	}

	// A trigger whose function is created again is too; one found by name gets the
	// declared function's schema.
	newStamp := *stamp
	newStamp.Returns = "trigger "
	newStamp.Args = nil
	desired.Tables[0].Columns[0].Type = ColumnType{Generic: "text"}
	rebuilt := *stamp
	rebuilt.Language = "sql" // not replaceable in place? language is, so change the result
	rebuilt.Returns = "event_trigger"
	desired.Functions = []*Function{&rebuilt}
	ops := Diff(desired, current)
	if got := triggerOps(ops); !strings.Contains(got, "DropTrigger users.kept (rebuild)") {
		t.Errorf("ops = %s", got)
	}
	for _, op := range ops {
		if op.Type == OpCreateTrigger && op.Trigger.Name == "added" && op.Trigger.FunctionSchema != "public" {
			t.Errorf("function schema = %q", op.Trigger.FunctionSchema)
		}
	}
}

func TestTriggerChanges(t *testing.T) {
	old := trig("t", func(t *Trigger) {
		t.FunctionSchema, t.Events, t.When = "app", []string{"insert", "update"}, "((old.a)::text IS DISTINCT FROM (new.a)::text)"
	})
	new := trig("t", func(t *Trigger) { t.Events, t.When = []string{"update", "insert"}, "OLD.a IS DISTINCT FROM NEW.a" })
	if c := TriggerChanges("postgres", DialectStandard, old, new); len(c) != 0 {
		t.Errorf("changes = %v", c)
	}
	new.FunctionSchema = "public"
	new.Args = []string{"x"}
	if c := strings.Join(TriggerChanges("postgres", DialectStandard, old, new), "; "); c != `function: app.stamp -> public.stamp; args: (none) -> "x"` {
		t.Errorf("changes = %s", c)
	}
	my := &Trigger{Name: "t", Timing: "before", Events: []string{"insert"}, ForEach: "row", Body: "SET NEW.a = 1"}
	if c := TriggerChanges("mysql", DialectMySQL, my, &Trigger{Name: "t", Timing: "before", Events: []string{"insert"},
		Body: "  SET NEW.a = 1\n"}); len(c) != 0 {
		t.Errorf("changes = %v", c)
	}
}

func TestValidate_Triggers(t *testing.T) {
	s := &Schema{Database: DatabaseConfig{Type: "postgres"},
		Functions: []*Function{{Name: "notrig", Language: "sql", Returns: "int", Body: "SELECT 1"}},
		Tables: []*Table{{Name: "t", SchemaName: "public", Source: "a:1", Columns: []*Column{{Name: "a"}}, Triggers: []*Trigger{
			{Name: "x", Timing: "sometime", Events: []string{"insert", "select"}, FunctionName: "notrig"},
			{Name: "x", Timing: "instead of", Events: []string{"update"}, ForEach: "row", Columns: []string{"b"}, Body: "y"},
		}}}}
	err := Validate(s)
	for _, want := range []string{
		`a:1: table "t": trigger "x": timing = "sometime" is not valid`,
		`event "select" is not valid`,
		`trigger "x" needs for_each`,
		`function "notrig()" returns int, but a trigger function returns trigger`,
		`trigger "x" is declared more than once`,
		`instead of triggers are on views`,
		`column "b" is not a column of the table`,
		`body is MySQL's`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
	s = &Schema{Database: DatabaseConfig{Type: "mysql"}, Tables: []*Table{
		{Name: "t", SchemaName: "public", Triggers: []*Trigger{
			{Name: "x", Timing: "instead of", Events: []string{"insert", "update"}, FunctionName: "f", When: "1"}}},
		{Name: "u", SchemaName: "public", Triggers: []*Trigger{{Name: "x", Timing: "after", Events: []string{"insert"}, Body: "SET @a = 1"}}},
	}}
	err = Validate(s)
	for _, want := range []string{
		`timing = "instead of" is not valid on MySQL`,
		"a MySQL trigger has one event",
		"needs a body",
		"function is PostgreSQL's",
		"when is PostgreSQL's",
		`table "u": trigger "x": the name is already used by a trigger of table "t"`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
}

func TestSplitFunctionName(t *testing.T) {
	for in, want := range map[string][2]string{
		"f": {"", "f"}, "app.f": {"app", "f"}, `"a.b"`: {"", "a.b"}, `app."a.b"`: {"app", "a.b"},
		`"my.app"."q""x"`: {"my.app", `q"x`}, "a.b.c": {"a.b", "c"},
	} {
		if s, n := SplitFunctionName(in); s != want[0] || n != want[1] {
			t.Errorf("SplitFunctionName(%q) = %q, %q", in, s, n)
		}
		if want[0] != "a.b" && JoinFunctionName(want[0], want[1]) != in && in != "a.b.c" {
			t.Errorf("JoinFunctionName(%q, %q) = %q", want[0], want[1], JoinFunctionName(want[0], want[1]))
		}
	}
}
