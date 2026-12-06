package schema

import (
	"errors"
	"fmt"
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
	validGenerated = map[string]bool{"always": true, "by_default": true}
	validActions   = map[string]bool{"cascade": true, "set null": true, "set default": true, "restrict": true, "no action": true}
)

func (v *validator) run() {
	enums := map[string]bool{}
	seenEnums := map[string]bool{}
	for _, e := range v.s.Enums {
		where := fmt.Sprintf("enum %q", e.Name)
		if v.mysql {
			v.add(e.Source, "%s: MySQL has no enum types. Remove the enum block and declare the column with "+
				"a native type instead, e.g. type = native(\"enum('a','b')\")", where)
		}
		key := e.SchemaName + "." + e.Name
		if seenEnums[key] {
			v.add(e.Source, "%s is declared more than once", where)
		}
		seenEnums[key] = true
		enums[e.Name] = true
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
	mysqlConstraints := map[string]string{}

	for _, t := range v.s.Tables {
		where := fmt.Sprintf("table %q", tableLabel(t))
		cols := map[string]*Column{}
		for _, c := range t.Columns {
			if cols[c.Name] != nil {
				v.add(t.Source, "%s: column %q is declared more than once", where, c.Name)
			}
			cols[c.Name] = c
			v.column(t, c, enums)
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

func (v *validator) column(t *Table, c *Column, enums map[string]bool) {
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

	if name, ok := strings.CutPrefix(c.Type.Generic, "enum."); ok && c.Type.Native == nil {
		switch {
		case v.mysql:
			v.add(t.Source, "%s: MySQL has no enum types, so type = \"enum.%s\" is not supported. "+
				"Use a native type instead, e.g. type = native(\"enum('a','b')\")", where, name)
		case !enums[name]:
			v.add(t.Source, "%s: type = \"enum.%s\" refers to an enum that is not declared. Add an enum %q block",
				where, name, name)
		}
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
