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

func TestFileState_MissingFileIsEmptyDatabase(t *testing.T) {
	got, err := (&FileState{Path: filepath.Join(t.TempDir(), "none.json")}).ReadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tables) != 0 || len(got.Enums) != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestFileState_InvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte(`{"version": 2, "tables": [`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (&FileState{Path: path}).ReadState(); err == nil || !strings.Contains(err.Error(), "failed to parse state file") {
		t.Errorf("expected a parse error, got %v", err)
	}
}

func TestFileState_WritesVersionAndCreatesDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "state.json")
	if err := (&FileState{Path: path}).WriteState(&schema.Schema{Database: schema.DatabaseConfig{Type: "mysql"}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"version": 3`) || !strings.Contains(string(data), `"provider": "mysql"`) {
		t.Errorf("state file:\n%s", data)
	}
}

// Version 3 records the names of primary keys and unique constraints, which a later plan
// needs to drop them. Version 2 files, without them, are still read.
func TestFileState_RecordsConstraintNames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	fs := &FileState{Path: path}
	want := &schema.Schema{Tables: []*schema.Table{{
		Name: "users", SchemaName: "public", PrimaryKey: []string{"id"}, PrimaryKeyName: "users_pk_custom",
		Columns: []*schema.Column{
			{Name: "id", Type: schema.ColumnType{Generic: "integer"}, PrimaryKey: true},
			{Name: "email", Type: schema.ColumnType{Generic: "text"}, Unique: true, UniqueName: "users_email_uq"},
		},
		Indexes: []*schema.Index{{Name: "uq_name", Columns: []string{"email"}, Unique: true, Constraint: true}},
	}}}
	if err := fs.WriteState(want); err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadState()
	if err != nil {
		t.Fatal(err)
	}
	tbl := got.Tables[0]
	if tbl.PrimaryKeyName != "users_pk_custom" || tbl.Columns[1].UniqueName != "users_email_uq" || !tbl.Indexes[0].Constraint {
		t.Errorf("names not kept: %+v %+v %+v", tbl, tbl.Columns[1], tbl.Indexes[0])
	}

	v2 := `{"version": 2, "provider": "postgres", "tables": [{"Name": "users", "SchemaName": "public", "PrimaryKey": ["id"],
	  "Columns": [{"Name": "id", "Type": {"Generic": "integer"}, "PrimaryKey": true}]}]}`
	if err := os.WriteFile(path, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = fs.ReadState()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tables) != 1 || got.Tables[0].PrimaryKeyName != "" {
		t.Errorf("got %+v", got.Tables)
	}
}

func TestFileState_Outdated(t *testing.T) {
	dir := t.TempDir()
	for name, want := range map[string]bool{"missing.json": false, "v2.json": true, "v3.json": false} {
		path := filepath.Join(dir, name)
		switch name {
		case "v2.json":
			os.WriteFile(path, []byte(`{"version": 2, "provider": "postgres"}`), 0o644)
		case "v3.json":
			if err := (&FileState{Path: path}).WriteState(&schema.Schema{}); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := (&FileState{Path: path}).Outdated(); err != nil || got != want {
			t.Errorf("%s: %v, %v; want %v", name, got, err, want)
		}
	}
}
