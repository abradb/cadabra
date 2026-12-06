//go:build integration

package integration

import (
	"path/filepath"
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
