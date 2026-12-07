package schema

import (
	"fmt"
	"sort"
	"strings"
)

// Trigger is a trigger on a table or (PostgreSQL) a view. On PostgreSQL it executes a
// function; on MySQL it has a body of its own. Its WHEN condition and body are raw SQL
// that cadabra writes into CREATE TRIGGER as declared.
type Trigger struct {
	Name    string
	Timing  string   // "before", "after" or "instead of"
	Events  []string // "insert", "update", "delete" and (PostgreSQL) "truncate"
	Columns []string `json:",omitempty"` // UPDATE OF these columns (PostgreSQL)
	ForEach string   // "row" or "statement"

	// PostgreSQL: the WHEN condition, the function executed and the arguments passed to
	// it, and the names of the transition tables (REFERENCING OLD TABLE AS ...).
	When           string   `json:",omitempty"`
	FunctionSchema string   `json:",omitempty"` // "" when not declared: found on the search_path
	FunctionName   string   `json:",omitempty"`
	Args           []string `json:",omitempty"`
	OldTable       string   `json:",omitempty"`
	NewTable       string   `json:",omitempty"`

	// Body is a MySQL trigger's statement.
	Body string `json:",omitempty"`

	// Definer is a current MySQL trigger's definer, as user@host, read from the database
	// or recorded in the state file after an apply. Replacing the trigger keeps it.
	// SQLMode is the sql_mode it was created with.
	Definer string `json:",omitempty"`
	SQLMode string `json:",omitempty"`
}

// triggerEvents are the events in the order PostgreSQL writes them.
var triggerEvents = []string{"insert", "delete", "update", "truncate"}

// SortEvents returns trigger events in the order PostgreSQL writes them, without
// duplicates.
func SortEvents(events []string) []string {
	seen := map[string]bool{}
	for _, e := range events {
		seen[e] = true
	}
	var out []string
	for _, e := range triggerEvents {
		if seen[e] {
			out = append(out, e)
			delete(seen, e)
		}
	}
	for e := range seen {
		out = append(out, e) // invalid, which validation reports
	}
	sort.Strings(out[len(out)-len(seen):])
	return out
}

// Function returns the function a PostgreSQL trigger executes, as "schema.name", or
// "name" when its schema isn't declared (see JoinFunctionName).
func (t *Trigger) Function() string {
	return JoinFunctionName(t.FunctionSchema, t.FunctionName)
}

// JoinFunctionName writes a trigger's function as SplitFunctionName reads it: "name",
// or "schema.name" when schemaName isn't "". A part that has a dot or a double quote
// is written in double quotes, with a double quote in it doubled, e.g. "a.b".
func JoinFunctionName(schemaName, name string) string {
	quote := func(s string) string {
		if !strings.ContainsAny(s, `."`) {
			return s
		}
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	if schemaName == "" {
		return quote(name)
	}
	return quote(schemaName) + "." + quote(name)
}

// SplitFunctionName splits a trigger's function, "name" or "schema.name", into its
// schema ("" when it has none) and name. A part may be in double quotes, as
// JoinFunctionName writes one with a dot; without any, the function is split at its
// last dot.
func SplitFunctionName(s string) (schemaName, name string) {
	if !strings.Contains(s, `"`) {
		if i := strings.LastIndex(s, "."); i > 0 {
			return s[:i], s[i+1:]
		}
		return "", s
	}
	var parts []string
	for i := 0; i <= len(s); {
		var part strings.Builder
		if i < len(s) && s[i] == '"' {
			for i++; i < len(s); i++ {
				if s[i] == '"' {
					if i+1 < len(s) && s[i+1] == '"' {
						part.WriteByte('"')
						i++
						continue
					}
					i++
					break
				}
				part.WriteByte(s[i])
			}
		} else {
			for ; i < len(s) && s[i] != '.'; i++ {
				part.WriteByte(s[i])
			}
		}
		parts = append(parts, part.String())
		if i >= len(s) || s[i] != '.' {
			break
		}
		i++ // the dot
	}
	if len(parts) == 1 {
		return "", parts[0]
	}
	return strings.Join(parts[:len(parts)-1], "."), parts[len(parts)-1]
}

// TriggerChanges lists what differs between current trigger old and declared trigger
// new, as "attribute: old -> new", in dialect d. The WHEN condition is compared as an
// expression, and a function without a schema matches one of that name in any schema.
func TriggerChanges(dbType string, d Dialect, old, new *Trigger) []string {
	var out []string
	add := func(name, a, b string) {
		if a != b {
			out = append(out, fmt.Sprintf("%s: %s -> %s", name, orDefault(a, "(none)"), orDefault(b, "(none)")))
		}
	}
	add("timing", old.Timing, new.Timing)
	if !sameStringSet(old.Events, new.Events) {
		add("events", strings.Join(SortEvents(old.Events), ", "), strings.Join(SortEvents(new.Events), ", "))
	}
	if dbType == "mysql" {
		if !SameBody(dbType, old.Body, new.Body) {
			out = append(out, "body changes")
		}
		return out
	}
	add("for_each", old.ForEach, new.ForEach)
	if !sameStringSet(old.Columns, new.Columns) {
		add("columns", strings.Join(old.Columns, ", "), strings.Join(new.Columns, ", "))
	}
	if (old.When == "") != (new.When == "") || (old.When != "" && !ExprEqualIn(d, old.When, new.When)) {
		add("when", old.When, new.When)
	}
	if old.FunctionName != new.FunctionName ||
		(old.FunctionSchema != "" && new.FunctionSchema != "" && old.FunctionSchema != new.FunctionSchema) {
		add("function", old.Function(), new.Function())
	}
	if strings.Join(old.Args, "\x00") != strings.Join(new.Args, "\x00") {
		add("args", strings.Join(quoteEach(old.Args), ", "), strings.Join(quoteEach(new.Args), ", "))
	}
	add("old_table", old.OldTable, new.OldTable)
	add("new_table", old.NewTable, new.NewTable)
	return out
}

// TriggerOwner is a table or view with triggers.
type TriggerOwner struct {
	SchemaName, Name string
	View             bool
	Triggers         []*Trigger
}

// TriggerOwners returns the tables and views of s that have triggers, or for current
// schemas, could have.
func TriggerOwners(s *Schema) []TriggerOwner {
	var out []TriggerOwner
	for _, t := range s.Tables {
		out = append(out, TriggerOwner{SchemaName: orPublic(t.SchemaName), Name: t.Name, Triggers: t.Triggers})
	}
	for _, v := range s.Views {
		if !v.Materialized {
			out = append(out, TriggerOwner{SchemaName: orPublic(v.SchemaName), Name: v.Name, View: true, Triggers: v.Triggers})
		}
	}
	return out
}

// TriggerSchemas returns the schemas whose triggers the declared schema s manages: those
// of the tables and views it declares a trigger on. Files written before cadabra
// managed triggers declare none, and leave the database's alone.
func TriggerSchemas(s *Schema) map[string]bool {
	out := map[string]bool{}
	for _, o := range TriggerOwners(s) {
		if len(o.Triggers) > 0 {
			out[o.SchemaName] = true
		}
	}
	return out
}

// ResolveTriggerFunction returns the schema of the function a declared trigger
// executes: the declared one, or if none is declared, that of the only declared function
// of that name without arguments, or "" for the search_path to find it.
func ResolveTriggerFunction(s *Schema, t *Trigger) string {
	if t.FunctionSchema != "" {
		return t.FunctionSchema
	}
	found := ""
	for _, f := range s.Functions {
		if f.Procedure || f.Name != t.FunctionName || len(f.IdentityTypes()) > 0 {
			continue
		}
		if found != "" && found != orPublic(f.SchemaName) {
			return ""
		}
		found = orPublic(f.SchemaName)
	}
	return found
}

// diffTriggers returns the operations that make the current triggers the declared ones.
// ops are the plan's other operations: a table or view created or created again gets
// all its triggers; on PostgreSQL a trigger whose function is dropped and created
// again, or that uses a column the plan drops or changes the type of, is dropped before
// and created again after. A changed trigger is replaced: with CREATE OR REPLACE
// TRIGGER on PostgreSQL, and by dropping it and creating it again on MySQL.
func diffTriggers(desired, current *Schema, ops []Operation, d Dialect) []Operation {
	dbType := desired.Database.Type
	managed := TriggerSchemas(desired)
	currentOwners := map[string]TriggerOwner{}
	for _, o := range TriggerOwners(current) {
		currentOwners[o.SchemaName+"."+o.Name] = o
	}
	// Views the plan creates, or drops and creates again, with all their triggers.
	recreated := map[string]bool{}
	for _, op := range ops {
		if op.Type == OpCreateView {
			recreated[orPublic(op.View.SchemaName)+"."+op.View.Name] = true
		}
	}
	rebuiltFns := map[string]bool{}
	for _, op := range ops {
		if op.Type == OpDropFunction && op.Rebuild && !op.Function.Procedure && len(op.Function.IdentityTypes()) == 0 {
			rebuiltFns[orPublic(op.Function.SchemaName)+"\x00"+op.Function.Name] = true
		}
	}
	changed := changedColumns(ops)
	for _, op := range ops {
		if op.Type == OpDropColumn && op.Rebuild {
			changed = append(changed, changedColumn{orPublic(op.SchemaName), op.Table, op.Column.Name})
		}
	}

	var out []Operation
	newOp := func(typ OperationType, o TriggerOwner, t *Trigger) Operation {
		return Operation{Type: typ, SchemaName: o.SchemaName, Table: o.Name, Trigger: t, TriggerOnView: o.View}
	}
	for _, o := range TriggerOwners(desired) {
		key := o.SchemaName + "." + o.Name
		cur, exists := currentOwners[key]
		if !exists || recreated[key] {
			for _, t := range o.Triggers {
				out = append(out, newOp(OpCreateTrigger, o, resolved(desired, t)))
			}
			continue
		}
		curTriggers := map[string]*Trigger{}
		for _, t := range cur.Triggers {
			curTriggers[t.Name] = t
		}
		declared := map[string]bool{}
		for _, t := range o.Triggers {
			declared[t.Name] = true
			t = resolved(desired, t)
			ct := curTriggers[t.Name]
			switch {
			case ct == nil:
				out = append(out, newOp(OpCreateTrigger, o, t))
			case dbType != "mysql" && triggerNeedsRebuild(d, desired, o, t, rebuiltFns, changed):
				drop := newOp(OpDropTrigger, o, ct)
				drop.Rebuild = true
				create := newOp(OpCreateTrigger, o, t)
				create.Rebuild, create.OldTrigger = true, ct
				out = append(out, drop, create)
			case len(TriggerChanges(dbType, d, ct, t)) > 0:
				replace := newOp(OpReplaceTrigger, o, t)
				replace.OldTrigger = ct
				out = append(out, replace)
			}
		}
		if !managed[o.SchemaName] {
			continue
		}
		for _, ct := range cur.Triggers {
			if !declared[ct.Name] {
				out = append(out, newOp(OpDropTrigger, o, ct))
			}
		}
	}
	return out
}

// resolved returns a declared trigger with the schema of its function filled in where
// the files tell it (see ResolveTriggerFunction).
func resolved(desired *Schema, t *Trigger) *Trigger {
	if t.FunctionName == "" || t.FunctionSchema != "" {
		return t
	}
	out := *t
	out.FunctionSchema = ResolveTriggerFunction(desired, t)
	return &out
}

// triggerNeedsRebuild reports whether a PostgreSQL trigger must be dropped and created
// again around the plan's other changes: its function is dropped and created again, or
// it uses a column (in UPDATE OF or its WHEN condition) that the plan drops or changes
// the type of, which PostgreSQL refuses while the trigger exists.
func triggerNeedsRebuild(d Dialect, desired *Schema, o TriggerOwner, t *Trigger, rebuiltFns map[string]bool, changed []changedColumn) bool {
	fnSchema := ResolveTriggerFunction(desired, t)
	for key := range rebuiltFns {
		s, n, _ := strings.Cut(key, "\x00")
		if n == t.FunctionName && (fnSchema == "" || fnSchema == s) {
			return true
		}
	}
	for _, c := range changed {
		if c.schema != o.SchemaName || c.table != o.Name {
			continue
		}
		if c.column == "" || contains(t.Columns, c.column) || (t.When != "" && ViewMentions(d, t.When, c.column)) {
			return true
		}
	}
	return false
}
