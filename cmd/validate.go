package cmd

import (
	"fmt"

	"github.com/abradb/cadabra/lang"
	"github.com/spf13/cobra"
)

var validateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Validate schema files",
	Long:  "Parses and validates all .cadabra files in the schema directory.",
	RunE:  runValidate,
}

func init() {
	rootCmd.AddCommand(validateCmd)
}

func runValidate(cmd *cobra.Command, args []string) error {
	schema, err := lang.ParseDir(schemaDir)
	if err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	// Validate FK references
	tableNames := make(map[string]bool)
	for _, t := range schema.Tables {
		tableNames[t.Name] = true
	}

	for _, t := range schema.Tables {
		for _, fk := range t.ForeignKeys {
			if !tableNames[fk.References] {
				return fmt.Errorf("table %q: foreign key %q references unknown table %q",
					t.Name, fk.Name, fk.References)
			}
		}
	}

	// Check for duplicate table names
	seen := make(map[string]bool)
	for _, t := range schema.Tables {
		key := t.SchemaName + "." + t.Name
		if seen[key] {
			return fmt.Errorf("duplicate table definition: %s", key)
		}
		seen[key] = true
	}

	fmt.Printf("Success! %d table(s) validated.\n", len(schema.Tables))
	return nil
}
