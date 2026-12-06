package cmd

import (
	"fmt"

	"github.com/abradb/cadabra/planner"
	"github.com/spf13/cobra"
)

var (
	sqlOnly           bool
	planOutput        string
	formatJSON        bool
	stateFileFallback bool
)

var planCmd = &cobra.Command{
	Use:   "plan",
	Short: "Preview database migrations (dry run)",
	Long: `Compares your declared schema against the current database state and shows
what changes would be made. No changes are applied.

Use --sql-only to generate SQL without connecting to a database.
Use --format json for machine-readable output.`,
	RunE: runPlan,
}

func init() {
	planCmd.Flags().BoolVar(&sqlOnly, "sql-only", false, "generate SQL without connecting to database")
	planCmd.Flags().StringVar(&planOutput, "out", "", "save plan to file (JSON format)")
	planCmd.Flags().BoolVar(&formatJSON, "format-json", false, "output plan as JSON")
	planCmd.Flags().BoolVar(&stateFileFallback, "state-file-fallback", false,
		"plan against .dbstate/state.json when the database can't be reached, instead of failing")
	rootCmd.AddCommand(planCmd)
}

func runPlan(cmd *cobra.Command, args []string) error {
	checkInit(schemaDir)

	p := &planner.Planner{
		SchemaDir: schemaDir,
		StateFile: stateFile,
		Log:       verboseLog(cmd),
		SQLOnly:   sqlOnly,

		StateFileFallback: stateFileFallback,
	}

	plan, err := p.GeneratePlan()
	if err != nil {
		return fmt.Errorf("plan failed: %w", err)
	}

	if formatJSON {
		return planner.FormatJSON(plan, cmd.OutOrStdout())
	}

	planner.FormatPlan(plan, cmd.OutOrStdout())

	if planOutput != "" {
		if err := planner.SavePlan(plan, planOutput); err != nil {
			return fmt.Errorf("failed to save plan: %w", err)
		}
		fmt.Printf("\nPlan saved to %s\n", planOutput)
	}

	return nil
}
