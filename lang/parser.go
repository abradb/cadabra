package lang

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/gohcl"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"

	"github.com/abradb/cadabra/schema"
)

// hclRoot is the top-level structure of a .cadabra file.
type hclRoot struct {
	Databases []hclDatabase `hcl:"db,block"`
	Tables    []hclTable    `hcl:"table,block"`
	Enums     []hclEnum     `hcl:"enum,block"`
	Views     []hclView     `hcl:"view,block"`

	MaterializedViews []hclMaterializedView `hcl:"materialized_view,block"`
	Sequences         []hclSequence         `hcl:"sequence,block"`
	Extensions        []hclExtension        `hcl:"extension,block"`
	Functions         []hclFunction         `hcl:"function,block"`
	Procedures        []hclFunction         `hcl:"procedure,block"`
	Lint              []hclLint             `hcl:"lint,block"`
}

// hclLint is the lint block, which sets the severity and options of lint rules.
type hclLint struct {
	Rules []hclLintRule `hcl:"rule,block"`
}

// hclLintRule is a rule block in the lint block. Its attributes depend on the rule, so
// the lint package checks them.
type hclLintRule struct {
	Name   string   `hcl:"name,label"`
	Remain hcl.Body `hcl:",remain"`
}

// hclLintIgnore is a lint_ignore block: a lint rule not to report for the object it is
// in, and why.
type hclLintIgnore struct {
	Rule   string `hcl:"rule,label"`
	Reason string `hcl:"reason"`
}

// hclFunction is a function or procedure block. Its arguments, result and body are raw
// SQL.
type hclFunction struct {
	Name          string            `hcl:"name,label"`
	SchemaName    *string           `hcl:"schema,optional"`
	Language      *string           `hcl:"language,optional"`
	Args          []hclArg          `hcl:"arg,block"`
	Returns       *string           `hcl:"returns,optional"`
	Body          string            `hcl:"body"`
	Volatility    *string           `hcl:"volatility,optional"`
	Strict        *bool             `hcl:"strict,optional"`
	Parallel      *string           `hcl:"parallel,optional"`
	Leakproof     *bool             `hcl:"leakproof,optional"`
	Set           map[string]string `hcl:"set,optional"`
	Security      *string           `hcl:"security,optional"`
	Deterministic *bool             `hcl:"deterministic,optional"`
	DataAccess    *string           `hcl:"data_access,optional"`
	LintIgnores   []hclLintIgnore   `hcl:"lint_ignore,block"`
}

type hclArg struct {
	Name    string  `hcl:"name,label"`
	Type    string  `hcl:"type"`
	Mode    *string `hcl:"mode,optional"`
	Default *string `hcl:"default,optional"`
}

type hclExtension struct {
	Name       string  `hcl:"name,label"`
	SchemaName *string `hcl:"schema,optional"`
	Version    *string `hcl:"version,optional"`
}

type hclSequence struct {
	Name       string  `hcl:"name,label"`
	SchemaName *string `hcl:"schema,optional"`
	Type       *string `hcl:"type,optional"`
	Start      *int64  `hcl:"start,optional"`
	Increment  *int64  `hcl:"increment,optional"`
	MinValue   *int64  `hcl:"min_value,optional"`
	MaxValue   *int64  `hcl:"max_value,optional"`
	Cache      *int64  `hcl:"cache,optional"`
	Cycle      *bool   `hcl:"cycle,optional"`
	OwnedBy    *string `hcl:"owned_by,optional"`
}

type hclMaterializedView struct {
	Name       string     `hcl:"name,label"`
	SchemaName *string    `hcl:"schema,optional"`
	As         string     `hcl:"as"`
	WithData   *bool      `hcl:"with_data,optional"`
	Indexes    []hclIndex `hcl:"index,block"`

	LintIgnores []hclLintIgnore `hcl:"lint_ignore,block"`
}

type hclView struct {
	Name        string       `hcl:"name,label"`
	SchemaName  *string      `hcl:"schema,optional"`
	As          string       `hcl:"as"`
	SQLSecurity *string      `hcl:"sql_security,optional"`
	Triggers    []hclTrigger `hcl:"trigger,block"`

	LintIgnores []hclLintIgnore `hcl:"lint_ignore,block"`
}

type hclDatabase struct {
	Type   string   `hcl:"type,label"`
	Remain hcl.Body `hcl:",remain"`
}

type hclEnum struct {
	Name       string   `hcl:"name,label"`
	SchemaName *string  `hcl:"schema,optional"`
	Values     []string `hcl:"values"`
}

type hclTable struct {
	Name        string          `hcl:"name,label"`
	SchemaName  *string         `hcl:"schema,optional"`
	PrimaryKey  []string        `hcl:"primary_key,optional"`
	Charset     *string         `hcl:"charset,optional"`
	Collation   *string         `hcl:"collation,optional"`
	Columns     []hclColumn     `hcl:"column,block"`
	Indexes     []hclIndex      `hcl:"index,block"`
	ForeignKeys []hclForeignKey `hcl:"foreign_key,block"`
	Checks      []hclCheck      `hcl:"check,block"`
	Triggers    []hclTrigger    `hcl:"trigger,block"`
	LintIgnores []hclLintIgnore `hcl:"lint_ignore,block"`
}

// hclTrigger is a trigger block, in a table or view block. function is a string,
// "name" or "schema.name", or a reference to a function block, function.name.
type hclTrigger struct {
	Name     string   `hcl:"name,label"`
	Timing   string   `hcl:"timing"`
	Events   []string `hcl:"events"`
	ForEach  *string  `hcl:"for_each,optional"`
	Columns  []string `hcl:"columns,optional"`
	When     *string  `hcl:"when,optional"`
	Function *string  `hcl:"function,optional"`
	Args     []string `hcl:"args,optional"`
	OldTable *string  `hcl:"old_table,optional"`
	NewTable *string  `hcl:"new_table,optional"`
	Body     *string  `hcl:"body,optional"`
}

type hclColumn struct {
	Name       string  `hcl:"name,label"`
	Type       string  `hcl:"type"`
	NotNull    *bool   `hcl:"not_null,optional"`
	Unique     *bool   `hcl:"unique,optional"`
	PrimaryKey *bool   `hcl:"primary_key,optional"`
	Default    *string `hcl:"default,optional"`
	Comment    *string `hcl:"comment,optional"`
	Generated  *string `hcl:"generated,optional"`
	Computed   *string `hcl:"computed,optional"`
	Stored     *bool   `hcl:"stored,optional"`
	OnUpdate   *string `hcl:"on_update,optional"`
	Charset    *string `hcl:"charset,optional"`
	Collation  *string `hcl:"collation,optional"`

	LintIgnores []hclLintIgnore `hcl:"lint_ignore,block"`
}

type hclIndex struct {
	Name    string   `hcl:"name,label"`
	Columns []string `hcl:"columns"`
	Unique  *bool    `hcl:"unique,optional"`
	Where   *string  `hcl:"where,optional"`

	LintIgnores []hclLintIgnore `hcl:"lint_ignore,block"`
}

type hclForeignKey struct {
	Name       string   `hcl:"name,label"`
	Columns    []string `hcl:"columns"`
	References string   `hcl:"references"`
	RefSchema  *string  `hcl:"ref_schema,optional"`
	RefColumns []string `hcl:"ref_columns"`
	OnDelete   *string  `hcl:"on_delete,optional"`
	OnUpdate   *string  `hcl:"on_update,optional"`

	LintIgnores []hclLintIgnore `hcl:"lint_ignore,block"`
}

type hclCheck struct {
	Name string `hcl:"name,label"`
	Expr string `hcl:"expr"`

	LintIgnores []hclLintIgnore `hcl:"lint_ignore,block"`
}

// buildEvalContext creates an HCL eval context with custom functions
// and all generic type keywords registered as variables.
// This allows bare identifiers like `type = serial` to evaluate to "serial".
func buildEvalContext() *hcl.EvalContext {
	vars := TypeKeywordVariables()

	// Add boolean values for HCL
	vars["true"] = cty.True
	vars["false"] = cty.False

	return &hcl.EvalContext{
		Functions: Functions(),
		Variables: vars,
	}
}

// ParseDir parses all .cadabra files in a directory and returns a unified Schema.
func ParseDir(dir string) (*schema.Schema, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "*.cadabra"))
	if err != nil {
		return nil, fmt.Errorf("failed to list schema files: %w", err)
	}

	// Filter out directories (e.g., .cadabra/)
	var files []string
	for _, f := range matches {
		info, err := os.Stat(f)
		if err != nil || info.IsDir() {
			continue
		}
		files = append(files, f)
	}

	if len(files) == 0 {
		return nil, fmt.Errorf("no .cadabra files found in %s", dir)
	}

	parser := hclparse.NewParser()
	var bodies []hcl.Body

	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", file, err)
		}
		hclFile, diags := parser.ParseHCL(src, file)
		if diags.HasErrors() {
			return nil, fmt.Errorf("syntax error:\n%s", formatDiagnostics(diags))
		}
		bodies = append(bodies, hclFile.Body)
	}

	// Merge all file bodies into one
	merged := hcl.MergeBodies(bodies)
	s, err := decodeBody(merged, columnSources(bodies))
	if err != nil {
		return nil, err
	}
	setSources(s, bodies)
	return s, nil
}

// sourceSchema finds the table and enum blocks of a file, to record where each is.
var sourceSchema = &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
	{Type: "table", LabelNames: []string{"name"}},
	{Type: "enum", LabelNames: []string{"name"}},
	{Type: "view", LabelNames: []string{"name"}},
	{Type: "materialized_view", LabelNames: []string{"name"}},
	{Type: "sequence", LabelNames: []string{"name"}},
	{Type: "extension", LabelNames: []string{"name"}},
	{Type: "function", LabelNames: []string{"name"}},
	{Type: "procedure", LabelNames: []string{"name"}},
	{Type: "lint"},
}}

// setSources records the file and line each table, enum and view is declared at, for
// validation messages. The merged body decodes blocks file by file in order, so the
// n-th table block found here is the n-th table decoded.
func setSources(s *schema.Schema, bodies []hcl.Body) {
	sources := map[string][]string{}
	for _, body := range bodies {
		content, _, _ := body.PartialContent(sourceSchema)
		if content == nil {
			return
		}
		for _, b := range content.Blocks {
			src := fmt.Sprintf("%s:%d", filepath.Base(b.DefRange.Filename), b.DefRange.Start.Line)
			sources[b.Type] = append(sources[b.Type], src)
		}
	}
	tables, enums := sources["table"], sources["enum"]
	if s.Lint != nil && len(sources["lint"]) > 0 {
		s.Lint.Source = sources["lint"][0]
	}
	// Functions are decoded before procedures.
	if fns := append(sources["function"], sources["procedure"]...); len(fns) == len(s.Functions) {
		for i, f := range s.Functions {
			f.Source = fns[i]
		}
	}
	if exts := sources["extension"]; len(exts) == len(s.Extensions) {
		for i, e := range s.Extensions {
			e.Source = exts[i]
		}
	}
	if seqs := sources["sequence"]; len(seqs) == len(s.Sequences) {
		for i, seq := range s.Sequences {
			seq.Source = seqs[i]
		}
	}
	// Views are decoded before materialized views.
	if views := append(sources["view"], sources["materialized_view"]...); len(views) == len(s.Views) {
		for i, v := range s.Views {
			v.Source = views[i]
		}
	}
	if len(tables) == len(s.Tables) {
		for i, t := range s.Tables {
			t.Source = tables[i]
		}
	}
	if len(enums) == len(s.Enums) {
		for i, e := range s.Enums {
			e.Source = enums[i]
		}
	}
}

// ParseBytes parses HCL source bytes (for testing).
func ParseBytes(src []byte, filename string) (*schema.Schema, error) {
	parser := hclparse.NewParser()
	hclFile, diags := parser.ParseHCL(src, filename)
	if diags.HasErrors() {
		return nil, fmt.Errorf("syntax error:\n%s", formatDiagnostics(diags))
	}
	s, err := decodeBody(hclFile.Body, columnSources([]hcl.Body{hclFile.Body}))
	if err != nil {
		return nil, err
	}
	setSources(s, []hcl.Body{hclFile.Body})
	return s, nil
}

// decodeBody decodes the merged body of the schema files. columns gives, for the n-th
// table block, where each of its columns is declared, for error messages.
func decodeBody(body hcl.Body, columns []map[string]string) (*schema.Schema, error) {
	var root hclRoot

	evalCtx := buildEvalContext()
	evalCtx.Variables["function"] = functionReferences(body)

	diags := gohcl.DecodeBody(body, evalCtx, &root)
	if diags.HasErrors() {
		return nil, fmt.Errorf("invalid schema file:\n%s", formatDiagnostics(diags))
	}

	result := &schema.Schema{}

	// Parse database
	if len(root.Databases) > 1 {
		return nil, fmt.Errorf("only one db block is allowed")
	}
	if len(root.Databases) == 1 {
		database, err := decodeDatabase(root.Databases[0], evalCtx)
		if err != nil {
			return nil, err
		}
		result.Database = *database
	}

	if len(root.Lint) > 1 {
		return nil, fmt.Errorf("only one lint block is allowed")
	}
	if len(root.Lint) == 1 {
		lint, err := decodeLint(root.Lint[0], evalCtx)
		if err != nil {
			return nil, err
		}
		result.Lint = lint
	}

	// Parse enums
	for _, he := range root.Enums {
		result.Enums = append(result.Enums, decodeEnum(he))
	}

	// Parse views
	for _, hv := range root.Views {
		v := decodeView(hv.Name, hv.SchemaName, hv.As)
		if hv.SQLSecurity != nil {
			v.SQLSecurity = strings.ToLower(strings.TrimSpace(*hv.SQLSecurity))
		}
		for _, ht := range hv.Triggers {
			v.Triggers = append(v.Triggers, decodeTrigger(ht))
		}
		v.LintIgnores = decodeLintIgnores(hv.LintIgnores)
		result.Views = append(result.Views, v)
	}
	for _, hm := range root.MaterializedViews {
		v := decodeView(hm.Name, hm.SchemaName, hm.As)
		v.Materialized = true
		v.WithNoData = hm.WithData != nil && !*hm.WithData
		for _, hi := range hm.Indexes {
			v.Indexes = append(v.Indexes, decodeIndex(hi))
		}
		v.LintIgnores = decodeLintIgnores(hm.LintIgnores)
		result.Views = append(result.Views, v)
	}

	// Parse extensions
	for _, he := range root.Extensions {
		e := &schema.Extension{Name: he.Name}
		if he.SchemaName != nil {
			e.SchemaName = *he.SchemaName
		}
		if he.Version != nil {
			e.Version = *he.Version
		}
		result.Extensions = append(result.Extensions, e)
	}

	// Parse functions
	for _, hf := range root.Functions {
		result.Functions = append(result.Functions, decodeFunction(hf, false))
	}
	for _, hp := range root.Procedures {
		result.Functions = append(result.Functions, decodeFunction(hp, true))
	}

	// Parse sequences
	for _, hs := range root.Sequences {
		seq := &schema.Sequence{Name: hs.Name, SchemaName: "public", Start: hs.Start, Increment: hs.Increment,
			MinValue: hs.MinValue, MaxValue: hs.MaxValue, Cache: hs.Cache}
		if hs.SchemaName != nil {
			seq.SchemaName = *hs.SchemaName
		}
		if hs.Type != nil {
			seq.Type = *hs.Type
		}
		if hs.Cycle != nil {
			seq.Cycle = *hs.Cycle
		}
		if hs.OwnedBy != nil {
			seq.OwnedBy = *hs.OwnedBy
		}
		result.Sequences = append(result.Sequences, seq)
	}

	// Parse tables
	for i, ht := range root.Tables {
		table, err := decodeTable(ht)
		if err != nil {
			var ce *columnError
			if errors.As(err, &ce) && i < len(columns) && columns[i][ce.column] != "" {
				return nil, fmt.Errorf("%s: table %q: %w", columns[i][ce.column], ht.Name, err)
			}
			return nil, fmt.Errorf("table %q: %w", ht.Name, err)
		}
		result.Tables = append(result.Tables, table)
	}

	// enum.<name> column types refer to the enum blocks; record which one's schema.
	schema.ResolveEnumTypes(result)

	return result, nil
}

func decodeDatabase(hd hclDatabase, ctx *hcl.EvalContext) (*schema.DatabaseConfig, error) {
	database := &schema.DatabaseConfig{
		Type:   hd.Type,
		Config: make(map[string]string),
	}

	// Decode remaining attributes dynamically
	attrs, diags := hd.Remain.JustAttributes()
	if diags.HasErrors() {
		return nil, fmt.Errorf("db %q block:\n%s", hd.Type, formatDiagnostics(diags))
	}

	for name, attr := range attrs {
		val, diags := attr.Expr.Value(ctx)
		if diags.HasErrors() {
			return nil, fmt.Errorf("db %q block, %s:\n%s", hd.Type, name, formatDiagnostics(diags))
		}

		switch val.Type() {
		case cty.String:
			database.Config[name] = val.AsString()
		case cty.Number:
			bf := val.AsBigFloat()
			if bf.IsInt() {
				i, _ := bf.Int64()
				database.Config[name] = fmt.Sprintf("%d", i)
			} else {
				database.Config[name] = bf.Text('f', -1)
			}
		default:
			database.Config[name] = val.GoString()
		}
	}

	return database, nil
}

// decodeFunction returns a function or procedure, with its keywords in lower case and
// the databases' defaults ("volatile", "unsafe", "contains sql", an argument's "in")
// written as "".
func decodeFunction(hf hclFunction, procedure bool) *schema.Function {
	lower := func(p *string, defaults ...string) string {
		if p == nil {
			return ""
		}
		v := strings.ToLower(strings.Join(strings.Fields(*p), " "))
		for _, d := range defaults {
			if v == d {
				return ""
			}
		}
		return v
	}
	f := &schema.Function{
		Name:          hf.Name,
		SchemaName:    "public",
		Procedure:     procedure,
		Language:      lower(hf.Language),
		Body:          hf.Body,
		Volatility:    lower(hf.Volatility, "volatile"),
		Parallel:      lower(hf.Parallel, "unsafe"),
		Security:      lower(hf.Security),
		DataAccess:    lower(hf.DataAccess, "contains sql"),
		Set:           hf.Set,
		Strict:        hf.Strict != nil && *hf.Strict,
		Leakproof:     hf.Leakproof != nil && *hf.Leakproof,
		Deterministic: hf.Deterministic != nil && *hf.Deterministic,
		LintIgnores:   decodeLintIgnores(hf.LintIgnores),
	}
	if hf.SchemaName != nil {
		f.SchemaName = *hf.SchemaName
	}
	if hf.Returns != nil {
		f.Returns = strings.TrimSpace(*hf.Returns)
	}
	for _, ha := range hf.Args {
		a := schema.FunctionArg{Name: ha.Name, Type: strings.TrimSpace(strings.TrimPrefix(ha.Type, nativePrefix)),
			Mode: lower(ha.Mode, "in"), Default: ha.Default}
		f.Args = append(f.Args, a)
	}
	return f
}

// functionReferences returns the value of the variable function, an object with an
// attribute for each function block, so that a trigger can refer to the function it
// executes as function.name. Its value is the function's name, qualified with its
// schema unless functions of that name are declared in several schemas.
func functionReferences(body hcl.Body) cty.Value {
	content, _, _ := body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
		{Type: "function", LabelNames: []string{"name"}}}})
	schemas := map[string]map[string]bool{}
	if content != nil {
		for _, b := range content.Blocks {
			name := b.Labels[0]
			schemaName := "public"
			if attrs, _, _ := b.Body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "schema"}}}); attrs != nil {
				if a := attrs.Attributes["schema"]; a != nil {
					if v, diags := a.Expr.Value(nil); !diags.HasErrors() && v.Type() == cty.String && v.IsKnown() && !v.IsNull() {
						schemaName = v.AsString()
					}
				}
			}
			if schemas[name] == nil {
				schemas[name] = map[string]bool{}
			}
			schemas[name][schemaName] = true
		}
	}
	if len(schemas) == 0 {
		return cty.EmptyObjectVal
	}
	refs := map[string]cty.Value{}
	for name, in := range schemas {
		ref := schema.JoinFunctionName("", name)
		if len(in) == 1 {
			for s := range in {
				ref = schema.JoinFunctionName(s, name)
			}
		}
		refs[name] = cty.StringVal(ref)
	}
	return cty.ObjectVal(refs)
}

// decodeTrigger returns a trigger, with its keywords in lower case.
func decodeTrigger(ht hclTrigger) *schema.Trigger {
	lower := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	t := &schema.Trigger{Name: ht.Name, Timing: lower(strings.ReplaceAll(ht.Timing, "_", " ")), Columns: ht.Columns,
		Args: ht.Args}
	for _, e := range ht.Events {
		t.Events = append(t.Events, lower(e))
	}
	if ht.ForEach != nil {
		t.ForEach = lower(*ht.ForEach)
	}
	if ht.When != nil {
		t.When = strings.TrimSpace(*ht.When)
	}
	if ht.Function != nil {
		t.FunctionSchema, t.FunctionName = schema.SplitFunctionName(strings.TrimSuffix(strings.TrimSpace(*ht.Function), "()"))
	}
	if ht.OldTable != nil {
		t.OldTable = *ht.OldTable
	}
	if ht.NewTable != nil {
		t.NewTable = *ht.NewTable
	}
	if ht.Body != nil {
		t.Body = *ht.Body
	}
	return t
}

func decodeEnum(he hclEnum) *schema.Enum {
	e := &schema.Enum{
		Name:       he.Name,
		SchemaName: "public",
		Values:     he.Values,
	}
	if he.SchemaName != nil {
		e.SchemaName = *he.SchemaName
	}
	return e
}

// decodeView returns a view. A trailing semicolon after its query is left out, as
// cadabra adds the statement's own.
func decodeView(name string, schemaName *string, as string) *schema.View {
	v := &schema.View{
		Name:       name,
		SchemaName: "public",
		Definition: strings.TrimRight(strings.TrimSpace(as), "; \t\r\n"),
	}
	if schemaName != nil {
		v.SchemaName = *schemaName
	}
	return v
}

func decodeTable(ht hclTable) (*schema.Table, error) {
	table := &schema.Table{
		Name:        ht.Name,
		SchemaName:  "public", // default
		LintIgnores: decodeLintIgnores(ht.LintIgnores),
	}

	if ht.SchemaName != nil {
		table.SchemaName = *ht.SchemaName
	}
	if ht.Charset != nil {
		table.Charset = *ht.Charset
	}
	if ht.Collation != nil {
		table.Collation = *ht.Collation
	}

	// Parse columns
	for _, hc := range ht.Columns {
		col, err := decodeColumn(hc)
		if err != nil {
			return nil, &columnError{column: hc.Name, err: err}
		}
		table.Columns = append(table.Columns, col)

		// Collect primary key columns. Both databases make them NOT NULL.
		if col.PrimaryKey {
			table.PrimaryKey = append(table.PrimaryKey, col.Name)
			col.NotNull = true
		}
	}

	// A table-level primary_key lists the key's columns in key order, for keys whose
	// order differs from the column order.
	if ht.PrimaryKey != nil {
		if len(table.PrimaryKey) > 0 {
			return nil, fmt.Errorf("primary key is declared both with the table's primary_key and on columns; use one or the other")
		}
		if len(ht.PrimaryKey) == 0 {
			return nil, fmt.Errorf("primary_key must list at least one column")
		}
		for _, name := range ht.PrimaryKey {
			col := findColumn(table, name)
			if col == nil {
				return nil, fmt.Errorf("primary_key column %q is not a column of the table", name)
			}
			col.PrimaryKey = true
			col.NotNull = true
		}
		table.PrimaryKey = ht.PrimaryKey
	}

	// Parse indexes
	for _, hi := range ht.Indexes {
		idx := decodeIndex(hi)
		table.Indexes = append(table.Indexes, idx)
	}

	// Parse foreign keys
	for _, hfk := range ht.ForeignKeys {
		fk := decodeForeignKey(hfk)
		// ref_schema defaults to the table's own schema.
		if fk.RefSchema == table.SchemaName {
			fk.RefSchema = ""
		}
		table.ForeignKeys = append(table.ForeignKeys, fk)
	}

	// Parse check constraints
	for _, hck := range ht.Checks {
		table.Checks = append(table.Checks, decodeCheck(hck))
	}

	for _, htr := range ht.Triggers {
		table.Triggers = append(table.Triggers, decodeTrigger(htr))
	}

	return table, nil
}

func decodeColumn(hc hclColumn) (*schema.Column, error) {
	if hc.Default != nil {
		// Written by inspect before version 0.5 for enums of another schema.
		def := schema.RepairLiteralSuffixes(*hc.Default)
		hc.Default = &def
	}
	col := &schema.Column{
		Name:      hc.Name,
		Default:   hc.Default,
		Comment:   hc.Comment,
		Generated: hc.Generated,
		Computed:  hc.Computed,
		OnUpdate:  hc.OnUpdate,

		LintIgnores: decodeLintIgnores(hc.LintIgnores),
	}
	if hc.Charset != nil {
		col.Charset = *hc.Charset
	}
	if hc.Collation != nil {
		col.Collation = *hc.Collation
	}
	if hc.Stored != nil {
		col.Stored = *hc.Stored
	}

	if hc.NotNull != nil {
		col.NotNull = *hc.NotNull
	}
	if hc.Unique != nil {
		col.Unique = *hc.Unique
	}
	if hc.PrimaryKey != nil {
		col.PrimaryKey = *hc.PrimaryKey
	}

	// Parse the type string. gohcl already evaluated it:
	//   bare keyword `serial` -> resolved via variable to "serial"
	//   string literal `"varchar(255)"` -> "varchar(255)"
	//   function call `native("JSONB[]")` -> "__native__:JSONB[]"
	colType, err := ParseColumnType(hc.Type)
	if err != nil {
		return nil, fmt.Errorf("type: %w", typeHint(err, hc.Type))
	}
	col.Type = colType

	// Identity and serial columns are always NOT NULL in the database, so declare
	// them that way too. Otherwise every plan would try to drop the constraint.
	if col.Generated != nil || colType.Generic == "serial" || colType.Generic == "bigserial" {
		col.NotNull = true
	}

	return col, nil
}

func decodeIndex(hi hclIndex) *schema.Index {
	idx := &schema.Index{
		Name:        hi.Name,
		Columns:     hi.Columns,
		LintIgnores: decodeLintIgnores(hi.LintIgnores),
	}
	if hi.Unique != nil {
		idx.Unique = *hi.Unique
	}
	if hi.Where != nil {
		idx.Where = schema.RepairLiteralSuffixes(*hi.Where)
	}
	return idx
}

func decodeForeignKey(hfk hclForeignKey) *schema.ForeignKey {
	fk := &schema.ForeignKey{
		Name:       hfk.Name,
		Columns:    hfk.Columns,
		References: hfk.References,
		RefColumns: hfk.RefColumns,

		LintIgnores: decodeLintIgnores(hfk.LintIgnores),
	}
	if hfk.RefSchema != nil {
		fk.RefSchema = *hfk.RefSchema
	}
	if hfk.OnDelete != nil {
		fk.OnDelete = normalizeAction(*hfk.OnDelete)
	}
	if hfk.OnUpdate != nil {
		fk.OnUpdate = normalizeAction(*hfk.OnUpdate)
	}
	return fk
}

// normalizeAction lower-cases a referential action and collapses its spacing. NO ACTION
// is the default, which databases report as no action at all, so it becomes "".
func normalizeAction(action string) string {
	a := strings.Join(strings.Fields(strings.ToLower(action)), " ")
	if a == "no action" {
		return ""
	}
	return a
}

func decodeCheck(hck hclCheck) *schema.Check {
	return &schema.Check{
		Name:        hck.Name,
		Expr:        schema.RepairLiteralSuffixes(hck.Expr),
		LintIgnores: decodeLintIgnores(hck.LintIgnores),
	}
}

// decodeLint returns the lint block's rule settings. The lint package checks the rule
// names, severities and options.
func decodeLint(hl hclLint, ctx *hcl.EvalContext) (*schema.LintConfig, error) {
	cfg := &schema.LintConfig{}
	for _, hr := range hl.Rules {
		attrs, diags := hr.Remain.JustAttributes()
		if diags.HasErrors() {
			return nil, fmt.Errorf("lint rule %q:\n%s", hr.Name, formatDiagnostics(diags))
		}
		r := schema.LintRuleConfig{Name: hr.Name, Options: map[string]string{}}
		if rng := hr.Remain.MissingItemRange(); rng.Filename != "" {
			r.Source = fmt.Sprintf("%s:%d", filepath.Base(rng.Filename), rng.Start.Line)
		}
		for name, attr := range attrs {
			val, diags := attr.Expr.Value(ctx)
			if diags.HasErrors() {
				return nil, fmt.Errorf("lint rule %q, %s:\n%s", hr.Name, name, formatDiagnostics(diags))
			}
			var text string
			switch {
			case val.IsNull() || !val.IsKnown():
				return nil, fmt.Errorf("lint rule %q: %s has no value", hr.Name, name)
			case val.Type() == cty.String:
				text = val.AsString()
			case val.Type() == cty.Number:
				text = val.AsBigFloat().Text('f', -1)
			case val.Type() == cty.Bool:
				text = fmt.Sprint(val.True())
			default:
				return nil, fmt.Errorf("lint rule %q: %s must be a string or a number", hr.Name, name)
			}
			if name == "severity" {
				r.Severity = text
				continue
			}
			r.Options[name] = text
		}
		cfg.Rules = append(cfg.Rules, r)
	}
	return cfg, nil
}

func decodeLintIgnores(his []hclLintIgnore) []schema.LintIgnore {
	var out []schema.LintIgnore
	for _, hi := range his {
		out = append(out, schema.LintIgnore{Rule: hi.Rule, Reason: hi.Reason})
	}
	return out
}

func findColumn(t *schema.Table, name string) *schema.Column {
	for _, c := range t.Columns {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// columnError is an error in a column block.
type columnError struct {
	column string
	err    error
}

func (e *columnError) Error() string { return fmt.Sprintf("column %q: %v", e.column, e.err) }
func (e *columnError) Unwrap() error { return e.err }

// typeHint adds advice to an error parsing a column type: the generic type the name is
// probably a typo of, and native() for types specific to a database.
func typeHint(err error, raw string) error {
	name := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.Index(name, "("); i >= 0 {
		name = strings.TrimSpace(name[:i])
	}
	hint := fmt.Sprintf(`use native(%q) for a type specific to your database`, strings.TrimSpace(raw))
	if s := closestType(name); s != "" {
		hint = fmt.Sprintf("did you mean %s? Or %s", s, hint)
	}
	return fmt.Errorf("%w\n  Hint: %s", err, hint)
}

// columnBlockSchema finds the column blocks of a table block.
var columnBlockSchema = &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
	{Type: "column", LabelNames: []string{"name"}},
}}

// columnSources returns, for each table block in order, where each of its columns is
// declared ("schema.cadabra:12"), for error messages.
func columnSources(bodies []hcl.Body) []map[string]string {
	var out []map[string]string
	for _, body := range bodies {
		content, _, _ := body.PartialContent(sourceSchema)
		if content == nil {
			continue
		}
		for _, b := range content.Blocks {
			if b.Type != "table" {
				continue
			}
			cols := map[string]string{}
			if inner, _, _ := b.Body.PartialContent(columnBlockSchema); inner != nil {
				for _, cb := range inner.Blocks {
					cols[cb.Labels[0]] = fmt.Sprintf("%s:%d", cb.DefRange.Filename, cb.DefRange.Start.Line)
				}
			}
			out = append(out, cols)
		}
	}
	return out
}
