package schema

import (
	"fmt"
	"strings"
)

var validTriggerEvents = map[string]bool{"insert": true, "update": true, "delete": true, "truncate": true}

// triggers checks the declared triggers: each named once (per table on PostgreSQL, per
// schema on MySQL), with the timing, events and level its database has, UPDATE OF
// columns of the table, and on PostgreSQL a function that, if declared, is a trigger
// function.
func (v *validator) triggers() {
	mysqlNames := map[string]string{}
	columns := map[string]map[string]bool{}
	sources := map[string]string{}
	for _, t := range v.s.Tables {
		cols := map[string]bool{}
		for _, c := range t.Columns {
			cols[c.Name] = true
		}
		columns[orPublic(t.SchemaName)+"."+t.Name] = cols
		sources[orPublic(t.SchemaName)+"."+t.Name] = t.Source
	}
	for _, view := range v.s.Views {
		sources[orPublic(view.SchemaName)+"."+view.Name] = view.Source
	}
	for _, o := range TriggerOwners(v.s) {
		kind := "table"
		if o.View {
			kind = "view"
		}
		source := sources[o.SchemaName+"."+o.Name]
		seen := map[string]bool{}
		for _, t := range o.Triggers {
			where := fmt.Sprintf("%s %q: trigger %q", kind, qualified(o.SchemaName, o.Name), t.Name)
			switch {
			case strings.TrimSpace(t.Name) == "":
				v.add(source, "%s %q: a trigger needs a name", kind, qualified(o.SchemaName, o.Name))
			case seen[t.Name]:
				v.add(source, "%s is declared more than once", where)
			case v.mysql && mysqlNames[o.SchemaName+"."+t.Name] != "":
				v.add(source, "%s: the name is already used by a trigger of table %q. MySQL trigger names are unique per "+
					"database", where, mysqlNames[o.SchemaName+"."+t.Name])
			}
			seen[t.Name] = true
			mysqlNames[o.SchemaName+"."+t.Name] = o.Name
			if len(t.Events) == 0 {
				v.add(source, "%s needs events, e.g. [\"insert\", \"update\"]", where)
			}
			for _, e := range t.Events {
				if !validTriggerEvents[e] {
					v.add(source, "%s: event %q is not valid. Use \"insert\", \"update\", \"delete\" or \"truncate\"", where, e)
				}
			}
			if dup := firstDuplicate(t.Events); dup != "" {
				v.add(source, "%s lists event %q more than once", where, dup)
			}
			if v.mysql {
				v.mysqlTrigger(source, where, o, t)
			} else {
				v.postgresTrigger(source, where, o, t, columns[o.SchemaName+"."+o.Name])
			}
		}
	}
}

func (v *validator) mysqlTrigger(source, where string, o TriggerOwner, t *Trigger) {
	if o.View {
		v.add(source, "%s: MySQL has no triggers on views", where)
	}
	if t.Timing != "before" && t.Timing != "after" {
		v.add(source, "%s: timing = %q is not valid on MySQL. Use \"before\" or \"after\"", where, t.Timing)
	}
	if len(t.Events) > 1 {
		v.add(source, "%s: a MySQL trigger has one event. Declare a trigger for each", where)
	}
	if len(t.Events) == 1 && t.Events[0] == "truncate" {
		v.add(source, "%s: MySQL has no truncate triggers", where)
	}
	if t.ForEach != "" && t.ForEach != "row" {
		v.add(source, "%s: MySQL triggers run for each row, so for_each = %q is not supported", where, t.ForEach)
	}
	if strings.TrimSpace(t.Body) == "" {
		v.add(source, "%s needs a body, the statement it runs", where)
	}
	for _, a := range []attrSet{{"function", t.FunctionName != ""}, {"args", len(t.Args) > 0}, {"columns", len(t.Columns) > 0},
		{"when", t.When != ""}, {"old_table", t.OldTable != ""}, {"new_table", t.NewTable != ""}} {
		if a.set {
			v.add(source, "%s: %s is PostgreSQL's. Remove it: a MySQL trigger runs its body", where, a.name)
		}
	}
}

func (v *validator) postgresTrigger(source, where string, o TriggerOwner, t *Trigger, cols map[string]bool) {
	switch t.Timing {
	case "before", "after":
	case "instead of":
		if !o.View {
			v.add(source, "%s: instead of triggers are on views. Use \"before\" or \"after\"", where)
		}
		if t.When != "" {
			v.add(source, "%s: an instead of trigger can't have a when condition", where)
		}
	default:
		v.add(source, "%s: timing = %q is not valid. Use \"before\", \"after\" or \"instead of\"", where, t.Timing)
	}
	if t.ForEach != "row" && t.ForEach != "statement" {
		v.add(source, "%s needs for_each = \"row\" or \"statement\"", where)
	}
	if t.Body != "" {
		v.add(source, "%s: body is MySQL's. A PostgreSQL trigger executes a function: declare it in a function block "+
			"that returns trigger, and name it in function", where)
	}
	if t.FunctionName == "" {
		v.add(source, "%s needs function, the trigger function it executes", where)
	}
	if len(t.Columns) > 0 && !contains(t.Events, "update") {
		v.add(source, "%s: columns are the columns of an update event, which it doesn't have", where)
	}
	for _, c := range t.Columns {
		if cols != nil && !cols[c] {
			v.add(source, "%s: column %q is not a column of the table", where, c)
		}
	}
	// A declared function of that name must be a trigger function.
	for _, f := range v.s.Functions {
		if f.Procedure || f.Name != t.FunctionName || (t.FunctionSchema != "" && orPublic(f.SchemaName) != t.FunctionSchema) {
			continue
		}
		if len(f.IdentityTypes()) == 0 && !strings.EqualFold(strings.TrimSpace(f.Returns), "trigger") {
			v.add(source, "%s: function %q returns %s, but a trigger function returns trigger", where,
				f.Label("postgres"), orDefault(f.Returns, "a record"))
		}
	}
}
