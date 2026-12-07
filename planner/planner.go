package planner

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/lint"
	"github.com/abradb/cadabra/provider"
	// Import providers to trigger init() registration
	_ "github.com/abradb/cadabra/provider/mysql"
	_ "github.com/abradb/cadabra/provider/postgres"
	"github.com/abradb/cadabra/schema"
	"github.com/abradb/cadabra/state"
)

// Planner orchestrates the plan/apply workflow.
type Planner struct {
	SchemaDir string
	StateFile string // if set, use file-based state instead of live introspection
	SQLOnly   bool   // generate SQL without connecting to a database

	// StateFileFallback plans against .dbstate/state.json in SchemaDir when the database
	// can't be reached. Without it, an unreachable database is an error.
	StateFileFallback bool

	// Log, if set, receives progress messages (--verbose): the database connected to,
	// the schemas read, and each statement as apply runs it. Passwords are never logged.
	Log io.Writer
}

func (p *Planner) logf(format string, args ...any) {
	if p.Log != nil {
		fmt.Fprintf(p.Log, format+"\n", args...)
	}
}

// Plan represents the result of comparing desired vs current state.
type Plan struct {
	Operations []schema.Operation `json:"operations"`
	SQL        []string           `json:"sql"`
	Summary    PlanSummary        `json:"summary"`
	Warnings   []string           `json:"warnings,omitempty"`
	// Destructive describes each change that deletes data or can lose it: dropped
	// tables and columns, and type changes that can truncate or reject values.
	Destructive []string `json:"destructive,omitempty"`
	// PrivilegeChanges describes each change to whose privileges a view's query runs
	// with (MySQL's SQL SECURITY and definer).
	PrivilegeChanges []string `json:"privilege_changes,omitempty"`
	// Transactional is set when the database runs the SQL in one transaction, so a
	// failed apply changes nothing. MySQL can't roll back schema changes.
	Transactional bool `json:"transactional"`
	// Lint lists what the lint rules found in the plan's changes, and LintSuppressed
	// what lint_ignore blocks suppressed (see the lint package).
	Lint           []lint.Finding `json:"lint,omitempty"`
	LintSuppressed []lint.Finding `json:"lint_suppressed,omitempty"`
	Desired        *schema.Schema `json:"-"`
	Current        *schema.Schema `json:"-"`
}

// PlanSummary counts the schemas the plan creates, and the tables, enums and views
// (materialized views included) the plan creates, modifies and destroys.
type PlanSummary struct {
	SchemasToCreate int `json:"schemas_to_create"`
	TablesToCreate  int `json:"tables_to_create"`
	TablesToModify  int `json:"tables_to_modify"`
	TablesToDestroy int `json:"tables_to_destroy"`
	EnumsToCreate   int `json:"enums_to_create"`
	EnumsToModify   int `json:"enums_to_modify"`
	EnumsToDestroy  int `json:"enums_to_destroy"`
	ViewsToCreate   int `json:"views_to_create"`
	ViewsToModify   int `json:"views_to_modify"`
	ViewsToDestroy  int `json:"views_to_destroy"`

	SequencesToCreate  int `json:"sequences_to_create"`
	SequencesToModify  int `json:"sequences_to_modify"`
	SequencesToDestroy int `json:"sequences_to_destroy"`

	ExtensionsToCreate  int `json:"extensions_to_create"`
	ExtensionsToModify  int `json:"extensions_to_modify"`
	ExtensionsToDestroy int `json:"extensions_to_destroy"`

	FunctionsToCreate  int `json:"functions_to_create"`
	FunctionsToModify  int `json:"functions_to_modify"`
	FunctionsToDestroy int `json:"functions_to_destroy"`

	ProceduresToCreate  int `json:"procedures_to_create"`
	ProceduresToModify  int `json:"procedures_to_modify"`
	ProceduresToDestroy int `json:"procedures_to_destroy"`

	TriggersToCreate  int `json:"triggers_to_create"`
	TriggersToModify  int `json:"triggers_to_modify"`
	TriggersToDestroy int `json:"triggers_to_destroy"`
}

// Created, Modified and Destroyed count all the objects the plan creates, modifies and
// destroys.
func (s PlanSummary) Created() int {
	return s.SchemasToCreate + s.TablesToCreate + s.EnumsToCreate + s.ViewsToCreate + s.SequencesToCreate +
		s.ExtensionsToCreate + s.FunctionsToCreate + s.ProceduresToCreate + s.TriggersToCreate
}

func (s PlanSummary) Modified() int {
	return s.TablesToModify + s.EnumsToModify + s.ViewsToModify + s.SequencesToModify + s.ExtensionsToModify +
		s.FunctionsToModify + s.ProceduresToModify + s.TriggersToModify
}

func (s PlanSummary) Destroyed() int {
	return s.TablesToDestroy + s.EnumsToDestroy + s.ViewsToDestroy + s.SequencesToDestroy + s.ExtensionsToDestroy +
		s.FunctionsToDestroy + s.ProceduresToDestroy + s.TriggersToDestroy
}

// GeneratePlan parses schema files, determines current state, diffs, and generates SQL.
func (p *Planner) GeneratePlan() (*Plan, error) {
	// 1. Parse declared schema
	desired, err := lang.ParseDir(p.SchemaDir)
	if err != nil {
		return nil, fmt.Errorf("parsing schema files: %w", err)
	}

	if err := schema.Validate(desired); err != nil {
		return nil, fmt.Errorf("invalid schema:\n%w", err)
	}
	if err := lint.CheckConfig(desired); err != nil {
		return nil, fmt.Errorf("invalid lint settings:\n%w", err)
	}
	warnings := schema.Warnings(desired)

	// Compare declarations in the form the database stores them.
	if prov, err := provider.Get(desired.Database.Type); err == nil {
		if n, ok := prov.(provider.SchemaNormalizer); ok {
			n.NormalizeSchema(desired)
		}
	}

	// 2. Get current state
	var current *schema.Schema
	var live provider.Provider // connected when the current state is read from the database

	if p.SQLOnly {
		// SQL-only mode: assume empty database
		current = &schema.Schema{}
	} else if p.StateFile != "" {
		// File-based state
		p.logf("Reading the current schema from the state file %s", p.StateFile)
		fs := &state.FileState{Path: p.StateFile}
		current, err = fs.ReadState()
		if err != nil {
			return nil, fmt.Errorf("reading state file: %w", err)
		}
	} else {
		// Live introspection
		prov, err := provider.Get(desired.Database.Type)
		if err != nil {
			return nil, err
		}

		p.logf("Connecting to %s", ConnectionSummary(desired.Database))
		if err := prov.Connect(desired.Database.Config); err != nil {
			defaultStateFile := filepath.Join(p.SchemaDir, ".dbstate", "state.json")
			_, statErr := os.Stat(defaultStateFile)
			if !p.StateFileFallback || statErr != nil {
				ce := NewConnectError(desired.Database, err)
				if statErr == nil {
					ce.Extra = fmt.Sprintf("To plan against the state file instead, pass --state-file %s, or "+
						"--state-file-fallback to use it only when the database can't be reached.", defaultStateFile)
				}
				return nil, ce
			}
			// Asked for: plan against the state file of the last apply, which may not
			// match the database.
			warnings = append(warnings, fmt.Sprintf("could not connect to the database (%v). "+
				"Planning against the state file %s instead, which only knows what the last apply with "+
				"--state-file wrote and may not match the database", err, defaultStateFile))
			fs := &state.FileState{Path: defaultStateFile}
			current, err = fs.ReadState()
			if err != nil {
				return nil, fmt.Errorf("reading fallback state file: %w", err)
			}
		} else {
			defer prov.Close()
			live = prov

			// Determine which schemas to introspect
			schemaNames := collectSchemaNames(desired)
			p.logf("Reading schemas: %s", strings.Join(schemaNames, ", "))
			if vs, ok := prov.(provider.ViewScope); ok {
				vs.ReadViewsIn(viewSchemaNames(desired))
			}
			if rs, ok := prov.(provider.RoutineScope); ok {
				rs.ReadRoutinesIn(routineSchemaNames(desired), triggerSchemaNames(desired))
			}
			ls := &state.LiveState{Provider: prov, Schemas: schemaNames}
			current, err = ls.ReadState()
			if err != nil {
				return nil, fmt.Errorf("introspecting database: %w", err)
			}
			keepManagedTables(current, tableSchemaNames(desired))
			if r, ok := prov.(provider.ExprRenderer); ok {
				warnings = append(warnings, reconcileExpressions(desired, current, r)...)
			}
			r, _ := prov.(provider.ViewRenderer)
			warnings = append(warnings, reconcileViews(desired, current, r)...)
		}
	}

	// 3. Diff
	if err := schema.CheckSkippedIndexes(desired, current); err != nil {
		return nil, err
	}
	if err := schema.CheckSkippedRoutines(desired, current); err != nil {
		return nil, err
	}
	ops := schema.Diff(desired, current)
	if err := schema.CheckDroppedViews(desired, current, ops); err != nil {
		return nil, err
	}
	if err := schema.CheckLateRoutines(desired.Database.Type, schema.DialectOf(desired.Database.Type, current.SQLMode), ops); err != nil {
		return nil, err
	}
	warnings = append(warnings, computedWarnings(ops, schema.DialectOf(desired.Database.Type, current.SQLMode))...)
	warnings = append(warnings, constraintNameWarnings(ops, desired.Database.Type)...)
	warnings = append(warnings, sequenceWarnings(ops)...)
	warnings = append(warnings, invalidIndexWarnings(ops)...)
	warnings = append(warnings, definerWarnings(ops, current.User)...)
	warnings = append(warnings, functionWarnings(ops, desired, current)...)
	warnings = append(warnings, routineDefinerWarnings(ops, desired.Database.Type, current.User)...)
	warnings = append(warnings, triggerWarnings(ops, desired, current)...)
	warnings = append(warnings, triggerDefinerWarnings(ops, desired.Database.Type, current.User)...)

	// 4. Generate SQL
	var sqlStmts []string
	transactional := false
	if prov, err := provider.Get(desired.Database.Type); err == nil {
		transactional = provider.TransactionalDDL(prov)
	}
	if len(ops) > 0 {
		prov, err := provider.Get(desired.Database.Type)
		if err != nil {
			return nil, err
		}
		sqlStmts, err = prov.GenerateSQL(ops)
		if err != nil {
			return nil, fmt.Errorf("generating SQL: %w", err)
		}
	}

	// Views that block the plan, once it is known the plan can be generated at all, so
	// that a change cadabra can't make is reported as such rather than as the views.
	if r, ok := live.(provider.ViewReader); ok {
		viewWarnings, err := checkViews(ops, r, desired)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, viewWarnings...)
	}
	if r, ok := live.(provider.ExtensionReader); ok {
		if err := checkExtensionDrops(ops, r); err != nil {
			return nil, err
		}
	}
	if r, ok := live.(provider.FunctionReader); ok {
		if err := checkFunctionDrops(ops, r); err != nil {
			return nil, err
		}
	}
	if r, ok := live.(provider.TriggerReader); ok {
		if err := checkViewTriggers(ops, desired, r); err != nil {
			return nil, err
		}
	}

	// 5. Build summary
	summary := buildSummary(ops)

	// 6. Lint the changes. This only reads what plan already has.
	lintResult, err := lint.CheckPlan(lint.Plan{Desired: desired, Current: current, Ops: ops,
		Destructive: func(op schema.Operation) string { return destructiveChange(op, desired.Database.Type) }})
	if err != nil {
		return nil, fmt.Errorf("invalid lint settings:\n%w", err)
	}

	return &Plan{
		Operations:  ops,
		SQL:         sqlStmts,
		Summary:     summary,
		Warnings:    warnings,
		Destructive: destructiveChanges(ops, desired.Database.Type),

		PrivilegeChanges: append(append(privilegeChanges(ops, desired.Database.Type),
			routinePrivilegeChanges(ops, desired.Database.Type, current.User)...),
			triggerPrivilegeChanges(ops, desired.Database.Type)...),
		Transactional:  transactional,
		Lint:           lintResult.Findings,
		LintSuppressed: lintResult.Suppressed,
		Desired:        desired,
		Current:        current,
	}, nil
}

// LintResult returns what the lint rules found in the plan's changes.
func (p *Plan) LintResult() lint.Result {
	return lint.Result{Findings: p.Lint, Suppressed: p.LintSuppressed}
}

// ApplyPlan executes the plan against the database. A plan without changes runs
// nothing, but with StateFile set, a state file in an older format is written again in
// the current one, with the constraint names read from the database.
func (p *Planner) ApplyPlan(plan *Plan) error {
	if len(plan.SQL) == 0 {
		if p.StateFile == "" {
			return nil
		}
		outdated, err := (&state.FileState{Path: p.StateFile}).Outdated()
		if err != nil || !outdated {
			return err
		}
		p.logf("Writing the state file %s in the current format", p.StateFile)
	}

	prov, err := provider.Get(plan.Desired.Database.Type)
	if err != nil {
		return err
	}

	p.logf("Connecting to %s", ConnectionSummary(plan.Desired.Database))
	if err := prov.Connect(plan.Desired.Database.Config); err != nil {
		return NewConnectError(plan.Desired.Database, err)
	}
	defer prov.Close()

	progress := func(i int) {
		p.logf("Running statement %d of %d:\n  %s", i+1, len(plan.SQL), indent(plan.SQL[i]))
	}
	if len(plan.SQL) > 0 {
		if err := prov.Execute(plan.SQL, progress); err != nil {
			ae := newApplyError(plan.SQL, provider.TransactionalDDL(prov), err)
			ae.StateFile = p.StateFile
			return ae
		}
	}

	// Update state file if configured
	if p.StateFile != "" {
		// Record the names the database gave the primary keys and unique constraints,
		// which a later plan needs to drop them.
		if vs, ok := prov.(provider.ViewScope); ok {
			vs.ReadViewsIn(viewSchemaNames(plan.Desired))
		}
		if rs, ok := prov.(provider.RoutineScope); ok {
			rs.ReadRoutinesIn(routineSchemaNames(plan.Desired), triggerSchemaNames(plan.Desired))
		}
		current, err := prov.Introspect(collectSchemaNames(plan.Desired))
		switch {
		case err == nil:
			schema.CopyConstraintNames(plan.Desired, current)
		case len(plan.SQL) == 0:
			// Only the names were to be added, so leave the file as it is.
			return fmt.Errorf("could not read the constraint names to record in the state file, which is left "+
				"as it was: %w", err)
		default:
			p.logf("Could not read the constraint names to record in the state file: %v", err)
		}
		fs := &state.FileState{Path: p.StateFile}
		if err := fs.WriteState(plan.Desired); err != nil {
			return fmt.Errorf("updating state file: %w", err)
		}
	}

	return nil
}

// SavePlan writes the plan to a JSON file.
func SavePlan(plan *Plan, path string) error {
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

// collectSchemaNames returns the schemas the declared tables, enums and views are in,
// which are the ones plan reads.
func collectSchemaNames(s *schema.Schema) []string {
	seen := tableSchemaNames(s)
	for _, v := range s.Views {
		if v.SchemaName != "" {
			seen[v.SchemaName] = true
		}
	}
	for _, seq := range s.Sequences {
		if seq.SchemaName != "" {
			seen[seq.SchemaName] = true
		}
	}
	for _, e := range s.Extensions {
		if e.SchemaName != "" {
			seen[e.SchemaName] = true // to see whether it exists
		}
	}
	for _, name := range routineSchemaNames(s) {
		seen[name] = true
	}
	for _, name := range triggerSchemaNames(s) {
		seen[name] = true
	}

	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}

	if len(names) == 0 {
		return []string{"public"}
	}
	sort.Strings(names)
	return names
}

// viewSchemaNames returns the schemas the declared views and materialized views are in:
// the only schemas whose views plan manages, and so reads.
func viewSchemaNames(s *schema.Schema) []string {
	names := []string{}
	seen := map[string]bool{}
	for _, v := range s.Views {
		if name := orPublic(v.SchemaName); !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

// tableSchemaNames returns the schemas whose tables and enums the declared schema
// manages, so that the ones it doesn't declare there are dropped: the schemas its
// tables and enums are in. Schema files that declare nothing at all manage public, as
// they did before cadabra managed views; files that declare only views, sequences,
// extensions or functions manage no tables.
func tableSchemaNames(s *schema.Schema) map[string]bool {
	seen := make(map[string]bool)
	for _, t := range s.Tables {
		if t.SchemaName != "" {
			seen[t.SchemaName] = true
		}
	}
	for _, e := range s.Enums {
		if e.SchemaName != "" {
			seen[e.SchemaName] = true
		}
	}
	if len(seen) == 0 && len(s.Views) == 0 && len(s.Sequences) == 0 && len(s.Extensions) == 0 && len(s.Functions) == 0 {
		seen["public"] = true
	}
	return seen
}

// keepManagedTables removes from a schema read from the database the tables and enums
// of schemas the declared schema doesn't manage (see tableSchemaNames). plan reads the
// schemas of declared views too, and must not drop the tables it finds there.
func keepManagedTables(current *schema.Schema, managed map[string]bool) {
	var tables []*schema.Table
	for _, t := range current.Tables {
		if managed[t.SchemaName] {
			tables = append(tables, t)
		}
	}
	var enums []*schema.Enum
	for _, e := range current.Enums {
		if managed[e.SchemaName] {
			enums = append(enums, e)
		}
	}
	current.Tables, current.Enums = tables, enums
}

func buildSummary(ops []schema.Operation) PlanSummary {
	var s PlanSummary
	modifiedTables := make(map[string]bool)
	modifiedViews := make(map[string]bool)
	modifyView := func(v *schema.View) {
		key := orPublic(v.SchemaName) + "." + v.Name
		if !modifiedViews[key] {
			modifiedViews[key] = true
			s.ViewsToModify++
		}
	}

	for _, op := range ops {
		switch {
		case op.Type == schema.OpCreateView && op.Rebuild, op.Type == schema.OpReplaceView:
			modifyView(op.View)
			continue
		case op.Type == schema.OpCreateView:
			s.ViewsToCreate++
			continue
		case op.Type == schema.OpDropView && !op.Rebuild:
			s.ViewsToDestroy++
			continue
		case op.Type == schema.OpDropView:
			continue // counted with its CreateView
		case op.View != nil:
			modifyView(op.View) // an index of a materialized view
			continue
		}
		if op.Trigger != nil {
			switch {
			case op.Type == schema.OpCreateTrigger && op.Rebuild, op.Type == schema.OpReplaceTrigger:
				s.TriggersToModify++
			case op.Type == schema.OpCreateTrigger:
				s.TriggersToCreate++
			case op.Type == schema.OpDropTrigger && !op.Rebuild:
				s.TriggersToDestroy++
			}
			continue
		}
		if op.Function != nil {
			create, modify, destroy := &s.FunctionsToCreate, &s.FunctionsToModify, &s.FunctionsToDestroy
			if op.Function.Procedure {
				create, modify, destroy = &s.ProceduresToCreate, &s.ProceduresToModify, &s.ProceduresToDestroy
			}
			switch {
			case op.Type == schema.OpCreateFunction && op.Rebuild, op.Type == schema.OpReplaceFunction:
				*modify++
			case op.Type == schema.OpCreateFunction:
				*create++
			case op.Type == schema.OpDropFunction && !op.Rebuild:
				*destroy++
			}
			continue
		}
		switch op.Type {
		case schema.OpCreateExtension:
			s.ExtensionsToCreate++
		case schema.OpAlterExtension:
			s.ExtensionsToModify++
		case schema.OpDropExtension:
			s.ExtensionsToDestroy++
		case schema.OpCreateSequence:
			s.SequencesToCreate++
		case schema.OpAlterSequence:
			s.SequencesToModify++
		case schema.OpDropSequence:
			s.SequencesToDestroy++
		case schema.OpCreateSchema:
			s.SchemasToCreate++
		case schema.OpCreateTable:
			s.TablesToCreate++
		case schema.OpDropTable:
			s.TablesToDestroy++
		case schema.OpCreateEnum:
			s.EnumsToCreate++
		case schema.OpAlterEnum:
			s.EnumsToModify++
		case schema.OpDropEnum:
			s.EnumsToDestroy++
		case schema.OpAddColumn, schema.OpDropColumn, schema.OpAlterColumn,
			schema.OpAddIndex, schema.OpDropIndex,
			schema.OpAddForeignKey, schema.OpDropForeignKey,
			schema.OpAddCheck, schema.OpDropCheck,
			schema.OpAddPrimaryKey, schema.OpDropPrimaryKey, schema.OpAlterTable:
			key := op.SchemaName + "." + op.Table
			if !modifiedTables[key] {
				modifiedTables[key] = true
				s.TablesToModify++
			}
		}
	}

	return s
}

// computedWarnings explains a computed column planned to change only because its
// expression is written differently from how the database stores it: the database
// rewrites expressions (PostgreSQL adds casts and parentheses), and plan compares the
// text without asking the database. It also explains a computed column declared as a
// plain one, as older versions of inspect wrote them.
func computedWarnings(ops []schema.Operation, d schema.Dialect) []string {
	var out []string
	dropped := map[string]*schema.Column{}
	for _, op := range ops {
		var old, new *schema.Column
		switch {
		case op.Type == schema.OpDropColumn && op.Rebuild:
			dropped[op.SchemaName+"\x00"+op.Table+"\x00"+op.Column.Name] = op.Column
			continue
		case op.Type == schema.OpAddColumn && op.Rebuild && dropped[op.SchemaName+"\x00"+op.Table+"\x00"+op.Column.Name] != nil:
			old, new = dropped[op.SchemaName+"\x00"+op.Table+"\x00"+op.Column.Name], op.Column
		case op.Type == schema.OpAlterColumn:
			old, new = op.OldColumn, op.NewColumn
		default:
			continue
		}
		if old.Computed != nil && new.Computed == nil {
			out = append(out, fmt.Sprintf("column %q of table %q is computed in the database (%s), but declared as a plain "+
				"column, so this plan stops computing it. cadabra inspect before version 0.5 wrote computed columns as plain "+
				"columns: if it should stay computed, run cadabra inspect again and copy its computed and stored attributes",
				new.Name, op.Table, *old.Computed))
			continue
		}
		if old.Computed == nil || new.Computed == nil || schema.ExprEqualIn(d, *old.Computed, *new.Computed) {
			continue
		}
		out = append(out, fmt.Sprintf("the computed expression of column %q of table %q differs from the database's (%s). "+
			"If it is the same expression written differently, write it as stored, which is how cadabra inspect prints it, "+
			"or every plan will change the column", new.Name, op.Table, *old.Computed))
	}
	return out
}

// checkViews finds the views that use a table the plan drops, or a column it drops,
// drops and adds back, or (where the database refuses it with views) changes the type
// of, and the views that use a view the plan drops. Views the plan drops itself, which
// diffViews does on PostgreSQL for the views the files declare, are left out. Where
// the database refuses the change (PostgreSQL), it returns an error asking to drop the
// other views around the change, rather than plan an apply that fails. Elsewhere
// (MySQL) it returns warnings, as the views fail when read until the column exists
// again. It runs catalog queries only.
func checkViews(ops []schema.Operation, r provider.ViewReader, desired *schema.Schema) ([]string, error) {
	blocks := r.ViewsBlockColumnChanges()
	dropped := map[string]bool{}
	for _, op := range ops {
		if op.Type == schema.OpDropView {
			dropped[orPublic(op.View.SchemaName)+"."+op.View.Name] = true
		}
	}
	// The views a catalog lookup returns, apart from those the plan drops. They are
	// named qualified with their schema when it isn't schemaName.
	others := func(schemaName string, views []string) []string {
		var out []string
		for _, v := range views {
			if dropped[orPublic(schemaName)+"."+v] || (strings.Contains(v, ".") && dropped[v]) {
				continue
			}
			out = append(out, v)
		}
		return out
	}
	declared := map[string]bool{}
	if desired != nil {
		for _, v := range desired.Views {
			declared[orPublic(v.SchemaName)+"."+v.Name] = true
		}
	}
	// mysqlAdvice says what to do about views MySQL leaves failing: change the declared
	// ones, and change or drop the others.
	mysqlAdvice := func(schemaName string, views []string) string {
		for _, v := range views {
			if !declared[orPublic(schemaName)+"."+v] && !(strings.Contains(v, ".") && declared[v]) {
				return fmt.Sprintf("cadabra doesn't manage views your files don't declare: change or drop %s",
					plural(len(views), "it", "them"))
			}
		}
		return fmt.Sprintf("Change %s query in your files", plural(len(views), "its", "their"))
	}

	var warnings, problems []string
	for _, op := range ops {
		if op.Type == schema.OpDropTable || op.Type == schema.OpDropView {
			name, what := op.Table, "table "+tableLabel(op)
			if op.Type == schema.OpDropView {
				name, what = op.View.Name, fmt.Sprintf("%s %q", op.View.Kind(), op.View.Label())
			}
			views, err := r.TableViews(orPublic(op.SchemaName), name)
			views = others(op.SchemaName, views)
			switch {
			case err != nil:
				warnings = append(warnings, fmt.Sprintf("could not check which views use %s: %v", what, err))
			case len(views) == 0:
			case blocks:
				problems = append(problems, fmt.Sprintf("%s is dropped, and %s %s %s it", what,
					plural(len(views), "view", "views"), strings.Join(quoteAll(views), ", "), plural(len(views), "uses", "use")))
			default:
				warnings = append(warnings, fmt.Sprintf("%s is dropped, and %s %s %s it. MySQL allows this, but reading %s "+
					"fails afterwards. %s", what,
					plural(len(views), "view", "views"), strings.Join(quoteAll(views), ", "), plural(len(views), "uses", "use"),
					plural(len(views), "it", "them"), mysqlAdvice(op.SchemaName, views)))
			}
			continue
		}
		var column, change string
		switch {
		case op.Type == schema.OpDropColumn && op.Rebuild:
			column, change = op.Column.Name, "is dropped and added back, because the database can't change it in place"
		case op.Type == schema.OpDropColumn:
			column, change = op.Column.Name, "is dropped"
		case op.Type == schema.OpAlterColumn && blocks && !op.OldColumn.Type.Equal(op.NewColumn.Type):
			column, change = op.NewColumn.Name, "changes type"
		default:
			continue
		}
		views, err := r.ColumnViews(orPublic(op.SchemaName), op.Table, column)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("could not check which views use column %q of table %s: %v",
				column, tableLabel(op), err))
			continue
		}
		views = others(op.SchemaName, views)
		if len(views) == 0 {
			continue
		}
		used := fmt.Sprintf("column %q of table %s %s, and %s %s %s it", column, tableLabel(op), change,
			plural(len(views), "view", "views"), strings.Join(quoteAll(views), ", "), plural(len(views), "uses", "use"))
		them := plural(len(views), "it", "them")
		switch {
		case blocks:
			problems = append(problems, used)
		case op.Rebuild:
			warnings = append(warnings, fmt.Sprintf("%s. MySQL allows this, and reading %s works again once the column is "+
				"added back, but fails in between, and keeps failing if apply stops before the column is added back", used, them))
		default:
			warnings = append(warnings, fmt.Sprintf("%s. MySQL allows this, but reading %s fails afterwards. %s",
				used, them, mysqlAdvice(op.SchemaName, views)))
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s.\nThe database refuses to drop a table, column or view another view uses, or to change "+
			"the type of a column a view uses, and cadabra drops and creates again around such a change only the views your "+
			"files declare. Drop the views (and any views that use them) before applying this plan, and create them "+
			"again afterwards, or declare them in view blocks", strings.Join(problems, ".\n"))
	}
	return warnings, nil
}

func orPublic(schemaName string) string {
	if schemaName == "" {
		return "public"
	}
	return schemaName
}

func quoteAll(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = fmt.Sprintf("%q", n)
	}
	return out
}

// constraintNameWarnings says when the plan drops a primary key or unique constraint
// whose name it doesn't know, which happens with a state file written before cadabra
// recorded the names. The generated SQL then assumes the database's default name.
func constraintNameWarnings(ops []schema.Operation, dbType string) []string {
	var out []string
	unknown := func(what, table, assumed string) {
		out = append(out, fmt.Sprintf("the name of the %s of table %q is not known, as the state file doesn't record it, "+
			"so cadabra assumes the default name %q. If it has another name, apply fails at that statement. "+
			"Plan against the database, without --state-file, to read the real name", what, table, assumed))
	}
	for _, op := range ops {
		switch {
		case op.Type == schema.OpDropPrimaryKey && dbType != "mysql" && op.TableDef != nil && op.TableDef.PrimaryKeyName == "":
			// MySQL drops the primary key without a name.
			unknown("primary key", op.Table, op.Table+"_pkey")
		case op.Type == schema.OpAlterColumn && op.OldColumn.Unique && !op.NewColumn.Unique && op.OldColumn.UniqueName == "":
			assumed := op.Table + "_" + op.OldColumn.Name + "_key"
			if dbType == "mysql" {
				assumed = op.OldColumn.Name
			}
			unknown(fmt.Sprintf("unique constraint on column %q", op.OldColumn.Name), op.Table, assumed)
		}
	}
	return out
}

// invalidIndexWarnings names each INVALID index the plan drops, which a failed CREATE
// INDEX CONCURRENTLY or REINDEX CONCURRENTLY left behind, and says how the plan
// replaces it.
func invalidIndexWarnings(ops []schema.Operation) []string {
	var out []string
	for _, op := range ops {
		if op.Type != schema.OpDropIndex || !op.Index.Invalid {
			continue
		}
		owner := "table " + tableLabel(op)
		if op.View != nil {
			owner = fmt.Sprintf("%s %q", op.View.Kind(), op.View.Label())
		}
		rebuilt := false
		for _, other := range ops {
			if other.Type == schema.OpAddIndex && other.Index.Name == op.Index.Name && other.Table == op.Table &&
				orPublic(other.SchemaName) == orPublic(op.SchemaName) {
				rebuilt = true
			}
		}
		what := "This plan drops it, as your files don't declare it"
		if rebuilt {
			what = "This plan drops it and builds it again in apply's transaction, which blocks writes to the table " +
				"while it is built, and fails, changing nothing, if the rows break a unique index. To build it again " +
				"without blocking writes, run DROP INDEX CONCURRENTLY and CREATE INDEX CONCURRENTLY by hand, after " +
				"fixing any duplicates, then plan again"
		}
		out = append(out, fmt.Sprintf("index %q of %s is INVALID: a CREATE INDEX CONCURRENTLY or REINDEX CONCURRENTLY "+
			"failed and left it behind, and PostgreSQL doesn't use it for queries or to enforce uniqueness. %s",
			op.Index.Name, owner, what))
	}
	return out
}

// sequenceWarnings says, for each sequence whose numbering the plan changes, that its
// current value stays: cadabra never restarts a sequence.
func sequenceWarnings(ops []schema.Operation) []string {
	var out []string
	for _, op := range ops {
		if op.Type != schema.OpAlterSequence {
			continue
		}
		o, n := op.OldSequence.Settings(), op.Sequence.Settings()
		if o.Start == n.Start && o.Increment == n.Increment && o.MinValue == n.MinValue && o.MaxValue == n.MaxValue &&
			o.Type == n.Type && o.Cycle == n.Cycle {
			continue
		}
		out = append(out, fmt.Sprintf("sequence %q changes how it numbers, but keeps its current value: cadabra never "+
			"restarts a sequence, and start only sets the value a RESTART goes back to. If the current value is outside "+
			"the new bounds, apply fails. To restart it, run ALTER SEQUENCE ... RESTART yourself", op.Sequence.Label()))
	}
	return out
}

// checkExtensionDrops refuses a plan that drops an extension other objects still use,
// apart from those the plan drops itself: cadabra never drops an extension with
// CASCADE, so PostgreSQL would refuse it at apply. It runs catalog queries only.
func checkExtensionDrops(ops []schema.Operation, r provider.ExtensionReader) error {
	dropped := map[string]bool{} // tables, views, columns and extensions the plan drops
	for _, op := range ops {
		switch op.Type {
		case schema.OpDropTable:
			dropped["rel\x00"+orPublic(op.SchemaName)+"\x00"+op.Table] = true
		case schema.OpDropView:
			dropped["rel\x00"+orPublic(op.SchemaName)+"\x00"+op.View.Name] = true
		case schema.OpDropColumn:
			if !op.Rebuild {
				dropped["col\x00"+orPublic(op.SchemaName)+"\x00"+op.Table+"\x00"+op.Column.Name] = true
			}
		case schema.OpDropExtension:
			dropped["ext\x00"+op.Extension.Name] = true
		}
	}
	var problems []string
	for _, op := range ops {
		if op.Type != schema.OpDropExtension {
			continue
		}
		deps, err := r.ExtensionDependents(op.Extension.Name)
		if err != nil {
			return fmt.Errorf("could not check what uses extension %q, which the plan drops: %w", op.Extension.Name, err)
		}
		var uses []string
		for _, d := range deps {
			switch {
			case d.Extension != "" && dropped["ext\x00"+d.Extension]:
			case d.Relation != "" && dropped["rel\x00"+d.SchemaName+"\x00"+d.Relation]:
			case d.Column != "" && dropped["col\x00"+d.SchemaName+"\x00"+d.Relation+"\x00"+d.Column]:
			default:
				uses = append(uses, d.Description)
			}
		}
		if len(uses) > 0 {
			problems = append(problems, fmt.Sprintf("extension %q is dropped, but these use it: %s",
				op.Extension.Name, strings.Join(uses, ", ")))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s.\ncadabra never drops an extension with CASCADE, which would drop them too. Change or drop "+
			"them first, or keep the extension block", strings.Join(problems, ".\n"))
	}
	return nil
}

// privilegeChanges describes the MySQL view replacements that change whose privileges
// the view's query runs with: a new SQL SECURITY, or a definer that isn't known (from a
// state file written before cadabra recorded it), which MySQL replaces with the user
// cadabra connects as.
func privilegeChanges(ops []schema.Operation, dbType string) []string {
	var out []string
	for _, op := range ops {
		if op.View == nil || op.OldView == nil || op.View.Materialized ||
			(op.Type != schema.OpReplaceView && op.Type != schema.OpCreateView) {
			continue
		}
		v, old := op.View, op.OldView
		if schema.SecurityChanges(v, old) {
			whose := "the user who reads it"
			if v.SQLSecurity == "definer" {
				whose = "its definer"
				if old.Definer != "" {
					whose += " " + old.Definer
				}
			}
			out = append(out, fmt.Sprintf("changes the SQL SECURITY of view %q from %s to %s: its query then runs with the "+
				"privileges of %s", v.Label(), schema.SecurityOf(old), v.SQLSecurity, whose))
		}
		if dbType == "mysql" && old.Definer == "" {
			out = append(out, fmt.Sprintf("replaces view %q, whose definer the state file doesn't record, so the user "+
				"cadabra connects as becomes its definer. Plan against the database, without --state-file, to keep it", v.Label()))
		}
	}
	return out
}

// definerWarnings says when replacing a MySQL view keeps a definer other than the
// account cadabra connects as, which needs a privilege the account may not have.
func definerWarnings(ops []schema.Operation, user string) []string {
	var out []string
	for _, op := range ops {
		if op.Type != schema.OpReplaceView || op.OldView == nil || op.OldView.Definer == "" || user == "" ||
			op.OldView.Definer == user {
			continue
		}
		out = append(out, fmt.Sprintf("replacing view %q keeps its definer %s, another account than the one cadabra "+
			"connects as (%s), which needs the SET_ANY_DEFINER privilege (SET_USER_ID before MySQL 8.2, or SUPER). "+
			"Without it, apply fails at that statement", op.View.Label(), op.OldView.Definer, user))
	}
	return out
}
