package postgres

import (
	"fmt"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// GenerateSQL produces PostgreSQL DDL statements for a list of operations.
func GenerateSQL(ops []schema.Operation) ([]string, error) {
	var stmts []string

	for _, op := range ops {
		sql, err := generateOp(op)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op.Describe(), err)
		}
		// An operation without SQL would stay in every later plan, so refuse it rather
		// than plan a change that can never be applied.
		if len(sql) == 0 && sequenceOwnerStmt(op) == "" {
			return nil, fmt.Errorf("%s: cadabra cannot generate SQL for this change on PostgreSQL", op.Describe())
		}
		stmts = append(stmts, sql...)
	}

	// Enum values go first: adding one depends on nothing else in a plan, and Execute
	// commits them before the rest, so the rest can use them.
	var addValues, rest []string
	for _, stmt := range stmts {
		if IsAddEnumValue(stmt) {
			addValues = append(addValues, stmt)
		} else {
			rest = append(rest, stmt)
		}
	}
	before, after := routineStatements(ops)
	stmts = append(append(addValues, before...), rest...)

	// A sequence's owner is set last, once its column exists.
	for _, op := range ops {
		if stmt := sequenceOwnerStmt(op); stmt != "" {
			stmts = append(stmts, stmt)
		}
	}

	// Foreign keys of new tables go last, once every table they may reference exists.
	// Emitting them with their CREATE TABLE fails whenever the referenced table is
	// created later in the same plan.
	for _, op := range ops {
		if op.Type != schema.OpCreateTable {
			continue
		}
		for _, fk := range op.TableDef.ForeignKeys {
			stmt, err := addFKStmt(op.SchemaName, op.Table, fk)
			if err != nil {
				return nil, fmt.Errorf("generating SQL for %s on %s: %w", op.Type, op.Table, err)
			}
			stmts = append(stmts, stmt)
		}
	}

	// Routine bodies are checked last, once everything they may use exists.
	stmts = append(stmts, after...)
	return stmts, nil
}

func generateOp(op schema.Operation) ([]string, error) {
	switch op.Type {
	case schema.OpCreateTable:
		return generateCreateTable(op)
	case schema.OpDropTable:
		return generateDropTable(op)
	case schema.OpAddColumn:
		return generateAddColumn(op)
	case schema.OpDropColumn:
		return generateDropColumn(op)
	case schema.OpAlterColumn:
		return generateAlterColumn(op)
	case schema.OpAddIndex:
		return generateAddIndex(op)
	case schema.OpDropIndex:
		return generateDropIndex(op)
	case schema.OpAddForeignKey:
		return generateAddFK(op)
	case schema.OpDropForeignKey:
		return generateDropFK(op)
	case schema.OpAddCheck:
		return generateAddCheck(op)
	case schema.OpDropCheck:
		return generateDropCheck(op)
	case schema.OpCreateSchema:
		// IF NOT EXISTS: in state-file and --sql-only mode cadabra can't see the schemas
		// that exist, so it may plan one that does.
		return []string{fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s;", quoteIdent(op.SchemaName))}, nil
	case schema.OpCreateEnum:
		return generateCreateEnum(op)
	case schema.OpDropEnum:
		return generateDropEnum(op)
	case schema.OpAlterEnum:
		return generateAlterEnum(op)
	case schema.OpAddPrimaryKey:
		return []string{fmt.Sprintf("ALTER TABLE %s ADD PRIMARY KEY (%s);",
			qualifyTable(op.SchemaName, op.Table), quoteCols(op.PrimaryKey))}, nil
	case schema.OpDropPrimaryKey:
		name := op.TableDef.PrimaryKeyName
		if name == "" {
			// Not read from the database (e.g. a state file): use PostgreSQL's default name.
			name = op.Table + "_pkey"
		}
		return []string{fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;",
			qualifyTable(op.SchemaName, op.Table), quoteIdent(name))}, nil
	case schema.OpAlterTable:
		return nil, errTableCharset
	case schema.OpCreateView:
		return generateCreateView(op.View)
	case schema.OpReplaceView:
		if op.View.Materialized {
			return nil, fmt.Errorf("a materialized view can't be replaced in place")
		}
		return []string{fmt.Sprintf("CREATE OR REPLACE VIEW %s AS\n%s;", qualifyTable(op.SchemaName, op.View.Name), op.View.Definition)}, nil
	case schema.OpCreateFunction, schema.OpReplaceFunction:
		stmt, err := createFunctionStmt(op.Function, op.Type == schema.OpReplaceFunction)
		if err != nil {
			return nil, err
		}
		return []string{stmt}, nil
	case schema.OpDropFunction:
		return []string{dropFunctionStmt(op.Function)}, nil
	case schema.OpCreateTrigger, schema.OpReplaceTrigger:
		stmt, err := createTriggerStmt(op)
		if err != nil {
			return nil, err
		}
		return []string{stmt}, nil
	case schema.OpDropTrigger:
		return []string{dropTriggerStmt(op)}, nil
	case schema.OpCreateExtension:
		stmt := "CREATE EXTENSION IF NOT EXISTS " + quoteIdent(op.Extension.Name)
		if op.Extension.SchemaName != "" {
			stmt += " SCHEMA " + quoteIdent(op.Extension.SchemaName)
		}
		if op.Extension.Version != "" {
			stmt += " VERSION " + quoteLiteral(op.Extension.Version)
		}
		return []string{stmt + ";"}, nil
	case schema.OpAlterExtension:
		var stmts []string
		if v := op.Extension.Version; v != "" && v != op.OldExtension.Version {
			stmts = append(stmts, fmt.Sprintf("ALTER EXTENSION %s UPDATE TO %s;", quoteIdent(op.Extension.Name), quoteLiteral(v)))
		}
		if s := op.Extension.SchemaName; s != "" && s != op.OldExtension.SchemaName {
			stmts = append(stmts, fmt.Sprintf("ALTER EXTENSION %s SET SCHEMA %s;", quoteIdent(op.Extension.Name), quoteIdent(s)))
		}
		return stmts, nil
	case schema.OpDropExtension:
		// Never CASCADE, which would drop the columns, views and other objects that use
		// it. plan checks for them first, and the apply fails if any are left.
		return []string{"DROP EXTENSION IF EXISTS " + quoteIdent(op.Extension.Name) + ";"}, nil
	case schema.OpCreateSequence:
		options, err := sequenceOptions(nil, op.Sequence)
		if err != nil {
			return nil, err
		}
		return []string{"CREATE SEQUENCE " + qualifyTable(op.SchemaName, op.Sequence.Name) + options + ";"}, nil
	case schema.OpAlterSequence:
		return generateAlterSequence(op)
	case schema.OpDropSequence:
		// Never CASCADE: a column default that still reads from it makes the apply fail.
		// IF EXISTS: dropping the column or table that owns it drops it too.
		return []string{"DROP SEQUENCE IF EXISTS " + qualifyTable(op.SchemaName, op.Sequence.Name) + ";"}, nil
	case schema.OpDropView:
		// Never CASCADE: a view that uses this one, and that the plan doesn't drop
		// first, makes the apply fail and roll back instead of being dropped with it.
		return []string{fmt.Sprintf("DROP %s IF EXISTS %s;", viewKeyword(op.View), qualifyTable(op.SchemaName, op.View.Name))}, nil
	default:
		return nil, fmt.Errorf("unsupported operation: %s", op.Type)
	}
}

// generateCreateView creates a view, or a materialized view with its indexes. The
// query goes on lines of its own, so a comment at its end can't swallow what follows.
func generateCreateView(v *schema.View) ([]string, error) {
	name := qualifyTable(v.SchemaName, v.Name)
	if !v.Materialized {
		return []string{fmt.Sprintf("CREATE VIEW %s AS\n%s;", name, v.Definition)}, nil
	}
	data := "WITH DATA"
	if v.WithNoData {
		data = "WITH NO DATA"
	}
	stmts := []string{fmt.Sprintf("CREATE MATERIALIZED VIEW %s AS\n%s\n%s;", name, v.Definition, data)}
	for _, idx := range v.Indexes {
		stmts = append(stmts, indexStmt(name, idx))
	}
	return stmts, nil
}

// sequenceOptions returns the options of CREATE SEQUENCE or ALTER SEQUENCE that set
// sequence new: for a new sequence (old nil), the settings it declares, and for an
// existing one, those that differ from old's. Never RESTART: the current value stays.
func sequenceOptions(old, new *schema.Sequence) (string, error) {
	// The type is written into the statement, so only a known one (validation rejects
	// others).
	typ, ok := schema.NormalizeSequenceType(new.Type)
	if !ok {
		return "", fmt.Errorf("sequence %q: %q is not a sequence type", new.Name, new.Type)
	}
	n := new.Settings()
	var o schema.SequenceSettings
	if old != nil {
		o = old.Settings()
	}
	changed := func(declared bool, differs bool) bool {
		if old == nil {
			return declared
		}
		return differs
	}
	var b strings.Builder
	if changed(new.Type != "", n.Type != o.Type) {
		b.WriteString(" AS " + typ)
	}
	if changed(new.Increment != nil, n.Increment != o.Increment) {
		fmt.Fprintf(&b, " INCREMENT BY %d", n.Increment)
	}
	// With the type or the increment's sign changed, the bounds are given too, so
	// PostgreSQL doesn't keep or derive others.
	retyped := old != nil && (n.Type != o.Type || (n.Increment > 0) != (o.Increment > 0))
	if changed(new.MinValue != nil, n.MinValue != o.MinValue || retyped) {
		fmt.Fprintf(&b, " MINVALUE %d", n.MinValue)
	}
	if changed(new.MaxValue != nil, n.MaxValue != o.MaxValue || retyped) {
		fmt.Fprintf(&b, " MAXVALUE %d", n.MaxValue)
	}
	if changed(new.Start != nil, n.Start != o.Start) {
		fmt.Fprintf(&b, " START WITH %d", n.Start)
	}
	if changed(new.Cache != nil, n.Cache != o.Cache) {
		fmt.Fprintf(&b, " CACHE %d", n.Cache)
	}
	if changed(new.Cycle, n.Cycle != o.Cycle) {
		if n.Cycle {
			b.WriteString(" CYCLE")
		} else {
			b.WriteString(" NO CYCLE")
		}
	}
	return b.String(), nil
}

// generateAlterSequence changes a sequence's settings, keeping its current value. A
// sequence that changes owner first loses the old one, here, before the plan drops
// columns (which would drop the sequence with its old owner); the new owner is set at
// the end of the plan (see sequenceOwnerStmt).
func generateAlterSequence(op schema.Operation) ([]string, error) {
	name := qualifyTable(op.SchemaName, op.Sequence.Name)
	options, err := sequenceOptions(op.OldSequence, op.Sequence)
	if err != nil {
		return nil, err
	}
	if op.OldSequence.OwnedBy != "" && op.OldSequence.OwnedBy != op.Sequence.OwnedBy {
		options += " OWNED BY NONE"
	}
	if options == "" {
		if op.OldSequence.OwnedBy != op.Sequence.OwnedBy {
			return []string{}, nil // only a new owner, set at the end
		}
		return nil, fmt.Errorf("nothing to change")
	}
	return []string{"ALTER SEQUENCE " + name + options + ";"}, nil
}

// sequenceOwnerStmt returns the statement giving a created or changed sequence its
// declared owner, or "".
func sequenceOwnerStmt(op schema.Operation) string {
	switch {
	case op.Type == schema.OpCreateSequence && op.Sequence.OwnedBy != "":
	case op.Type == schema.OpAlterSequence && op.Sequence.OwnedBy != "" && op.Sequence.OwnedBy != op.OldSequence.OwnedBy:
	default:
		return ""
	}
	table, column, _ := schema.SplitOwnedBy(op.Sequence.OwnedBy)
	return fmt.Sprintf("ALTER SEQUENCE %s OWNED BY %s.%s;", qualifyTable(op.SchemaName, op.Sequence.Name),
		qualifyTable(op.SchemaName, table), quoteIdent(column))
}

func viewKeyword(v *schema.View) string {
	if v.Materialized {
		return "MATERIALIZED VIEW"
	}
	return "VIEW"
}

// errTableCharset is returned for a table that declares a charset or collation, which
// validation rejects on PostgreSQL.
var errTableCharset = fmt.Errorf("charset and collation are supported only on MySQL")

func generateCreateTable(op schema.Operation) ([]string, error) {
	t := op.TableDef
	if t.Charset != "" || t.Collation != "" {
		return nil, errTableCharset
	}
	var colDefs []string

	for _, col := range t.Columns {
		def, err := columnDef(col)
		if err != nil {
			return nil, err
		}
		colDefs = append(colDefs, def)
	}

	// Primary key constraint
	if len(t.PrimaryKey) > 0 {
		colDefs = append(colDefs,
			fmt.Sprintf("PRIMARY KEY (%s)", quoteCols(t.PrimaryKey)))
	}

	qualifiedName := qualifyTable(op.SchemaName, op.Table)
	stmt := fmt.Sprintf("CREATE TABLE %s (\n  %s\n);",
		qualifiedName, strings.Join(colDefs, ",\n  "))

	stmts := []string{stmt}

	// Create indexes
	for _, idx := range t.Indexes {
		idxSQL := indexStmt(qualifiedName, idx)
		stmts = append(stmts, idxSQL)
	}

	// Create check constraints
	for _, ck := range t.Checks {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s);",
			qualifiedName, quoteIdent(ck.Name), ck.Expr))
	}

	// Column comments
	for _, col := range t.Columns {
		if col.Comment != nil {
			stmts = append(stmts, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s;",
				qualifiedName, quoteIdent(col.Name), quoteLiteral(*col.Comment)))
		}
	}

	return stmts, nil
}

func generateDropTable(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("DROP TABLE IF EXISTS %s;", qualifyTable(op.SchemaName, op.Table)),
	}, nil
}

func generateAddColumn(op schema.Operation) ([]string, error) {
	def, err := columnDef(op.Column)
	if err != nil {
		return nil, err
	}
	tableName := qualifyTable(op.SchemaName, op.Table)
	stmts := []string{fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s;", tableName, def)}
	if op.Column.Comment != nil && *op.Column.Comment != "" {
		stmts = append(stmts, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s;",
			tableName, quoteIdent(op.Column.Name), quoteLiteral(*op.Column.Comment)))
	}
	return stmts, nil
}

func generateDropColumn(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;",
			qualifyTable(op.SchemaName, op.Table), quoteIdent(op.Column.Name)),
	}, nil
}

func generateAlterColumn(op schema.Operation) ([]string, error) {
	var stmts []string
	oldCol, newCol := op.OldColumn, op.NewColumn
	tableName := qualifyTable(op.SchemaName, op.Table)
	colName := quoteIdent(newCol.Name)
	alter := func(action string) {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s %s;", tableName, colName, action))
	}

	oldIdentity, newIdentity := identityMode(oldCol), identityMode(newCol)

	// A computed column becomes a plain one, keeping its values. Any other change to a
	// computed expression re-creates the column (see schema.Diff), as PostgreSQL before
	// 17 can't change one in place.
	switch {
	case oldCol.Computed != nil && newCol.Computed == nil:
		alter("DROP EXPRESSION")
	case newCol.Computed != nil && (oldCol.Computed == nil || !schema.ExprEqual(*oldCol.Computed, *newCol.Computed) || !newCol.Stored):
		return nil, fmt.Errorf("cannot change how column %q of table %q is computed in place", newCol.Name, op.Table)
	}

	// Identity is dropped first: an identity column can't get a default or lose NOT NULL.
	if oldIdentity != "" && newIdentity == "" {
		alter("DROP IDENTITY")
	}

	// Type change
	if !oldCol.Type.Equal(newCol.Type) {
		if isSerial(newCol.Type) {
			return nil, fmt.Errorf("cannot change column %q to %s: PostgreSQL has no serial type to convert to. "+
				"Use an integer type with generated = \"by_default\" (or \"always\") instead", newCol.Name, newCol.Type.Generic)
		}
		newType, err := MapType(newCol.Type)
		if err != nil {
			return nil, err
		}
		switch typeChangeCast(oldCol.Type, newCol.Type) {
		case castUsing:
			// No implicit or assignment cast exists (e.g. text to integer, or to an
			// enum), so convert explicitly. The conversion is strict: a value that
			// doesn't convert fails the apply, which rolls back.
			// To an enum from anything but a string (e.g. another enum), convert
			// through text, as there is no direct cast.
			from := colName
			if _, toEnum := newCol.Type.EnumName(); toEnum && (oldCol.Type.Native != nil || !stringTypes[strings.ToLower(oldCol.Type.Generic)]) {
				from += "::text"
			}
			alter(fmt.Sprintf("TYPE %s USING %s::%s", newType, from, newType))
		case castRefused:
			return nil, fmt.Errorf("cadabra won't change column %q of table %q from %s to %s: PostgreSQL has no "+
				"automatic conversion, and an explicit one can round or reinterpret values (e.g. to numeric with a "+
				"scale, a float, a date or time, jsonb or bytea, or between integers and booleans). Migrate it by hand: "+
				"add a new column, fill it with an explicit expression, then drop the old column and rename the new one",
				newCol.Name, op.Table, oldCol.Type.String(), newCol.Type.String())
		default:
			alter("TYPE " + newType)
		}
		// A serial column's default reads from its sequence. Without the serial type
		// the default is no longer declared, so remove it.
		if isSerial(oldCol.Type) && newCol.Default == nil {
			alter("DROP DEFAULT")
		}
	}

	// Default change
	if !schema.DefaultsEqual(oldCol.Default, newCol.Default) {
		if newCol.Default != nil {
			alter("SET DEFAULT " + *newCol.Default)
		} else {
			alter("DROP DEFAULT")
		}
	}

	// Nullability change
	if oldCol.NotNull != newCol.NotNull {
		if newCol.NotNull {
			alter("SET NOT NULL")
		} else {
			alter("DROP NOT NULL")
		}
	}

	// Identity added or changed. Needs NOT NULL and no default, both handled above.
	switch {
	case newIdentity != "" && oldIdentity == "":
		alter("ADD GENERATED " + newIdentity + " AS IDENTITY")
	case newIdentity != "" && newIdentity != oldIdentity:
		alter("SET GENERATED " + newIdentity)
	}

	// Unique change
	if oldCol.Unique != newCol.Unique {
		if newCol.Unique {
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD UNIQUE (%s);", tableName, colName))
		} else {
			name := oldCol.UniqueName
			if name == "" {
				// Not read from the database (e.g. a state file): use the name
				// PostgreSQL gives a column's UNIQUE constraint.
				name = op.Table + "_" + oldCol.Name + "_key"
			}
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", tableName, quoteIdent(name)))
		}
	}

	// Comment change. An empty comment removes it.
	if ptrStr(oldCol.Comment) != ptrStr(newCol.Comment) {
		if ptrStr(newCol.Comment) != "" {
			stmts = append(stmts,
				fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s;",
					tableName, colName, quoteLiteral(*newCol.Comment)))
		} else {
			stmts = append(stmts,
				fmt.Sprintf("COMMENT ON COLUMN %s.%s IS NULL;",
					tableName, colName))
		}
	}

	return stmts, nil
}

// identityMode returns the SQL keywords for a column's identity mode ("ALWAYS" or
// "BY DEFAULT"), or "" when it isn't an identity column.
func identityMode(col *schema.Column) string {
	if col.Generated == nil {
		return ""
	}
	switch strings.ToLower(*col.Generated) {
	case "always":
		return "ALWAYS"
	case "by_default":
		return "BY DEFAULT"
	}
	return ""
}

func isSerial(ct schema.ColumnType) bool {
	if ct.Native != nil {
		return false
	}
	g := strings.ToLower(ct.Generic)
	return g == "serial" || g == "bigserial"
}

func generateAddIndex(op schema.Operation) ([]string, error) {
	return []string{
		indexStmt(qualifyTable(op.SchemaName, op.Table), op.Index),
	}, nil
}

func generateDropIndex(op schema.Operation) ([]string, error) {
	// An index that backs a UNIQUE constraint can only be dropped with the constraint.
	if op.Index.Constraint {
		return []string{fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT IF EXISTS %s;",
			qualifyTable(op.SchemaName, op.Table), quoteIdent(op.Index.Name))}, nil
	}
	// Quote schema and index separately: "public"."idx", not "public.idx".
	return []string{
		fmt.Sprintf("DROP INDEX IF EXISTS %s;", qualifyTable(op.SchemaName, op.Index.Name)),
	}, nil
}

func generateAddFK(op schema.Operation) ([]string, error) {
	stmt, err := addFKStmt(op.SchemaName, op.Table, op.ForeignKey)
	if err != nil {
		return nil, err
	}
	return []string{stmt}, nil
}

func generateDropFK(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT IF EXISTS %s;",
			qualifyTable(op.SchemaName, op.Table), quoteIdent(op.ForeignKey.Name)),
	}, nil
}

// Helper functions

func columnDef(col *schema.Column) (string, error) {
	pgType, err := MapType(col.Type)
	if err != nil {
		return "", err
	}

	parts := []string{quoteIdent(col.Name), pgType}

	// Validation rejects these on PostgreSQL; refuse rather than leave them out.
	if col.OnUpdate != nil || col.Charset != "" || col.Collation != "" {
		return "", fmt.Errorf("column %q: on_update, charset and collation are supported only on MySQL", col.Name)
	}

	// Identity column
	if mode := identityMode(col); mode != "" {
		parts = append(parts, "GENERATED "+mode+" AS IDENTITY")
	}

	// Computed column. Validation allows only stored ones: virtual ones need
	// PostgreSQL 18.
	if col.Computed != nil {
		if !col.Stored {
			return "", fmt.Errorf("column %q: computed columns on PostgreSQL must be stored (stored = true)", col.Name)
		}
		parts = append(parts, "GENERATED ALWAYS AS ("+*col.Computed+") STORED")
	}

	if col.NotNull {
		parts = append(parts, "NOT NULL")
	}
	if col.Unique {
		parts = append(parts, "UNIQUE")
	}
	if col.Default != nil {
		parts = append(parts, "DEFAULT", *col.Default)
	}

	return strings.Join(parts, " "), nil
}

func indexStmt(tableName string, idx *schema.Index) string {
	unique := ""
	if idx.Unique {
		unique = "UNIQUE "
	}
	where := ""
	if idx.Where != "" {
		where = " WHERE (" + idx.Where + ")"
	}
	return fmt.Sprintf("CREATE %sINDEX %s ON %s (%s)%s;",
		unique, quoteIdent(idx.Name), tableName, quoteCols(idx.Columns), where)
}

// addFKStmt adds fk to table schemaName.table. The referenced table is in fk.RefSchema,
// or in the same schema as the table when that is empty.
func addFKStmt(schemaName, table string, fk *schema.ForeignKey) (string, error) {
	refSchema := fk.RefSchema
	if refSchema == "" {
		refSchema = schemaName
	}
	stmt := fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)",
		qualifyTable(schemaName, table), quoteIdent(fk.Name), quoteCols(fk.Columns),
		qualifyTable(refSchema, fk.References), quoteCols(fk.RefColumns))

	if fk.OnDelete != "" {
		action, err := fkAction(fk.OnDelete)
		if err != nil {
			return "", fmt.Errorf("foreign key %q on_delete: %w", fk.Name, err)
		}
		stmt += " ON DELETE " + action
	}
	if fk.OnUpdate != "" {
		action, err := fkAction(fk.OnUpdate)
		if err != nil {
			return "", fmt.Errorf("foreign key %q on_update: %w", fk.Name, err)
		}
		stmt += " ON UPDATE " + action
	}

	return stmt + ";", nil
}

// fkAction validates a referential action and returns it as SQL keywords.
func fkAction(action string) (string, error) {
	switch a := strings.ToUpper(strings.Join(strings.Fields(action), " ")); a {
	case "CASCADE", "SET NULL", "SET DEFAULT", "RESTRICT", "NO ACTION":
		return a, nil
	}
	return "", fmt.Errorf("unsupported referential action %q", action)
}

func qualifyTable(schemaName, tableName string) string {
	if schemaName != "" && schemaName != "public" {
		return quoteIdent(schemaName) + "." + quoteIdent(tableName)
	}
	return quoteIdent(tableName)
}

// quoteIdent quotes a PostgreSQL identifier, doubling any embedded double quotes.
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// quoteLiteral quotes a PostgreSQL string literal, doubling any embedded single quotes.
// Backslashes need no escaping with standard_conforming_strings on (the default since
// PostgreSQL 9.1).
func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func quoteCols(cols []string) string {
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = quoteIdent(c)
	}
	return strings.Join(quoted, ", ")
}

func generateAddCheck(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s);",
			qualifyTable(op.SchemaName, op.Table), quoteIdent(op.Check.Name), op.Check.Expr),
	}, nil
}

func generateDropCheck(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT IF EXISTS %s;",
			qualifyTable(op.SchemaName, op.Table), quoteIdent(op.Check.Name)),
	}, nil
}

func generateCreateEnum(op schema.Operation) ([]string, error) {
	quoted := make([]string, len(op.Enum.Values))
	for i, v := range op.Enum.Values {
		quoted[i] = quoteLiteral(v)
	}
	typeName := quoteIdent(op.Enum.Name)
	if op.SchemaName != "" && op.SchemaName != "public" {
		typeName = quoteIdent(op.SchemaName) + "." + typeName
	}
	return []string{
		fmt.Sprintf("CREATE TYPE %s AS ENUM (%s);", typeName, strings.Join(quoted, ", ")),
	}, nil
}

func generateDropEnum(op schema.Operation) ([]string, error) {
	typeName := quoteIdent(op.Enum.Name)
	if op.SchemaName != "" && op.SchemaName != "public" {
		typeName = quoteIdent(op.SchemaName) + "." + typeName
	}
	return []string{
		fmt.Sprintf("DROP TYPE IF EXISTS %s;", typeName),
	}, nil
}

func generateAlterEnum(op schema.Operation) ([]string, error) {
	typeName := quoteIdent(op.Enum.Name)
	if op.SchemaName != "" && op.SchemaName != "public" {
		typeName = quoteIdent(op.SchemaName) + "." + typeName
	}

	if err := checkEnumChange(op.OldEnum.Values, op.Enum.Values); err != nil {
		return nil, fmt.Errorf("enum %q: %w", op.Enum.Name, err)
	}

	// PostgreSQL can only add values. Each new value goes after the value declared
	// before it (or before the first existing value), so the order matches the schema.
	existing := make(map[string]bool, len(op.OldEnum.Values))
	for _, v := range op.OldEnum.Values {
		existing[v] = true
	}
	var stmts []string
	for i, v := range op.Enum.Values {
		if existing[v] {
			continue
		}
		stmt := fmt.Sprintf("ALTER TYPE %s ADD VALUE %s", typeName, quoteLiteral(v))
		switch {
		case i > 0:
			stmt += " AFTER " + quoteLiteral(op.Enum.Values[i-1])
		case len(op.OldEnum.Values) > 0:
			stmt += " BEFORE " + quoteLiteral(op.OldEnum.Values[0])
		}
		stmts = append(stmts, stmt+";")
		existing[v] = true
	}

	return stmts, nil
}

// checkEnumChange returns an error unless desired keeps every current value in the same
// order, which is the only kind of change PostgreSQL can make to an enum in place.
func checkEnumChange(current, desired []string) error {
	pos := make(map[string]int, len(desired))
	for i, v := range desired {
		pos[v] = i
	}
	var removed []string
	last := -1
	reordered := false
	for _, v := range current {
		i, ok := pos[v]
		if !ok {
			removed = append(removed, v)
			continue
		}
		if i < last {
			reordered = true
		}
		last = i
	}
	const howTo = "PostgreSQL can only add values to an enum. To make this change, add a new enum " +
		"with the values you want, change the columns to use it, then remove the old enum " +
		"(or put the values back as they are in the database)"
	switch {
	case len(removed) > 0:
		return fmt.Errorf("removing values (%s) is not supported. %s", strings.Join(quoteAll(removed), ", "), howTo)
	case reordered:
		return fmt.Errorf("reordering existing values is not supported. %s", howTo)
	}
	return nil
}

func quoteAll(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = quoteLiteral(v)
	}
	return out
}

func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// IsAddEnumValue reports whether stmt is an ALTER TYPE ... ADD VALUE statement made by
// GenerateSQL.
func IsAddEnumValue(stmt string) bool {
	return strings.HasPrefix(stmt, "ALTER TYPE ") && strings.Contains(stmt, " ADD VALUE ")
}

var (
	stringTypes  = map[string]bool{"text": true, "varchar": true, "char": true}
	integerTypes = map[string]bool{"integer": true, "int": true, "bigint": true, "smallint": true, "serial": true, "bigserial": true}
	// strictFromString are the generic types a string converts to strictly: a value
	// that isn't valid input fails, and a valid one converts without rounding or
	// reinterpretation. numeric counts only without a precision (see typeChangeCast).
	strictFromString = map[string]bool{"integer": true, "int": true, "bigint": true, "smallint": true,
		"numeric": true, "decimal": true, "boolean": true, "bool": true, "uuid": true, "json": true}
	// strictNativeFromString are native types a string converts to strictly.
	strictNativeFromString = map[string]bool{"inet": true, "cidr": true}
)

type castKind int

const (
	castDefault castKind = iota // PostgreSQL's own conversion, without USING
	castUsing                   // an explicit, strict conversion with USING
	castRefused                 // no safe conversion: the user migrates the data by hand
)

// typeChangeCast decides how a column's type change converts its values.
//
// PostgreSQL converts most changes itself (castDefault), using its assignment casts,
// which reject a value that doesn't fit, e.g. one too long for a shorter varchar.
// Changes it has no automatic conversion for need USING. cadabra adds one only where
// the explicit conversion is strict (castUsing): from a string to an integer type,
// numeric without a precision, boolean, uuid, json, inet or cidr, and to an enum, where
// invalid input makes the apply fail and roll back. The others it refuses
// (castRefused), because an explicit conversion would change data silently: numeric
// with a scale rounds, floats round, a date drops a time, timestamps and times drop or
// assume a time zone, jsonb drops duplicate keys, bytea reads backslash escapes, and
// integers and booleans map to each other.
func typeChangeCast(from, to schema.ColumnType) castKind {
	if to.Native == nil && strings.HasPrefix(to.Generic, "enum.") {
		return castUsing
	}
	f := strings.ToLower(from.Generic)
	if from.Native != nil {
		f = ""
	}
	if to.Native != nil {
		if stringTypes[f] && strictNativeFromString[strings.ToLower(strings.TrimSpace(*to.Native))] {
			return castUsing
		}
		return castDefault
	}
	t := strings.ToLower(to.Generic)
	switch {
	case f == "":
		return castDefault
	case stringTypes[f] && stringTypes[t]:
		return castDefault
	case stringTypes[f] && (t == "numeric" || t == "decimal"):
		if len(to.Parameters) == 0 {
			return castUsing
		}
		return castRefused
	case stringTypes[f] && strictFromString[t]:
		return castUsing
	case stringTypes[f]:
		return castRefused
	case integerTypes[f] && (t == "boolean" || t == "bool"):
		return castRefused
	case (f == "boolean" || f == "bool") && integerTypes[t]:
		return castRefused
	}
	return castDefault
}
