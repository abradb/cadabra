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
