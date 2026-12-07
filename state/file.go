package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/abradb/cadabra/schema"
)

// stateVersion is the version of the state file format written. Version 1 had no
// enums, and versions 1 and 2 no constraint names; they are still read.
const stateVersion = 3

// stateFile is the JSON structure for the state file.
type stateFile struct {
	Version  int             `json:"version"`
	Provider string          `json:"provider"`
	Tables   []*schema.Table `json:"tables"`
	Enums    []*schema.Enum  `json:"enums,omitempty"`
	// Views, sequences, extensions and functions were added without a new version: an older cadabra, which
	// doesn't manage them, ignores them.
	Views      []*schema.View      `json:"views,omitempty"`
	Sequences  []*schema.Sequence  `json:"sequences,omitempty"`
	Extensions []*schema.Extension `json:"extensions,omitempty"`
	Functions  []*schema.Function  `json:"functions,omitempty"`
}

// FileState reads/writes state from a JSON file on disk.
type FileState struct {
	Path string
}

func (f *FileState) ReadState() (*schema.Schema, error) {
	data, err := os.ReadFile(f.Path)
	if err != nil {
		if os.IsNotExist(err) {
			// No state file yet. Return empty schema (fresh database)
			return &schema.Schema{}, nil
		}
		return nil, fmt.Errorf("failed to read state file: %w", err)
	}

	var sf stateFile
	if err := json.Unmarshal(data, &sf); err != nil {
		return nil, fmt.Errorf("failed to parse state file: %w", err)
	}

	if sf.Version < 1 || sf.Version > stateVersion {
		return nil, fmt.Errorf("unsupported state file version: %d (this version of cadabra reads versions 1 to %d; "+
			"a newer version may need a newer cadabra)", sf.Version, stateVersion)
	}

	s := &schema.Schema{
		Database:   schema.DatabaseConfig{Type: sf.Provider},
		Tables:     sf.Tables,
		Enums:      sf.Enums,
		Views:      sf.Views,
		Sequences:  sf.Sequences,
		Extensions: sf.Extensions,
		Functions:  sf.Functions,
	}
	// Files written before enum references recorded their enum's schema.
	schema.ResolveEnumTypes(s)
	return s, nil
}

// Outdated reports whether the state file exists and was written in an older version
// of the format, which the next apply rewrites in the current one.
func (f *FileState) Outdated() (bool, error) {
	data, err := os.ReadFile(f.Path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to read state file: %w", err)
	}
	var sf struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &sf); err != nil {
		return false, fmt.Errorf("failed to parse state file: %w", err)
	}
	return sf.Version < stateVersion, nil
}

func (f *FileState) WriteState(s *schema.Schema) error {
	sf := stateFile{
		Version:    stateVersion,
		Provider:   s.Database.Type,
		Tables:     s.Tables,
		Enums:      s.Enums,
		Views:      s.Views,
		Sequences:  s.Sequences,
		Extensions: s.Extensions,
		Functions:  s.Functions,
	}

	data, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal state: %w", err)
	}

	// Ensure directory exists
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create state directory: %w", err)
	}

	if err := os.WriteFile(f.Path, data, 0644); err != nil {
		return fmt.Errorf("failed to write state file: %w", err)
	}

	return nil
}
