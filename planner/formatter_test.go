package planner

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestColumnChanges_ShowsEveryAttribute(t *testing.T) {
	def, comment, gen := "0", "Age in years", "by_default"
	old := &schema.Column{Name: "age", Type: schema.ColumnType{Generic: "integer"}}
	new := &schema.Column{
		Name:      "age",
		Type:      schema.ColumnType{Generic: "bigint"},
		NotNull:   true,
		Unique:    true,
		Default:   &def,
		Comment:   &comment,
		Generated: &gen,
	}

	got := strings.Join(columnChanges(old, new, schema.DialectStandard), "\n")
	want := strings.Join([]string{
		"type: integer -> bigint",
		"not_null: false -> true",
		"unique: false -> true",
		"default: (none) -> 0",
		`comment: (none) -> "Age in years"`,
		`generated: (none) -> "by_default"`,
	}, "\n")
	if got != want {
		t.Errorf("changes:\n%s\nwant:\n%s", got, want)
	}

	if changes := columnChanges(new, new, schema.DialectStandard); len(changes) != 0 {
		t.Errorf("identical columns should have no changes, got %v", changes)
	}
}

func TestFormatPlan_CreateSchema(t *testing.T) {
	for dbType, want := range map[string]string{"postgres": `+ schema "app" will be created`, "mysql": `+ database "app" will be created`} {
		plan := &Plan{
			Operations: []schema.Operation{{Type: schema.OpCreateSchema, SchemaName: "app"}},
			Summary:    PlanSummary{SchemasToCreate: 1},
			Desired:    &schema.Schema{Database: schema.DatabaseConfig{Type: dbType}},
		}
		var b strings.Builder
		FormatPlan(plan, &b)
		if !strings.Contains(b.String(), want) || !strings.Contains(b.String(), "Plan: 1 to create") {
			t.Errorf("%s plan:\n%s\nwant %q", dbType, b.String(), want)
		}
	}
}

func TestComputedWarnings(t *testing.T) {
	old, new, same := "(price * (qty)::numeric)", "price * qty", "price*qty"
	col := func(expr *string) *schema.Column { return &schema.Column{Name: "total", Computed: expr, Stored: true} }
	ops := []schema.Operation{
		{Type: schema.OpDropColumn, Table: "items", Column: col(&old), Rebuild: true},
		{Type: schema.OpDropColumn, Table: "other", Column: col(&old), Rebuild: true},
		{Type: schema.OpAddColumn, Table: "items", Column: col(&new), Rebuild: true},
		{Type: schema.OpAlterColumn, Table: "lines", OldColumn: col(&new), NewColumn: col(&same)},
	}
	got := computedWarnings(ops, schema.DialectStandard)
	if len(got) != 1 || !strings.Contains(got[0], `column "total" of table "items" differs from the database's ((price * (qty)::numeric))`) {
		t.Errorf("warnings = %q", got)
	}
}

// A flagged column change shows why it is flagged.
func TestFormatPlan_DestructiveReason(t *testing.T) {
	text := schema.ColumnType{Generic: "text"}
	expr := "a * 2"
	ops := []schema.Operation{
		{Type: schema.OpAlterColumn, Table: "t", OldColumn: &schema.Column{Name: "c", Type: text, IntrospectedCollation: "latin1_swedish_ci"},
			NewColumn: &schema.Column{Name: "c", Type: text, Charset: "utf8mb4"}},
		{Type: schema.OpDropColumn, Table: "t", Column: &schema.Column{Name: "v", Type: text, Computed: &expr}, Rebuild: true},
	}
	plan := &Plan{Operations: ops, Summary: buildSummary(ops), Desired: &schema.Schema{Database: schema.DatabaseConfig{Type: "mysql"}}}
	var b strings.Builder
	FormatPlan(plan, &b)
	out := b.String()
	for _, want := range []string{`this changes the character set of column "c" of table "t" from latin1 to utf8mb4`,
		"MySQL can't roll this back"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "computed ones") {
		t.Errorf("wrong reason:\n%s", out)
	}
}

// A table's new default character set and collation is shown as a modification that
// leaves existing columns alone, and isn't flagged.
func TestFormatPlan_TableCollation(t *testing.T) {
	ops := []schema.Operation{{Type: schema.OpAlterTable, Table: "t",
		OldTable: &schema.Table{Name: "t", IntrospectedCollation: "latin1_swedish_ci"},
		TableDef: &schema.Table{Name: "t", Charset: "utf8mb4"}}}
	plan := &Plan{Operations: ops, Summary: buildSummary(ops), Desired: &schema.Schema{Database: schema.DatabaseConfig{Type: "mysql"}},
		Destructive: destructiveChanges(ops, "mysql")}
	var b strings.Builder
	FormatPlan(plan, &b)
	out := b.String()
	for _, want := range []string{`~ table "t" will be modified`, "default collation: latin1_swedish_ci -> charset utf8mb4",
		"existing columns keep theirs", "0 to create, 1 to modify"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
	if len(plan.Destructive) != 0 {
		t.Errorf("destructive = %v", plan.Destructive)
	}
}
