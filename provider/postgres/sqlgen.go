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
		if len(sql) == 0 {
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
	stmts = append(addValues, rest...)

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
	default:
		return nil, fmt.Errorf("unsupported operation: %s", op.Type)
	}
}

func generateCreateTable(op schema.Operation) ([]string, error) {
	t := op.TableDef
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
		if strings.HasPrefix(newCol.Type.Generic, "enum.") || needsUsing(oldCol.Type, newCol.Type) {
			// No implicit or assignment cast exists (e.g. text to integer, or to an
			// enum), so convert explicitly. Rows whose value doesn't convert fail.
			alter(fmt.Sprintf("TYPE %s USING %s::%s", newType, colName, newType))
		} else {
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

	// Identity column
	if mode := identityMode(col); mode != "" {
		parts = append(parts, "GENERATED "+mode+" AS IDENTITY")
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
)

// needsUsing reports whether PostgreSQL needs a USING clause to change a column from one
// generic type to another: from a string type to any other type, and between integers
// and booleans. Other changes use the assignment cast, which is stricter than an
// explicit one: it rejects a value too long for a shorter varchar, where an explicit
// cast would cut it short.
func needsUsing(from, to schema.ColumnType) bool {
	if from.Native != nil || to.Native != nil {
		return false
	}
	f, t := strings.ToLower(from.Generic), strings.ToLower(to.Generic)
	switch {
	case stringTypes[f]:
		return !stringTypes[t]
	case integerTypes[f] && (t == "boolean" || t == "bool"):
		return true
	case (f == "boolean" || f == "bool") && integerTypes[t]:
		return true
	}
	return false
}
