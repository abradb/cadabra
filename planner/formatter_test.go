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

	got := strings.Join(columnChanges(old, new), "\n")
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

	if changes := columnChanges(new, new); len(changes) != 0 {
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
