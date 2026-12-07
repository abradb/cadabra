package lang

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/abradb/cadabra/schema"
)

// PasswordEnvVar is the environment variable the db block written by WriteSchema reads
// the password from.
const PasswordEnvVar = "DB_PASSWORD"

// WriteSchema writes a Schema as HCL text to the given writer.
// Used by the inspect command to reverse-engineer DB -> .cadabra files.
//
// The password is never written. If the db config has one, the db block reads it with
// env("DB_PASSWORD") instead.
func WriteSchema(s *schema.Schema, w io.Writer) error {
	var blocks []string
	if s.Database.Type != "" {
		var b bytes.Buffer
		writeDatabase(s.Database, &b)
		blocks = append(blocks, b.String())
	}
	for _, e := range s.Extensions {
		var b bytes.Buffer
		writeExtension(e, &b)
		blocks = append(blocks, b.String())
	}
	for _, e := range s.Enums {
		var b bytes.Buffer
		writeEnum(e, &b)
		blocks = append(blocks, b.String())
	}
	for _, seq := range s.Sequences {
		var b bytes.Buffer
		writeSequence(seq, &b)
		blocks = append(blocks, b.String())
	}
	for _, f := range s.Functions {
		var b bytes.Buffer
		writeFunction(s.Database.Type, f, &b)
		blocks = append(blocks, b.String())
	}
	for _, t := range s.Tables {
		var b bytes.Buffer
		if err := writeTable(s, t, &b); err != nil {
			return err
		}
		blocks = append(blocks, b.String())
	}
	for _, v := range s.Views {
		var b bytes.Buffer
		writeView(v, &b)
		blocks = append(blocks, b.String())
	}

	// Align the = signs of each block, as terraform fmt does. Formatting only changes
	// spacing, never the tokens, so the escaping of every value stays as written.
	_, err := w.Write(hclwrite.Format([]byte(strings.Join(blocks, "\n"))))
	return err
}

// dbKeyOrder is the order of the well-known db block settings; any others follow
// alphabetically.
var dbKeyOrder = []string{"host", "port", "user", "password", "name"}

// hclIdentRe matches names that can be written as HCL attribute names.
var hclIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

func writeDatabase(db schema.DatabaseConfig, w io.Writer) {
	fmt.Fprintf(w, "db %s {\n", hclString(db.Type))

	rank := make(map[string]int, len(dbKeyOrder))
	for i, k := range dbKeyOrder {
		rank[k] = i
	}
	keys := make([]string, 0, len(db.Config))
	for k := range db.Config {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, iKnown := rank[keys[i]]
		rj, jKnown := rank[keys[j]]
		switch {
		case iKnown && jKnown:
			return ri < rj
		case iKnown != jKnown:
			return iKnown
		default:
			return keys[i] < keys[j]
		}
	})

	for _, k := range keys {
		v := db.Config[k]
		switch {
		case k == "password":
			if v != "" {
				fmt.Fprintf(w, "  password = env(%s)\n", hclString(PasswordEnvVar))
			}
		case strings.Contains(strings.ToLower(k), "password"):
			// Other secrets (e.g. an sslpassword query parameter) are left out entirely.
		case !hclIdentRe.MatchString(k):
			// Not a valid attribute name, so it can't be a setting cadabra reads.
		default:
			fmt.Fprintf(w, "  %s = %s\n", k, hclString(v))
		}
	}
	fmt.Fprintln(w, "}")
}

func writeExtension(e *schema.Extension, w io.Writer) {
	fmt.Fprintf(w, "extension %s {\n", hclString(e.Name))
	if e.SchemaName != "" && e.SchemaName != "public" {
		fmt.Fprintf(w, "  schema = %s\n", hclString(e.SchemaName))
	}
	if e.Version != "" {
		fmt.Fprintf(w, "  version = %s\n", hclString(e.Version))
	}
	fmt.Fprintln(w, "}")
}

// writeFunction writes a function or procedure block, with only the attributes that
// aren't the database's defaults.
func writeFunction(dbType string, f *schema.Function, w io.Writer) {
	fmt.Fprintf(w, "%s %s {\n", f.Kind(), hclString(f.Name))
	if f.SchemaName != "" && f.SchemaName != "public" {
		fmt.Fprintf(w, "  schema = %s\n", hclString(f.SchemaName))
	}
	if f.Language != "" {
		fmt.Fprintf(w, "  language = %s\n", hclString(f.Language))
	}
	for _, a := range f.Args {
		fmt.Fprintf(w, "  arg %s {\n", hclString(a.Name))
		fmt.Fprintf(w, "    type = %s\n", hclString(a.Type))
		if a.Mode != "" {
			fmt.Fprintf(w, "    mode = %s\n", hclString(a.Mode))
		}
		if a.Default != nil {
			fmt.Fprintf(w, "    default = %s\n", hclString(*a.Default))
		}
		fmt.Fprintln(w, "  }")
	}
	if f.Returns != "" {
		fmt.Fprintf(w, "  returns = %s\n", hclString(f.Returns))
	}
	for _, attr := range []struct{ name, value string }{{"volatility", f.Volatility}, {"parallel", f.Parallel},
		{"data_access", f.DataAccess}} {
		if attr.value != "" {
			fmt.Fprintf(w, "  %s = %s\n", attr.name, hclString(attr.value))
		}
	}
	for _, attr := range []struct {
		name  string
		value bool
	}{{"strict", f.Strict}, {"leakproof", f.Leakproof}, {"deterministic", f.Deterministic}} {
		if attr.value {
			fmt.Fprintf(w, "  %s = true\n", attr.name)
		}
	}
	// MySQL's default is definer, which inspect leaves out, as for views.
	if f.Security != "" && !(dbType == "mysql" && f.Security == "definer") {
		fmt.Fprintf(w, "  security = %s\n", hclString(f.Security))
	}
	if len(f.Set) > 0 {
		fmt.Fprintln(w, "  set = {")
		for _, name := range schema.SettingNames(f.Set) {
			key := name
			if !hclIdentRe.MatchString(name) {
				key = hclString(name)
			}
			fmt.Fprintf(w, "    %s = %s\n", key, hclString(f.Set[name]))
		}
		fmt.Fprintln(w, "  }")
	}
	fmt.Fprintf(w, "  body = %s\n", hclText(f.Body, "  "))
	fmt.Fprintln(w, "}")
}

// hclText returns s, such as a routine's body, as an HCL value that parses back to s,
// apart from a newline added at its end: a heredoc when s spans lines, so it reads as
// written, and otherwise a quoted string (see hclString). indent is the indentation of
// the attribute. The heredoc's lines are indented one level more, which <<- removes, or
// if that doesn't give s back (lines indented with tabs), not at all. A heredoc is used
// only when parsing it gives s back.
func hclText(s, indent string) string {
	if !strings.Contains(s, "\n") || strings.ContainsAny(s, "\r\x00") {
		return hclString(s)
	}
	for _, r := range s {
		if r != '\n' && r != '\t' && !unicode.IsPrint(r) {
			return hclString(s)
		}
	}
	marker := "EOT"
	for i := 1; ; i++ {
		clash := false
		for _, line := range strings.Split(s, "\n") {
			if strings.TrimSpace(line) == marker {
				clash = true
				break
			}
		}
		if !clash {
			break
		}
		marker = fmt.Sprintf("EOT%d", i)
	}
	escaped := strings.ReplaceAll(strings.ReplaceAll(s, "${", "$${"), "%{", "%%{")
	escaped = strings.TrimSuffix(escaped, "\n")
	want := strings.TrimSuffix(s, "\n") + "\n"
	lines := strings.Split(escaped, "\n")
	inner := indent + "  "
	indented := make([]string, len(lines))
	for i, line := range lines {
		if line != "" {
			line = inner + line
		}
		indented[i] = line
	}
	for _, text := range []string{
		"<<-" + marker + "\n" + strings.Join(indented, "\n") + "\n" + indent + marker,
		"<<" + marker + "\n" + escaped + "\n" + marker,
	} {
		if parsesTo(text, want) {
			return text
		}
	}
	return hclString(s)
}

// parsesTo reports whether an HCL value parses to want.
func parsesTo(value, want string) bool {
	f, diags := hclparse.NewParser().ParseHCL([]byte("x = "+value+"\n"), "check.hcl")
	if diags.HasErrors() {
		return false
	}
	attrs, diags := f.Body.JustAttributes()
	if diags.HasErrors() || attrs["x"] == nil {
		return false
	}
	v, diags := attrs["x"].Expr.Value(nil)
	return !diags.HasErrors() && v.Type() == cty.String && v.AsString() == want
}

func writeEnum(e *schema.Enum, w io.Writer) {
	fmt.Fprintf(w, "enum %s {\n", hclString(e.Name))
	if e.SchemaName != "" && e.SchemaName != "public" {
		fmt.Fprintf(w, "  schema = %s\n", hclString(e.SchemaName))
	}
	fmt.Fprintf(w, "  values = [%s]\n", quoteList(e.Values))
	fmt.Fprintln(w, "}")
}

// writeSequence writes a sequence with only the settings that aren't PostgreSQL's
// defaults.
func writeSequence(seq *schema.Sequence, w io.Writer) {
	m := schema.MinimalSequence(seq)
	fmt.Fprintf(w, "sequence %s {\n", hclString(m.Name))
	if m.SchemaName != "" && m.SchemaName != "public" {
		fmt.Fprintf(w, "  schema = %s\n", hclString(m.SchemaName))
	}
	if m.Type != "" {
		fmt.Fprintf(w, "  type = %s\n", hclString(m.Type))
	}
	for _, setting := range []struct {
		name  string
		value *int64
	}{{"start", m.Start}, {"increment", m.Increment}, {"min_value", m.MinValue}, {"max_value", m.MaxValue}, {"cache", m.Cache}} {
		if setting.value != nil {
			fmt.Fprintf(w, "  %s = %d\n", setting.name, *setting.value)
		}
	}
	if m.Cycle {
		fmt.Fprintln(w, "  cycle = true")
	}
	if m.OwnedBy != "" {
		fmt.Fprintf(w, "  owned_by = %s\n", hclString(m.OwnedBy))
	}
	fmt.Fprintln(w, "}")
}

func writeView(v *schema.View, w io.Writer) {
	block := "view"
	if v.Materialized {
		block = "materialized_view"
	}
	fmt.Fprintf(w, "%s %s {\n", block, hclString(v.Name))
	if v.SchemaName != "" && v.SchemaName != "public" {
		fmt.Fprintf(w, "  schema = %s\n", hclString(v.SchemaName))
	}
	fmt.Fprintf(w, "  as = %s\n", hclString(v.Definition))
	// MySQL's default is definer, which inspect leaves out.
	if v.SQLSecurity != "" && v.SQLSecurity != "definer" {
		fmt.Fprintf(w, "  sql_security = %s\n", hclString(v.SQLSecurity))
	}
	if v.Materialized && v.WithNoData {
		fmt.Fprintln(w, "  with_data = false")
	}
	for _, idx := range v.Indexes {
		writeIndex(idx, w)
	}
	for _, tr := range v.Triggers {
		writeTrigger(tr, w)
	}
	fmt.Fprintln(w, "}")
}

// writeTrigger writes a trigger block. Its function is written with its schema unless
// that is public, and a name with a dot in double quotes (see schema.JoinFunctionName).
func writeTrigger(t *schema.Trigger, w io.Writer) {
	fmt.Fprintf(w, "  trigger %s {\n", hclString(t.Name))
	fmt.Fprintf(w, "    timing = %s\n", hclString(t.Timing))
	fmt.Fprintf(w, "    events = [%s]\n", quoteList(schema.SortEvents(t.Events)))
	if len(t.Columns) > 0 {
		fmt.Fprintf(w, "    columns = [%s]\n", quoteList(t.Columns))
	}
	if t.ForEach != "" {
		fmt.Fprintf(w, "    for_each = %s\n", hclString(t.ForEach))
	}
	if t.When != "" {
		fmt.Fprintf(w, "    when = %s\n", hclString(t.When))
	}
	if t.FunctionName != "" {
		fnSchema := t.FunctionSchema
		if fnSchema == "public" {
			fnSchema = ""
		}
		fn := schema.JoinFunctionName(fnSchema, t.FunctionName)
		fmt.Fprintf(w, "    function = %s\n", hclString(fn))
	}
	if len(t.Args) > 0 {
		fmt.Fprintf(w, "    args = [%s]\n", quoteList(t.Args))
	}
	if t.OldTable != "" {
		fmt.Fprintf(w, "    old_table = %s\n", hclString(t.OldTable))
	}
	if t.NewTable != "" {
		fmt.Fprintf(w, "    new_table = %s\n", hclString(t.NewTable))
	}
	if t.Body != "" {
		fmt.Fprintf(w, "    body = %s\n", hclText(t.Body, "    "))
	}
	fmt.Fprintln(w, "  }")
}

func writeTable(s *schema.Schema, t *schema.Table, w io.Writer) error {
	fmt.Fprintf(w, "table %s {\n", hclString(t.Name))

	options := false
	if t.SchemaName != "" && t.SchemaName != "public" {
		fmt.Fprintf(w, "  schema = %s\n", hclString(t.SchemaName))
		options = true
	}
	if t.Charset != "" {
		fmt.Fprintf(w, "  charset = %s\n", hclString(t.Charset))
		options = true
	}
	if t.Collation != "" {
		fmt.Fprintf(w, "  collation = %s\n", hclString(t.Collation))
		options = true
	}
	if options {
		fmt.Fprintln(w, "")
	}

	// The primary key is written on its columns, unless its order differs from the
	// column order, which only the table-level primary_key can express.
	pkOnColumns := primaryKeyInColumnOrder(t)
	if !pkOnColumns {
		fmt.Fprintf(w, "  primary_key = [%s]\n", quoteList(t.PrimaryKey))
		fmt.Fprintln(w, "")
	}

	// Columns
	for _, col := range t.Columns {
		writeColumn(s, t, col, pkOnColumns && col.PrimaryKey, w)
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

	for _, tr := range t.Triggers {
		writeTrigger(tr, w)
	}

	fmt.Fprintln(w, "}")
	return nil
}

// primaryKeyInColumnOrder reports whether the primary key lists its columns in the
// order they appear in the table.
func primaryKeyInColumnOrder(t *schema.Table) bool {
	var inOrder []string
	pk := make(map[string]bool, len(t.PrimaryKey))
	for _, name := range t.PrimaryKey {
		pk[name] = true
	}
	for _, col := range t.Columns {
		if pk[col.Name] {
			inOrder = append(inOrder, col.Name)
		}
	}
	return strings.Join(inOrder, "\x00") == strings.Join(t.PrimaryKey, "\x00")
}

func writeColumn(s *schema.Schema, t *schema.Table, col *schema.Column, primaryKey bool, w io.Writer) {
	fmt.Fprintf(w, "  column %s {\n", hclString(col.Name))

	// Type. An enum reference names the enum's schema when enum.<name> would find
	// another enum, or none, from the table's schema.
	typeStr := col.Type.String()
	if _, ok := col.Type.EnumName(); ok {
		typeStr = s.EnumRef(col.Type, t.SchemaName)
	}
	if col.Type.Native != nil {
		fmt.Fprintf(w, "    type = native(%s)\n", hclString(typeStr))
	} else if !bareIdentRe.MatchString(typeStr) {
		fmt.Fprintf(w, "    type = %s\n", hclString(typeStr))
	} else {
		fmt.Fprintf(w, "    type = %s\n", typeStr)
	}

	if primaryKey {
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
	if col.OnUpdate != nil {
		fmt.Fprintf(w, "    on_update = %s\n", hclString(*col.OnUpdate))
	}
	if col.Charset != "" {
		fmt.Fprintf(w, "    charset = %s\n", hclString(col.Charset))
	}
	if col.Collation != "" {
		fmt.Fprintf(w, "    collation = %s\n", hclString(col.Collation))
	}
	if col.Computed != nil {
		fmt.Fprintf(w, "    computed = %s\n", hclString(*col.Computed))
		if col.Stored {
			fmt.Fprintln(w, "    stored = true")
		}
	}

	fmt.Fprintln(w, "  }")
}

func writeIndex(idx *schema.Index, w io.Writer) {
	fmt.Fprintf(w, "  index %s {\n", hclString(idx.Name))
	fmt.Fprintf(w, "    columns = [%s]\n", quoteList(idx.Columns))
	if idx.Unique {
		fmt.Fprintln(w, "    unique = true")
	}
	if idx.Where != "" {
		fmt.Fprintf(w, "    where = %s\n", hclString(idx.Where))
	}
	fmt.Fprintln(w, "  }")
}

func writeForeignKey(fk *schema.ForeignKey, w io.Writer) {
	fmt.Fprintf(w, "  foreign_key %s {\n", hclString(fk.Name))
	fmt.Fprintf(w, "    columns = [%s]\n", quoteList(fk.Columns))
	fmt.Fprintf(w, "    references = %s\n", hclString(fk.References))
	if fk.RefSchema != "" {
		fmt.Fprintf(w, "    ref_schema = %s\n", hclString(fk.RefSchema))
	}
	fmt.Fprintf(w, "    ref_columns = [%s]\n", quoteList(fk.RefColumns))
	if fk.OnDelete != "" {
		fmt.Fprintf(w, "    on_delete = %s\n", hclString(fk.OnDelete))
	}
	if fk.OnUpdate != "" {
		fmt.Fprintf(w, "    on_update = %s\n", hclString(fk.OnUpdate))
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
