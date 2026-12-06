package planner

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// fakeRenderer renders expressions from a fixed table, like a database would.
type fakeRenderer struct {
	renderings map[string]string
	err        error
	got        []provider.Expression
}

func (f *fakeRenderer) RenderExpressions(t *schema.Table, exprs []provider.Expression) ([]string, error) {
	f.got = append(f.got, exprs...)
	if f.err != nil {
		return nil, f.err
	}
	out := make([]string, len(exprs))
	for i, e := range exprs {
		out[i] = f.renderings[e.Expr]
	}
	return out, nil
}

func exprSchemas() (desired, current *schema.Schema) {
	table := func(between, where, other string) *schema.Table {
		return &schema.Table{Name: "t", SchemaName: "public",
			Checks:  []*schema.Check{{Name: "range", Expr: between}, {Name: "other", Expr: other}},
			Indexes: []*schema.Index{{Name: "idx", Columns: []string{"a"}, Where: where}},
		}
	}
	desired = &schema.Schema{Tables: []*schema.Table{table("a BETWEEN 0 AND 9", "a BETWEEN 1 AND 2", "a <> 1")}}
	current = &schema.Schema{Tables: []*schema.Table{table("a >= 0 AND a <= 9", "a >= 1 AND a <= 3", "a != 1")}}
	return desired, current
}

func TestReconcileExpressions(t *testing.T) {
	desired, current := exprSchemas()
	r := &fakeRenderer{renderings: map[string]string{
		"a BETWEEN 0 AND 9": "a >= 0 AND a <= 9", // the same expression
		"a BETWEEN 1 AND 2": "a >= 1 AND a <= 2", // a real change
	}}

	if warnings := reconcileExpressions(desired, current, r); len(warnings) != 0 {
		t.Errorf("unexpected warnings: %v", warnings)
	}
	// "a <> 1" and "a != 1" are equal as text, so the database isn't asked about them.
	if len(r.got) != 2 {
		t.Errorf("rendered %d expressions, want 2: %+v", len(r.got), r.got)
	}
	ops := schema.Diff(desired, current)
	if len(ops) != 2 || ops[0].Index == nil || ops[1].Index == nil {
		t.Errorf("only the changed predicate should be planned, got %d operations", len(ops))
	}
}

func TestReconcileExpressions_RenderError(t *testing.T) {
	desired, current := exprSchemas()
	warnings := reconcileExpressions(desired, current, &fakeRenderer{err: errors.New("read-only transaction")})
	if len(warnings) != 2 || !strings.Contains(warnings[0], `check "range" of table "t" (as stored: a >= 0 AND a <= 9)`) ||
		!strings.Contains(warnings[0], "read-only transaction") {
		t.Errorf("warnings = %v", warnings)
	}
	if len(schema.Diff(desired, current)) != 4 {
		t.Error("without the database's rendering, the differences stay changes")
	}

	var out bytes.Buffer
	FormatPlan(&Plan{Warnings: warnings}, &out)
	if !strings.Contains(out.String(), "Warning: could not ask the database") || !strings.Contains(out.String(), "No changes") {
		t.Errorf("plan output:\n%s", out.String())
	}
}
