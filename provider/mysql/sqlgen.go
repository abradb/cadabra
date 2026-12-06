package mysql

import (
	"fmt"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// GenerateSQL produces MySQL DDL statements for a list of operations.
func GenerateSQL(ops []schema.Operation) ([]string, error) {
	var stmts, restoreFKs []string
	dropping := droppedObjects(ops)

	for _, op := range ops {
		sql, err := generateOp(op)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op.Describe(), err)
		}
		// An operation without SQL would stay in every later plan, so refuse it rather
		// than plan a change that can never be applied.
		if len(sql) == 0 {
			return nil, fmt.Errorf("%s: cadabra cannot generate SQL for this change on MySQL", op.Describe())
		}
		// MySQL refuses to drop an index a foreign key uses. Drop the key first and add
		// it back at the end, once any new indexes exist.
		before, after, err := releaseForeignKeys(op, dropping)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op.Describe(), err)
		}
		stmts = append(stmts, before...)
		stmts = append(stmts, sql...)
		restoreFKs = append(restoreFKs, after...)
	}
	stmts = append(stmts, restoreFKs...)

	// Foreign keys of new tables go last, once every table they may reference exists.
	// Emitting them with their CREATE TABLE fails whenever the referenced table is
	// created later in the same plan.
	for _, op := range ops {
		if op.Type != schema.OpCreateTable {
			continue
		}
		for _, fk := range op.TableDef.ForeignKeys {
			stmt, err := addFKStmt(op.Table, fk)
			if err != nil {
				return nil, fmt.Errorf("generating SQL for %s on %s: %w", op.Type, op.Table, err)
			}
			stmts = append(stmts, stmt)
		}
	}

	return stmts, nil
}

// errEnumBlock explains that MySQL has no standalone enum types.
var errEnumBlock = fmt.Errorf("MySQL has no enum types, so enum blocks are not supported. " +
	"Declare the column with a native type instead, e.g. type = native(\"enum('a','b')\")")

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
	case schema.OpCreateEnum, schema.OpDropEnum, schema.OpAlterEnum:
		return nil, errEnumBlock
	case schema.OpAddPrimaryKey:
		return []string{fmt.Sprintf("ALTER TABLE %s ADD PRIMARY KEY (%s);",
			backtick(op.Table), backtickCols(op.PrimaryKey))}, nil
	case schema.OpDropPrimaryKey:
		return []string{fmt.Sprintf("ALTER TABLE %s DROP PRIMARY KEY;", backtick(op.Table))}, nil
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

	if len(t.PrimaryKey) > 0 {
		colDefs = append(colDefs,
			fmt.Sprintf("PRIMARY KEY (%s)", backtickCols(t.PrimaryKey)))
	}

	for _, ck := range t.Checks {
		colDefs = append(colDefs,
			fmt.Sprintf("CONSTRAINT %s CHECK (%s)", backtick(ck.Name), ck.Expr))
	}

	stmt := fmt.Sprintf("CREATE TABLE %s (\n  %s\n);",
		backtick(op.Table), strings.Join(colDefs, ",\n  "))

	stmts := []string{stmt}

	for _, idx := range t.Indexes {
		stmt, err := indexStmt(op.Table, idx)
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, stmt)
	}

	return stmts, nil
}

func generateDropTable(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("DROP TABLE IF EXISTS %s;", backtick(op.Table)),
	}, nil
}

func generateAddColumn(op schema.Operation) ([]string, error) {
	def, err := columnDef(op.Column)
	if err != nil {
		return nil, err
	}
	return []string{
		fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s;", backtick(op.Table), def),
	}, nil
}

func generateDropColumn(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;", backtick(op.Table), backtick(op.Column.Name)),
	}, nil
}

func generateAlterColumn(op schema.Operation) ([]string, error) {
	oldCol, newCol := op.OldColumn, op.NewColumn
	var stmts []string

	// MODIFY COLUMN takes the full new definition. UNIQUE is left out of it: in a
	// MODIFY it adds another unique index every time, and leaving it out doesn't drop
	// the existing one. The unique index is changed separately below.
	without := func(c *schema.Column) schema.Column {
		cp := *c
		cp.Unique = false
		return cp
	}
	o, n := without(oldCol), without(newCol)
	if !schema.ColumnsEqual(&o, &n) {
		def, err := columnDef(&n)
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s;", backtick(op.Table), def))
	}

	if oldCol.Unique != newCol.Unique {
		if newCol.Unique {
			// Named after the column, like the index a column's UNIQUE creates.
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD UNIQUE INDEX %s (%s);",
				backtick(op.Table), backtick(newCol.Name), backtick(newCol.Name)))
		} else {
			name := oldCol.UniqueName
			if name == "" {
				name = oldCol.Name
			}
			stmts = append(stmts, fmt.Sprintf("DROP INDEX %s ON %s;", backtick(name), backtick(op.Table)))
		}
	}

	return stmts, nil
}

func generateAddIndex(op schema.Operation) ([]string, error) {
	stmt, err := indexStmt(op.Table, op.Index)
	if err != nil {
		return nil, err
	}
	return []string{stmt}, nil
}

func generateDropIndex(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("DROP INDEX %s ON %s;", backtick(op.Index.Name), backtick(op.Table)),
	}, nil
}

func generateAddFK(op schema.Operation) ([]string, error) {
	stmt, err := addFKStmt(op.Table, op.ForeignKey)
	if err != nil {
		return nil, err
	}
	return []string{stmt}, nil
}

func generateDropFK(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY %s;",
			backtick(op.Table), backtick(op.ForeignKey.Name)),
	}, nil
}

func generateAddCheck(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s);",
			backtick(op.Table), backtick(op.Check.Name), op.Check.Expr),
	}, nil
}

func generateDropCheck(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s DROP CHECK %s;",
			backtick(op.Table), backtick(op.Check.Name)),
	}, nil
}

// Helper functions

func columnDef(col *schema.Column) (string, error) {
	// MySQL's identity is AUTO_INCREMENT, which, like generated = "by_default",
	// accepts explicit values. Nothing in MySQL matches "always".
	autoIncrement := IsAutoIncrement(col.Type.Generic)
	if col.Generated != nil {
		if !strings.EqualFold(*col.Generated, "by_default") {
			return "", fmt.Errorf("column %q: generated = %q is not supported on MySQL, whose AUTO_INCREMENT "+
				"columns accept explicit values; use generated = \"by_default\" or type = serial / bigserial",
				col.Name, *col.Generated)
		}
		autoIncrement = true
	}

	myType, err := MapType(col.Type)
	if err != nil {
		return "", err
	}

	parts := []string{backtick(col.Name), myType}

	// AUTO_INCREMENT for serial types and generated = "by_default"
	if autoIncrement {
		parts = append(parts, "NOT NULL", "AUTO_INCREMENT")
	} else {
		if col.NotNull {
			parts = append(parts, "NOT NULL")
		}
	}

	if col.Unique {
		parts = append(parts, "UNIQUE")
	}
	if col.Default != nil {
		parts = append(parts, "DEFAULT", *col.Default)
	}
	if col.Comment != nil {
		parts = append(parts, "COMMENT "+quoteString(*col.Comment))
	}

	return strings.Join(parts, " "), nil
}

func indexStmt(tableName string, idx *schema.Index) (string, error) {
	if idx.Where != "" {
		return "", fmt.Errorf("index %q: MySQL has no partial indexes, so where is not supported", idx.Name)
	}
	unique := ""
	if idx.Unique {
		unique = "UNIQUE "
	}
	return fmt.Sprintf("CREATE %sINDEX %s ON %s (%s);",
		unique, backtick(idx.Name), backtick(tableName), backtickCols(idx.Columns)), nil
}

func addFKStmt(tableName string, fk *schema.ForeignKey) (string, error) {
	// ref_schema is another database on the same server.
	refTable := backtick(fk.References)
	if fk.RefSchema != "" {
		refTable = backtick(fk.RefSchema) + "." + refTable
	}
	stmt := fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)",
		backtick(tableName), backtick(fk.Name), backtickCols(fk.Columns),
		refTable, backtickCols(fk.RefColumns))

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

// backtick quotes a MySQL identifier, doubling any embedded backticks.
func backtick(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// quoteString quotes a MySQL string literal. MySQL treats backslash as an escape
// character inside string literals (unless NO_BACKSLASH_ESCAPES is set), so
// backslashes are doubled as well as single quotes. Quotes are doubled rather than
// backslash-escaped so the literal stays closed in either mode.
func quoteString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func backtickCols(cols []string) string {
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = backtick(c)
	}
	return strings.Join(quoted, ", ")
}

// planDrops records what a plan drops, by table: foreign keys, indexes and primary keys.
type planDrops struct {
	foreignKeys map[string]bool // table + "\x00" + name
	indexes     map[string]bool // table + "\x00" + name
	primaryKeys map[string]bool // table
	released    map[string]bool // foreign keys already dropped to release an index
}

func droppedObjects(ops []schema.Operation) *planDrops {
	d := &planDrops{
		foreignKeys: map[string]bool{},
		indexes:     map[string]bool{},
		primaryKeys: map[string]bool{},
		released:    map[string]bool{},
	}
	for _, op := range ops {
		switch op.Type {
		case schema.OpDropForeignKey:
			d.foreignKeys[op.Table+"\x00"+op.ForeignKey.Name] = true
		case schema.OpDropIndex:
			d.indexes[op.Table+"\x00"+op.Index.Name] = true
		case schema.OpDropPrimaryKey:
			d.primaryKeys[op.Table] = true
		}
	}
	return d
}

// releaseForeignKeys returns the statements that let op drop an index (or primary key)
// that a foreign key staying in the plan needs: MySQL requires every foreign key to
// have an index starting with its columns. When no other remaining index covers the
// key, it is dropped before op and added back afterwards, when MySQL uses whatever
// index then covers it or creates its own.
func releaseForeignKeys(op schema.Operation, d *planDrops) (before, after []string, err error) {
	t := op.TableDef
	var dropped []string
	switch {
	case t == nil:
		return nil, nil, nil
	case op.Type == schema.OpDropIndex:
		dropped = op.Index.Columns
	case op.Type == schema.OpDropPrimaryKey:
		dropped = op.PrimaryKey
	default:
		return nil, nil, nil
	}

	for _, fk := range t.ForeignKeys {
		key := t.Name + "\x00" + fk.Name
		if d.foreignKeys[key] || d.released[key] || !hasPrefix(dropped, fk.Columns) || coveredElsewhere(t, fk, op, d) {
			continue
		}
		stmt, err := addFKStmt(t.Name, fk)
		if err != nil {
			return nil, nil, err
		}
		d.released[key] = true
		before = append(before, fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY %s;", backtick(t.Name), backtick(fk.Name)))
		after = append(after, stmt)
	}
	return before, after, nil
}

// coveredElsewhere reports whether an index other than the one op drops, and not
// dropped by the plan either, starts with the foreign key's columns.
func coveredElsewhere(t *schema.Table, fk *schema.ForeignKey, op schema.Operation, d *planDrops) bool {
	if op.Type != schema.OpDropPrimaryKey && !d.primaryKeys[t.Name] && hasPrefix(t.PrimaryKey, fk.Columns) {
		return true
	}
	if len(fk.Columns) == 1 {
		for _, c := range t.Columns {
			if c.Name == fk.Columns[0] && c.Unique {
				return true
			}
		}
	}
	for _, idx := range t.Indexes {
		if (op.Index != nil && idx.Name == op.Index.Name) || d.indexes[t.Name+"\x00"+idx.Name] {
			continue
		}
		if hasPrefix(idx.Columns, fk.Columns) {
			return true
		}
	}
	return false
}

// hasPrefix reports whether cols starts with prefix.
func hasPrefix(cols, prefix []string) bool {
	if len(prefix) == 0 || len(prefix) > len(cols) {
		return false
	}
	for i := range prefix {
		if cols[i] != prefix[i] {
			return false
		}
	}
	return true
}
