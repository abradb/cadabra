package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestFileState_RoundTripsEnums(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".dbstate", "state.json")
	fs := &FileState{Path: path}
	want := &schema.Schema{
		Database: schema.DatabaseConfig{Type: "postgres"},
		Enums:    []*schema.Enum{{Name: "status", SchemaName: "public", Values: []string{"a", "b"}}},
		Tables:   []*schema.Table{{Name: "users", SchemaName: "public", Columns: []*schema.Column{{Name: "id", Type: schema.ColumnType{Generic: "integer"}}}}},
	}
	if err := fs.WriteState(want); err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Enums) != 1 || got.Enums[0].Name != "status" || strings.Join(got.Enums[0].Values, ",") != "a,b" {
		t.Errorf("enums = %+v", got.Enums)
	}
	if ops := schema.Diff(want, got); len(ops) != 0 {
		t.Errorf("state should match the schema it was written from, got %d operations", len(ops))
	}
}

func TestFileState_ReadsVersion1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	v1 := `{"version": 1, "provider": "postgres", "tables": [{"Name": "users", "SchemaName": "public"}]}`
	if err := os.WriteFile(path, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := (&FileState{Path: path}).ReadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tables) != 1 || got.Tables[0].Name != "users" || len(got.Enums) != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestFileState_RejectsNewerVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte(`{"version": 99}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (&FileState{Path: path}).ReadState(); err == nil || !strings.Contains(err.Error(), "newer cadabra") {
		t.Errorf("expected a version error, got %v", err)
	}
}
