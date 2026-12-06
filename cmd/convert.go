package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/abradb/cadabra/lang"
	"github.com/spf13/cobra"
)

var convertSQL string

var convertCmd = &cobra.Command{
	Use:   "convert [file]",
	Short: "Convert SQL DDL to .cadabra format",
	Long: `Takes SQL DDL statements and outputs .cadabra HCL format.
Supports CREATE TABLE, CREATE INDEX, CREATE TYPE ENUM, and ALTER TABLE constraints.

Examples:
  cadabra convert schema.sql
  cadabra convert --sql "CREATE TABLE users (id SERIAL PRIMARY KEY, email VARCHAR(255))"
  pg_dump --schema-only mydb | cadabra convert -`,
	RunE: runConvert,
}

func init() {
	convertCmd.Flags().StringVar(&convertSQL, "sql", "", "SQL string to convert (alternative to file input)")
	rootCmd.AddCommand(convertCmd)
}

func runConvert(cmd *cobra.Command, args []string) error {
	var sqlInput string

	if convertSQL != "" {
		// From --sql flag
		sqlInput = convertSQL
	} else if len(args) > 0 {
		if args[0] == "-" {
			// From stdin
			data, err := io.ReadAll(os.Stdin)
			if err != nil {
				return fmt.Errorf("failed to read stdin: %w", err)
			}
			sqlInput = string(data)
		} else {
			// From file
			data, err := os.ReadFile(args[0])
			if err != nil {
				return fmt.Errorf("failed to read %s: %w", args[0], err)
			}
			sqlInput = string(data)
		}
	} else {
		return usageError{errors.New("provide a SQL file, use --sql flag, or pipe from stdin with -")}
	}

	sqlInput = strings.TrimSpace(sqlInput)
	if sqlInput == "" {
		return fmt.Errorf("empty SQL input")
	}

	schema, err := lang.ParseSQL(sqlInput)
	if err != nil {
		return fmt.Errorf("failed to parse SQL: %w", err)
	}

	if err := lang.WriteSchema(schema, cmd.OutOrStdout()); err != nil {
		return err
	}
	for _, w := range schema.Warnings {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", w)
	}
	return nil
}
