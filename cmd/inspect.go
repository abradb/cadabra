package cmd

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/provider"
	_ "github.com/abradb/cadabra/provider/mysql"
	_ "github.com/abradb/cadabra/provider/postgres"
	"github.com/spf13/cobra"
)

var (
	inspectURL     string
	inspectSchemas string
	inspectOutput  string
)

var inspectCmd = &cobra.Command{
	Use:   "inspect",
	Short: "Reverse-engineer a database into .cadabra files",
	Long: `Connects to an existing database, introspects its schema, and outputs
the result as .cadabra HCL files. Useful for onboarding existing databases.

Example:
  cadabra inspect --url "postgres://user:pass@localhost:5432/mydb"
  cadabra inspect --url "mysql://user:pass@localhost:3306/mydb" --output ./schemas/`,
	RunE: runInspect,
}

func init() {
	inspectCmd.Flags().StringVar(&inspectURL, "url", "", "database connection URL (required)")
	inspectCmd.Flags().StringVar(&inspectSchemas, "schemas", "", "comma-separated schema names to introspect (default: public)")
	inspectCmd.Flags().StringVar(&inspectOutput, "output", "", "output directory for generated .cadabra files (default: stdout)")
	inspectCmd.MarkFlagRequired("url")
	rootCmd.AddCommand(inspectCmd)
}

func runInspect(cmd *cobra.Command, args []string) error {
	// Parse the URL to determine provider type
	providerType, config, err := parseConnectionURL(inspectURL)
	if err != nil {
		return fmt.Errorf("invalid connection URL: %w", err)
	}

	// Get provider
	prov, err := provider.Get(providerType)
	if err != nil {
		return err
	}

	// Connect
	if err := prov.Connect(config); err != nil {
		return fmt.Errorf("failed to connect: %w\nCheck: Is the database running? Are the credentials correct?", err)
	}
	defer prov.Close()

	// Determine schemas to introspect
	schemaNames := []string{"public"}
	if inspectSchemas != "" {
		schemaNames = strings.Split(inspectSchemas, ",")
		for i := range schemaNames {
			schemaNames[i] = strings.TrimSpace(schemaNames[i])
		}
	} else if providerType == "mysql" {
		schemaNames = []string{config["name"]}
	}

	// Introspect
	schema, err := prov.Introspect(schemaNames)
	if err != nil {
		return fmt.Errorf("introspection failed: %w", err)
	}

	// Set the database config for output
	schema.Database.Type = providerType
	schema.Database.Config = config

	// Output
	if inspectOutput != "" {
		// Write to file
		if err := os.MkdirAll(inspectOutput, 0755); err != nil {
			return fmt.Errorf("failed to create output directory: %w", err)
		}
		outPath := filepath.Join(inspectOutput, "main.cadabra")
		f, err := os.Create(outPath)
		if err != nil {
			return fmt.Errorf("failed to create output file: %w", err)
		}
		defer f.Close()

		if err := lang.WriteSchema(schema, f); err != nil {
			return err
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "Schema written to %s\n", outPath)
	} else {
		// Write to stdout
		if err := lang.WriteSchema(schema, cmd.OutOrStdout()); err != nil {
			return err
		}
	}

	return nil
}

// parseConnectionURL parses a database URL like postgres://user:pass@host:port/dbname
// and returns the provider type and config map.
func parseConnectionURL(rawURL string) (string, map[string]string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", nil, err
	}

	providerType := strings.ToLower(u.Scheme)
	if providerType == "postgresql" {
		providerType = "postgres"
	}

	config := make(map[string]string)

	if u.User != nil {
		config["user"] = u.User.Username()
		if p, ok := u.User.Password(); ok {
			config["password"] = p
		}
	}

	host := u.Hostname()
	if host != "" {
		config["host"] = host
	}

	port := u.Port()
	if port != "" {
		config["port"] = port
	}

	// Database name is the path without leading slash
	dbName := strings.TrimPrefix(u.Path, "/")
	if dbName != "" {
		config["name"] = dbName
	}

	// Parse query parameters as additional config
	for key, values := range u.Query() {
		if len(values) > 0 {
			config[key] = values[0]
		}
	}

	return providerType, config, nil
}
