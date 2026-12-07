package planner

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// fakeViewRenderer renders a query by looking it up; unknown queries render as themselves.
type fakeViewRenderer struct {
	renders map[string]provider.ViewRendering
	asked   []string
}

func (f *fakeViewRenderer) RenderViews(queries []string) ([]provider.ViewRendering, error) {
	out := make([]provider.ViewRendering, len(queries))
	for i, q := range queries {
		f.asked = append(f.asked, q)
		if r, ok := f.renders[q]; ok {
			out[i] = r
		} else {
			out[i] = provider.ViewRendering{Definition: q}
		}
	}
	return out, nil
}

func TestReconcileViews(t *testing.T) {
	cols := []schema.ViewColumn{{Name: "id", Type: "integer"}}
	current := &schema.Schema{Views: []*schema.View{
		{Name: "same", SchemaName: "public", Definition: "SELECT id FROM t WHERE s = 'a'::text", Columns: cols},
		{Name: "changed", SchemaName: "public", Definition: "SELECT id FROM t", Columns: cols},
		{Name: "missing", SchemaName: "public", Definition: "SELECT id FROM t", Columns: cols},
		{Name: "refused", SchemaName: "public", Definition: "SELECT id FROM t", Columns: cols},
		{Name: "unstable", SchemaName: "public", Definition: "stored", Columns: cols},
		{Name: "untouched", SchemaName: "public", Definition: "SELECT 1", Columns: cols},
	}}
	desired := &schema.Schema{Database: schema.DatabaseConfig{Type: "postgres"}, Views: []*schema.View{
		{Name: "same", SchemaName: "public", Definition: "select id from t where s = 'a'"},
		{Name: "changed", SchemaName: "public", Definition: "SELECT id, x FROM t"},
		{Name: "missing", SchemaName: "public", Definition: "SELECT id, new_column FROM t"},
		{Name: "refused", SchemaName: "public", Definition: "SELECT id, 1 AS one FROM t -- why"},
		{Name: "unstable", SchemaName: "public", Definition: "declared"},
		{Name: "untouched", SchemaName: "public", Definition: "select 1"},
		{Name: "new", SchemaName: "public", Definition: "SELECT 2"},
	}}
	r := &fakeViewRenderer{renders: map[string]provider.ViewRendering{
		"select id from t where s = 'a'":    {Definition: "SELECT id FROM t WHERE s = 'a'::text", Columns: cols},
		"SELECT id, x FROM t":               {Definition: "SELECT id, x FROM t", Columns: append(cols, schema.ViewColumn{Name: "x", Type: "text"})},
		"SELECT id, new_column FROM t":      {Err: errors.New("column does not exist"), Missing: true},
		"SELECT id, 1 AS one FROM t -- why": {Err: errors.New("not sent to the database because it contains a comment")},
		// The stored query renders as the declared one does, after a round.
		"declared": {Definition: "rendered once"},
		"stored":   {Definition: "rendered once"},
	}}
	warnings := reconcileViews(desired, current, r)

	ops := schema.Diff(desired, current)
	var got []string
	for _, op := range ops {
		s := op.Type.String() + " " + op.View.Name
		if op.Rebuild {
			s += " (rebuild)"
		}
		got = append(got, s)
	}
	// changed keeps its columns and adds one: replaced. missing can't be rendered as its
	// column comes later in the plan: rebuilt. refused keeps its columns: replaced.
	want := "DropView missing (rebuild), ReplaceView changed, CreateView missing (rebuild), ReplaceView refused, CreateView new"
	if strings.Join(got, ", ") != want {
		t.Errorf("ops = %s\nwant  %s", strings.Join(got, ", "), want)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], `declared query of view "refused"`) {
		t.Errorf("warnings = %q", warnings)
	}
	for _, q := range r.asked {
		if q == "select 1" {
			t.Error("a query written as stored is not rendered")
		}
	}
	// The views are created as declared, not as rendered.
	for _, op := range ops {
		if op.View.Name == "changed" && op.View.Definition != "SELECT id, x FROM t" {
			t.Errorf("changed is created as %q", op.View.Definition)
		}
	}
}

// Without a renderer (MySQL), a query written differently is replaced, with a warning.
func TestReconcileViews_MySQL(t *testing.T) {
	current := &schema.Schema{Views: []*schema.View{{Name: "v", SchemaName: "public", Definition: "select count(0) AS n from t"}}}
	desired := &schema.Schema{Database: schema.DatabaseConfig{Type: "mysql", Config: map[string]string{"name": "app"}},
		Views: []*schema.View{{Name: "v", SchemaName: "public", Definition: "SELECT count(0) AS `n` FROM `app`.`t`"}}}
	if w := reconcileViews(desired, current, nil); len(w) != 0 {
		t.Errorf("written as stored: warnings = %q", w)
	}
	desired.Views[0].Definition = "SELECT count(*) AS n FROM t"
	w := reconcileViews(desired, current, nil)
	if len(w) != 1 || !strings.Contains(w[0], `the query of view "v" is written differently from how MySQL stores it (select count(0) AS n from t)`) {
		t.Errorf("warnings = %q", w)
	}
	if ops := schema.Diff(desired, current); len(ops) != 1 || ops[0].Type != schema.OpReplaceView {
		t.Errorf("ops = %+v", ops)
	}
}

func TestBuildSummary_Views(t *testing.T) {
	v := &schema.View{Name: "v", SchemaName: "public"}
	m := &schema.View{Name: "m", SchemaName: "public", Materialized: true}
	ops := []schema.Operation{
		{Type: schema.OpDropView, View: v, Rebuild: true},
		{Type: schema.OpDropView, View: &schema.View{Name: "gone"}},
		{Type: schema.OpCreateView, View: v, Rebuild: true},
		{Type: schema.OpCreateView, View: &schema.View{Name: "new"}},
		{Type: schema.OpReplaceView, View: &schema.View{Name: "r"}},
		{Type: schema.OpAddIndex, View: m, Table: "m", Index: &schema.Index{Name: "i"}},
		{Type: schema.OpDropIndex, View: m, Table: "m", Index: &schema.Index{Name: "j"}},
	}
	s := buildSummary(ops)
	if s.ViewsToCreate != 1 || s.ViewsToModify != 3 || s.ViewsToDestroy != 1 || s.TablesToModify != 0 {
		t.Errorf("summary = %+v", s)
	}
}

func TestFormatPlan_Views(t *testing.T) {
	old := &schema.View{Name: "v", SchemaName: "public", Definition: "SELECT a, b FROM t"}
	v := &schema.View{Name: "v", SchemaName: "public", Definition: "SELECT b, a FROM t", Columns: []schema.ViewColumn{{Name: "b"}}}
	ops := []schema.Operation{
		{Type: schema.OpDropView, View: old, Rebuild: true},
		{Type: schema.OpDropView, View: &schema.View{Name: "gone", SchemaName: "app"}},
		{Type: schema.OpCreateView, View: v, OldView: old, Rebuild: true},
		{Type: schema.OpCreateView, View: &schema.View{Name: "new", SchemaName: "public", Definition: "SELECT 1"}},
		{Type: schema.OpReplaceView, View: &schema.View{Name: "r", SchemaName: "public", Definition: "SELECT 2"}},
	}
	plan := &Plan{Operations: ops, Summary: buildSummary(ops), Desired: &schema.Schema{Database: schema.DatabaseConfig{Type: "postgres"}}}
	var b bytes.Buffer
	FormatPlan(plan, &b)
	out := b.String()
	for _, want := range []string{
		`- view "app.gone" will be dropped`,
		`-/+ view "v" will be dropped and created again, because its columns change`,
		`+ view "new" will be created`,
		"as: SELECT 1",
		`~ view "r" will be replaced, with CREATE OR REPLACE VIEW`,
		"Plan: 1 to create, 2 to modify, 1 to destroy.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "table") {
		t.Errorf("views are not tables:\n%s", out)
	}
}

// Views the plan drops itself aren't reported as blocking it, and a view the plan drops
// is checked for other views that use it.
func TestCheckViews_DroppedViews(t *testing.T) {
	ops := []schema.Operation{
		{Type: schema.OpDropView, SchemaName: "public", View: &schema.View{Name: "managed", SchemaName: "public"}, Rebuild: true},
		{Type: schema.OpDropColumn, Table: "t", SchemaName: "public", Column: &schema.Column{Name: "a"}},
	}
	r := &fakeViews{blocks: true, views: map[string][]string{"t.a": {"managed"}, "managed": {"reports.other"}}}
	_, err := checkViews(ops, r, nil)
	if err == nil || !strings.Contains(err.Error(), `view "managed" is dropped, and view "reports.other" uses it`) ||
		strings.Contains(err.Error(), `column "a"`) {
		t.Errorf("err = %v", err)
	}
	r.views["managed"] = nil
	if _, err := checkViews(ops, r, nil); err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestDestructive_MaterializedViews(t *testing.T) {
	m := &schema.View{Name: "m", SchemaName: "public", Materialized: true}
	empty := &schema.View{Name: "e", SchemaName: "public", Materialized: true, WithNoData: true}
	got := destructiveChanges([]schema.Operation{
		{Type: schema.OpDropView, View: m},
		{Type: schema.OpDropView, View: m, Rebuild: true},
		{Type: schema.OpCreateView, View: m, Rebuild: true},
		{Type: schema.OpCreateView, View: empty, Rebuild: true},
		{Type: schema.OpCreateView, View: m},
		{Type: schema.OpDropView, View: &schema.View{Name: "v"}},
	}, "postgres")
	if len(got) != 3 || !strings.Contains(got[0], `drops materialized view "m" and the rows it stores`) ||
		!strings.Contains(got[1], "runs its query to fill it again") || !strings.Contains(got[2], "creates it again empty") {
		t.Errorf("destructive = %q", got)
	}
}

func TestSequencePlanOutput(t *testing.T) {
	n := int64(5)
	old := &schema.Sequence{Name: "s", SchemaName: "public"}
	new := &schema.Sequence{Name: "s", SchemaName: "public", Increment: &n}
	ops := []schema.Operation{
		{Type: schema.OpCreateSequence, Sequence: &schema.Sequence{Name: "c", SchemaName: "app", Start: &n, OwnedBy: "t.c"}},
		{Type: schema.OpAlterSequence, Sequence: new, OldSequence: old},
		{Type: schema.OpDropSequence, Sequence: &schema.Sequence{Name: "d", SchemaName: "public"}},
	}
	plan := &Plan{Operations: ops, Summary: buildSummary(ops), Destructive: destructiveChanges(ops, "postgres"),
		Warnings: sequenceWarnings(ops)}
	var b bytes.Buffer
	FormatPlan(plan, &b)
	for _, want := range []string{
		`+ sequence "app.c" will be created (start 5, owned by t.c)`,
		`~ sequence "s" will be modified`, "increment: 1 -> 5", "its current value is kept",
		`- sequence "d" will be dropped, with its current value`,
		`drops sequence "d" and its current value`,
		`sequence "s" changes how it numbers, but keeps its current value`,
		"Plan: 1 to create, 1 to modify, 1 to destroy.",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, b.String())
		}
	}
}

type fakeExtensions map[string][]provider.Dependent

func (f fakeExtensions) ExtensionDependents(name string) ([]provider.Dependent, error) {
	return f[name], nil
}

// Objects the plan drops itself don't stop it dropping an extension; others do.
func TestCheckExtensionDrops(t *testing.T) {
	r := fakeExtensions{
		"citext": {{Description: "column email of table users", SchemaName: "public", Relation: "users", Column: "email"},
			{Description: "column note of table old", SchemaName: "public", Relation: "old", Column: "note"}},
		"cube": {{Description: "extension earthdistance", Extension: "earthdistance"}},
	}
	ops := []schema.Operation{
		{Type: schema.OpDropTable, SchemaName: "public", Table: "old"},
		{Type: schema.OpDropExtension, Extension: &schema.Extension{Name: "earthdistance"}},
		{Type: schema.OpDropExtension, Extension: &schema.Extension{Name: "cube"}},
		{Type: schema.OpDropExtension, Extension: &schema.Extension{Name: "citext"}},
	}
	err := checkExtensionDrops(ops, r)
	if err == nil || !strings.Contains(err.Error(), `extension "citext" is dropped, but these use it: column email of table users.`) ||
		strings.Contains(err.Error(), "note") || strings.Contains(err.Error(), "cube") {
		t.Errorf("err = %v", err)
	}
	ops = append(ops, schema.Operation{Type: schema.OpDropColumn, SchemaName: "public", Table: "users", Column: &schema.Column{Name: "email"}})
	if err := checkExtensionDrops(ops, r); err != nil {
		t.Errorf("err = %v", err)
	}
	plan := &Plan{Operations: ops, Summary: buildSummary(ops), Destructive: destructiveChanges(ops, "postgres")}
	var b bytes.Buffer
	FormatPlan(plan, &b)
	if !strings.Contains(b.String(), `- extension "cube" will be dropped, with the objects it installed`) ||
		!strings.Contains(b.String(), `drops extension "citext" and the functions, types and other objects it installed`) {
		t.Errorf("output:\n%s", b.String())
	}
}

func TestPrivilegeChanges(t *testing.T) {
	old := &schema.View{Name: "v", SchemaName: "public", SQLSecurity: "invoker", Definer: "root@%"}
	ops := []schema.Operation{
		{Type: schema.OpReplaceView, View: &schema.View{Name: "v", SchemaName: "public", SQLSecurity: "definer"}, OldView: old},
		{Type: schema.OpReplaceView, View: &schema.View{Name: "w", SchemaName: "public"}, OldView: &schema.View{Name: "w"}},
	}
	got := privilegeChanges(ops, "mysql")
	if len(got) != 2 || !strings.Contains(got[0], `from invoker to definer: its query then runs with the privileges of its definer root@%`) ||
		!strings.Contains(got[1], `replaces view "w", whose definer the state file doesn't record`) {
		t.Errorf("changes = %q", got)
	}
	if w := definerWarnings(ops, "cadabra@%"); len(w) != 1 || !strings.Contains(w[0], "keeps its definer root@%") {
		t.Errorf("warnings = %q", w)
	}
	plan := &Plan{Operations: ops, Summary: buildSummary(ops), PrivilegeChanges: got,
		Desired: &schema.Schema{Database: schema.DatabaseConfig{Type: "mysql"}}}
	var b bytes.Buffer
	FormatPlan(plan, &b)
	if !strings.Contains(b.String(), "Warning: this plan changes whose privileges views or routines use:") ||
		!strings.Contains(b.String(), "sql_security: invoker -> definer, a privilege change") ||
		len(ApplyWarnings(plan)) != 1 {
		t.Errorf("output:\n%s", b.String())
	}
}
