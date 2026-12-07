package schema

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Validate checks a declared schema for mistakes that parsing doesn't catch: unknown
// columns, tables and enums, duplicate names, invalid attribute values and features
// the target database doesn't support. It returns every problem found, each naming
// where it is and how to fix it, or nil.
func Validate(s *Schema) error {
	v := &validator{s: s, mysql: s.Database.Type == "mysql"}
	v.run()
	return errors.Join(v.errs...)
}

type validator struct {
	s     *Schema
	mysql bool
	errs  []error
}

func (v *validator) add(source, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if source != "" {
		msg = source + ": " + msg
	}
	v.errs = append(v.errs, errors.New(msg))
}

var (
	// charsetNameRe matches MySQL character set and collation names.
	charsetNameRe  = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	validGenerated = map[string]bool{"always": true, "by_default": true}
	validActions   = map[string]bool{"cascade": true, "set null": true, "set default": true, "restrict": true, "no action": true}
)

func (v *validator) run() {
	seenEnums := map[string]bool{}
	for _, e := range v.s.Enums {
		where := fmt.Sprintf("enum %q", e.Name)
		key := e.SchemaName + "." + e.Name
		if seenEnums[key] {
			v.add(e.Source, "%s is declared more than once", where)
		}
		seenEnums[key] = true
		if len(e.Values) == 0 {
			v.add(e.Source, "%s has no values", where)
		}
		if dup := firstDuplicate(e.Values); dup != "" {
			v.add(e.Source, "%s: value %q is listed more than once", where, dup)
		}
	}

	tables := map[string]*Table{}
	managedSchemas := map[string]bool{}
	for _, t := range v.s.Tables {
		key := t.SchemaName + "." + t.Name
		if tables[key] != nil {
			v.add(t.Source, "table %q is declared more than once (also at %s)", tableLabel(t), tables[key].Source)
			continue
		}
		tables[key] = t
		managedSchemas[t.SchemaName] = true
	}

	// PostgreSQL index names are unique per schema; MySQL foreign key and check
	// constraint names are unique per database.
	indexNames := map[string]string{}
	v.views(tables, indexNames)
	v.sequences(tables)
	v.extensions()
	v.functions()
	v.triggers()
	mysqlConstraints := map[string]string{}

	for _, t := range v.s.Tables {
		where := fmt.Sprintf("table %q", tableLabel(t))
		v.charsetOptions(t, where, t.Charset, t.Collation, "on PostgreSQL a table's encoding is the database's, "+
			"and cadabra doesn't manage collations there")
		cols := map[string]*Column{}
		for _, c := range t.Columns {
			if cols[c.Name] != nil {
				v.add(t.Source, "%s: column %q is declared more than once", where, c.Name)
			}
			cols[c.Name] = c
			v.column(t, c)
		}

		for _, name := range t.PrimaryKey {
			if cols[name] == nil {
				v.add(t.Source, "%s: primary key column %q is not a column of the table", where, name)
			}
		}
		if v.mysql {
			v.autoIncrementKeys(t, where)
		}

		constraints := map[string]bool{}
		for _, idx := range t.Indexes {
			iw := fmt.Sprintf("%s: index %q", where, idx.Name)
			if len(idx.Columns) == 0 {
				v.add(t.Source, "%s has no columns", iw)
			}
			v.columnsExist(t, iw, idx.Columns, cols)
			if dup := firstDuplicate(idx.Columns); dup != "" {
				v.add(t.Source, "%s lists column %q more than once", iw, dup)
			}
			if idx.Where != "" && v.mysql {
				v.add(t.Source, "%s: MySQL has no partial indexes, so where is not supported. Remove it", iw)
			}
			for _, fk := range t.ForeignKeys {
				if v.mysql && fk.Name == idx.Name && !idx.Unique && strings.Join(fk.Columns, "\x00") == strings.Join(idx.Columns, "\x00") {
					v.add(t.Source, "%s has the name and columns of foreign key %q, whose index MySQL creates itself. "+
						"Remove the index block, or give it another name", iw, fk.Name)
				}
			}
			if c := cols[idx.Name]; c != nil && c.Unique && v.mysql {
				v.add(t.Source, "%s: column %q has unique = true, which MySQL implements as a unique index named %q. "+
					"Give the index another name, or remove unique from the column", iw, c.Name, c.Name)
			}
			scope := t.Name
			if !v.mysql {
				scope = t.SchemaName
			}
			key := scope + "." + idx.Name
			if other, ok := indexNames[key]; ok {
				v.add(t.Source, "%s: the name is already used by %s. Index names must be unique per %s",
					iw, other, map[bool]string{true: "table", false: "schema"}[v.mysql])
			}
			indexNames[key] = fmt.Sprintf("index %q of table %q", idx.Name, tableLabel(t))
		}

		for _, fk := range t.ForeignKeys {
			fw := fmt.Sprintf("%s: foreign key %q", where, fk.Name)
			if constraints[fk.Name] {
				v.add(t.Source, "%s: the name is already used by another constraint of the table", fw)
			}
			constraints[fk.Name] = true
			v.mysqlConstraintName(t, fw, fk.Name, mysqlConstraints)

			if len(fk.Columns) == 0 {
				v.add(t.Source, "%s has no columns", fw)
			}
			if len(fk.Columns) != len(fk.RefColumns) {
				v.add(t.Source, "%s has %d columns but %d ref_columns. List one referenced column for each column",
					fw, len(fk.Columns), len(fk.RefColumns))
			}
			v.columnsExist(t, fw, fk.Columns, cols)
			if v.mysql {
				v.virtualColumns(t, fw, "columns", fk.Columns, cols)
			}
			for _, a := range []struct{ attr, value string }{{"on_delete", fk.OnDelete}, {"on_update", fk.OnUpdate}} {
				if a.value != "" && !validActions[a.value] {
					v.add(t.Source, "%s: %s = %q is not a referential action. Use cascade, set null, set default, restrict or no action",
						fw, a.attr, a.value)
				}
			}

			// The referenced table is checked only when its schema is managed here.
			refSchema := RefSchema(t, fk)
			if !managedSchemas[refSchema] {
				continue
			}
			target := tables[refSchema+"."+fk.References]
			if target == nil {
				v.missingReference(t, fw, fk, refSchema)
				continue
			}
			targetCols := map[string]*Column{}
			for _, c := range target.Columns {
				targetCols[c.Name] = c
			}
			missing := false
			for _, rc := range fk.RefColumns {
				if targetCols[rc] == nil {
					missing = true
					v.add(t.Source, "%s: ref_columns has %q, which is not a column of table %q",
						fw, rc, qualified(refSchema, fk.References))
				}
			}
			if v.mysql {
				v.virtualColumns(t, fw, "ref_columns", fk.RefColumns, targetCols)
			}
			if !missing && len(fk.RefColumns) > 0 && !v.isUniqueKey(target, fk.RefColumns) {
				v.add(t.Source, "%s: ref_columns (%s) are not the primary key or a unique column or index of table %q, "+
					"so the database can't create the foreign key. Make them the primary key, set unique = true, "+
					"or add a unique index on them",
					fw, strings.Join(fk.RefColumns, ", "), qualified(refSchema, fk.References))
			}
		}

		for _, ck := range t.Checks {
			cw := fmt.Sprintf("%s: check %q", where, ck.Name)
			if constraints[ck.Name] {
				v.add(t.Source, "%s: the name is already used by another constraint of the table", cw)
			}
			constraints[ck.Name] = true
			v.mysqlConstraintName(t, cw, ck.Name, mysqlConstraints)
			if strings.TrimSpace(ck.Expr) == "" {
				v.add(t.Source, "%s has an empty expr", cw)
			}
		}
	}
}

// views checks the declared views: a name no other view or table of the schema has, a
// query that is one statement, and a materialized view's indexes. indexNames records
// the index names used per schema (see run).
func (v *validator) views(tables map[string]*Table, indexNames map[string]string) {
	seen := map[string]*View{}
	for _, view := range v.s.Views {
		where := fmt.Sprintf("%s %q", view.Kind(), view.Label())
		key := orPublic(view.SchemaName) + "." + view.Name
		if other := seen[key]; other != nil {
			v.add(view.Source, "%s is declared more than once (also at %s)", where, other.Source)
			continue
		}
		seen[key] = view
		if t := tables[view.SchemaName+"."+view.Name]; t != nil {
			v.add(view.Source, "%s has the name of table %q (at %s). A view and a table of the same schema can't "+
				"have the same name", where, tableLabel(t), t.Source)
		}
		switch {
		case view.SQLSecurity == "":
		case !v.mysql:
			v.add(view.Source, "%s: sql_security is MySQL's SQL SECURITY. Remove it: on PostgreSQL a view runs its query "+
				"with its owner's privileges, and cadabra doesn't manage security_invoker", where)
		case view.SQLSecurity != "definer" && view.SQLSecurity != "invoker":
			v.add(view.Source, "%s: sql_security = %q is not valid. Use \"definer\" or \"invoker\"", where, view.SQLSecurity)
		}
		if view.Materialized && v.mysql {
			v.add(view.Source, "%s: MySQL has no materialized views. Use a view, or a table your application fills", where)
		}
		for _, idx := range view.Indexes {
			iw := fmt.Sprintf("%s: index %q", where, idx.Name)
			if len(idx.Columns) == 0 {
				v.add(view.Source, "%s has no columns", iw)
			}
			if dup := firstDuplicate(idx.Columns); dup != "" {
				v.add(view.Source, "%s lists column %q more than once", iw, dup)
			}
			key := orPublic(view.SchemaName) + "." + idx.Name
			if other, ok := indexNames[key]; ok {
				v.add(view.Source, "%s: the name is already used by %s. Index names must be unique per schema", iw, other)
			}
			indexNames[key] = fmt.Sprintf("index %q of %s", idx.Name, where)
		}
		if strings.TrimSpace(view.Definition) == "" {
			v.add(view.Source, "%s has an empty query (as)", where)
			continue
		}
		d := DialectStandard
		if v.mysql {
			d = DialectMySQL
		}
		for _, t := range sqlTokens(d, view.Definition) {
			if t.kind == sqlPunct && t.text == ";" {
				v.add(view.Source, "%s: as must be a single query, but it has a ; that ends a statement", where)
				break
			}
		}
	}
}

// sequences checks the declared sequences: PostgreSQL only, a name no table or view of
// the schema has, settings PostgreSQL accepts, and an owned_by column that exists.
func (v *validator) sequences(tables map[string]*Table) {
	seen := map[string]*Sequence{}
	declaredSchemas := map[string]bool{}
	for _, t := range v.s.Tables {
		declaredSchemas[orPublic(t.SchemaName)] = true
	}
	views := map[string]bool{}
	for _, view := range v.s.Views {
		views[orPublic(view.SchemaName)+"."+view.Name] = true
	}
	for _, seq := range v.s.Sequences {
		where := fmt.Sprintf("sequence %q", seq.Label())
		if v.mysql {
			v.add(seq.Source, "%s: MySQL has no sequences. Use an AUTO_INCREMENT column instead: serial, bigserial "+
				"or generated = \"by_default\"", where)
			continue
		}
		key := sequenceKey(seq)
		if other := seen[key]; other != nil {
			v.add(seq.Source, "%s is declared more than once (also at %s)", where, other.Source)
			continue
		}
		seen[key] = seq
		if tables[seq.SchemaName+"."+seq.Name] != nil || views[key] {
			v.add(seq.Source, "%s has the name of a table or view of its schema, which PostgreSQL doesn't allow", where)
		}
		typ, ok := NormalizeSequenceType(seq.Type)
		if !ok {
			v.add(seq.Source, "%s: type = %q is not a sequence type. Use smallint, integer or bigint", where, seq.Type)
			continue
		}
		set := seq.Settings()
		limits := sequenceTypes[typ]
		switch {
		case set.Increment == 0:
			v.add(seq.Source, "%s: increment can't be 0", where)
		case set.MinValue >= set.MaxValue:
			v.add(seq.Source, "%s: min_value (%d) must be less than max_value (%d)", where, set.MinValue, set.MaxValue)
		case set.MinValue < limits[0] || set.MaxValue > limits[1]:
			v.add(seq.Source, "%s: min_value and max_value must be within the range of type %s (%d to %d)",
				where, typ, limits[0], limits[1])
		case set.Start < set.MinValue || set.Start > set.MaxValue:
			v.add(seq.Source, "%s: start (%d) must be between min_value (%d) and max_value (%d)",
				where, set.Start, set.MinValue, set.MaxValue)
		}
		if set.Cache < 1 {
			v.add(seq.Source, "%s: cache must be at least 1", where)
		}
		if seq.OwnedBy == "" {
			continue
		}
		table, column, ok := SplitOwnedBy(seq.OwnedBy)
		if !ok {
			v.add(seq.Source, "%s: owned_by = %q must name a column as \"table.column\", of a table in the sequence's schema",
				where, seq.OwnedBy)
			continue
		}
		t := tables[seq.SchemaName+"."+table]
		switch {
		case t == nil && declaredSchemas[orPublic(seq.SchemaName)]:
			v.add(seq.Source, "%s: owned_by names table %q, which is not declared in schema %q. A sequence can only "+
				"belong to a table of its own schema", where, table, orPublic(seq.SchemaName))
		case t == nil:
		case findColumnIn(t, column) == nil:
			v.add(seq.Source, "%s: owned_by names column %q, which is not a column of table %q", where, column, tableLabel(t))
		default:
			// The serial pattern: only the owning column's default reads from it. A
			// sequence other defaults share is a sequence of its own.
			readers := 0
			for _, other := range v.s.Tables {
				if orPublic(other.SchemaName) != orPublic(seq.SchemaName) {
					continue
				}
				for _, oc := range other.Columns {
					if readsSequence(oc, seq.Name) {
						readers++
					}
				}
			}
			if c := findColumnIn(t, column); readsSequence(c, seq.Name) && readers == 1 {
				v.add(seq.Source, "%s belongs to column %q of table %q, whose default reads from it, which is what a "+
					"serial column is. Declare the column as serial or bigserial (or an identity column with generated) "+
					"and remove the sequence block", where, column, tableLabel(t))
			}
		}
	}
}

// readsSequence reports whether a column's default reads from sequence name.
func readsSequence(c *Column, name string) bool {
	return c.Default != nil && strings.Contains(*c.Default, "nextval(") && strings.Contains(*c.Default, name)
}

func findColumnIn(t *Table, name string) *Column {
	for _, c := range t.Columns {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// extensions checks the declared extensions: PostgreSQL only, and each declared once.
func (v *validator) extensions() {
	seen := map[string]*Extension{}
	for _, e := range v.s.Extensions {
		where := fmt.Sprintf("extension %q", e.Name)
		switch {
		case v.mysql:
			v.add(e.Source, "%s: MySQL has no extensions. Remove the block; MySQL's features need no installing", where)
		case seen[e.Name] != nil:
			v.add(e.Source, "%s is declared more than once (also at %s)", where, seen[e.Name].Source)
		case strings.TrimSpace(e.Name) == "":
			v.add(e.Source, "an extension needs a name")
		}
		seen[e.Name] = e
	}
}

// virtualColumns reports MySQL virtual computed columns among a foreign key's columns or
// ref_columns, which MySQL refuses.
func (v *validator) virtualColumns(t *Table, where, attr string, names []string, cols map[string]*Column) {
	for _, name := range names {
		if c := cols[name]; c != nil && c.Computed != nil && !c.Stored {
			v.add(t.Source, "%s: %s has %q, a virtual computed column, which MySQL doesn't allow in a foreign key. "+
				"Make it stored (stored = true)", where, attr, name)
		}
	}
}

// isUniqueKey reports whether cols are the primary key, a unique column or a unique
// index (not partial) of t. PostgreSQL matches a foreign key to a key with the same
// columns in any order; MySQL needs the same order.
func (v *validator) isUniqueKey(t *Table, cols []string) bool {
	same := func(key []string) bool {
		if v.mysql {
			return strings.Join(key, "\x00") == strings.Join(cols, "\x00")
		}
		return sameStringSet(key, cols)
	}
	if len(t.PrimaryKey) > 0 && same(t.PrimaryKey) {
		return true
	}
	for _, c := range t.Columns {
		if c.Unique && same([]string{c.Name}) {
			return true
		}
	}
	for _, idx := range t.Indexes {
		if idx.Unique && idx.Where == "" && same(idx.Columns) {
			return true
		}
	}
	return false
}

// autoIncrementKeys checks MySQL's rules for AUTO_INCREMENT columns (serial, bigserial
// and generated = "by_default"): a table has at most one, and it must be the first
// column of a key, or MySQL rejects the table.
func (v *validator) autoIncrementKeys(t *Table, where string) {
	var auto []*Column
	for _, c := range t.Columns {
		g := strings.ToLower(c.Type.Generic)
		if (c.Type.Native == nil && (g == "serial" || g == "bigserial")) ||
			(c.Generated != nil && *c.Generated == "by_default") {
			auto = append(auto, c)
		}
	}
	if len(auto) > 1 {
		v.add(t.Source, "%s: columns %q and %q are both AUTO_INCREMENT (serial, bigserial or generated = \"by_default\"), "+
			"but MySQL allows one per table", where, auto[0].Name, auto[1].Name)
	}
	for _, c := range auto {
		starts := c.Unique || (len(t.PrimaryKey) > 0 && t.PrimaryKey[0] == c.Name)
		for _, idx := range t.Indexes {
			if len(idx.Columns) > 0 && idx.Columns[0] == c.Name {
				starts = true
			}
		}
		if !starts {
			v.add(t.Source, "%s: column %q is AUTO_INCREMENT (serial, bigserial or generated = \"by_default\"), and MySQL "+
				"requires it to be the first column of a key. Make it the first column of the primary key, add an index "+
				"whose columns start with it, or set unique = true on it", where, c.Name)
		}
	}
}

// missingReference reports a foreign key whose table isn't declared in refSchema. A key
// without ref_schema references a table in its own table's schema, so when a table of
// that name is declared in another schema, say which ref_schema to add.
func (v *validator) missingReference(t *Table, where string, fk *ForeignKey, refSchema string) {
	var elsewhere []string
	for _, other := range v.s.Tables {
		if other.Name == fk.References && other.SchemaName != refSchema {
			elsewhere = append(elsewhere, other.SchemaName)
		}
	}
	if len(elsewhere) > 0 {
		v.add(t.Source, "%s references table %q, which is not declared in schema %q. A foreign key references a table in "+
			"its own table's schema unless ref_schema says otherwise: add ref_schema = %q",
			where, fk.References, refSchema, elsewhere[0])
		return
	}
	v.add(t.Source, "%s references table %q, which is not declared. Declare it, fix references, "+
		"or set ref_schema if the table is in another schema", where, qualified(refSchema, fk.References))
}

func (v *validator) column(t *Table, c *Column) {
	where := fmt.Sprintf("table %q: column %q", tableLabel(t), c.Name)

	if c.Generated != nil {
		switch {
		case !validGenerated[*c.Generated]:
			v.add(t.Source, "%s: generated = %q is not valid. Use \"always\" or \"by_default\"", where, *c.Generated)
		case v.mysql && *c.Generated == "always":
			v.add(t.Source, "%s: generated = \"always\" is not supported on MySQL, whose AUTO_INCREMENT columns "+
				"accept explicit values. Use generated = \"by_default\"", where)
		}
		if c.Default != nil {
			v.add(t.Source, "%s: an identity column (generated) can't also have a default. Remove one of them", where)
		}
		if g := strings.ToLower(c.Type.Generic); c.Type.Native == nil && (g == "serial" || g == "bigserial") {
			v.add(t.Source, "%s: a serial column can't also be generated. Use an integer type with generated, or serial without it", where)
		}
	}

	switch {
	case c.Computed == nil && c.Stored:
		v.add(t.Source, "%s: stored applies only to computed columns. Add computed = \"<expression>\", or remove stored", where)
	case c.Computed == nil:
	case strings.TrimSpace(*c.Computed) == "":
		v.add(t.Source, "%s: computed is empty", where)
	case c.Default != nil:
		v.add(t.Source, "%s: a computed column can't also have a default. Remove one of them", where)
	case c.Generated != nil:
		v.add(t.Source, "%s: a computed column can't also be an identity column (generated). Remove one of them", where)
	case c.Type.Native == nil && (strings.EqualFold(c.Type.Generic, "serial") || strings.EqualFold(c.Type.Generic, "bigserial")):
		v.add(t.Source, "%s: a computed column can't be serial. Use an integer type", where)
	case !v.mysql && !c.Stored:
		v.add(t.Source, "%s: computed columns on PostgreSQL must set stored = true. cadabra supports only stored "+
			"computed columns there, which every supported PostgreSQL version has", where)
	}

	if c.OnUpdate != nil {
		switch _, ok := NormalizeOnUpdate(*c.OnUpdate); {
		case !v.mysql:
			v.add(t.Source, "%s: on_update is MySQL's ON UPDATE CURRENT_TIMESTAMP, which PostgreSQL doesn't have. "+
				"Remove it, and set the column in the application or with a trigger, which cadabra doesn't manage", where)
		case !ok:
			v.add(t.Source, "%s: on_update = %q is not valid. Use \"CURRENT_TIMESTAMP\", \"CURRENT_TIMESTAMP(n)\" "+
				"for a column with n fractional second digits, or \"none\" to remove it", where, *c.OnUpdate)
		case c.Computed != nil:
			v.add(t.Source, "%s: a computed column can't have on_update", where)
		}
	}
	v.charsetOptions(t, where, c.Charset, c.Collation, "on PostgreSQL a column's encoding is the database's, "+
		"and cadabra doesn't manage column collations there")

	if name, ok := c.Type.EnumName(); ok {
		ref := name
		if c.Type.EnumSchema != "" {
			ref = c.Type.EnumSchema + "." + name
		}
		if _, err := v.s.ResolveEnum(ref, t.SchemaName); err != nil {
			v.add(t.Source, "%s: %v", where, err)
		}
	}
}

// charsetOptions checks a table's or column's charset and collation: MySQL only, valid
// names, which are written into generated SQL, and a collation of the character set.
// postgresHint explains what to do instead on PostgreSQL.
func (v *validator) charsetOptions(t *Table, where, charset, collation, postgresHint string) {
	for _, a := range []struct{ attr, value string }{{"charset", charset}, {"collation", collation}} {
		switch {
		case a.value == "":
		case !v.mysql:
			v.add(t.Source, "%s: %s is supported only on MySQL. Remove it; %s", where, a.attr, postgresHint)
		case !charsetNameRe.MatchString(a.value):
			v.add(t.Source, "%s: %s = %q is not a valid name", where, a.attr, a.value)
		}
	}
	if v.mysql && charset != "" && collation != "" && !strings.EqualFold(CollationCharset(collation), charset) {
		v.add(t.Source, "%s: collation %q is not a collation of character set %q", where, collation, charset)
	}
}

func (v *validator) columnsExist(t *Table, where string, names []string, cols map[string]*Column) {
	for _, name := range names {
		if cols[name] == nil {
			v.add(t.Source, "%s: column %q is not a column of table %q", where, name, tableLabel(t))
		}
	}
}

func (v *validator) mysqlConstraintName(t *Table, where, name string, seen map[string]string) {
	if !v.mysql {
		return
	}
	if other, ok := seen[name]; ok {
		v.add(t.Source, "%s: the name is already used by %s. MySQL constraint names must be unique per database", where, other)
	}
	seen[name] = fmt.Sprintf("a constraint of table %q", tableLabel(t))
}

func tableLabel(t *Table) string {
	return qualified(t.SchemaName, t.Name)
}

func qualified(schemaName, name string) string {
	if schemaName == "" || schemaName == "public" {
		return name
	}
	return schemaName + "." + name
}

func firstDuplicate(values []string) string {
	seen := map[string]bool{}
	for _, v := range values {
		if seen[v] {
			return v
		}
		seen[v] = true
	}
	return ""
}
