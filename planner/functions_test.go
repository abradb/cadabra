package planner

import (
	"bytes"
	"strings"
	"testing"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

type fakeFunctions map[string][]provider.Dependent

func (f fakeFunctions) FunctionDependents(fn *schema.Function) ([]provider.Dependent, error) {
	return f[fn.Name], nil
}

// Objects the plan drops itself don't stop it dropping a function; others do.
func TestCheckFunctionDrops(t *testing.T) {
	r := fakeFunctions{
		"stamp": {{Description: "trigger t on table users", SchemaName: "public", Relation: "users", Trigger: "t"},
			{Description: "view v", SchemaName: "public", Relation: "v", View: true}},
		"code": {{Description: "default value for column code of table items", SchemaName: "public", Relation: "items", Column: "code"}},
	}
	stamp := &schema.Function{Name: "stamp", SchemaName: "public", Owner: "o"}
	code := &schema.Function{Name: "code", SchemaName: "public", Owner: "o"}
	ops := []schema.Operation{
		{Type: schema.OpDropView, SchemaName: "public", View: &schema.View{Name: "v"}, Rebuild: true},
		{Type: schema.OpDropTable, SchemaName: "public", Table: "users"},
		{Type: schema.OpDropFunction, Function: stamp},
		{Type: schema.OpDropFunction, Function: code, Rebuild: true},
	}
	err := checkFunctionDrops(ops, r)
	if err == nil || !strings.Contains(err.Error(), `function "code()" is dropped and created again, as PostgreSQL can't `+
		`change it in place, but these use it: default value for column code of table items`) || strings.Contains(err.Error(), "stamp") {
		t.Errorf("err = %v", err)
	}
	ops = append(ops, schema.Operation{Type: schema.OpDropColumn, SchemaName: "public", Table: "items",
		Column: &schema.Column{Name: "code"}})
	if err := checkFunctionDrops(ops, r); err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestFunctionPlanOutput(t *testing.T) {
	old := &schema.Function{Name: "f", SchemaName: "public", Language: "sql", Returns: "int", Body: "SELECT 1", Owner: "admin"}
	f := &schema.Function{Name: "f", SchemaName: "public", Language: "sql", Returns: "bigint", Body: "SELECT 1",
		Security: "definer"}
	g := &schema.Function{Name: "g", SchemaName: "public", Language: "plpgsql", Returns: "trigger", Body: "x"}
	ops := []schema.Operation{
		{Type: schema.OpDropFunction, Function: old, Rebuild: true},
		{Type: schema.OpCreateFunction, Function: f, OldFunction: old, Rebuild: true},
		{Type: schema.OpCreateFunction, Function: g},
		{Type: schema.OpDropFunction, Function: &schema.Function{Name: "h", Procedure: true}},
	}
	desired := &schema.Schema{Database: schema.DatabaseConfig{Type: "postgres"}}
	plan := &Plan{Operations: ops, Summary: buildSummary(ops), Desired: desired,
		PrivilegeChanges: routinePrivilegeChanges(ops, "postgres", "cadabra"),
		Warnings:         functionWarnings(ops, desired, &schema.Schema{})}
	var b bytes.Buffer
	FormatPlan(plan, &b)
	out := b.String()
	for _, want := range []string{
		`-/+ function "f()" will be dropped and created again, because PostgreSQL replaces it in place only when`,
		`returns: int -> bigint`,
		`security: invoker -> definer, a privilege change`,
		`+ function "g()" will be created (plpgsql, returns trigger)`,
		`- procedure "h()" will be dropped`,
		`Plan: 1 to create, 1 to modify, 1 to destroy.`,
		`changes the SECURITY of function "f()" from invoker to definer: it then runs with the privileges of its owner`,
		`creates SECURITY DEFINER function "f()" again, so the user cadabra connects as, cadabra, owns it instead of admin`,
		`Privileges granted on it (GRANT EXECUTE) are dropped with it`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if s := plan.Summary; s.FunctionsToCreate != 1 || s.FunctionsToModify != 1 || s.ProceduresToDestroy != 1 {
		t.Errorf("summary = %+v", s)
	}
}

func TestTriggerPlanOutput(t *testing.T) {
	old := &schema.Trigger{Name: "t", Timing: "before", Events: []string{"insert"}, ForEach: "row", Body: "SET @a = 1", Definer: "o@%"}
	new := &schema.Trigger{Name: "t", Timing: "before", Events: []string{"insert"}, Body: "SET @a = 2"}
	ops := []schema.Operation{
		{Type: schema.OpReplaceTrigger, SchemaName: "public", Table: "users", Trigger: new, OldTrigger: old},
		{Type: schema.OpCreateTrigger, SchemaName: "public", Table: "users", Trigger: &schema.Trigger{Name: "u",
			Timing: "after", Events: []string{"update"}}},
		{Type: schema.OpDropTrigger, SchemaName: "public", Table: "users", Trigger: &schema.Trigger{Name: "v"}},
	}
	desired := &schema.Schema{Database: schema.DatabaseConfig{Type: "mysql"}}
	plan := &Plan{Operations: ops, Summary: buildSummary(ops), Desired: desired,
		Warnings: triggerDefinerWarnings(ops, "mysql", "cadabra@%")}
	var b bytes.Buffer
	FormatPlan(plan, &b)
	for _, want := range []string{
		`~ trigger "t" on table "users" will be replaced, by dropping it and creating it again`,
		"body changes", "keeps its definer o@%",
		`+ trigger "u" on table "users" will be created (after update)`,
		`- trigger "v" on table "users" will be dropped`,
		`replacing trigger "t" of table "users" keeps its definer o@%`,
		"Plan: 1 to create, 1 to modify, 1 to destroy.",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q in:\n%s", want, b.String())
		}
	}
}

// A SECURITY DEFINER function whose argument types change is dropped and created anew,
// owned by the user cadabra connects as: a privilege change.
func TestRoutinePrivilegeChanges_NewSignature(t *testing.T) {
	old := &schema.Function{Name: "f", SchemaName: "public", Security: "definer", Owner: "admin",
		Args: []schema.FunctionArg{{Name: "a", Type: "integer"}}}
	new := &schema.Function{Name: "f", SchemaName: "public", Security: "definer",
		Args: []schema.FunctionArg{{Name: "a", Type: "integer"}, {Name: "b", Type: "text"}}}
	ops := []schema.Operation{{Type: schema.OpCreateFunction, Function: new}, {Type: schema.OpDropFunction, Function: old}}
	got := strings.Join(routinePrivilegeChanges(ops, "postgres", "cadabra"), "\n")
	if !strings.Contains(got, `replaces SECURITY DEFINER function "f(integer)", owned by admin, with "f(integer, text)", `+
		`which the user cadabra connects as, cadabra, owns`) {
		t.Errorf("changes = %q", got)
	}
	if got := routinePrivilegeChanges(ops, "postgres", "admin"); len(got) != 0 {
		t.Errorf("same owner: %v", got)
	}
	new.Security = ""
	if got := routinePrivilegeChanges(ops, "postgres", "cadabra"); len(got) != 0 {
		t.Errorf("invoker: %v", got)
	}
}
