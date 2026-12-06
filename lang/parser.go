package lang

import (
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
	Columns     []hclColumn     `hcl:"column,block"`
	Indexes     []hclIndex      `hcl:"index,block"`
	ForeignKeys []hclForeignKey `hcl:"foreign_key,block"`
	Checks      []hclCheck      `hcl:"check,block"`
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
}

type hclIndex struct {
	Name    string   `hcl:"name,label"`
	Columns []string `hcl:"columns"`
	Unique  *bool    `hcl:"unique,optional"`
	Where   *string  `hcl:"where,optional"`
}

type hclForeignKey struct {
	Name       string   `hcl:"name,label"`
	Columns    []string `hcl:"columns"`
	References string   `hcl:"references"`
	RefSchema  *string  `hcl:"ref_schema,optional"`
	RefColumns []string `hcl:"ref_columns"`
	OnDelete   *string  `hcl:"on_delete,optional"`
	OnUpdate   *string  `hcl:"on_update,optional"`
}

type hclCheck struct {
	Name string `hcl:"name,label"`
	Expr string `hcl:"expr"`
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
			return nil, fmt.Errorf("parse error in %s: %s", file, diags.Error())
		}
		bodies = append(bodies, hclFile.Body)
	}

	// Merge all file bodies into one
	merged := hcl.MergeBodies(bodies)
	s, err := decodeBody(merged)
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
}}

// setSources records the file and line each table and enum is declared at, for
// validation messages. The merged body decodes blocks file by file in order, so the
// n-th table block found here is the n-th table decoded.
func setSources(s *schema.Schema, bodies []hcl.Body) {
	var tables, enums []string
	for _, body := range bodies {
		content, _, _ := body.PartialContent(sourceSchema)
		if content == nil {
			return
		}
		for _, b := range content.Blocks {
			src := fmt.Sprintf("%s:%d", filepath.Base(b.DefRange.Filename), b.DefRange.Start.Line)
			if b.Type == "table" {
				tables = append(tables, src)
			} else {
				enums = append(enums, src)
			}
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
		return nil, fmt.Errorf("parse error: %s", diags.Error())
	}
	s, err := decodeBody(hclFile.Body)
	if err != nil {
		return nil, err
	}
	setSources(s, []hcl.Body{hclFile.Body})
	return s, nil
}

func decodeBody(body hcl.Body) (*schema.Schema, error) {
	var root hclRoot

	evalCtx := buildEvalContext()

	diags := gohcl.DecodeBody(body, evalCtx, &root)
	if diags.HasErrors() {
		return nil, fmt.Errorf("decode error: %s", diags.Error())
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

	// Parse enums
	for _, he := range root.Enums {
		result.Enums = append(result.Enums, decodeEnum(he))
	}

	// Parse tables
	for _, ht := range root.Tables {
		table, err := decodeTable(ht)
		if err != nil {
			return nil, fmt.Errorf("table %q: %w", ht.Name, err)
		}
		result.Tables = append(result.Tables, table)
	}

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
		return nil, fmt.Errorf("database %q: %s", hd.Type, diags.Error())
	}

	for name, attr := range attrs {
		val, diags := attr.Expr.Value(ctx)
		if diags.HasErrors() {
			return nil, fmt.Errorf("database %q attribute %q: %s", hd.Type, name, diags.Error())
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

func decodeTable(ht hclTable) (*schema.Table, error) {
	table := &schema.Table{
		Name:       ht.Name,
		SchemaName: "public", // default
	}

	if ht.SchemaName != nil {
		table.SchemaName = *ht.SchemaName
	}

	// Parse columns
	for _, hc := range ht.Columns {
		col, err := decodeColumn(hc)
		if err != nil {
			return nil, fmt.Errorf("column %q: %w", hc.Name, err)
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

	return table, nil
}

func decodeColumn(hc hclColumn) (*schema.Column, error) {
	col := &schema.Column{
		Name:      hc.Name,
		Default:   hc.Default,
		Comment:   hc.Comment,
		Generated: hc.Generated,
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
		return nil, fmt.Errorf("type: %w", err)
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
		Name:    hi.Name,
		Columns: hi.Columns,
	}
	if hi.Unique != nil {
		idx.Unique = *hi.Unique
	}
	if hi.Where != nil {
		idx.Where = *hi.Where
	}
	return idx
}

func decodeForeignKey(hfk hclForeignKey) *schema.ForeignKey {
	fk := &schema.ForeignKey{
		Name:       hfk.Name,
		Columns:    hfk.Columns,
		References: hfk.References,
		RefColumns: hfk.RefColumns,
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
		Name: hck.Name,
		Expr: hck.Expr,
	}
}

func findColumn(t *schema.Table, name string) *schema.Column {
	for _, c := range t.Columns {
		if c.Name == name {
			return c
		}
	}
	return nil
}
