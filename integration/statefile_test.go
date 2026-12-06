//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abradb/cadabra/planner"
)

// With --state-file, plan compares against the state written by the last apply, which
// must include everything apply created.
func TestPostgres_StateFileConverges(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "state.json")
	writeProject(t, dir, "postgres", cfg, pgSchemaV1)

	p := &planner.Planner{SchemaDir: dir, StateFile: stateFile}
	first, err := p.GeneratePlan()
	if err != nil {
		t.Fatal(err)
	}
	if first.Summary.EnumsToCreate != 1 || first.Summary.TablesToCreate != 2 {
		t.Errorf("summary = %+v, want 1 enum and 2 tables to create", first.Summary)
	}
	if err := p.ApplyPlan(first); err != nil {
		t.Fatal(err)
	}

	again, err := p.GeneratePlan()
	if err != nil {
		t.Fatal(err)
	}
	requireNoChanges(t, again)

	// The live database agrees.
	requireNoChanges(t, plan(t, dir))
}

// The state file records the names the database gave primary keys and unique
// constraints, so a later plan from it drops them by their real names, even when
// PostgreSQL shortened the default name of a long table's key.
func TestPostgres_StateFileRecordsConstraintNames(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "state.json")
	table := strings.Repeat("t", 60)
	keyed := `
table "` + table + `" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "a_rather_long_column_name_for_a_unique_constraint_here" {
    type   = text
    unique = true
  }
}
`
	writeProject(t, dir, "postgres", cfg, keyed)
	p := &planner.Planner{SchemaDir: dir, StateFile: stateFile}
	first, err := p.GeneratePlan()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ApplyPlan(first); err != nil {
		t.Fatal(err)
	}
	recorded := readFile(t, stateFile)
	if !strings.Contains(recorded, `"PrimaryKeyName": "`+table[:58]+`_pkey"`) {
		t.Fatalf("state file lacks the primary key's name:\n%s", recorded)
	}

	// Without the names, as in a state file from an earlier version, plan says it
	// doesn't know them.
	unkeyed := strings.NewReplacer("primary_key = true", "", "unique = true", "").Replace(keyed)
	writeProject(t, dir, "postgres", cfg, unkeyed)
	var state map[string]any
	if err := json.Unmarshal([]byte(recorded), &state); err != nil {
		t.Fatal(err)
	}
	state["version"] = 2
	for _, tbl := range state["tables"].([]any) {
		delete(tbl.(map[string]any), "PrimaryKeyName")
		for _, col := range tbl.(map[string]any)["Columns"].([]any) {
			delete(col.(map[string]any), "UniqueName")
		}
	}
	old, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	oldFile := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(oldFile, old, 0o644); err != nil {
		t.Fatal(err)
	}
	guess, err := (&planner.Planner{SchemaDir: dir, StateFile: oldFile}).GeneratePlan()
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(guess.Warnings, "\n"); strings.Count(w, "is not known") != 2 {
		t.Errorf("warnings = %s", w)
	}

	// With them, the plan drops both by their real names.
	change, err := p.GeneratePlan()
	if err != nil {
		t.Fatal(err)
	}
	if len(change.Warnings) != 0 {
		t.Errorf("warnings = %v", change.Warnings)
	}
	if err := p.ApplyPlan(change); err != nil {
		t.Fatal(err)
	}
	requireNoChanges(t, plan(t, dir))
}
