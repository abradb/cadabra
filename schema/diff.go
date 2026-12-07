package schema

import (
	"fmt"
	"sort"
	"strings"
)

// Diff compares the desired schema against the current schema and returns
// an ordered list of operations needed to migrate from current to desired.
func Diff(desired, current *Schema) []Operation {
	// Schemas the declared tables and enums need, then enums (tables may reference them).
	ops := createSchemas(desired, current)
	ops = append(ops, diffExtensions(desired, current)...)
	ops = append(ops, diffEnums(desired.Enums, current.Enums)...)
	ops = append(ops, diffSequences(desired, current)...)
	// Functions after the types and sequences they may use, before the tables (see
	// Operation.Priority).
	ops = append(ops, diffFunctions(desired, current, DialectOf(desired.Database.Type, current.SQLMode))...)

	desiredTables := tableMap(desired.Tables)
	currentTables := tableMap(current.Tables)

	// Iterate the slices, not the maps, so the plan is the same on every run.

	// Tables to create (in desired but not current)
	for _, dt := range desired.Tables {
		if _, exists := currentTables[tableKey(dt)]; !exists {
			ops = append(ops, Operation{
				Type:       OpCreateTable,
				Table:      dt.Name,
				SchemaName: dt.SchemaName,
				TableDef:   dt,
			})
		}
	}

	// Tables to drop (in current but not desired)
	for _, ct := range current.Tables {
		if _, exists := desiredTables[tableKey(ct)]; !exists {
			// Drop all FKs referencing this table first
			for _, otherTable := range current.Tables {
				for _, fk := range otherTable.ForeignKeys {
					if fk.References == ct.Name && RefSchema(otherTable, fk) == ct.SchemaName {
						ops = append(ops, Operation{
							Type:       OpDropForeignKey,
							Table:      otherTable.Name,
							SchemaName: otherTable.SchemaName,
							ForeignKey: fk,
						})
					}
				}
			}
			ops = append(ops, Operation{
				Type:       OpDropTable,
				Table:      ct.Name,
				SchemaName: ct.SchemaName,
				TableDef:   ct,
			})
		}
	}

	// Tables that exist in both. diff their contents
	for _, dt := range desired.Tables {
		ct, exists := currentTables[tableKey(dt)]
		if !exists {
			continue
		}
		ops = append(ops, diffTable(dt, ct, desired.Database.Type, DialectOf(desired.Database.Type, current.SQLMode))...)
	}

	// Foreign keys that use a primary key or unique key being dropped or replaced must
	// be dropped first and added back afterwards.
	ops = append(ops, rebuildForeignKeysOnDroppedKeys(desired, current, ops)...)

	// Views, around the table changes on PostgreSQL (see diffViews).
	ops = append(ops, diffViews(desired, current, ops, DialectOf(desired.Database.Type, current.SQLMode))...)

	// Triggers, once it is known which tables, views, columns and functions change.
	ops = append(ops, diffTriggers(desired, current, ops, DialectOf(desired.Database.Type, current.SQLMode))...)

	// Sort by priority for correct execution order
	sort.SliceStable(ops, func(i, j int) bool {
		return ops[i].Priority() < ops[j].Priority()
	})

	return ops
}

// createSchemas returns an operation creating each schema (on MySQL, database) that a
// declared table, enum or view is in and that doesn't exist: introspection didn't find
// it and no current table, enum or view is in it. "public" always exists. Schemas are never dropped,
// so a schema left empty by a plan stays.
func createSchemas(desired, current *Schema) []Operation {
	exists := map[string]bool{"": true, "public": true}
	for _, name := range current.Schemas {
		exists[name] = true
	}
	for _, t := range current.Tables {
		exists[t.SchemaName] = true
	}
	for _, e := range current.Enums {
		exists[e.SchemaName] = true
	}
	for _, v := range current.Views {
		exists[v.SchemaName] = true
	}
	for _, s := range current.Sequences {
		exists[s.SchemaName] = true
	}
	for _, f := range current.Functions {
		exists[f.SchemaName] = true
	}
	var names []string
	need := func(name string) {
		if !exists[name] {
			exists[name] = true
			names = append(names, name)
		}
	}
	for _, e := range desired.Enums {
		need(e.SchemaName)
	}
	for _, t := range desired.Tables {
		need(t.SchemaName)
	}
	for _, v := range desired.Views {
		need(v.SchemaName)
	}
	for _, s := range desired.Sequences {
		need(s.SchemaName)
	}
	for _, f := range desired.Functions {
		need(orPublic(f.SchemaName))
	}
	for _, e := range desired.Extensions {
		if e.SchemaName != "" {
			need(e.SchemaName)
		}
	}
	sort.Strings(names)
	var ops []Operation
	for _, name := range names {
		ops = append(ops, Operation{Type: OpCreateSchema, SchemaName: name})
	}
	return ops
}

// diffTable compares two versions of the same table and returns the operations
// needed to transform current into desired.
func diffTable(desired, current *Table, dbType string, d Dialect) []Operation {
	var ops []Operation
	schemaName := desired.SchemaName
	tableName := desired.Name

	// The table's default character set and collation (MySQL), before the columns
	// added in the same plan, which get them.
	defaultChanges := !TableCharsetsEqual(desired, current)
	if defaultChanges {
		ops = append(ops, Operation{
			Type:       OpAlterTable,
			Table:      tableName,
			SchemaName: schemaName,
			TableDef:   desired,
			OldTable:   current,
		})
	}

	// Columns the database can't change in place are dropped and added again, and so
	// are the keys, indexes, foreign keys and checks that use them.
	rebuilt := rebuiltColumns(desired, current, dbType, d)

	// Diff columns. A column changed while the table's default changes must keep its
	// own character set, which may only be known from the old default (see OldTable).
	columnOps := diffColumns(tableName, schemaName, desired.Columns, current.Columns, rebuilt, d)
	for i := range columnOps {
		if defaultChanges && columnOps[i].Type == OpAlterColumn {
			columnOps[i].OldTable = current
		}
	}
	ops = append(ops, columnOps...)

	// Diff the primary key
	if !stringsEqual(desired.PrimaryKey, current.PrimaryKey) || usesAny(current.PrimaryKey, rebuilt) {
		if len(current.PrimaryKey) > 0 {
			ops = append(ops, Operation{
				Type:       OpDropPrimaryKey,
				Table:      tableName,
				SchemaName: schemaName,
				TableDef:   current,
				PrimaryKey: current.PrimaryKey,
			})
		}
		if len(desired.PrimaryKey) > 0 {
			ops = append(ops, Operation{
				Type:       OpAddPrimaryKey,
				Table:      tableName,
				SchemaName: schemaName,
				TableDef:   desired,
				PrimaryKey: desired.PrimaryKey,
			})
		}
	}

	// Diff indexes
	ops = append(ops, diffIndexes(tableName, schemaName, desired.Indexes, current, rebuilt, d)...)

	// Diff foreign keys
	ops = append(ops, diffForeignKeys(tableName, schemaName, desired.ForeignKeys, current.ForeignKeys, rebuilt)...)

	// Diff check constraints
	ops = append(ops, diffChecks(tableName, schemaName, desired.Checks, current.Checks, rebuilt, d)...)

	return ops
}

// rebuiltColumns returns the columns of a table that change in a way the database can't
// make in place, so they are dropped and added again: on PostgreSQL, a computed
// column's expression, or a plain column becoming computed; on MySQL, a computed
// column changing between stored and virtual, or a plain column becoming or ceasing to
// be a virtual one. Other changes to computed columns are made in place: PostgreSQL can
// turn a computed column into a plain one, and MySQL can change a computed column's
// expression and turn a plain column into a stored one and back.
func rebuiltColumns(desired, current *Table, dbType string, d Dialect) map[string]bool {
	currentCols := map[string]*Column{}
	for _, c := range current.Columns {
		currentCols[c.Name] = c
	}
	rebuilt := map[string]bool{}
	for _, dc := range desired.Columns {
		cc := currentCols[dc.Name]
		if cc == nil {
			continue
		}
		was, is := cc.Computed != nil, dc.Computed != nil
		switch {
		case !was && !is:
			continue
		case dbType == "mysql":
			if (was && is && cc.Stored != dc.Stored) || (was != is && !(was && cc.Stored) && !(is && dc.Stored)) {
				rebuilt[dc.Name] = true
			}
		case is && (!was || !ExprEqualIn(d, *dc.Computed, *cc.Computed) || dc.Stored != cc.Stored):
			rebuilt[dc.Name] = true
		}
	}
	return rebuilt
}

// usesAny reports whether any of cols is in set.
func usesAny(cols []string, set map[string]bool) bool {
	for _, c := range cols {
		if set[c] {
			return true
		}
	}
	return false
}

// exprUsesAny reports whether a SQL expression mentions one of the columns in set, as a
// name outside string literals: plain (in any case), or quoted with double quotes or
// backticks. A false match only rebuilds a check that didn't need it.
func exprUsesAny(expr string, set map[string]bool, d Dialect) bool {
	if len(set) == 0 {
		return false
	}
	expr = standardStrings(expr, d)
	lower := map[string]bool{}
	for c := range set {
		lower[strings.ToLower(c)] = true
	}
	for i := 0; i < len(expr); {
		c := expr[i]
		switch {
		case c == '\'':
			i = quotedEnd(expr, i, '\'')
		case !d.mysql() && (c == 'E' || c == 'e') && i+1 < len(expr) && expr[i+1] == '\'' && (i == 0 || !isWordChar(expr[i-1])):
			// A PostgreSQL escape string, in which a backslash escapes a quote.
			i = quotedEndIn(expr, i+1, '\'', true)
		case c == '"' || c == '`':
			end := quotedEnd(expr, i, c)
			name := strings.ReplaceAll(expr[i+1:max(i+1, end-1)], string([]byte{c, c}), string(c))
			if set[name] {
				return true
			}
			i = end
		case isWordChar(c):
			j := i
			for j < len(expr) && (isWordChar(expr[j]) || expr[j] == '$') {
				j++
			}
			if lower[strings.ToLower(expr[i:j])] {
				return true
			}
			i = j
		default:
			i++
		}
	}
	return false
}

// quotedEnd returns the index just past the quoted text starting at s[start], where a
// doubled quote character stands for itself.
func quotedEnd(s string, start int, quote byte) int {
	return quotedEndIn(s, start, quote, false)
}

// quotedEndIn is quotedEnd where, with backslash (a MySQL string), a backslash also
// escapes the next character.
func quotedEndIn(s string, start int, quote byte, backslash bool) int {
	for i := start + 1; i < len(s); i++ {
		switch {
		case backslash && s[i] == '\\':
			i++
		case s[i] == quote:
			if i+1 < len(s) && s[i+1] == quote {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(s)
}

func diffColumns(table, schemaName string, desired, current []*Column, rebuilt map[string]bool, d Dialect) []Operation {
	var ops []Operation

	desiredMap := make(map[string]*Column)
	for _, c := range desired {
		desiredMap[c.Name] = c
	}

	currentMap := make(map[string]*Column)
	for _, c := range current {
		currentMap[c.Name] = c
	}

	// Added columns
	for _, dc := range desired {
		if _, exists := currentMap[dc.Name]; !exists {
			ops = append(ops, Operation{
				Type:       OpAddColumn,
				Table:      table,
				SchemaName: schemaName,
				Column:     dc,
			})
		}
	}

	// Dropped columns
	for _, cc := range current {
		if _, exists := desiredMap[cc.Name]; !exists {
			ops = append(ops, Operation{
				Type:       OpDropColumn,
				Table:      table,
				SchemaName: schemaName,
				Column:     cc,
			})
		}
	}

	// Altered columns
	for _, dc := range desired {
		cc, exists := currentMap[dc.Name]
		if !exists {
			continue
		}
		dc = serialAsRead(dc, cc)
		if rebuilt[dc.Name] {
			ops = append(ops,
				Operation{Type: OpDropColumn, Table: table, SchemaName: schemaName, Column: cc, NewColumn: dc, Rebuild: true},
				Operation{Type: OpAddColumn, Table: table, SchemaName: schemaName, Column: dc, Rebuild: true})
			continue
		}
		if columnsEqual(dc, cc, d) {
			continue
		}
		ops = append(ops, Operation{
			Type:       OpAlterColumn,
			Table:      table,
			SchemaName: schemaName,
			OldColumn:  cc,
			NewColumn:  dc,
		})
	}

	return ops
}

// serialAsRead returns declared column dc as current column cc has it when dc is a
// serial column and cc an integer column whose default reads from a sequence it doesn't
// own. Earlier versions of cadabra read such a column as serial, and inspect wrote it
// so; it is now read with its type and default, and declaring it serial still matches.
func serialAsRead(dc, cc *Column) *Column {
	if dc.Type.Native != nil || cc.Type.Native != nil || dc.Default != nil || cc.Default == nil ||
		dc.Generated != nil || cc.Generated != nil || !strings.HasPrefix(strings.ToLower(*cc.Default), "nextval(") {
		return dc
	}
	want := map[string]string{"serial": "integer", "bigserial": "bigint"}[strings.ToLower(dc.Type.Generic)]
	if want == "" || normalizeTypeName(cc.Type.Generic) != want {
		return dc
	}
	out := *dc
	out.Type, out.Default = cc.Type, cc.Default
	return &out
}

func diffIndexes(table, schemaName string, desired []*Index, currentTable *Table, rebuilt map[string]bool, d Dialect) []Operation {
	var ops []Operation
	current := currentTable.Indexes

	desiredMap := make(map[string]*Index)
	for _, idx := range desired {
		desiredMap[idx.Name] = idx
	}

	currentMap := make(map[string]*Index)
	for _, idx := range current {
		currentMap[idx.Name] = idx
	}

	// Added indexes
	for _, di := range desired {
		if _, exists := currentMap[di.Name]; !exists {
			ops = append(ops, Operation{
				Type:       OpAddIndex,
				Table:      table,
				SchemaName: schemaName,
				Index:      di,
			})
		}
	}

	// Dropped indexes
	for _, ci := range current {
		if _, exists := desiredMap[ci.Name]; !exists {
			ops = append(ops, Operation{
				Type:       OpDropIndex,
				Table:      table,
				SchemaName: schemaName,
				Index:      ci,
				TableDef:   currentTable,
			})
		}
	}

	// Changed indexes (drop + recreate)
	for _, di := range desired {
		ci, exists := currentMap[di.Name]
		if !exists {
			continue
		}
		if !ci.Invalid && indexesEqual(di, ci, d) && !usesAny(ci.Columns, rebuilt) && !exprUsesAny(ci.Where, rebuilt, d) {
			continue
		}
		ops = append(ops, Operation{
			Type:       OpDropIndex,
			Table:      table,
			SchemaName: schemaName,
			Index:      ci,
			TableDef:   currentTable,
		})
		ops = append(ops, Operation{
			Type:       OpAddIndex,
			Table:      table,
			SchemaName: schemaName,
			Index:      di,
		})
	}

	return ops
}

func diffForeignKeys(table, schemaName string, desired, current []*ForeignKey, rebuilt map[string]bool) []Operation {
	var ops []Operation

	desiredMap := make(map[string]*ForeignKey)
	for _, fk := range desired {
		desiredMap[fk.Name] = fk
	}

	currentMap := make(map[string]*ForeignKey)
	for _, fk := range current {
		currentMap[fk.Name] = fk
	}

	// Added FKs
	for _, dfk := range desired {
		if _, exists := currentMap[dfk.Name]; !exists {
			ops = append(ops, Operation{
				Type:       OpAddForeignKey,
				Table:      table,
				SchemaName: schemaName,
				ForeignKey: dfk,
			})
		}
	}

	// Dropped FKs
	for _, cfk := range current {
		if _, exists := desiredMap[cfk.Name]; !exists {
			ops = append(ops, Operation{
				Type:       OpDropForeignKey,
				Table:      table,
				SchemaName: schemaName,
				ForeignKey: cfk,
			})
		}
	}

	// Changed FKs (drop + recreate)
	for _, dfk := range desired {
		cfk, exists := currentMap[dfk.Name]
		if !exists {
			continue
		}
		if foreignKeysEqual(dfk, cfk) && !usesAny(cfk.Columns, rebuilt) {
			continue
		}
		ops = append(ops, Operation{
			Type:       OpDropForeignKey,
			Table:      table,
			SchemaName: schemaName,
			ForeignKey: cfk,
		})
		ops = append(ops, Operation{
			Type:       OpAddForeignKey,
			Table:      table,
			SchemaName: schemaName,
			ForeignKey: dfk,
		})
	}

	return ops
}

// Helper functions

func tableKey(t *Table) string {
	return t.SchemaName + "." + t.Name
}

func tableMap(tables []*Table) map[string]*Table {
	m := make(map[string]*Table)
	for _, t := range tables {
		m[tableKey(t)] = t
	}
	return m
}

// ColumnsEqual reports whether declared column a has the definition of current column
// b, ignoring the primary key, which is compared at table level. Attributes a doesn't
// declare that cadabra leaves alone, such as MySQL's ON UPDATE, match any.
func ColumnsEqual(a, b *Column) bool {
	return columnsEqual(a, b, DialectStandard)
}

// ColumnsEqualIn is ColumnsEqual for a database whose expressions are in dialect d.
func ColumnsEqualIn(d Dialect, a, b *Column) bool {
	return columnsEqual(a, b, d)
}

func columnsEqual(a, b *Column, d Dialect) bool {
	if !a.Type.Equal(b.Type) {
		return false
	}
	if a.NotNull != b.NotNull {
		return false
	}
	if a.Unique != b.Unique {
		return false
	}
	if !defaultsEqual(a.Default, b.Default, d) && !booleanDefaultsEqual(a, b, d) {
		return false
	}
	// An empty comment is no comment: both databases store '' as no comment.
	if derefString(a.Comment) != derefString(b.Comment) {
		return false
	}
	if !stringPtrEqual(a.Generated, b.Generated) {
		return false
	}
	if (a.Computed == nil) != (b.Computed == nil) || a.Stored != b.Stored {
		return false
	}
	if a.Computed != nil && !ExprEqualIn(d, *a.Computed, *b.Computed) {
		return false
	}
	if !OnUpdateEqual(a, b) || !charsetsEqual(a, b) {
		return false
	}
	return true
}

// OnUpdateEqual reports whether declared column a has the ON UPDATE of current column
// b. A column that doesn't declare on_update leaves the database's alone, so it matches
// any; on_update = "none" matches a column without one.
func OnUpdateEqual(a, b *Column) bool {
	if a.OnUpdate == nil {
		return true
	}
	return onUpdate(a) == onUpdate(b)
}

// onUpdate returns a column's ON UPDATE value in the form MySQL reports it, or
// OnUpdateNone for none.
func onUpdate(c *Column) string {
	if c.OnUpdate == nil {
		return OnUpdateNone
	}
	if v, ok := NormalizeOnUpdate(*c.OnUpdate); ok {
		return v
	}
	return *c.OnUpdate
}

func indexesEqual(a, b *Index, d Dialect) bool {
	if a.Unique != b.Unique {
		return false
	}
	if !ExprEqualIn(d, a.Where, b.Where) {
		return false
	}
	if len(a.Columns) != len(b.Columns) {
		return false
	}
	for i := range a.Columns {
		if a.Columns[i] != b.Columns[i] {
			return false
		}
	}
	return true
}

func foreignKeysEqual(a, b *ForeignKey) bool {
	if a.References != b.References || a.RefSchema != b.RefSchema {
		return false
	}
	if !stringsEqual(a.Columns, b.Columns) {
		return false
	}
	if !stringsEqual(a.RefColumns, b.RefColumns) {
		return false
	}
	if a.OnDelete != b.OnDelete {
		return false
	}
	if a.OnUpdate != b.OnUpdate {
		return false
	}
	return true
}

func stringsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// DefaultsEqual reports whether two column defaults are the same after normalization.
func DefaultsEqual(a, b *string) bool {
	return defaultsEqual(a, b, DialectStandard)
}

// DefaultsEqualIn is DefaultsEqual for defaults in dialect d.
func DefaultsEqualIn(d Dialect, a, b *string) bool {
	return defaultsEqual(a, b, d)
}

func defaultsEqual(a, b *string, d Dialect) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return NormalizeDefaultIn(d, *a) == NormalizeDefaultIn(d, *b)
}

// booleanDefaultsEqual reports whether two boolean columns have the same default
// written differently: MySQL stores true and false as 1 and 0.
func booleanDefaultsEqual(a, b *Column, d Dialect) bool {
	if a.Default == nil || b.Default == nil || normalizeTypeName(a.Type.Generic) != "boolean" {
		return false
	}
	canon := func(s string) string {
		switch strings.ToLower(strings.Trim(NormalizeDefaultIn(d, s), "'")) {
		case "true", "1":
			return "true"
		case "false", "0":
			return "false"
		}
		return s
	}
	return canon(*a.Default) == canon(*b.Default)
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func stringPtrEqual(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func diffChecks(table, schemaName string, desired, current []*Check, rebuilt map[string]bool, d Dialect) []Operation {
	var ops []Operation

	desiredMap := make(map[string]*Check)
	for _, c := range desired {
		desiredMap[c.Name] = c
	}

	currentMap := make(map[string]*Check)
	for _, c := range current {
		currentMap[c.Name] = c
	}

	// Added checks
	for _, dc := range desired {
		if _, exists := currentMap[dc.Name]; !exists {
			ops = append(ops, Operation{
				Type:       OpAddCheck,
				Table:      table,
				SchemaName: schemaName,
				Check:      dc,
			})
		}
	}

	// Dropped checks
	for _, cc := range current {
		if _, exists := desiredMap[cc.Name]; !exists {
			ops = append(ops, Operation{
				Type:       OpDropCheck,
				Table:      table,
				SchemaName: schemaName,
				Check:      cc,
			})
		}
	}

	// Changed checks (drop + recreate)
	for _, dc := range desired {
		cc, exists := currentMap[dc.Name]
		if !exists {
			continue
		}
		if ExprEqualIn(d, dc.Expr, cc.Expr) && !exprUsesAny(cc.Expr, rebuilt, d) {
			continue
		}
		ops = append(ops, Operation{
			Type:       OpDropCheck,
			Table:      table,
			SchemaName: schemaName,
			Check:      cc,
		})
		ops = append(ops, Operation{
			Type:       OpAddCheck,
			Table:      table,
			SchemaName: schemaName,
			Check:      dc,
		})
	}

	return ops
}

func diffEnums(desired, current []*Enum) []Operation {
	var ops []Operation

	desiredMap := make(map[string]*Enum)
	for _, e := range desired {
		key := e.SchemaName + "." + e.Name
		desiredMap[key] = e
	}

	currentMap := make(map[string]*Enum)
	for _, e := range current {
		key := e.SchemaName + "." + e.Name
		currentMap[key] = e
	}

	// Added enums
	for _, de := range desired {
		if _, exists := currentMap[de.SchemaName+"."+de.Name]; !exists {
			ops = append(ops, Operation{
				Type:       OpCreateEnum,
				SchemaName: de.SchemaName,
				Enum:       de,
			})
		}
	}

	// Dropped enums
	for _, ce := range current {
		if _, exists := desiredMap[ce.SchemaName+"."+ce.Name]; !exists {
			ops = append(ops, Operation{
				Type:       OpDropEnum,
				SchemaName: ce.SchemaName,
				Enum:       ce,
			})
		}
	}

	// Changed enums (values added/removed)
	for _, de := range desired {
		ce, exists := currentMap[de.SchemaName+"."+de.Name]
		if !exists {
			continue
		}
		if stringsEqual(de.Values, ce.Values) {
			continue
		}
		ops = append(ops, Operation{
			Type:       OpAlterEnum,
			SchemaName: de.SchemaName,
			Enum:       de,
			OldEnum:    ce,
		})
	}

	return ops
}

// droppedKey is a primary key or unique key (a unique index or a unique column) that
// a plan drops.
type droppedKey struct {
	schema, table string
	columns       []string
}

// rebuildForeignKeysOnDroppedKeys returns the operations that drop every current foreign
// key referencing a primary or unique key that is being dropped, and add back the ones
// that are still declared. Neither database lets a key be dropped while a foreign key
// depends on it, and a key that is replaced (e.g. a unique index renamed, or a unique
// column turned into a unique index) is dropped before the new one exists.
func rebuildForeignKeysOnDroppedKeys(desired, current *Schema, ops []Operation) []Operation {
	type fkKey struct{ schema, table, name string }
	dropping := map[fkKey]bool{}
	adding := map[fkKey]bool{}
	var dropped []droppedKey
	for _, op := range ops {
		switch op.Type {
		case OpDropForeignKey:
			dropping[fkKey{op.SchemaName, op.Table, op.ForeignKey.Name}] = true
		case OpAddForeignKey:
			adding[fkKey{op.SchemaName, op.Table, op.ForeignKey.Name}] = true
		case OpDropPrimaryKey:
			dropped = append(dropped, droppedKey{op.SchemaName, op.Table, op.PrimaryKey})
		case OpDropIndex:
			if op.Index.Unique && op.Index.Where == "" {
				dropped = append(dropped, droppedKey{op.SchemaName, op.Table, op.Index.Columns})
			}
		case OpDropColumn:
			// A column dropped to be added again (Rebuild) loses its unique key too.
			if op.Column.Unique {
				dropped = append(dropped, droppedKey{op.SchemaName, op.Table, []string{op.Column.Name}})
			}
		case OpAlterColumn:
			if op.OldColumn.Unique && !op.NewColumn.Unique {
				dropped = append(dropped, droppedKey{op.SchemaName, op.Table, []string{op.OldColumn.Name}})
			}
		}
	}
	if len(dropped) == 0 {
		return nil
	}

	desiredTables := tableMap(desired.Tables)
	var out []Operation
	for _, ct := range current.Tables {
		for _, fk := range ct.ForeignKeys {
			uses := false
			for _, key := range dropped {
				if fk.References == key.table && RefSchema(ct, fk) == key.schema && sameStringSet(fk.RefColumns, key.columns) {
					uses = true
				}
			}
			key := fkKey{ct.SchemaName, ct.Name, fk.Name}
			if !uses || dropping[key] {
				continue
			}
			out = append(out, Operation{
				Type:       OpDropForeignKey,
				Table:      ct.Name,
				SchemaName: ct.SchemaName,
				ForeignKey: fk,
			})
			dropping[key] = true

			// Add it back if it is still declared and not already being re-created.
			dt := desiredTables[tableKey(ct)]
			if dt == nil || adding[key] {
				continue
			}
			for _, dfk := range dt.ForeignKeys {
				if dfk.Name == fk.Name {
					out = append(out, Operation{
						Type:       OpAddForeignKey,
						Table:      dt.Name,
						SchemaName: dt.SchemaName,
						ForeignKey: dfk,
					})
					adding[key] = true
				}
			}
		}
	}
	return out
}

// CheckSkippedIndexes returns an error if the desired schema declares an index that
// exists in the current schema as an index cadabra can't represent. Planning it would
// try to create an index whose name is already taken.
func CheckSkippedIndexes(desired, current *Schema) error {
	currentTables := tableMap(current.Tables)
	for _, dt := range desired.Tables {
		ct := currentTables[tableKey(dt)]
		if ct == nil {
			continue
		}
		for _, idx := range dt.Indexes {
			if reason, ok := ct.SkippedIndexes[idx.Name]; ok {
				return fmt.Errorf("table %q: index %q already exists in the database, but cadabra can't manage it "+
					"because %s. Remove the index block, or give it another name",
					dt.Name, idx.Name, reason)
			}
		}
	}
	currentViews := map[string]*View{}
	for _, v := range current.Views {
		currentViews[viewKey(v)] = v
	}
	for _, dv := range desired.Views {
		cv := currentViews[viewKey(dv)]
		if cv == nil {
			continue
		}
		for _, idx := range dv.Indexes {
			if reason, ok := cv.SkippedIndexes[idx.Name]; ok {
				return fmt.Errorf("materialized view %q: index %q already exists in the database, but cadabra can't "+
					"manage it because %s. Remove the index block, or give it another name", dv.Label(), idx.Name, reason)
			}
		}
	}
	return nil
}

// RefSchema returns the schema of the table a foreign key of table t references.
func RefSchema(t *Table, fk *ForeignKey) string {
	if fk.RefSchema != "" {
		return fk.RefSchema
	}
	return t.SchemaName
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		if seen[s] == 0 {
			return false
		}
		seen[s]--
	}
	return true
}
