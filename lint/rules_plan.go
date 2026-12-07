package lint

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// The rules about a plan's changes. They judge each operation from what the declared and
// current schemas say, for the database versions cadabra supports (PostgreSQL 15 and
// later, MySQL 8.4 and later). Where that can't tell whether a change locks or rewrites
// a table, they report nothing, so that what they report can be trusted. They don't
// know how many rows a table has: on a small table, a lock they report is brief.

// planRules runs the rules about a plan's changes on its operations.
func (c *checker) planRules(ops []schema.Operation, current *schema.Schema, destructive func(schema.Operation) string) {
	created, addsKey := map[string]bool{}, map[string]bool{}
	for _, op := range ops {
		switch op.Type {
		case schema.OpCreateTable:
			created[tableKey(op.SchemaName, op.Table)] = true
		case schema.OpAddPrimaryKey:
			addsKey[tableKey(op.SchemaName, op.Table)] = true
		}
	}
	currentTables := map[string]*schema.Table{}
	for _, t := range current.Tables {
		currentTables[tableKey(t.SchemaName, t.Name)] = t
	}
	dialect := schema.DialectOf(c.dbType, current.SQLMode)

	for _, op := range ops {
		if destructive != nil {
			if d := destructive(op); d != "" {
				f := c.opFinding("destructive/data-loss", op)
				f.Message = "This plan " + d + "."
				f.Fix = "Make sure the data isn't needed, or back it up, before applying. If the change isn't meant, " +
					"change your files so the plan keeps the data."
				c.report(f)
			}
		}
		k := tableKey(op.SchemaName, op.Table)
		if op.View != nil || op.Table == "" || created[k] {
			continue // a materialized view's index, or a table the plan creates: nothing reads it yet
		}
		switch op.Type {
		case schema.OpAddColumn:
			c.addColumn(op)
		case schema.OpAlterColumn:
			c.alterColumn(op, currentTables[k], dialect)
		case schema.OpAddIndex:
			if c.dbType == "postgres" {
				f := c.opFinding("lock/index-not-concurrent", op)
				f.Message = "Creating an index on an existing table blocks writes to the table (a SHARE lock) until " +
					"the index is built, which reads every row."
				f.Fix = fmt.Sprintf("Create it by hand first, outside a transaction: %s Then plan again: cadabra "+
					"finds the index and plans nothing for it. If CREATE INDEX CONCURRENTLY fails, it leaves an INVALID "+
					"index: drop it with DROP INDEX CONCURRENTLY and try again.", concurrentIndex(op.SchemaName, op.Table, op.Index))
				c.report(f)
			}
		case schema.OpDropPrimaryKey:
			// cadabra drops and adds a MySQL primary key in one ALTER TABLE, which MySQL
			// does in place. Dropping one alone copies the table.
			if c.dbType == "mysql" && !addsKey[k] {
				f := c.opFinding("lock/drop-primary-key", op)
				f.Message = "MySQL drops a primary key without adding another by copying the table (ALGORITHM=COPY), " +
					"which blocks writes to it until the copy is done."
				f.Fix = "Replace the key in the same change, declaring the new primary key, which MySQL does in place; " +
					"or apply in a maintenance window."
				c.report(f)
			}
		case schema.OpAddPrimaryKey:
			if c.dbType == "postgres" {
				f := c.opFinding("lock/index-not-concurrent", op)
				f.Message = "Adding a primary key to an existing table builds its unique index under an ACCESS " +
					"EXCLUSIVE lock, which blocks reads and writes until it is built."
				f.Fix = fmt.Sprintf("Build the index by hand first, outside a transaction, with CREATE UNIQUE INDEX "+
					"CONCURRENTLY %s ON %s (%s), then add the key with ALTER TABLE %s ADD CONSTRAINT %s PRIMARY KEY "+
					"USING INDEX %s, which is quick once the columns are NOT NULL.",
					quoteIdent(op.Table+"_pkey"), qualifiedIdent(op.SchemaName, op.Table), quoteIdents(op.PrimaryKey),
					qualifiedIdent(op.SchemaName, op.Table), quoteIdent(op.Table+"_pkey"), quoteIdent(op.Table+"_pkey"))
				c.report(f)
			}
		case schema.OpAddForeignKey:
			f := c.opFinding("lock/add-foreign-key", op)
			if c.dbType == "mysql" {
				f.Message = "MySQL adds a foreign key to an existing table by copying the table (ALGORITHM=COPY, as " +
					"foreign_key_checks is on), which blocks writes to it until the copy is done."
				f.Fix = "Add it in a maintenance window, or with an online schema change tool such as gh-ost or " +
					"pt-online-schema-change, then plan again: cadabra finds the key and plans nothing for it."
			} else {
				ref := quoteTable(schema.RefSchema(&schema.Table{SchemaName: op.SchemaName}, op.ForeignKey), op.ForeignKey.References)
				f.Message = fmt.Sprintf("Adding a foreign key checks every row of the table while it holds a SHARE ROW "+
					"EXCLUSIVE lock on it and on %s, which blocks writes to both.", ref)
				fk := op.ForeignKey
				refSchema := fk.RefSchema
				if refSchema == "" {
					refSchema = op.SchemaName
				}
				f.Fix = fmt.Sprintf("Add it by hand in two steps: ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) "+
					"REFERENCES %s (%s) NOT VALID, with the key's ON DELETE and ON UPDATE, which is quick, then ALTER "+
					"TABLE %s VALIDATE CONSTRAINT %s, which checks the rows without blocking writes. Then plan again: "+
					"cadabra finds the key and plans nothing for it.",
					qualifiedIdent(op.SchemaName, op.Table), quoteIdent(fk.Name), quoteIdents(fk.Columns),
					qualifiedIdent(refSchema, fk.References), quoteIdents(fk.RefColumns),
					qualifiedIdent(op.SchemaName, op.Table), quoteIdent(fk.Name))
			}
			c.report(f)
		case schema.OpAddCheck:
			f := c.opFinding("lock/add-check", op)
			if c.dbType == "mysql" {
				f.Message = "MySQL adds a check to an existing table by copying the table (ALGORITHM=COPY), which " +
					"blocks writes to it until the copy is done."
				f.Fix = "Add it in a maintenance window, or with an online schema change tool such as gh-ost or " +
					"pt-online-schema-change, then plan again."
			} else {
				f.Message = "Adding a check checks every row of the table under an ACCESS EXCLUSIVE lock, which blocks " +
					"reads and writes until it is done."
				f.Fix = fmt.Sprintf("Add it by hand in two steps: ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s) NOT "+
					"VALID, which is quick, then ALTER TABLE %s VALIDATE CONSTRAINT %s, which checks the rows without "+
					"blocking reads or writes. Then plan again: cadabra finds the check and plans nothing for it.",
					qualifiedIdent(op.SchemaName, op.Table), quoteIdent(op.Check.Name), op.Check.Expr,
					qualifiedIdent(op.SchemaName, op.Table), quoteIdent(op.Check.Name))
			}
			c.report(f)
		}
	}
}

func (c *checker) addColumn(op schema.Operation) {
	col := op.Column
	serial := isSerial(col.Type)

	// A new column that rewrites or copies the table, or blocks writes while it is added.
	var why string
	switch {
	case c.dbType == "mysql" && col.Computed != nil && col.Stored:
		why = "MySQL adds a stored computed column by copying the table (ALGORITHM=COPY) to compute it for every " +
			"row, which blocks writes to the table until the copy is done."
	case c.dbType == "mysql" && (serial || (col.Generated != nil && strings.EqualFold(*col.Generated, "by_default"))):
		why = "MySQL adds an AUTO_INCREMENT column by rebuilding the table under a shared lock (LOCK=SHARED), " +
			"which blocks writes to it until the table is rebuilt."
	case c.dbType == "mysql":
	case col.Computed != nil:
		why = "PostgreSQL adds a stored computed column by rewriting the table to compute it for every row, under " +
			"an ACCESS EXCLUSIVE lock that blocks reads and writes until it is done."
	case serial || col.Generated != nil:
		why = "PostgreSQL adds a serial or identity column by rewriting the table to number every row, under an " +
			"ACCESS EXCLUSIVE lock that blocks reads and writes until it is done."
	case col.Default != nil:
		if fn := c.volatileCall(*col.Default); fn != "" {
			why = fmt.Sprintf("Its default calls %s, which is volatile, so PostgreSQL rewrites the table to compute "+
				"it for every row, under an ACCESS EXCLUSIVE lock that blocks reads and writes until it is done. "+
				"(A default that isn't volatile, such as a constant or now(), is added without a rewrite.)", fn)
		}
	}
	if why != "" {
		f := c.opFinding("lock/add-column-rewrite", op)
		f.Message = why
		f.Fix = "Add the column without the default or computed expression, fill it in batches, then declare the " +
			"rest; or apply in a maintenance window."
		c.report(f)
	}

	// A NOT NULL column without a value for the existing rows.
	if col.NotNull && col.Default == nil && col.Computed == nil && col.Generated == nil && !serial {
		f := c.opFinding("safety/not-null-without-default", op)
		if c.dbType == "mysql" {
			f.Message = "The column is NOT NULL without a default, so MySQL gives the table's existing rows the " +
				"type's implicit default: an empty string, 0 or a zero date."
		} else {
			f.Message = "The column is NOT NULL without a default, so the apply fails if the table has any rows."
		}
		f.Fix = "Declare a default, or add the column without not_null, fill it, then set not_null = true."
		c.report(f)
	}

	if c.dbType == "postgres" && col.Unique {
		f := c.opFinding("lock/index-not-concurrent", op)
		f.Message = "Adding a unique column to an existing table builds its unique index under an ACCESS " +
			"EXCLUSIVE lock, which blocks reads and writes until it is built."
		f.Fix = "Add the column without unique first. Then build the index by hand, outside a transaction, with " +
			"CREATE UNIQUE INDEX CONCURRENTLY, and declare it as a unique index block."
		c.report(f)
	}
}

// timeZoneChange reports whether a type change is between timestamp and timestamptz,
// in either direction, and whether either type has a precision. PostgreSQL rewrites the
// table for such a change, except when neither has a precision and the session's
// TimeZone is UTC, which plan doesn't know.
func timeZoneChange(from, to schema.ColumnType) (change, precision bool) {
	f, fp, ok1 := genericOf(from)
	t, tp, ok2 := genericOf(to)
	change = ok1 && ok2 && (f == "timestamp" && t == "timestamptz" || f == "timestamptz" && t == "timestamp")
	return change, len(fp) > 0 || len(tp) > 0
}

func (c *checker) alterColumn(op schema.Operation, current *schema.Table, d schema.Dialect) {
	old, new := op.OldColumn, op.NewColumn
	k := qualifiedIdent(op.SchemaName, op.Table)

	if !old.Type.Equal(new.Type) {
		switch {
		case c.dbType == "postgres" && !pgTypeChangeInPlace(old.Type, new.Type):
			f := c.opFinding("lock/column-type-change", op)
			f.Message = fmt.Sprintf("Changing the type from %s to %s makes PostgreSQL rewrite the table and rebuild "+
				"its indexes, under an ACCESS EXCLUSIVE lock that blocks reads and writes until it is done.",
				old.Type.String(), new.Type.String())
			if tz, precision := timeZoneChange(old.Type, new.Type); tz && !precision {
				f.Message = fmt.Sprintf("Changing the type from %s to %s makes PostgreSQL rewrite the table and "+
					"rebuild its indexes, under an ACCESS EXCLUSIVE lock that blocks reads and writes until it is "+
					"done, unless the TimeZone of the session that applies it is UTC.", old.Type.String(), new.Type.String())
			}
			f.Fix = "Add a new column of the new type, fill it in batches (and keep it filled, e.g. with a trigger), " +
				"then switch to it; or apply in a maintenance window."
			c.report(f)
		case c.dbType == "mysql" && !mysqlTypeChangeInPlace(old, new):
			f := c.opFinding("lock/column-type-change", op)
			f.Message = fmt.Sprintf("MySQL changes the type from %s to %s by copying the table (ALGORITHM=COPY), "+
				"which blocks writes to it until the copy is done.", old.Type.String(), new.Type.String())
			f.Fix = "Apply in a maintenance window, or with an online schema change tool such as gh-ost or " +
				"pt-online-schema-change."
			c.report(f)
		}
	}

	if c.dbType == "mysql" {
		from, to := old.DeclaredCharset(), new.DeclaredCharset()
		// A new expression, stored or virtual, or a plain column becoming stored computed.
		// (Adding a virtual column is INSTANT, and a plain column becoming a virtual one is
		// dropped and added back.)
		computedChanges := new.Computed != nil &&
			(old.Computed == nil && new.Stored || old.Computed != nil && !schema.ExprEqualIn(d, *old.Computed, *new.Computed))
		switch {
		case old.Type.Equal(new.Type) && from != "" && to != "" && !strings.EqualFold(from, to):
			f := c.opFinding("lock/column-type-change", op)
			f.Message = fmt.Sprintf("MySQL changes the character set from %s to %s by copying the table "+
				"(ALGORITHM=COPY), which blocks writes to it until the copy is done.", from, to)
			f.Fix = "Apply in a maintenance window, or with an online schema change tool such as gh-ost or " +
				"pt-online-schema-change."
			c.report(f)
		case computedChanges:
			f := c.opFinding("lock/column-type-change", op)
			f.Message = "MySQL changes how a computed column is computed, stored or virtual, by copying the table " +
				"(ALGORITHM=COPY), which blocks writes to it until the copy is done."
			f.Fix = "Apply in a maintenance window, or with an online schema change tool."
			c.report(f)
		}
	}

	if c.dbType == "postgres" && !old.NotNull && new.NotNull && !hasNotNullCheck(current, new.Name, d) {
		f := c.opFinding("lock/set-not-null", op)
		f.Message = "SET NOT NULL reads every row to check for NULLs, under an ACCESS EXCLUSIVE lock that blocks " +
			"reads and writes until it is done."
		f.Fix = fmt.Sprintf("Add a check first, by hand: ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s IS NOT NULL) "+
			"NOT VALID, then ALTER TABLE %s VALIDATE CONSTRAINT %s, which doesn't block reads or writes. Declare it "+
			"as a check block: SET NOT NULL then uses it instead of reading the rows, and the check can be dropped "+
			"afterwards.", k, quoteIdent(new.Name+"_not_null"), quoteIdent(new.Name), k, quoteIdent(new.Name+"_not_null"))
		c.report(f)
	}

	if c.dbType == "postgres" && !old.Unique && new.Unique {
		f := c.opFinding("lock/index-not-concurrent", op)
		f.Message = "Making a column unique builds its unique index under an ACCESS EXCLUSIVE lock, which blocks " +
			"reads and writes until it is built."
		f.Fix = fmt.Sprintf("Build the index by hand first, outside a transaction, with CREATE UNIQUE INDEX "+
			"CONCURRENTLY ... ON %s (%s), and declare it as a unique index block instead of unique = true.",
			qualifiedIdent(op.SchemaName, op.Table), quoteIdent(new.Name))
		c.report(f)
	}
}

// opFinding starts a finding about an operation's object, with the lint_ignore blocks
// of the declared object and its table.
func (c *checker) opFinding(rule string, op schema.Operation) Finding {
	f := Finding{Rule: rule}
	if op.Table != "" && op.View == nil {
		f.Table = tableName(op.SchemaName, op.Table)
	}
	t := c.tables[tableKey(op.SchemaName, op.Table)]
	if t != nil && op.View == nil {
		f.Source = t.Source
		f.ignores = append(f.ignores, t.LintIgnores)
	}
	what := "table " + quoteTable(op.SchemaName, op.Table)
	switch {
	case op.View != nil:
		f.Object = fmt.Sprintf("%s %q", op.View.Kind(), op.View.Label())
		for _, v := range c.desired.Views {
			if tableKey(v.SchemaName, v.Name) == tableKey(op.View.SchemaName, op.View.Name) {
				f.Source = v.Source
				f.ignores = append(f.ignores, v.LintIgnores)
			}
		}
	case op.Sequence != nil:
		f.Object = fmt.Sprintf("sequence %q", op.Sequence.Label())
	case op.Extension != nil:
		f.Object = fmt.Sprintf("extension %q", op.Extension.Name)
	case op.Function != nil:
		f.Object = fmt.Sprintf("%s %q", op.Function.Kind(), op.Function.Label(c.dbType))
	case op.NewColumn != nil || op.Column != nil:
		col := op.NewColumn
		if col == nil {
			col = op.Column
		}
		f.Object = fmt.Sprintf("column %q of %s", col.Name, what)
		if t != nil {
			for _, dc := range t.Columns {
				if dc.Name == col.Name {
					f.ignores = append(f.ignores, dc.LintIgnores)
				}
			}
		}
	case op.Index != nil:
		f.Object = fmt.Sprintf("index %q of %s", op.Index.Name, what)
		if t != nil {
			for _, di := range t.Indexes {
				if di.Name == op.Index.Name {
					f.ignores = append(f.ignores, di.LintIgnores)
				}
			}
		}
	case op.ForeignKey != nil:
		f.Object = fmt.Sprintf("foreign key %q of %s", op.ForeignKey.Name, what)
		if t != nil {
			for _, dfk := range t.ForeignKeys {
				if dfk.Name == op.ForeignKey.Name {
					f.ignores = append(f.ignores, dfk.LintIgnores)
				}
			}
		}
	case op.Check != nil:
		f.Object = fmt.Sprintf("check %q of %s", op.Check.Name, what)
		if t != nil {
			for _, dc := range t.Checks {
				if dc.Name == op.Check.Name {
					f.ignores = append(f.ignores, dc.LintIgnores)
				}
			}
		}
	case op.Type == schema.OpAddPrimaryKey || op.Type == schema.OpDropPrimaryKey:
		f.Object = "primary key of " + what
	default:
		f.Object = what
	}
	return f
}

// volatileFuncs are built-in PostgreSQL functions that are volatile, which a column
// default can call. Other built-in functions a default commonly calls, such as now()
// and current_date, are stable, so a column with them is added without a rewrite.
var volatileFuncs = map[string]bool{
	"random": true, "random_normal": true, "gen_random_uuid": true, "uuidv4": true, "uuidv7": true,
	"uuid_generate_v1": true, "uuid_generate_v1mc": true, "uuid_generate_v4": true, "gen_random_bytes": true,
	"clock_timestamp": true, "timeofday": true, "nextval": true, "txid_current": true, "pg_current_xact_id": true,
}

var (
	callRe          = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_$]*)\s*\(`)
	stringLiteralRe = regexp.MustCompile(`'(?:[^']|'')*'`)
)

// volatileCall returns the name of a volatile function a default calls: a built-in one
// in volatileFuncs, or a declared function that isn't immutable or stable. A function
// whose volatility isn't known isn't reported.
func (c *checker) volatileCall(def string) string {
	declared := map[string]bool{}
	for _, f := range c.desired.Functions {
		if !f.Procedure && f.Volatility == "" {
			declared[strings.ToLower(f.Name)] = true
		}
	}
	for _, m := range callRe.FindAllStringSubmatch(stringLiteralRe.ReplaceAllString(def, "''"), -1) {
		name := strings.ToLower(m[1])
		if volatileFuncs[name] || declared[name] {
			return m[1] + "()"
		}
	}
	return ""
}

// hasNotNullCheck reports whether a current table has a check that the column is NOT
// NULL, which PostgreSQL uses for SET NOT NULL instead of reading the rows. cadabra
// doesn't read whether a check is validated, so a NOT VALID one counts too.
func hasNotNullCheck(t *schema.Table, column string, d schema.Dialect) bool {
	if t == nil {
		return false
	}
	want := []string{column + " IS NOT NULL", `"` + column + `" IS NOT NULL`}
	for _, ck := range t.Checks {
		for _, w := range want {
			if schema.ExprEqualIn(d, ck.Expr, w) {
				return true
			}
		}
	}
	return false
}

func isSerial(ct schema.ColumnType) bool {
	if ct.Native != nil {
		return false
	}
	g := strings.ToLower(ct.Generic)
	return g == "serial" || g == "bigserial"
}

// genericOf returns a generic type's name in canonical form, with serial types as the
// integer types they are, and its parameters; ok is false for a native type.
func genericOf(ct schema.ColumnType) (name string, params []string, ok bool) {
	if ct.Native != nil {
		return "", nil, false
	}
	name = strings.ToLower(strings.TrimSpace(ct.Generic))
	switch name {
	case "int", "serial":
		name = "integer"
	case "bigserial":
		name = "bigint"
	case "decimal":
		name = "numeric"
	case "bool":
		name = "boolean"
	}
	return name, ct.Parameters, true
}

// pgTypeChangeInPlace reports whether PostgreSQL changes a column's type without
// rewriting the table: to the same type, a longer or unlimited varchar or text, a
// numeric with more digits and the same scale or without limits, or a time or timestamp
// with more fractional digits. A change of or to a native type isn't known, so it
// counts as in place. A change between timestamp and timestamptz rewrites the table (see
// timeZoneChange).
func pgTypeChangeInPlace(from, to schema.ColumnType) bool {
	f, fp, ok1 := genericOf(from)
	t, tp, ok2 := genericOf(to)
	if !ok1 || !ok2 {
		return true
	}
	switch {
	case f == t && sameParams(fp, tp):
		return true
	case (f == "varchar" || f == "text") && t == "text":
		return true
	case (f == "varchar" || f == "text") && t == "varchar" && len(tp) == 0:
		return true
	case f == "varchar" && t == "varchar":
		return len(fp) == 1 && len(tp) == 1 && atoi(tp[0]) >= atoi(fp[0])
	case f == "numeric" && t == "numeric":
		if len(tp) == 0 {
			return true
		}
		if len(fp) == 0 {
			return false
		}
		return scale(fp) == scale(tp) && atoi(tp[0]) >= atoi(fp[0])
	case f == t && (f == "timestamp" || f == "timestamptz" || f == "time" || f == "timetz"):
		return timeDigits(tp) >= timeDigits(fp)
	}
	return false
}

// mysqlTypeChangeInPlace reports whether MySQL changes a column's type without copying
// the table: a varchar that gets longer, while its length still takes as many bytes to
// store (up to 255 bytes or over), or an ENUM or SET that gets new values at the end and
// still stores its values in as many bytes. A change whose cost
// depends on what isn't known, such as a column's character set, counts as in place.
func mysqlTypeChangeInPlace(old, new *schema.Column) bool {
	from, to := old.Type, new.Type
	if a, ok1 := enumValues(from); ok1 {
		b, ok2 := enumValues(to)
		return ok2 && len(b) >= len(a) && stringsEqual(a, b[:len(a)]) && (len(a) > 255) == (len(b) > 255)
	}
	fl, ok1 := mysqlVarcharLength(from)
	tl, ok2 := mysqlVarcharLength(to)
	if ok1 && ok2 {
		if tl < fl {
			return false
		}
		charset := old.DeclaredCharset()
		if c := new.DeclaredCharset(); c != "" {
			charset = c
		}
		if charset == "" {
			// Not known (as from an older state file): MySQL's default is utf8mb4. When
			// a single-byte character set would decide otherwise, don't report it.
			return (fl*4 > 255) == (tl*4 > 255) || (fl > 255) == (tl > 255)
		}
		width, known := charsetWidth[strings.ToLower(charset)]
		if !known {
			return true
		}
		return (fl*width > 255) == (tl*width > 255)
	}
	if a, ok1 := setValues(from); ok1 {
		b, ok2 := setValues(to)
		return ok2 && len(b) >= len(a) && stringsEqual(a, b[:len(a)]) && setBytes(len(a)) == setBytes(len(b))
	}
	// MySQL copies the table for any other type change, generic or native.
	f, fp, ok1 := genericOf(from)
	t, tp, ok2 := genericOf(to)
	return ok1 && ok2 && f == t && sameParams(fp, tp)
}

var setTypeRe = regexp.MustCompile(`(?i)^\s*set\s*\(`)

// setValues returns the values of a MySQL SET type such as set('a','b').
func setValues(ct schema.ColumnType) ([]string, bool) {
	if ct.Native == nil || !setTypeRe.MatchString(*ct.Native) {
		return nil, false
	}
	return schema.ParseInlineEnumType("enum(" + (*ct.Native)[strings.Index(*ct.Native, "(")+1:])
}

// setBytes is how many bytes MySQL stores a SET of n values in.
func setBytes(n int) int {
	if n > 32 {
		return 8
	}
	return (n + 7) / 8
}

// charsetWidth is the most bytes a character takes in common MySQL character sets.
var charsetWidth = map[string]int{
	"latin1": 1, "ascii": 1, "binary": 1, "latin2": 1, "cp1250": 1, "cp1251": 1, "cp1252": 1,
	"utf8mb3": 3, "utf8": 3, "utf8mb4": 4, "ucs2": 2, "utf16": 4, "utf16le": 4, "utf32": 4,
}

var varcharRe = regexp.MustCompile(`(?i)^\s*varchar\s*\(\s*([0-9]+)\s*\)\s*$`)

// mysqlVarcharLength returns the length of a varchar(n) type, generic or native.
func mysqlVarcharLength(ct schema.ColumnType) (int, bool) {
	if ct.Native == nil {
		if strings.EqualFold(ct.Generic, "varchar") && len(ct.Parameters) == 1 {
			n, err := strconv.Atoi(ct.Parameters[0])
			return n, err == nil
		}
		return 0, false
	}
	m := varcharRe.FindStringSubmatch(*ct.Native)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

func enumValues(ct schema.ColumnType) ([]string, bool) {
	if ct.Native == nil {
		return nil, false
	}
	return schema.ParseInlineEnumType(*ct.Native)
}

func sameParams(a, b []string) bool {
	return stringsEqual(a, b)
}

func stringsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.TrimSpace(a[i]) != strings.TrimSpace(b[i]) {
			return false
		}
	}
	return true
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// scale returns the scale of numeric(p) or numeric(p,s).
func scale(params []string) int {
	if len(params) > 1 {
		return atoi(params[1])
	}
	return 0
}

// timeDigits returns a time or timestamp type's fractional digits: 6 when it has no
// precision, as on PostgreSQL.
func timeDigits(params []string) int {
	if len(params) == 0 {
		return 6
	}
	return atoi(params[0])
}

// concurrentIndex returns the statement that creates an index concurrently.
func concurrentIndex(schemaName, table string, idx *schema.Index) string {
	unique := ""
	if idx.Unique {
		unique = "UNIQUE "
	}
	where := ""
	if idx.Where != "" {
		where = " WHERE " + idx.Where
	}
	return fmt.Sprintf("CREATE %sINDEX CONCURRENTLY %s ON %s (%s)%s;", unique, quoteIdent(idx.Name),
		qualifiedIdent(schemaName, table), quoteIdents(idx.Columns), where)
}

// quoteIdent quotes a PostgreSQL name, for the statements fix suggestions show.
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func qualifiedIdent(schemaName, name string) string {
	return quoteIdent(orPublic(schemaName)) + "." + quoteIdent(name)
}

func quoteIdents(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = quoteIdent(n)
	}
	return strings.Join(out, ", ")
}
