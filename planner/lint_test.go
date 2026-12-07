package planner

import (
	"bytes"
	"strings"
	"testing"

	"github.com/abradb/cadabra/lint"
	"github.com/abradb/cadabra/schema"
)

// A plan without lint findings has the JSON fields it had before lint: lint and
// lint_suppressed are left out.
func TestFormatJSON_NoLintFields(t *testing.T) {
	var b bytes.Buffer
	if err := FormatJSON(&Plan{}, &b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "lint") {
		t.Errorf("a plan without findings has lint fields:\n%s", b.String())
	}
	b.Reset()
	plan := &Plan{Lint: []lint.Finding{{Rule: "lock/add-check", Severity: lint.Warning, Object: "o", Message: "m"}}}
	if err := FormatJSON(plan, &b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"lint": [`, `"rule": "lock/add-check"`, `"severity": "warning"`} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("JSON lacks %s:\n%s", want, b.String())
		}
	}
}

// The plan lists its lint findings after the summary, and counts destructive changes
// without listing them again.
func TestFormatPlan_Lint(t *testing.T) {
	desired := &schema.Schema{Database: schema.DatabaseConfig{Type: "postgres"},
		Tables: []*schema.Table{{Name: "t", SchemaName: "public", PrimaryKey: []string{"id"},
			Columns: []*schema.Column{{Name: "id", Type: schema.ColumnType{Generic: "integer"}, PrimaryKey: true}},
			Checks:  []*schema.Check{{Name: "c", Expr: "id > 0"}}}}}
	current := &schema.Schema{Tables: []*schema.Table{{Name: "t", SchemaName: "public", PrimaryKey: []string{"id"},
		Columns: []*schema.Column{{Name: "id", Type: schema.ColumnType{Generic: "integer"}, PrimaryKey: true},
			{Name: "old", Type: schema.ColumnType{Generic: "text"}}}}}}
	ops := schema.Diff(desired, current)
	res, err := lint.CheckPlan(lint.Plan{Desired: desired, Current: current, Ops: ops,
		Destructive: func(op schema.Operation) string { return destructiveChange(op, "postgres") }})
	if err != nil {
		t.Fatal(err)
	}
	plan := &Plan{Operations: ops, Summary: buildSummary(ops), Desired: desired, Current: current,
		Destructive: destructiveChanges(ops, "postgres"), Lint: res.Findings, SQL: []string{"SELECT 1;"}}
	var b bytes.Buffer
	FormatPlan(plan, &b)
	out := b.String()
	for _, want := range []string{
		"Lint: 0 errors, 2 warnings",
		`warning destructive/data-loss: 1 finding, listed under "this plan deletes data or can lose it" above`,
		`warning lock/add-check: check "c" of table "t"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "Lint:") > strings.Index(out, "Generated SQL:") {
		t.Errorf("lint should come before the SQL:\n%s", out)
	}
}
