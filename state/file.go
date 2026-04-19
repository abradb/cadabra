package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/abradb/cadabra/schema"
)

const stateVersion = 1

// stateFile is the JSON structure for the state file.
type stateFile struct {
	Version  int              `json:"version"`
	Provider string           `json:"provider"`
	Tables   []*schema.Table  `json:"tables"`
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

	if sf.Version != stateVersion {
		return nil, fmt.Errorf("unsupported state file version: %d (expected %d)", sf.Version, stateVersion)
	}

	return &schema.Schema{
		Database: schema.DatabaseConfig{Type: sf.Provider},
		Tables:   sf.Tables,
	}, nil
}

func (f *FileState) WriteState(s *schema.Schema) error {
	sf := stateFile{
		Version:  stateVersion,
		Provider: s.Database.Type,
		Tables:   s.Tables,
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
