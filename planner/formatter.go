package planner

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/fatih/color"

	"github.com/abradb/cadabra/lint"
	"github.com/abradb/cadabra/schema"
)

var (
	green  = color.New(color.FgGreen)
	red    = color.New(color.FgRed)
	yellow = color.New(color.FgYellow)
	bold   = color.New(color.Bold)

	redBold = color.New(color.FgRed, color.Bold)
)

// FormatPlan writes a human-readable, colored plan to the writer.
func FormatPlan(plan *Plan, w io.Writer) {
	for _, warning := range plan.Warnings {
		yellow.Fprintf(w, "Warning: %s\n\n", warning)
	}
	if len(plan.Operations) == 0 {
		fmt.Fprintln(w, "No changes. Your database is up to date.")
		return
	}

	fmt.Fprintln(w, "")
	bold.Fprintln(w, "cadabra will perform the following actions:")
	fmt.Fprintln(w, "")

	// Print schema and enum operations first
	for _, op := range plan.Operations {
		switch op.Type {
		case schema.OpCreateSchema:
			// On MySQL a schema is a database.
			kind := "schema"
			if dbTypeOf(plan) == "mysql" {
				kind = "database"
			}
			green.Fprintf(w, "  + %s %q will be created\n", kind, op.SchemaName)
			fmt.Fprintln(w, "")
		case schema.OpCreateEnum:
			green.Fprintf(w, "  + enum %q will be created [%s]\n", op.Enum.Name, strings.Join(op.Enum.Values, ", "))
			fmt.Fprintln(w, "")
		case schema.OpDropEnum:
			red.Fprintf(w, "  - enum %q will be dropped\n", op.Enum.Name)
			fmt.Fprintln(w, "")
		case schema.OpAlterEnum:
			yellow.Fprintf(w, "  ~ enum %q will be modified\n", op.Enum.Name)
			fmt.Fprintln(w, "")
		case schema.OpCreateExtension:
			green.Fprintf(w, "  + extension %q will be created%s\n", op.Extension.Name, describeExtension(op.Extension))
			fmt.Fprintln(w, "")
		case schema.OpAlterExtension:
			yellow.Fprintf(w, "  ~ extension %q will be modified\n", op.Extension.Name)
			for _, c := range schema.ExtensionChanges(op.OldExtension, op.Extension) {
				yellow.Fprintf(w, "        %s\n", c)
			}
			fmt.Fprintln(w, "")
		case schema.OpDropExtension:
			red.Fprintf(w, "  - extension %q will be dropped, with the objects it installed\n", op.Extension.Name)
			fmt.Fprintln(w, "")
		case schema.OpCreateSequence:
			green.Fprintf(w, "  + sequence %q will be created%s\n", op.Sequence.Label(), describeSequence(op.Sequence))
			fmt.Fprintln(w, "")
		case schema.OpAlterSequence:
			yellow.Fprintf(w, "  ~ sequence %q will be modified\n", op.Sequence.Label())
			for _, c := range schema.SequenceChanges(op.OldSequence, op.Sequence) {
				yellow.Fprintf(w, "        %s\n", c)
			}
			yellow.Fprintf(w, "        its current value is kept: cadabra never restarts a sequence\n")
			fmt.Fprintln(w, "")
		case schema.OpDropSequence:
			red.Fprintf(w, "  - sequence %q will be dropped, with its current value\n", op.Sequence.Label())
			fmt.Fprintln(w, "")
		}
	}

	printFunctions(w, plan)

	// Group table operations
	tableOps := groupByTable(plan.Operations)

	for _, tg := range tableOps {
		printTableGroup(w, tg, dbTypeOf(plan), planDialect(plan))
		fmt.Fprintln(w, "")
	}

	printViews(w, plan)
	printTriggers(w, plan)

	// Summary
	// Schemas, tables and enums all count as objects, as in "Plan: 2 to create".
	sum := plan.Summary
	fmt.Fprintf(w, "Plan: %d to create, %d to modify, %d to destroy.\n", sum.Created(), sum.Modified(), sum.Destroyed())

	if len(plan.Destructive) > 0 {
		fmt.Fprintln(w, "")
		redBold.Fprintf(w, "Warning: this plan deletes data or can lose it:\n")
		for _, d := range plan.Destructive {
			red.Fprintf(w, "  - %s\n", d)
		}
	}
	if len(plan.PrivilegeChanges) > 0 {
		fmt.Fprintln(w, "")
		redBold.Fprintf(w, "Warning: this plan changes whose privileges views or routines use:\n")
		for _, c := range plan.PrivilegeChanges {
			red.Fprintf(w, "  - %s\n", c)
		}
	}

	// Lint findings, without repeating those shown above.
	if len(plan.Lint) > 0 || len(plan.LintSuppressed) > 0 {
		fmt.Fprintln(w, "")
		lint.Format(w, plan.LintResult(), map[string]string{
			"destructive/data-loss":        `listed under "this plan deletes data or can lose it" above`,
			"security/definer-search-path": "shown as warnings at the top",
		}, false)
	}

	// Show SQL
	if len(plan.SQL) > 0 {
		fmt.Fprintln(w, "")
		bold.Fprintln(w, "Generated SQL:")
		fmt.Fprintln(w, "")
		for _, stmt := range plan.SQL {
			fmt.Fprintf(w, "  %s\n", stmt)
		}
	}
}

// FormatJSON writes the plan as JSON.
func FormatJSON(plan *Plan, w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(plan)
}

type tableGroup struct {
	Table      string
	SchemaName string
	Action     string // "create", "modify", "destroy"
	Ops        []schema.Operation
}

func groupByTable(ops []schema.Operation) []tableGroup {
	type key struct {
		schema string
		table  string
	}

	groups := make(map[key]*tableGroup)
	var order []key

	for _, op := range ops {
		// Skip schema, enum and view operations. they're printed separately
		if op.Type == schema.OpCreateSchema || op.Type == schema.OpCreateEnum || op.Type == schema.OpDropEnum ||
			op.Type == schema.OpAlterEnum || op.View != nil || op.Sequence != nil || op.Extension != nil || op.Function != nil ||
			op.Trigger != nil {
			continue
		}
		k := key{op.SchemaName, op.Table}
		g, exists := groups[k]
		if !exists {
			g = &tableGroup{
				Table:      op.Table,
				SchemaName: op.SchemaName,
			}
			groups[k] = g
			order = append(order, k)
		}
		g.Ops = append(g.Ops, op)

		// Determine the overall action for this table
		switch op.Type {
		case schema.OpCreateTable:
			g.Action = "create"
		case schema.OpDropTable:
			g.Action = "destroy"
		default:
			if g.Action == "" {
				g.Action = "modify"
			}
		}
	}

	result := make([]tableGroup, 0, len(order))
	for _, k := range order {
		result = append(result, *groups[k])
	}
	return result
}

func printTableGroup(w io.Writer, tg tableGroup, dbType string, d schema.Dialect) {
	tableName := fmt.Sprintf("%q", tg.Table)
	if tg.SchemaName != "" && tg.SchemaName != "public" {
		tableName = fmt.Sprintf("%s.%s", tg.SchemaName, tableName)
	}

	switch tg.Action {
	case "create":
		green.Fprintf(w, "  + table %s will be created\n", tableName)
		for _, op := range tg.Ops {
			printCreateDetails(w, op)
		}
	case "destroy":
		red.Fprintf(w, "  - table %s will be destroyed, with all its rows\n", tableName)
	case "modify":
		yellow.Fprintf(w, "  ~ table %s will be modified\n", tableName)
		for _, op := range tg.Ops {
			printModifyOp(w, op, dbType, d)
		}
	}
}

func printCreateDetails(w io.Writer, op schema.Operation) {
	if op.Type != schema.OpCreateTable {
		return
	}

	t := op.TableDef
	if t.Charset != "" || t.Collation != "" {
		green.Fprintf(w, "    + default %s\n", describeTableCollation(t))
	}
	for _, col := range t.Columns {
		desc := describeColumn(col)
		green.Fprintf(w, "    + column %q (%s)\n", col.Name, desc)
	}
	for _, idx := range t.Indexes {
		desc := describeIndex(idx)
		green.Fprintf(w, "    + index %q %s\n", idx.Name, desc)
	}
	for _, fk := range t.ForeignKeys {
		desc := describeForeignKey(fk)
		green.Fprintf(w, "    + foreign_key %q %s\n", fk.Name, desc)
	}
	for _, ck := range t.Checks {
		green.Fprintf(w, "    + check %q (%s)\n", ck.Name, ck.Expr)
	}
}

func printModifyOp(w io.Writer, op schema.Operation, dbType string, d schema.Dialect) {
	switch op.Type {
	case schema.OpAlterTable:
		yellow.Fprintf(w, "    ~ default collation: %s -> %s\n", describeTableCollation(op.OldTable), describeTableCollation(op.TableDef))
		yellow.Fprintf(w, "        columns added later get it; existing columns keep theirs\n")
	case schema.OpAddColumn:
		desc := describeColumn(op.Column)
		if op.Rebuild {
			green.Fprintf(w, "    + column %q (%s) will be added back\n", op.Column.Name, desc)
			break
		}
		green.Fprintf(w, "    + column %q (%s) will be added\n", op.Column.Name, desc)
	case schema.OpDropColumn:
		if op.Rebuild {
			red.Fprintf(w, "    - column %q will be dropped and added back, because the database can't make this change in place. "+
				"Indexes, keys and checks that use it are rebuilt\n", op.Column.Name)
			if dbType == "mysql" {
				red.Fprintf(w, "      MySQL can't roll this back: if a statement fails after the column is dropped, it stays dropped\n")
			}
			break
		}
		red.Fprintf(w, "    - column %q will be removed, with its data\n", op.Column.Name)
	case schema.OpAlterColumn:
		yellow.Fprintf(w, "    ~ column %q will be altered\n", op.NewColumn.Name)
		printColumnChanges(w, op.OldColumn, op.NewColumn, d)
		if d := destructiveChange(op, dbType); d != "" {
			if op.OldColumn.Type.Equal(op.NewColumn.Type) {
				red.Fprintf(w, "        this %s\n", d)
			} else {
				red.Fprintf(w, "        the type change can lose data\n")
			}
		}
	case schema.OpAddIndex:
		desc := describeIndex(op.Index)
		green.Fprintf(w, "    + index %q %s will be added\n", op.Index.Name, desc)
	case schema.OpDropIndex:
		red.Fprintf(w, "    - index %q will be removed\n", op.Index.Name)
	case schema.OpAddForeignKey:
		desc := describeForeignKey(op.ForeignKey)
		green.Fprintf(w, "    + foreign_key %q %s will be added\n", op.ForeignKey.Name, desc)
	case schema.OpDropForeignKey:
		red.Fprintf(w, "    - foreign_key %q will be removed\n", op.ForeignKey.Name)
	case schema.OpAddCheck:
		green.Fprintf(w, "    + check %q (%s) will be added\n", op.Check.Name, op.Check.Expr)
	case schema.OpDropCheck:
		red.Fprintf(w, "    - check %q will be removed\n", op.Check.Name)
	case schema.OpAddPrimaryKey:
		green.Fprintf(w, "    + primary key (%s) will be added\n", strings.Join(op.PrimaryKey, ", "))
	case schema.OpDropPrimaryKey:
		red.Fprintf(w, "    - primary key (%s) will be removed\n", strings.Join(op.PrimaryKey, ", "))
	}
}

func printColumnChanges(w io.Writer, old, new *schema.Column, d schema.Dialect) {
	for _, c := range columnChanges(old, new, d) {
		yellow.Fprintf(w, "        %s\n", c)
	}
}

// columnChanges lists every attribute that differs between two versions of a column,
// as "attribute: old -> new". Expressions are compared in dialect d.
func columnChanges(old, new *schema.Column, d schema.Dialect) []string {
	var out []string
	if !old.Type.Equal(new.Type) {
		out = append(out, fmt.Sprintf("type: %s -> %s", old.Type.String(), new.Type.String()))
	}
	if old.NotNull != new.NotNull {
		out = append(out, fmt.Sprintf("not_null: %v -> %v", old.NotNull, new.NotNull))
	}
	if old.Unique != new.Unique {
		out = append(out, fmt.Sprintf("unique: %v -> %v", old.Unique, new.Unique))
	}
	if !schema.DefaultsEqualIn(d, old.Default, new.Default) {
		out = append(out, fmt.Sprintf("default: %s -> %s", showOptional(old.Default), showOptional(new.Default)))
	}
	if optional(old.Comment) != optional(new.Comment) {
		out = append(out, fmt.Sprintf("comment: %s -> %s", showQuoted(old.Comment), showQuoted(new.Comment)))
	}
	if optional(old.Generated) != optional(new.Generated) {
		out = append(out, fmt.Sprintf("generated: %s -> %s", showQuoted(old.Generated), showQuoted(new.Generated)))
	}
	if (old.Computed == nil) != (new.Computed == nil) || (old.Computed != nil && !schema.ExprEqualIn(d, *old.Computed, *new.Computed)) {
		out = append(out, fmt.Sprintf("computed: %s -> %s", showOptional(old.Computed), showOptional(new.Computed)))
	}
	if old.Stored != new.Stored {
		out = append(out, fmt.Sprintf("stored: %v -> %v", old.Stored, new.Stored))
	}
	if !schema.OnUpdateEqual(new, old) {
		out = append(out, fmt.Sprintf("on_update: %s -> %s", showOptional(old.OnUpdate), showOptional(new.OnUpdate)))
	}
	if !schema.CharsetsEqual(new, old) {
		out = append(out, fmt.Sprintf("collation: %s -> %s", describeCollation(old), describeCollation(new)))
	}
	return out
}

func optional(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// showOptional shows a value that may be unset, such as a default expression.
func showOptional(p *string) string {
	if p == nil {
		return "(none)"
	}
	return *p
}

// showQuoted shows an optional string value, such as a comment, quoted.
func showQuoted(p *string) string {
	if p == nil || *p == "" {
		return "(none)"
	}
	return fmt.Sprintf("%q", *p)
}

func describeColumn(col *schema.Column) string {
	parts := []string{col.Type.String()}
	if col.PrimaryKey {
		parts = append(parts, "primary key")
	}
	if col.NotNull {
		parts = append(parts, "not null")
	}
	if col.Unique {
		parts = append(parts, "unique")
	}
	if col.Default != nil {
		parts = append(parts, fmt.Sprintf("default: %s", *col.Default))
	}
	if col.OnUpdate != nil {
		parts = append(parts, "on update "+*col.OnUpdate)
	}
	if col.Charset != "" || col.Collation != "" {
		parts = append(parts, describeCollation(col))
	}
	if col.Computed != nil {
		storage := "virtual"
		if col.Stored {
			storage = "stored"
		}
		parts = append(parts, fmt.Sprintf("computed (%s): %s", storage, *col.Computed))
	}
	return strings.Join(parts, ", ")
}

func describeIndex(idx *schema.Index) string {
	cols := "on (" + strings.Join(idx.Columns, ", ") + ")"
	if idx.Where != "" {
		cols += " where " + idx.Where
	}
	if idx.Unique {
		return cols + ", unique"
	}
	return cols
}

func describeForeignKey(fk *schema.ForeignKey) string {
	ref := fk.References
	if fk.RefSchema != "" {
		ref = fk.RefSchema + "." + ref
	}
	s := fmt.Sprintf("(%s) -> %s(%s)",
		strings.Join(fk.Columns, ", "),
		ref,
		strings.Join(fk.RefColumns, ", "))
	if fk.OnDelete != "" {
		s += " on delete " + fk.OnDelete
	}
	return s
}

// planDialect returns the dialect of the plan's expressions.
func planDialect(plan *Plan) schema.Dialect {
	sqlMode := ""
	if plan.Current != nil {
		sqlMode = plan.Current.SQLMode
	}
	return schema.DialectOf(dbTypeOf(plan), sqlMode)
}

// dbTypeOf returns the plan's database type, or "" when it isn't known.
func dbTypeOf(plan *Plan) string {
	if plan.Desired == nil {
		return ""
	}
	return plan.Desired.Database.Type
}

// describeTableCollation shows a MySQL table's default character set and collation.
func describeTableCollation(t *schema.Table) string {
	switch {
	case t.IntrospectedCollation != "":
		return t.IntrospectedCollation
	case t.Collation != "":
		return t.Collation
	case t.Charset != "":
		return "charset " + t.Charset
	}
	return "the database's default"
}

// describeCollation shows a MySQL column's character set and collation.
func describeCollation(c *schema.Column) string {
	switch {
	case c.IntrospectedCollation != "":
		return c.IntrospectedCollation
	case c.Collation != "":
		return c.Collation
	case c.Charset != "":
		return "charset " + c.Charset
	}
	return "the table's default"
}

// printViews prints the plan's view and materialized view operations, after the
// tables they use.
func printViews(w io.Writer, plan *Plan) {
	d := planDialect(plan)
	dbName := ""
	if plan.Desired != nil {
		dbName = plan.Desired.Database.Config["name"]
	}
	type indexGroup struct {
		view *schema.View
		ops  []schema.Operation
	}
	var indexGroups []*indexGroup
	groups := map[string]*indexGroup{}
	for _, op := range plan.Operations {
		if op.View == nil {
			continue
		}
		v := op.View
		label := fmt.Sprintf("%s %q", v.Kind(), v.Label())
		switch op.Type {
		case schema.OpCreateView:
			if op.Rebuild {
				red.Fprintf(w, "  -/+ %s will be dropped and created again, because %s\n", label, rebuildReason(op, d, dbName))
				red.Fprintf(w, "      privileges granted on it are dropped with it: grant them again after applying\n")
			} else {
				green.Fprintf(w, "  + %s will be created\n", label)
			}
			printViewQuery(w, v)
			if v.Materialized {
				if v.WithNoData {
					green.Fprintf(w, "      with no data: empty until REFRESH MATERIALIZED VIEW\n")
				}
				for _, idx := range v.Indexes {
					green.Fprintf(w, "    + index %q %s\n", idx.Name, describeIndex(idx))
				}
			}
			fmt.Fprintln(w, "")
		case schema.OpReplaceView:
			yellow.Fprintf(w, "  ~ %s will be replaced, with CREATE OR REPLACE VIEW\n", label)
			printViewQuery(w, v)
			if old := op.OldView; old != nil && schema.SecurityChanges(v, old) {
				red.Fprintf(w, "      sql_security: %s -> %s, a privilege change\n", schema.SecurityOf(old), v.SQLSecurity)
			}
			if old := op.OldView; old != nil && old.Definer != "" {
				yellow.Fprintf(w, "      keeps its definer %s\n", old.Definer)
			}
			fmt.Fprintln(w, "")
		case schema.OpDropView:
			if !op.Rebuild {
				red.Fprintf(w, "  - %s will be dropped\n", label)
				fmt.Fprintln(w, "")
			}
		default:
			key := v.Label()
			if groups[key] == nil {
				groups[key] = &indexGroup{view: v}
				indexGroups = append(indexGroups, groups[key])
			}
			groups[key].ops = append(groups[key].ops, op)
		}
	}
	for _, g := range indexGroups {
		yellow.Fprintf(w, "  ~ %s %q will be modified\n", g.view.Kind(), g.view.Label())
		for _, op := range g.ops {
			printModifyOp(w, op, dbTypeOf(plan), d)
		}
		fmt.Fprintln(w, "")
	}
}

func printViewQuery(w io.Writer, v *schema.View) {
	fmt.Fprintf(w, "      as: %s\n", v.Definition)
}

// rebuildReason says why a view is dropped and created again rather than changed in
// place.
func rebuildReason(op schema.Operation, d schema.Dialect, dbName string) string {
	old, v := op.OldView, op.View
	switch {
	case old == nil:
		return "it changes"
	case old.Materialized != v.Materialized:
		return fmt.Sprintf("it was a %s", old.Kind())
	case !v.SameDefinition(d, dbName, old) && v.Materialized:
		return "its query changes, and a materialized view can't be changed in place"
	case !v.SameDefinition(d, dbName, old) && v.Columns == nil:
		return "its query changes in a way cadabra can't check, and PostgreSQL replaces a view in place only when it keeps its columns"
	case !v.SameDefinition(d, dbName, old):
		return "its columns change, and PostgreSQL replaces a view in place only when it keeps its columns and adds new ones last"
	}
	return "it uses a table, column, view or function this plan drops or changes, which PostgreSQL refuses while the view exists"
}

// printFunctions prints the plan's function and procedure operations.
func printFunctions(w io.Writer, plan *Plan) {
	dbType := dbTypeOf(plan)
	d := planDialect(plan)
	for _, op := range plan.Operations {
		f := op.Function
		if f == nil {
			continue
		}
		label := fmt.Sprintf("%s %q", f.Kind(), f.Label(dbType))
		switch {
		case op.Type == schema.OpCreateFunction && op.Rebuild:
			reason := "MySQL can't replace a routine in place"
			if dbType != "mysql" {
				reason = "PostgreSQL replaces it in place only when it keeps its result type, argument names and defaults"
			}
			red.Fprintf(w, "  -/+ %s will be dropped and created again, because %s\n", label, reason)
			printFunctionChanges(w, dbType, d, op)
			red.Fprintf(w, "      privileges granted on it are dropped with it: grant them again after applying\n")
		case op.Type == schema.OpCreateFunction:
			green.Fprintf(w, "  + %s will be created%s\n", label, describeFunction(f))
		case op.Type == schema.OpReplaceFunction:
			yellow.Fprintf(w, "  ~ %s will be replaced, with CREATE OR REPLACE %s\n", label, strings.ToUpper(f.Kind()))
			printFunctionChanges(w, dbType, d, op)
		case op.Type == schema.OpDropFunction && !op.Rebuild:
			red.Fprintf(w, "  - %s will be dropped\n", label)
		default:
			continue
		}
		fmt.Fprintln(w, "")
	}
}

func printFunctionChanges(w io.Writer, dbType string, d schema.Dialect, op schema.Operation) {
	old := op.OldFunction
	if old == nil {
		return
	}
	for _, c := range schema.FunctionChanges(dbType, d, old, op.Function) {
		if strings.HasPrefix(c, "security:") {
			red.Fprintf(w, "        %s, a privilege change\n", c)
			continue
		}
		yellow.Fprintf(w, "        %s\n", c)
	}
	if dbType == "mysql" && old.Definer != "" {
		yellow.Fprintf(w, "      keeps its definer %s\n", old.Definer)
	}
}

// printTriggers prints the plan's trigger operations, after the tables and views they
// are on.
func printTriggers(w io.Writer, plan *Plan) {
	dbType := dbTypeOf(plan)
	d := planDialect(plan)
	for _, op := range plan.Operations {
		t := op.Trigger
		if t == nil {
			continue
		}
		label := fmt.Sprintf("trigger %q on %s", t.Name, triggerOwner(op))
		switch {
		case op.Type == schema.OpCreateTrigger && op.Rebuild:
			red.Fprintf(w, "  -/+ %s will be dropped and created again, because it uses a function or column this plan "+
				"drops and creates again or changes, which PostgreSQL refuses while the trigger exists\n", label)
		case op.Type == schema.OpCreateTrigger:
			green.Fprintf(w, "  + %s will be created (%s)\n", label, describeTrigger(t))
		case op.Type == schema.OpReplaceTrigger:
			how := "with CREATE OR REPLACE TRIGGER"
			if dbType == "mysql" {
				how = "by dropping it and creating it again, as MySQL has no CREATE OR REPLACE TRIGGER"
			}
			yellow.Fprintf(w, "  ~ %s will be replaced, %s\n", label, how)
			if op.OldTrigger != nil {
				for _, c := range schema.TriggerChanges(dbType, d, op.OldTrigger, t) {
					yellow.Fprintf(w, "        %s\n", c)
				}
				if dbType == "mysql" && op.OldTrigger.Definer != "" {
					yellow.Fprintf(w, "      keeps its definer %s\n", op.OldTrigger.Definer)
				}
			}
		case op.Type == schema.OpDropTrigger && !op.Rebuild:
			red.Fprintf(w, "  - %s will be dropped\n", label)
		default:
			continue
		}
		fmt.Fprintln(w, "")
	}
}

// describeTrigger says when a trigger runs and what, e.g. "before insert or update for
// each row, executes set_updated_at()".
func describeTrigger(t *schema.Trigger) string {
	s := t.Timing + " " + strings.Join(schema.SortEvents(t.Events), " or ")
	if len(t.Columns) > 0 {
		s += " of " + strings.Join(t.Columns, ", ")
	}
	if t.ForEach != "" {
		s += " for each " + t.ForEach
	}
	if t.When != "" {
		s += " when " + t.When
	}
	if t.FunctionName != "" {
		s += ", executes " + t.Function() + "()"
	}
	return s
}

// describeFunction lists a new routine's language and result, e.g. " (plpgsql,
// returns trigger)".
func describeFunction(f *schema.Function) string {
	var parts []string
	if f.Language != "" {
		parts = append(parts, f.Language)
	}
	if f.Returns != "" {
		parts = append(parts, "returns "+f.Returns)
	}
	if f.Security == "definer" {
		parts = append(parts, "security definer")
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

// describeSequence lists a new sequence's declared settings, e.g. " (start 1000,
// owned by orders.number)".
func describeSequence(seq *schema.Sequence) string {
	m := schema.MinimalSequence(seq)
	var parts []string
	if m.Type != "" {
		parts = append(parts, m.Type)
	}
	for _, setting := range []struct {
		name  string
		value *int64
	}{{"start", m.Start}, {"increment", m.Increment}, {"min", m.MinValue}, {"max", m.MaxValue}, {"cache", m.Cache}} {
		if setting.value != nil {
			parts = append(parts, fmt.Sprintf("%s %d", setting.name, *setting.value))
		}
	}
	if m.Cycle {
		parts = append(parts, "cycle")
	}
	if m.OwnedBy != "" {
		parts = append(parts, "owned by "+m.OwnedBy)
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

func describeExtension(e *schema.Extension) string {
	var parts []string
	if e.SchemaName != "" {
		parts = append(parts, "schema "+e.SchemaName)
	}
	if e.Version != "" {
		parts = append(parts, "version "+e.Version)
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}
