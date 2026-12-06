package lang

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"

	"github.com/abradb/cadabra/schema"
)

// WriteSchema writes a Schema as HCL text to the given writer.
// Used by the inspect command to reverse-engineer DB -> .cadabra files.
func WriteSchema(s *schema.Schema, w io.Writer) error {
	// Database block
	if s.Database.Type != "" {
		fmt.Fprintf(w, "db %s {\n", hclString(s.Database.Type))
		for k, v := range s.Database.Config {
			fmt.Fprintf(w, "  %s = %s\n", k, hclString(v))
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
	fmt.Fprintf(w, "enum %s {\n", hclString(e.Name))
	if e.SchemaName != "" && e.SchemaName != "public" {
		fmt.Fprintf(w, "  schema = %s\n", hclString(e.SchemaName))
	}
	fmt.Fprintf(w, "  values = [%s]\n", quoteList(e.Values))
	fmt.Fprintln(w, "}")
}

func writeTable(t *schema.Table, w io.Writer) error {
	fmt.Fprintf(w, "table %s {\n", hclString(t.Name))

	if t.SchemaName != "" && t.SchemaName != "public" {
		fmt.Fprintf(w, "  schema = %s\n", hclString(t.SchemaName))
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
	fmt.Fprintf(w, "  column %s {\n", hclString(col.Name))

	// Type
	typeStr := col.Type.String()
	if col.Type.Native != nil || !bareIdentRe.MatchString(typeStr) {
		fmt.Fprintf(w, "    type = %s\n", hclString(typeStr))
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
		fmt.Fprintf(w, "    default = %s\n", hclString(*col.Default))
	}
	if col.Comment != nil {
		fmt.Fprintf(w, "    comment = %s\n", hclString(*col.Comment))
	}
	if col.Generated != nil {
		fmt.Fprintf(w, "    generated = %s\n", hclString(*col.Generated))
	}

	fmt.Fprintln(w, "  }")
}

func writeIndex(idx *schema.Index, w io.Writer) {
	fmt.Fprintf(w, "  index %s {\n", hclString(idx.Name))
	fmt.Fprintf(w, "    columns = [%s]\n", quoteList(idx.Columns))
	if idx.Unique {
		fmt.Fprintln(w, "    unique = true")
	}
	fmt.Fprintln(w, "  }")
}

func writeForeignKey(fk *schema.ForeignKey, w io.Writer) {
	fmt.Fprintf(w, "  foreign_key %s {\n", hclString(fk.Name))
	fmt.Fprintf(w, "    columns     = [%s]\n", quoteList(fk.Columns))
	fmt.Fprintf(w, "    references  = %s\n", hclString(fk.References))
	fmt.Fprintf(w, "    ref_columns = [%s]\n", quoteList(fk.RefColumns))
	if fk.OnDelete != "" {
		fmt.Fprintf(w, "    on_delete   = %s\n", hclString(fk.OnDelete))
	}
	if fk.OnUpdate != "" {
		fmt.Fprintf(w, "    on_update   = %s\n", hclString(fk.OnUpdate))
	}
	fmt.Fprintln(w, "  }")
}

func writeCheck(ck *schema.Check, w io.Writer) {
	fmt.Fprintf(w, "  check %s {\n", hclString(ck.Name))
	fmt.Fprintf(w, "    expr = %s\n", hclString(ck.Expr))
	fmt.Fprintln(w, "  }")
}

func quoteList(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = hclString(item)
	}
	return strings.Join(quoted, ", ")
}

// bareIdentRe matches type keywords that can be written unquoted (type = integer).
var bareIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// hclString returns s as an HCL quoted string literal that parses back to exactly s.
//
// HCL quoted strings are templates, so the template introducers ${ and %{ are escaped
// by doubling their first character ($${ and %%{). Quotes, backslashes, newlines, tabs
// and other non-printable characters use only the escapes HCL accepts (\n \r \t \"
// \\ \uNNNN \UNNNNNNNN). Block labels such as table "..." are not templates, but HCL
// decodes them with the same escapes and rejects an unescaped ${ or %{ in them, so the
// same encoding is used for labels.
func hclString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '$', '%':
			b.WriteRune(r)
			if i+1 < len(s) && s[i+1] == '{' {
				b.WriteRune(r)
			}
		default:
			switch {
			case unicode.IsPrint(r):
				b.WriteRune(r)
			case r <= 0xFFFF:
				fmt.Fprintf(&b, `\u%04x`, r)
			default:
				fmt.Fprintf(&b, `\U%08x`, r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
