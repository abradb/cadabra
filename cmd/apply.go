package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/abradb/cadabra/lint"
	"github.com/abradb/cadabra/planner"
	"github.com/abradb/cadabra/state"
	"github.com/spf13/cobra"
)

var (
	autoApprove     bool
	applyLintFailOn string
)

var applyCmd = &cobra.Command{
	Use:   "apply",
	Short: "Apply database migrations",
	Long: `Generates a migration plan and applies it to the database.
Shows the plan first and asks for confirmation unless --auto-approve is set.`,
	RunE: runApply,
}

func init() {
	applyCmd.Flags().BoolVar(&autoApprove, "auto-approve", false, "skip confirmation prompt")
	applyCmd.Flags().StringVar(&applyLintFailOn, "lint-fail-on", "none",
		"refuse to apply when lint finds problems of this severity or worse: error, warning or none")
	rootCmd.AddCommand(applyCmd)
}

func runApply(cmd *cobra.Command, args []string) error {
	failOn, err := lint.ParseFailOn(applyLintFailOn)
	if err != nil {
		return usageError{fmt.Errorf("--lint-fail-on: %w", err)}
	}
	checkInit(schemaDir)

	p := &planner.Planner{
		SchemaDir: schemaDir,
		StateFile: stateFile,
		Log:       verboseLog(cmd),
	}

	plan, err := p.GeneratePlan()
	if err != nil {
		return fmt.Errorf("plan failed: %w", err)
	}

	if len(plan.Operations) == 0 {
		planner.FormatPlan(plan, cmd.OutOrStdout())
		if stateFile == "" {
			return nil
		}
		// Nothing to run, but a state file in an older format is written again.
		outdated, err := (&state.FileState{Path: stateFile}).Outdated()
		if err != nil || !outdated {
			return err
		}
		if err := p.ApplyPlan(plan); err != nil {
			return fmt.Errorf("updating the state file: %w", err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "\nUpdated the state file %s to the current format.\n", stateFile)
		return nil
	}

	// Show the plan, then anything to know before applying it. The warnings are shown
	// with --auto-approve too.
	planner.FormatPlan(plan, cmd.OutOrStdout())
	planner.FormatApplyWarnings(plan, cmd.ErrOrStderr())
	if err := plan.LintResult().Failure(failOn, "--lint-fail-on"); err != nil {
		return fmt.Errorf("apply refused, nothing was changed: %w", err)
	}

	// Confirm
	if !autoApprove {
		fmt.Print("\nDo you want to apply these changes? (yes/no): ")
		reader := bufio.NewReader(os.Stdin)
		answer, _ := reader.ReadString('\n')
		answer = strings.TrimSpace(strings.ToLower(answer))
		if answer != "yes" {
			fmt.Println("Apply cancelled.")
			return nil
		}
	}

	// Apply
	if err := p.ApplyPlan(plan); err != nil {
		return fmt.Errorf("apply failed: %w", err)
	}

	fmt.Println("\nApply complete!")
	return nil
}
