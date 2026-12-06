package schema

// Ownership: cadabra drops a view that the files don't declare only in a schema where
// they declare at least one view, and a materialized view only in a schema where they
// declare at least one materialized view. Files written before cadabra managed views
// declare none, so the views (and materialized views) a database already has are left
// alone, as are those in other schemas.

// viewKinds returns the schemas in which s declares views, and those in which it
// declares materialized views.
func viewKinds(s *Schema) (views, materialized map[string]bool) {
	views, materialized = map[string]bool{}, map[string]bool{}
	for _, v := range s.Views {
		if v.Materialized {
			materialized[orPublic(v.SchemaName)] = true
		} else {
			views[orPublic(v.SchemaName)] = true
		}
	}
	return views, materialized
}

// ManagesView reports whether the declared schema s manages current view v: it
// declares v, or at least one view of v's kind in v's schema, so that v is dropped if
// it isn't declared.
func ManagesView(s *Schema, v *View) bool {
	for _, dv := range s.Views {
		if viewKey(dv) == viewKey(v) {
			return true
		}
	}
	views, materialized := viewKinds(s)
	if v.Materialized {
		return materialized[orPublic(v.SchemaName)]
	}
	return views[orPublic(v.SchemaName)]
}

// viewAction is what a plan does with a view.
type viewAction int

const (
	viewKeep    viewAction = iota
	viewCreate             // new: create it
	viewReplace            // CREATE OR REPLACE VIEW
	viewRebuild            // drop the current view and create the declared one
	viewDrop               // drop it: not declared
)

// diffViews returns the operations that make the current views (and materialized
// views) the declared ones. tableOps are the plan's other operations: on PostgreSQL,
// which refuses to drop or change the type of a column a view uses, or to drop a table
// or view another view uses, the views that use what they drop or retype are dropped
// before them and created again after them.
//
// Views are dropped in an order where each comes before the views it uses, and created
// (or replaced) in an order where each comes after the views it uses. Which views a
// view uses comes from the database's catalog for current views, where it was read,
// and otherwise from the names its query mentions; a false match only adds an ordering
// constraint, or rebuilds a view that didn't need it.
func diffViews(desired, current *Schema, tableOps []Operation, d Dialect) []Operation {
	dbType := desired.Database.Type
	dbName := desired.Database.Config["name"]
	declared := map[string]*View{}
	for _, v := range desired.Views {
		declared[viewKey(v)] = v
	}
	currentViews := map[string]*View{}
	for _, v := range current.Views {
		currentViews[viewKey(v)] = v
	}

	actions := map[string]viewAction{}
	for _, dv := range desired.Views {
		cv := currentViews[viewKey(dv)]
		switch {
		case cv == nil:
			actions[viewKey(dv)] = viewCreate
		case cv.Materialized != dv.Materialized:
			actions[viewKey(dv)] = viewRebuild
		case dv.SameDefinition(d, dbName, cv):
		case dv.Materialized:
			actions[viewKey(dv)] = viewRebuild // no CREATE OR REPLACE for materialized views
		case dbType == "mysql" || columnsKept(cv.Columns, dv.Columns):
			actions[viewKey(dv)] = viewReplace
		default:
			actions[viewKey(dv)] = viewRebuild
		}
	}
	for _, cv := range current.Views {
		if declared[viewKey(cv)] == nil && ManagesView(desired, cv) {
			actions[viewKey(cv)] = viewDrop
		}
	}

	// On PostgreSQL, a declared view that uses a table or column the plan drops or
	// retypes, or a view the plan drops, is rebuilt around the change. Views that cadabra
	// doesn't manage are left to checkViews in the planner, which reads the catalog.
	if dbType != "mysql" {
		changed := changedColumns(tableOps)
		for {
			more := false
			for _, cv := range current.Views {
				key := viewKey(cv)
				if declared[key] == nil {
					continue
				}
				switch actions[key] {
				case viewRebuild, viewDrop:
					continue
				}
				if viewUsesChanged(d, cv, changed) || usesDroppedView(d, cv, current.Views, actions) {
					actions[key] = viewRebuild
					more = true
				}
			}
			if !more {
				break
			}
		}
	}

	// Drops, each view before the views it uses.
	var dropped []*View
	for _, cv := range current.Views {
		switch actions[viewKey(cv)] {
		case viewRebuild, viewDrop:
			dropped = append(dropped, cv)
		}
	}
	dropped = OrderViews(dropped, func(a, b *View) bool { return viewUses(d, a, b) })
	var ops []Operation
	for i := len(dropped) - 1; i >= 0; i-- {
		cv := dropped[i]
		ops = append(ops, Operation{Type: OpDropView, SchemaName: cv.SchemaName, View: cv,
			Rebuild: actions[viewKey(cv)] == viewRebuild})
	}

	// Creates and replacements, each view after the views it uses.
	var created []*View
	for _, dv := range desired.Views {
		switch actions[viewKey(dv)] {
		case viewCreate, viewReplace, viewRebuild:
			created = append(created, dv)
		}
	}
	created = OrderViews(created, func(a, b *View) bool { return ViewMentions(d, a.Definition, b.Name) })
	for _, dv := range created {
		cv := currentViews[viewKey(dv)]
		switch actions[viewKey(dv)] {
		case viewReplace:
			ops = append(ops, Operation{Type: OpReplaceView, SchemaName: dv.SchemaName, View: dv, OldView: cv})
		default:
			ops = append(ops, Operation{Type: OpCreateView, SchemaName: dv.SchemaName, View: dv,
				OldView: cv, Rebuild: actions[viewKey(dv)] == viewRebuild})
		}
	}

	// The indexes of materialized views that stay. One that is created or rebuilt gets
	// its indexes with it.
	for _, dv := range desired.Views {
		cv := currentViews[viewKey(dv)]
		if !dv.Materialized || cv == nil || actions[viewKey(dv)] != viewKeep {
			continue
		}
		owner := &Table{Name: cv.Name, SchemaName: cv.SchemaName, Indexes: cv.Indexes}
		for _, op := range diffIndexes(dv.Name, dv.SchemaName, dv.Indexes, owner, nil, d) {
			op.View = dv
			ops = append(ops, op)
		}
	}
	return ops
}

// columnsKept reports whether a view with columns new can replace one with columns old
// in place, as PostgreSQL requires: the same columns, by name and type, in the same
// order, and any new ones after them. Unknown columns can't be shown to be kept.
func columnsKept(old, new []ViewColumn) bool {
	if old == nil || new == nil || len(new) < len(old) {
		return false
	}
	for i := range old {
		if old[i] != new[i] {
			return false
		}
	}
	return true
}

// changedColumn is a table, or a column of it, that a plan drops or whose type it
// changes. column is "" for the whole table.
type changedColumn struct {
	schema, table, column string
}

func changedColumns(ops []Operation) []changedColumn {
	var out []changedColumn
	for _, op := range ops {
		switch {
		case op.Type == OpDropTable:
			out = append(out, changedColumn{orPublic(op.SchemaName), op.Table, ""})
		case op.Type == OpDropColumn:
			out = append(out, changedColumn{orPublic(op.SchemaName), op.Table, op.Column.Name})
		case op.Type == OpAlterColumn && !op.OldColumn.Type.Equal(op.NewColumn.Type):
			out = append(out, changedColumn{orPublic(op.SchemaName), op.Table, op.NewColumn.Name})
		}
	}
	return out
}

// viewUsesChanged reports whether current view v uses one of the changed tables or
// columns.
func viewUsesChanged(d Dialect, v *View, changed []changedColumn) bool {
	for _, c := range changed {
		if v.Uses != nil {
			for _, dep := range v.Uses {
				if orPublic(dep.SchemaName) != c.schema || dep.Name != c.table {
					continue
				}
				if c.column == "" || dep.Columns == nil || contains(dep.Columns, c.column) {
					return true
				}
			}
			continue
		}
		if ViewMentions(d, v.Definition, c.table) && (c.column == "" || ViewMentions(d, v.Definition, c.column)) {
			return true
		}
	}
	return false
}

// usesDroppedView reports whether current view v uses a view the plan drops.
func usesDroppedView(d Dialect, v *View, views []*View, actions map[string]viewAction) bool {
	for _, other := range views {
		switch actions[viewKey(other)] {
		case viewRebuild, viewDrop:
			if other != v && viewUses(d, v, other) {
				return true
			}
		}
	}
	return false
}

// viewUses reports whether current view a uses view b: by the catalog, where it was
// read, or else by name.
func viewUses(d Dialect, a, b *View) bool {
	if a.Uses != nil {
		for _, dep := range a.Uses {
			if orPublic(dep.SchemaName) == orPublic(b.SchemaName) && dep.Name == b.Name {
				return true
			}
		}
		return false
	}
	return ViewMentions(d, a.Definition, b.Name)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
