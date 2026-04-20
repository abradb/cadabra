package cmd

import (
	"fmt"
	"os"
	"path/filepath"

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
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.PersistentFlags().StringVar(&schemaDir, "schema-dir", ".", "directory containing .cadabra files")
	rootCmd.PersistentFlags().StringVar(&stateFile, "state-file", "", "path to state file (enables offline mode)")
	rootCmd.PersistentFlags().BoolVar(&verbose, "verbose", false, "enable verbose output")
}

// checkInit warns if the project hasn't been initialized.
func checkInit(dir string) {
	lockPath := filepath.Join(dir, ".cadabra", ".cadabra.lock.json")
	if _, err := os.Stat(lockPath); os.IsNotExist(err) {
		fmt.Fprintln(os.Stderr, "Warning: project not initialized. Run `cadabra init` first.")
		fmt.Fprintln(os.Stderr, "")
	}
}
