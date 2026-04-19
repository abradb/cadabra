package lang

import (
	"fmt"
	"io"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// WriteSchema writes a Schema as HCL text to the given writer.
// Used by the inspect command to reverse-engineer DB -> .cadabra files.
func WriteSchema(s *schema.Schema, w io.Writer) error {
	// Database block
	if s.Database.Type != "" {
		fmt.Fprintf(w, "db %q {\n", s.Database.Type)
		for k, v := range s.Database.Config {
			fmt.Fprintf(w, "  %s = %q\n", k, v)
		}
		fmt.Fprintln(w, "}")
		fmt.Fprintln(w, "")
	}

	// Enum blocks
	for _, e := range s.Enums {
		writeEnum(e, w)
		fmt.Fprintln(w, "")
	}

	// Table blocks
	for i, t := range s.Tables {
		if i > 0 || len(s.Enums) > 0 {
			fmt.Fprintln(w, "")
		}
		if err := writeTable(t, w); err != nil {
			return err
		}
	}

	return nil
}

func writeEnum(e *schema.Enum, w io.Writer) {
	fmt.Fprintf(w, "enum %q {\n", e.Name)
	if e.SchemaName != "" && e.SchemaName != "public" {
		fmt.Fprintf(w, "  schema = %q\n", e.SchemaName)
	}
	fmt.Fprintf(w, "  values = [%s]\n", quoteList(e.Values))
	fmt.Fprintln(w, "}")
}

func writeTable(t *schema.Table, w io.Writer) error {
	fmt.Fprintf(w, "table %q {\n", t.Name)

	if t.SchemaName != "" && t.SchemaName != "public" {
		fmt.Fprintf(w, "  schema = %q\n", t.SchemaName)
		fmt.Fprintln(w, "")
	}

	// Columns
	for _, col := range t.Columns {
		writeColumn(col, w)
	}

	// Indexes
	for _, idx := range t.Indexes {
		writeIndex(idx, w)
	}

	// Foreign keys
	for _, fk := range t.ForeignKeys {
		writeForeignKey(fk, w)
	}

	// Check constraints
	for _, ck := range t.Checks {
		writeCheck(ck, w)
	}

	fmt.Fprintln(w, "}")
	return nil
}

func writeColumn(col *schema.Column, w io.Writer) {
	fmt.Fprintf(w, "  column %q {\n", col.Name)

	// Type
	typeStr := col.Type.String()
	if col.Type.Native != nil || strings.Contains(typeStr, "(") || strings.HasPrefix(typeStr, "enum.") {
		fmt.Fprintf(w, "    type = %q\n", typeStr)
	} else {
		fmt.Fprintf(w, "    type = %s\n", typeStr)
	}

	if col.PrimaryKey {
		fmt.Fprintln(w, "    primary_key = true")
	}
	if col.NotNull {
		fmt.Fprintln(w, "    not_null = true")
	}
	if col.Unique {
		fmt.Fprintln(w, "    unique = true")
	}
	if col.Default != nil {
		fmt.Fprintf(w, "    default = %q\n", *col.Default)
	}
	if col.Comment != nil {
		fmt.Fprintf(w, "    comment = %q\n", *col.Comment)
	}
	if col.Generated != nil {
		fmt.Fprintf(w, "    generated = %q\n", *col.Generated)
	}

	fmt.Fprintln(w, "  }")
}

func writeIndex(idx *schema.Index, w io.Writer) {
	fmt.Fprintf(w, "  index %q {\n", idx.Name)
	fmt.Fprintf(w, "    columns = [%s]\n", quoteList(idx.Columns))
	if idx.Unique {
		fmt.Fprintln(w, "    unique = true")
	}
	fmt.Fprintln(w, "  }")
}

func writeForeignKey(fk *schema.ForeignKey, w io.Writer) {
	fmt.Fprintf(w, "  foreign_key %q {\n", fk.Name)
	fmt.Fprintf(w, "    columns     = [%s]\n", quoteList(fk.Columns))
	fmt.Fprintf(w, "    references  = %q\n", fk.References)
	fmt.Fprintf(w, "    ref_columns = [%s]\n", quoteList(fk.RefColumns))
	if fk.OnDelete != "" {
		fmt.Fprintf(w, "    on_delete   = %q\n", fk.OnDelete)
	}
	if fk.OnUpdate != "" {
		fmt.Fprintf(w, "    on_update   = %q\n", fk.OnUpdate)
	}
	fmt.Fprintln(w, "  }")
}

func writeCheck(ck *schema.Check, w io.Writer) {
	fmt.Fprintf(w, "  check %q {\n", ck.Name)
	fmt.Fprintf(w, "    expr = %q\n", ck.Expr)
	fmt.Fprintln(w, "  }")
}

func quoteList(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = fmt.Sprintf("%q", item)
	}
	return strings.Join(quoted, ", ")
}
