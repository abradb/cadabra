package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/provider"
	_ "github.com/abradb/cadabra/provider/mysql"
	_ "github.com/abradb/cadabra/provider/postgres"
	"github.com/spf13/cobra"
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize a new cadabra project",
	Long: `Initializes a cadabra project.

Creates db.cadabra (connection config) and schema.cadabra (table definitions)
if they don't exist, then resolves the database provider and sets up the
.cadabra directory.`,
	RunE: runInit,
}

func init() {
	rootCmd.AddCommand(initCmd)
}

func runInit(cmd *cobra.Command, args []string) error {
	dir := schemaDir

	fmt.Println("Initializing cadabra...")
	fmt.Println()

	createdFiles := false

	// Step 1: Create db.cadabra if it doesn't exist
	dbPath := filepath.Join(dir, "db.cadabra")
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		dbScaffold := `# Database connection
# Use env() for sensitive values. Never hardcode credentials.
db "postgres" {
  host     = "localhost"
  port     = 5432
  user     = "postgres"
  password = env("DB_PASSWORD")
  name     = "myapp"
}
`
		if err := os.WriteFile(dbPath, []byte(dbScaffold), 0644); err != nil {
			return fmt.Errorf("failed to create db.cadabra: %w", err)
		}
		fmt.Println("  Created db.cadabra")
		createdFiles = true
	} else {
		fmt.Println("  Found db.cadabra")
	}

	// Step 2: Create schema.cadabra if no schema files exist
	schemaPath := filepath.Join(dir, "schema.cadabra")
	hasSchemaFiles := false
	matches, _ := filepath.Glob(filepath.Join(dir, "*.cadabra"))
	for _, m := range matches {
		base := filepath.Base(m)
		info, err := os.Stat(m)
		if err != nil || info.IsDir() {
			continue
		}
		if base != "db.cadabra" {
			hasSchemaFiles = true
			break
		}
	}

	if !hasSchemaFiles {
		schemaScaffold := `# Define your tables
# Split into multiple files as your schema grows:
#   users.schema.cadabra, posts.schema.cadabra, etc.

table "users" {
  schema = "public"
  column "id" {
    type        = serial
    primary_key = true
  }
  column "email" {
    type     = "varchar(255)"
    not_null = true
    unique   = true
  }
  column "created_at" {
    type    = timestamp
    default = "now()"
  }
}
`
		if err := os.WriteFile(schemaPath, []byte(schemaScaffold), 0644); err != nil {
			return fmt.Errorf("failed to create schema.cadabra: %w", err)
		}
		fmt.Println("  Created schema.cadabra")
		createdFiles = true
	}

	// Step 3: Parse .cadabra files to find db block
	schema, err := lang.ParseDir(dir)
	if err != nil {
		if createdFiles {
			fmt.Println("  Warning: could not fully parse schema (env vars may not be set yet)")
			return setupCadabraDir(dir, "postgres")
		}
		return fmt.Errorf("failed to parse schema files: %w", err)
	}

	if schema.Database.Type == "" {
		fmt.Println("  Warning: no db block found")
		fmt.Println("  Add a db block to db.cadabra:")
		fmt.Println()
		fmt.Println("    db \"postgres\" {")
		fmt.Println("      host = \"localhost\"")
		fmt.Println("      name = \"mydb\"")
		fmt.Println("    }")
		fmt.Println()

		cadabraDir := filepath.Join(dir, ".cadabra")
		os.MkdirAll(cadabraDir, 0755)
		stateDir := filepath.Join(dir, ".dbstate")
		os.MkdirAll(stateDir, 0755)
		return nil
	}

	return setupCadabraDir(dir, schema.Database.Type)
}

func setupCadabraDir(dir, dbType string) error {
	prov, err := provider.Get(dbType)
	if err != nil {
		return fmt.Errorf("unknown database %q: %w", dbType, err)
	}

	meta := prov.Metadata()
	fmt.Printf("  Detected db: %s\n", dbType)
	fmt.Printf("  Resolved: %s v%s (%s)\n", meta.Name, meta.Version, meta.Source)

	// Create .cadabra/dbs/<name>/db.json
	dbDir := filepath.Join(dir, ".cadabra", "dbs", dbType)
	if err := os.MkdirAll(dbDir, 0755); err != nil {
		return fmt.Errorf("failed to create .cadabra/dbs/%s: %w", dbType, err)
	}

	metaJSON, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal db metadata: %w", err)
	}

	dbJSONPath := filepath.Join(dbDir, "db.json")
	if err := os.WriteFile(dbJSONPath, metaJSON, 0644); err != nil {
		return fmt.Errorf("failed to write db.json: %w", err)
	}
	fmt.Printf("  Created .cadabra/dbs/%s/db.json\n", dbType)

	// Create .cadabra/.cadabra.lock.json
	lock := lockFile{
		Version: 1,
		DBs: map[string]lockEntry{
			dbType: {
				Version:    meta.Version,
				Source:     meta.Source,
				ResolvedAt: time.Now().UTC().Format(time.RFC3339),
			},
		},
	}

	lockJSON, err := json.MarshalIndent(lock, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal lock file: %w", err)
	}

	lockPath := filepath.Join(dir, ".cadabra", ".cadabra.lock.json")
	if err := os.WriteFile(lockPath, lockJSON, 0644); err != nil {
		return fmt.Errorf("failed to write .cadabra.lock.json: %w", err)
	}
	fmt.Println("  Created .cadabra/.cadabra.lock.json")

	// Create .dbstate directory
	stateDir := filepath.Join(dir, ".dbstate")
	os.MkdirAll(stateDir, 0755)

	fmt.Println()
	fmt.Println("Initialized! Next steps:")
	fmt.Println("  cadabra validate  # check your schema files")
	fmt.Println("  cadabra plan      # preview migrations")
	fmt.Println("  cadabra apply     # apply migrations")

	return nil
}

type lockFile struct {
	Version int                  `json:"version"`
	DBs     map[string]lockEntry `json:"dbs"`
}

type lockEntry struct {
	Version    string `json:"version"`
	Source     string `json:"source"`
	ResolvedAt string `json:"resolved_at"`
}
