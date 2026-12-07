package cmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/planner"
	"github.com/abradb/cadabra/schema"
	"github.com/abradb/cadabra/visualize"
	"github.com/spf13/cobra"
)

var (
	vizFormat  string
	vizOutput  string
	vizFromDB  bool
	vizURL     string
	vizDiff    bool
	vizColumns string
	vizViews   bool
	vizEnums   bool
	vizSchemas []string
	vizTables  []string
	vizExclude []string
)

var visualizeCmd = &cobra.Command{
	Use:   "visualize",
	Short: "Draw an entity-relationship diagram of the schema",
	Long: `Draws the tables of the schema, their columns and the foreign keys between them as
a Mermaid erDiagram (the default, which GitHub renders in Markdown), Graphviz DOT, or SVG.

By default it draws the schema files, without a database. --from-db draws the database
in the db block instead (or --url, a database without schema files), reading it as plan
does, and --diff draws the schema files with what plan would add, change or drop marked.
visualize never changes a database.

Example:
  cadabra visualize > schema.mmd
  cadabra visualize -o schema.md           # Markdown with a mermaid block
  cadabra visualize -o schema.svg --columns keys
  cadabra visualize --format dot | dot -Tpng > schema.png
  cadabra visualize --from-db --schema public,billing
  cadabra visualize --url "postgres://user:pass@localhost:5432/mydb" --views
  cadabra visualize --diff --table 'order*'`,
	Args: cobra.NoArgs,
	RunE: runVisualize,
}

func init() {
	f := visualizeCmd.Flags()
	f.StringVar(&vizFormat, "format", "", "mermaid, dot or svg (default: from the -o file's extension, else mermaid)")
	f.StringVarP(&vizOutput, "output", "o", "", "write the diagram to this file instead of stdout")
	f.BoolVar(&vizFromDB, "from-db", false, "draw the database in the db block instead of the schema files")
	f.StringVar(&vizURL, "url", "", "draw the database at this connection URL instead of the schema files")
	f.BoolVar(&vizDiff, "diff", false, "draw the schema files with what plan would add, change or drop marked")
	f.StringVar(&vizColumns, "columns", "all", "columns to show: all, keys (primary, foreign and unique keys) or none")
	f.BoolVar(&vizViews, "views", false, "also draw views and materialized views, with what they read")
	f.BoolVar(&vizEnums, "enums", false, "also draw enums, with the columns that use them")
	f.StringSliceVar(&vizSchemas, "schema", nil, "draw only these schemas (comma-separated or repeated); with --from-db, the schemas read")
	f.StringSliceVar(&vizTables, "table", nil, "draw only the tables and views whose name or schema.name matches one of these glob patterns")
	f.StringSliceVar(&vizExclude, "exclude", nil, "leave out the tables and views whose name or schema.name matches one of these glob patterns")
	rootCmd.AddCommand(visualizeCmd)
}

// vizFormats maps output file extensions to the format they imply. .md is a Markdown
// file with the Mermaid diagram in a mermaid code block.
var vizFormats = map[string]string{
	".mmd": "mermaid", ".mermaid": "mermaid", ".md": "mermaid",
	".dot": "dot", ".gv": "dot",
	".svg": "svg",
}

// vizFormatFor returns the format to write: --format, else the one the output file's
// extension implies, else mermaid. A --format the extension contradicts is an error.
func vizFormatFor(format, output string) (string, error) {
	switch format {
	case "", "mermaid", "dot", "svg":
	default:
		return "", fmt.Errorf("--format: unknown format %q: use mermaid, dot or svg", format)
	}
	implied := vizFormats[strings.ToLower(filepath.Ext(output))]
	switch {
	case format == "" && implied != "":
		return implied, nil
	case format == "":
		return "mermaid", nil
	case implied != "" && implied != format:
		return "", fmt.Errorf("--format %s doesn't match the extension of %s, which is for %s", format, output, implied)
	}
	return format, nil
}

func runVisualize(cmd *cobra.Command, args []string) error {
	format, err := vizFormatFor(vizFormat, vizOutput)
	if err != nil {
		return usageError{err}
	}
	columns, err := visualize.ParseColumns(vizColumns)
	if err != nil {
		return usageError{fmt.Errorf("--columns: %w", err)}
	}
	for _, flag := range []struct {
		name     string
		patterns []string
	}{{"--table", vizTables}, {"--exclude", vizExclude}} {
		if err := visualize.CheckPatterns(flag.patterns); err != nil {
			return usageError{fmt.Errorf("%s: %w", flag.name, err)}
		}
	}
	fromDB := vizFromDB || vizURL != ""
	if vizDiff && fromDB {
		return usageError{fmt.Errorf("--diff draws the schema files against the database, so it can't be used with --from-db or --url")}
	}
	if err := checkVizOutput(vizOutput, schemaDir); err != nil {
		return usageError{err}
	}
	var schemas []string
	for _, s := range vizSchemas {
		if s = strings.TrimSpace(s); s != "" {
			schemas = append(schemas, s)
		}
	}
	opts := visualize.Options{Columns: columns, Views: vizViews, Enums: vizEnums, Schemas: schemas,
		Tables: vizTables, Exclude: vizExclude}

	var diagram *visualize.Diagram
	warnedEmpty := false // the database has no tables the account can see
	switch {
	case fromDB:
		var db schema.DatabaseConfig
		var names []string
		if vizURL != "" {
			providerType, config, err := parseConnectionURL(vizURL)
			if err != nil {
				return fmt.Errorf("invalid connection URL: %w", err)
			}
			db = schema.DatabaseConfig{Type: providerType, Config: config}
			names = []string{"public"} // on MySQL, the database in the URL
		} else {
			declared, err := lang.ParseDir(schemaDir)
			if err != nil {
				return fmt.Errorf("parsing schema files: %w", err)
			}
			db = declared.Database
			names = planner.DeclaredSchemaNames(declared)
		}
		if len(schemas) > 0 {
			names = schemas
		}
		s, err := planner.ReadDatabase(db, names, vizViews, verboseLog(cmd))
		if err != nil {
			return err
		}
		s.Database = db
		if len(s.Tables) == 0 {
			warnedEmpty = true
			fmt.Fprintf(cmd.ErrOrStderr(), "Warning: the database has no tables in the schemas read (%s). If it does have "+
				"tables, the account may lack the SELECT privilege on them, as information_schema lists only the "+
				"tables an account has a privilege on: see \"The account plan connects as\" under cadabra plan in the README.\n",
				strings.Join(names, ", "))
		}
		opts.DatabaseName = db.Config["name"]
		diagram = visualize.Build(s, opts)
	case vizDiff:
		declared, err := parseValid()
		if err != nil {
			return err
		}
		p := &planner.Planner{SchemaDir: schemaDir, StateFile: stateFile, Log: verboseLog(cmd)}
		plan, err := p.GeneratePlan()
		if err != nil {
			return fmt.Errorf("plan failed: %w", err)
		}
		for _, w := range plan.Warnings {
			fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", w)
		}
		opts.DatabaseName = declared.Database.Config["name"]
		diagram = visualize.BuildDiff(declared, plan.Operations, opts)
	default:
		declared, err := parseValid()
		if err != nil {
			return err
		}
		opts.DatabaseName = declared.Database.Config["name"]
		diagram = visualize.Build(declared, opts)
	}

	var out bytes.Buffer
	switch format {
	case "dot":
		err = visualize.WriteDOT(&out, diagram)
	case "svg":
		err = visualize.WriteSVG(&out, diagram)
	default:
		if strings.EqualFold(filepath.Ext(vizOutput), ".md") {
			out.WriteString("```mermaid\n")
			err = visualize.WriteMermaid(&out, diagram)
			out.WriteString("```\n")
		} else {
			err = visualize.WriteMermaid(&out, diagram)
		}
		if out.Len() > visualize.MermaidMaxText || len(diagram.Edges) > visualize.MermaidMaxEdges {
			fmt.Fprintf(cmd.ErrOrStderr(), "Warning: the diagram has %d characters and %d relationships, more than "+
				"Mermaid renders by default (%d and %d), so GitHub may not show it. Draw less of it with --schema, "+
				"--table, --exclude or --columns keys, or use --format svg.\n",
				out.Len(), len(diagram.Edges), visualize.MermaidMaxText, visualize.MermaidMaxEdges)
		}
	}
	if err != nil {
		return err
	}
	if len(diagram.Nodes) == 0 && !warnedEmpty {
		fmt.Fprintln(cmd.ErrOrStderr(), "Warning: there are no tables to draw.")
	}
	if vizOutput == "" {
		_, err := io.Copy(cmd.OutOrStdout(), &out)
		return err
	}
	if err := os.WriteFile(vizOutput, out.Bytes(), 0o644); err != nil {
		return fmt.Errorf("writing the diagram: %w", err)
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Diagram written to %s\n", vizOutput)
	return nil
}

// parseValid parses and validates the schema files, as validate does.
func parseValid() (*schema.Schema, error) {
	s, err := lang.ParseDir(schemaDir)
	if err != nil {
		return nil, fmt.Errorf("parsing schema files: %w", err)
	}
	if err := schema.Validate(s); err != nil {
		return nil, fmt.Errorf("invalid schema:\n%w", err)
	}
	return s, nil
}

// checkVizOutput refuses an output file that would overwrite schema files: one ending
// in .cadabra, or one of the .cadabra files in dir, by another name or through a link.
func checkVizOutput(output, dir string) error {
	if output == "" {
		return nil
	}
	if strings.EqualFold(filepath.Ext(output), ".cadabra") {
		return fmt.Errorf("-o %s would overwrite a schema file: write the diagram to a .mmd, .md, .dot or .svg file", output)
	}
	out, err := os.Stat(output)
	if err != nil {
		return nil // a new file
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.cadabra"))
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && os.SameFile(fi, out) {
			return fmt.Errorf("-o %s is the schema file %s: write the diagram to another file", output, f)
		}
	}
	return nil
}
