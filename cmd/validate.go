package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/lint"
	"github.com/abradb/cadabra/schema"
	"github.com/spf13/cobra"
)

var (
	validateLint       bool
	validateLintFailOn string
	validateJSON       bool
)

var validateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Validate schema files",
	Long: `Parses and validates all .cadabra files in the schema directory: unknown columns,
tables and enums, duplicate names, invalid attribute values, and features the database
in the db block doesn't support. plan and apply run the same checks.

With --lint, also runs the lint rules about the declared schema (missing foreign key
indexes, tables without a primary key, naming conventions, ...) on all of it, without
connecting to a database. The rules about changes, such as table locks, need the
database and run in plan.`,
	RunE: runValidate,
}

func init() {
	validateCmd.Flags().BoolVar(&validateLint, "lint", false, "also run the lint rules about the declared schema")
	validateCmd.Flags().StringVar(&validateLintFailOn, "lint-fail-on", "error",
		"with --lint, exit with an error on lint findings of this severity or worse: error, warning or none")
	validateCmd.Flags().BoolVar(&validateJSON, "format-json", false, "with --lint, print the lint findings as JSON")
	rootCmd.AddCommand(validateCmd)
}

func runValidate(cmd *cobra.Command, args []string) error {
	failOn, err := lint.ParseFailOn(validateLintFailOn)
	if err != nil {
		return usageError{fmt.Errorf("--lint-fail-on: %w", err)}
	}
	// --lint-fail-on and --format-json mean nothing without --lint, so they ask for it.
	runLint := validateLint || cmd.Flags().Changed("lint-fail-on") || validateJSON

	s, err := lang.ParseDir(schemaDir)
	if err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}
	if err := schema.Validate(s); err != nil {
		return fmt.Errorf("validation failed:\n%w", err)
	}
	if err := lint.CheckConfig(s); err != nil {
		return fmt.Errorf("validation failed: invalid lint settings:\n%w", err)
	}

	for _, w := range schema.Warnings(s) {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", w)
	}
	if !runLint {
		fmt.Fprintf(cmd.OutOrStdout(), "Success! %d table(s) validated.\n", len(s.Tables))
		return nil
	}

	res, err := lint.CheckSchema(s)
	if err != nil {
		return fmt.Errorf("validation failed: invalid lint settings:\n%w", err)
	}
	if validateJSON {
		out := struct {
			Lint           []lint.Finding `json:"lint"`
			LintSuppressed []lint.Finding `json:"lint_suppressed"`
		}{append([]lint.Finding{}, res.Findings...), append([]lint.Finding{}, res.Suppressed...)}
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "Success! %d table(s) validated.\n\n", len(s.Tables))
		lint.Format(cmd.OutOrStdout(), res, map[string]string{
			"security/definer-search-path": "shown as warnings above",
		}, true)
	}
	return res.Failure(failOn, "--lint-fail-on")
}
