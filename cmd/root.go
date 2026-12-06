package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

var (
	schemaDir string
	stateFile string
	verbose   bool
)

var rootCmd = &cobra.Command{
	Use:   "cadabra",
	Short: "Declarative database schema management",
	Long: `cadabra is a CLI tool for managing database schemas declaratively.

Write your database schema in HCL-based .cadabra files, and cadabra will
plan and apply migrations by diffing your declared state against the actual
database state.

Similar to Terraform, but for database schemas.`,
}

func SetVersion(v string) {
	rootCmd.Version = v
	rootCmd.SetVersionTemplate("{{.Version}}\n")
}

func Execute() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

// run runs the command line args and returns the exit code. An error is printed once,
// to stderr, followed by the command's usage only when the command line itself is wrong
// (an unknown command or flag, or a missing required flag).
func run(args []string, stderr io.Writer) int {
	rootCmd.SetArgs(args)
	cmd, err := rootCmd.ExecuteC()
	if err == nil {
		return 0
	}
	fmt.Fprintf(stderr, "Error: %v\n", err)
	if isUsageError(err) {
		fmt.Fprintf(stderr, "\n%s", cmd.UsageString())
	}
	return 1
}

// usageError is an error in how a command was invoked.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

func isUsageError(err error) bool {
	var ue usageError
	if errors.As(err, &ue) {
		return true
	}
	// cobra reports these itself, without a way to mark them.
	msg := err.Error()
	return strings.HasPrefix(msg, "unknown command ") || strings.HasPrefix(msg, "required flag(s) ")
}

func init() {
	// Errors are printed once by run, with the usage only for usage errors.
	rootCmd.SilenceErrors = true
	rootCmd.SilenceUsage = true
	rootCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{err} })

	rootCmd.PersistentFlags().StringVar(&schemaDir, "schema-dir", ".", "directory containing .cadabra files")
	rootCmd.PersistentFlags().StringVar(&stateFile, "state-file", "", "path to state file (enables offline mode)")
	rootCmd.PersistentFlags().BoolVar(&verbose, "verbose", false,
		"print progress to stderr: the database connected to and each SQL statement as apply runs it")
}

// checkInit warns if the project hasn't been initialized.
func checkInit(dir string) {
	lockPath := filepath.Join(dir, ".cadabra", ".cadabra.lock.json")
	if _, err := os.Stat(lockPath); os.IsNotExist(err) {
		fmt.Fprintln(os.Stderr, "Warning: project not initialized. Run `cadabra init` first.")
		fmt.Fprintln(os.Stderr, "")
	}
}

// verboseLog returns where --verbose output goes (stderr, so it never mixes with a JSON
// plan on stdout), or nil without --verbose.
func verboseLog(cmd *cobra.Command) io.Writer {
	if !verbose {
		return nil
	}
	return cmd.ErrOrStderr()
}
