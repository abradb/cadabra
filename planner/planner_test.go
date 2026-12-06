package planner

import (
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestBuildSummary(t *testing.T) {
	ops := []schema.Operation{
		{Type: schema.OpCreateEnum},
		{Type: schema.OpAlterEnum},
		{Type: schema.OpDropEnum},
		{Type: schema.OpCreateTable, Table: "a"},
		{Type: schema.OpAddCheck, Table: "b", SchemaName: "public"},
		{Type: schema.OpDropCheck, Table: "b", SchemaName: "public"},
		{Type: schema.OpDropTable, Table: "c"},
	}
	got := buildSummary(ops)
	want := PlanSummary{
		TablesToCreate: 1, TablesToModify: 1, TablesToDestroy: 1,
		EnumsToCreate: 1, EnumsToModify: 1, EnumsToDestroy: 1,
	}
	if got != want {
		t.Errorf("summary = %+v, want %+v", got, want)
	}
}
