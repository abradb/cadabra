package cmd

import (
	"fmt"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/schema"
	"github.com/spf13/cobra"
)

var validateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Validate schema files",
	Long: `Parses and validates all .cadabra files in the schema directory: unknown columns,
tables and enums, duplicate names, invalid attribute values, and features the database
in the db block doesn't support. plan and apply run the same checks.`,
	RunE: runValidate,
}

func init() {
	rootCmd.AddCommand(validateCmd)
}

func runValidate(cmd *cobra.Command, args []string) error {
	s, err := lang.ParseDir(schemaDir)
	if err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}
	if err := schema.Validate(s); err != nil {
		return fmt.Errorf("validation failed:\n%w", err)
	}

	for _, w := range schema.Warnings(s) {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", w)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Success! %d table(s) validated.\n", len(s.Tables))
	return nil
}
