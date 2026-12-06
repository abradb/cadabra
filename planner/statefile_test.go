package planner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// failingIntrospection connects and runs statements, but can't read the schema.
type failingIntrospection struct{}

func (failingIntrospection) Name() string                                     { return "failing_introspection" }
func (failingIntrospection) Connect(map[string]string) error                  { return nil }
func (failingIntrospection) Close() error                                     { return nil }
func (failingIntrospection) MapType(schema.ColumnType) (string, error)        { return "", nil }
func (failingIntrospection) ReverseMapType(string) schema.ColumnType          { return schema.ColumnType{} }
func (failingIntrospection) GenerateSQL([]schema.Operation) ([]string, error) { return nil, nil }
func (failingIntrospection) Execute([]string, func(int)) error                { return nil }
func (failingIntrospection) MapDefault(d string, _ schema.ColumnType) string  { return d }
func (failingIntrospection) Metadata() provider.DBMetadata                    { return provider.DBMetadata{} }
func (failingIntrospection) Introspect([]string) (*schema.Schema, error) {
	return nil, errors.New("permission denied")
}

func init() {
	provider.Register("failing_introspection", func() provider.Provider { return failingIntrospection{} })
}

// An apply with nothing to change leaves an older state file as it is when it can't
// read the constraint names it would add, and says so.
func TestApplyPlan_NoOpKeepsStateFileWhenIntrospectionFails(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "state.json")
	old := `{"version": 2, "provider": "failing_introspection", "tables": []}`
	if err := os.WriteFile(stateFile, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &Planner{StateFile: stateFile}
	plan := &Plan{Desired: &schema.Schema{Database: schema.DatabaseConfig{Type: "failing_introspection"}}}
	err := p.ApplyPlan(plan)
	if err == nil || !strings.Contains(err.Error(), "left as it was") {
		t.Errorf("err = %v", err)
	}
	if got, _ := os.ReadFile(stateFile); string(got) != old {
		t.Errorf("the state file was written:\n%s", got)
	}
}
