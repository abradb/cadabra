package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/abradb/cadabra/planner"
	"github.com/spf13/cobra"
)

var autoApprove bool

var applyCmd = &cobra.Command{
	Use:   "apply",
	Short: "Apply database migrations",
	Long: `Generates a migration plan and applies it to the database.
Shows the plan first and asks for confirmation unless --auto-approve is set.`,
	RunE: runApply,
}

func init() {
	applyCmd.Flags().BoolVar(&autoApprove, "auto-approve", false, "skip confirmation prompt")
	rootCmd.AddCommand(applyCmd)
}

func runApply(cmd *cobra.Command, args []string) error {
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
		return nil
	}

	// Show the plan, then anything to know before applying it. The warnings are shown
	// with --auto-approve too.
	planner.FormatPlan(plan, cmd.OutOrStdout())
	planner.FormatApplyWarnings(plan, cmd.ErrOrStderr())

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
