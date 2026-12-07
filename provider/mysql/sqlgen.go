package mysql

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// GenerateSQL produces MySQL DDL statements for a list of operations.
func GenerateSQL(ops []schema.Operation) ([]string, error) {
	var stmts, restoreFKs []string
	dropping := droppedObjects(ops)

	// MySQL requires an AUTO_INCREMENT column to start a key after every statement, so
	// a table whose keys change around one gets its key and column changes in a single
	// ALTER TABLE, emitted at the position of the last of them. This relies on the order
	// schema.Diff produces for a table (sorted by Operation.Priority, and within a
	// priority by diffTable: columns, primary key, indexes, foreign keys, checks): the
	// statement then comes after the table's column and index operations, and before its
	// foreign keys and checks, which may need the new columns and keys.
	combined := combinedTables(ops)
	last := map[string]int{}
	for i, op := range ops {
		if combined[tableKey(op.SchemaName, op.Table)] && combinable(op) {
			last[tableKey(op.SchemaName, op.Table)] = i
		}
	}
	clauses := map[string][]string{}

	for i, op := range ops {
		var sql []string
		if combined[tableKey(op.SchemaName, op.Table)] && combinable(op) {
			c, omitted, err := alterClauses(op, dropping)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", op.Describe(), err)
			}
			if len(c) == 0 && !omitted {
				return nil, fmt.Errorf("%s: cadabra cannot generate SQL for this change on MySQL", op.Describe())
			}
			clauses[tableKey(op.SchemaName, op.Table)] = append(clauses[tableKey(op.SchemaName, op.Table)], c...)
			switch c := clauses[tableKey(op.SchemaName, op.Table)]; {
			case i != last[tableKey(op.SchemaName, op.Table)] || len(c) == 0:
			case len(c) == 1:
				sql = []string{fmt.Sprintf("ALTER TABLE %s %s;", qualified(op.SchemaName, op.Table), c[0])}
			default:
				sql = []string{fmt.Sprintf("ALTER TABLE %s\n  %s;", qualified(op.SchemaName, op.Table), strings.Join(c, ",\n  "))}
			}
		} else {
			var err error
			sql, err = generateOp(op)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", op.Describe(), err)
			}
			// An operation without SQL would stay in every later plan, so refuse it
			// rather than plan a change that can never be applied.
			if len(sql) == 0 {
				return nil, fmt.Errorf("%s: cadabra cannot generate SQL for this change on MySQL", op.Describe())
			}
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
			stmt, err := addFKStmt(op.SchemaName, op.Table, fk)
			if err != nil {
				return nil, fmt.Errorf("generating SQL for %s on %s: %w", op.Type, op.Table, err)
			}
			stmts = append(stmts, stmt)
		}
	}

	return stmts, nil
}

// errEnumBlock is returned for an enum operation, which NormalizeSchema prevents: MySQL
// has no enum types, so enum.x columns get ENUM column types instead.
var errEnumBlock = fmt.Errorf("MySQL has no standalone enum types; enum blocks become ENUM column types " +
	"when the schema is planned, so this operation can't be applied")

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
		// A schema other than "public" is another database on the same server. IF NOT
		// EXISTS: in state-file and --sql-only mode cadabra can't see which exist.
		return []string{fmt.Sprintf("CREATE DATABASE IF NOT EXISTS %s;", backtick(op.SchemaName))}, nil
	case schema.OpAlterTable:
		// Only the default changes, which columns added later get. Existing columns keep
		// their character set and collation, and their values: converting them is
		// declared on each column (see README).
		options := tableOptions(op.TableDef)
		if options == "" {
			return nil, nil
		}
		return []string{fmt.Sprintf("ALTER TABLE %s %s;", qualified(op.SchemaName, op.Table), options)}, nil
	case schema.OpCreateEnum, schema.OpDropEnum, schema.OpAlterEnum:
		return nil, errEnumBlock
	case schema.OpAddPrimaryKey:
		return []string{fmt.Sprintf("ALTER TABLE %s ADD PRIMARY KEY (%s);",
			qualified(op.SchemaName, op.Table), backtickCols(op.PrimaryKey))}, nil
	case schema.OpDropPrimaryKey:
		return []string{fmt.Sprintf("ALTER TABLE %s DROP PRIMARY KEY;", qualified(op.SchemaName, op.Table))}, nil
	case schema.OpCreateView, schema.OpReplaceView, schema.OpDropView:
		return generateViewOp(op)
	case schema.OpCreateSequence, schema.OpAlterSequence, schema.OpDropSequence:
		return nil, fmt.Errorf("MySQL has no sequences")
	case schema.OpCreateExtension, schema.OpAlterExtension, schema.OpDropExtension:
		return nil, fmt.Errorf("MySQL has no extensions")
	case schema.OpCreateFunction:
		stmt, err := createRoutineStmt(op.Function, op.OldFunction)
		if err != nil {
			return nil, err
		}
		return []string{stmt}, nil
	case schema.OpReplaceFunction:
		return nil, fmt.Errorf("MySQL can't replace a routine in place")
	case schema.OpDropFunction:
		return []string{dropRoutineStmt(op.Function)}, nil
	case schema.OpCreateTrigger:
		stmt, err := createTriggerStmt(op)
		if err != nil {
			return nil, err
		}
		return []string{stmt}, nil
	case schema.OpReplaceTrigger:
		// MySQL has no CREATE OR REPLACE TRIGGER: drop it and create it again, keeping
		// its definer, in adjacent statements.
		stmt, err := createTriggerStmt(op)
		if err != nil {
			return nil, err
		}
		return []string{dropTriggerStmt(op), stmt}, nil
	case schema.OpDropTrigger:
		return []string{dropTriggerStmt(op)}, nil
	default:
		return nil, fmt.Errorf("unsupported operation: %s", op.Type)
	}
}

// generateViewOp creates, replaces or drops a view. The query goes on a line of its
// own, so a comment at its end can't swallow what follows.
func generateViewOp(op schema.Operation) ([]string, error) {
	v := op.View
	if v.Materialized {
		return nil, errMaterializedView
	}
	name := qualified(op.SchemaName, v.Name)
	if op.Type == schema.OpDropView {
		return []string{fmt.Sprintf("DROP VIEW IF EXISTS %s;", name)}, nil
	}
	options, err := viewOptions(v, op.OldView)
	if err != nil {
		return nil, err
	}
	create := "CREATE"
	if op.Type == schema.OpReplaceView {
		create = "CREATE OR REPLACE"
	}
	return []string{fmt.Sprintf("%s%s VIEW %s AS\n%s;", create, options, name, v.Definition)}, nil
}

// viewOptions returns the DEFINER and SQL SECURITY of a view cadabra creates or
// replaces. Without them, MySQL makes the user cadabra connects as the definer and the
// security DEFINER, which could let the readers of a view read through it what its
// own definer, or they themselves, can't. So a view that replaces current view old
// keeps old's definer and, unless it declares one, its SQL SECURITY. A new view gets
// the declared SQL SECURITY, if any, and MySQL's default definer.
func viewOptions(v, old *schema.View) (string, error) {
	var b strings.Builder
	security := v.SQLSecurity
	if old != nil {
		if old.Definer != "" {
			definer, err := quoteAccount(old.Definer)
			if err != nil {
				return "", fmt.Errorf("view %q: %w", v.Name, err)
			}
			b.WriteString(" DEFINER = " + definer)
		}
		if security == "" {
			security = old.SQLSecurity
		}
	}
	switch strings.ToLower(security) {
	case "":
	case "definer":
		b.WriteString(" SQL SECURITY DEFINER")
	case "invoker":
		b.WriteString(" SQL SECURITY INVOKER")
	default:
		return "", fmt.Errorf("view %q: sql_security = %q is not definer or invoker", v.Name, security)
	}
	return b.String(), nil
}

// quoteAccount quotes a MySQL account written as user@host, as information_schema
// reports a definer, as 'user'@'host'. The host follows the last @.
func quoteAccount(account string) (string, error) {
	i := strings.LastIndex(account, "@")
	if i < 0 {
		return "", fmt.Errorf("definer %q is not an account (user@host)", account)
	}
	return quoteString(account[:i]) + "@" + quoteString(account[i+1:]), nil
}

// errMaterializedView is returned for a materialized view, which validation rejects on
// MySQL.
var errMaterializedView = fmt.Errorf("MySQL has no materialized views")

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

	options := tableOptions(t)
	if options != "" {
		options = " " + options
	}
	stmt := fmt.Sprintf("CREATE TABLE %s (\n  %s\n)%s;",
		qualified(op.SchemaName, op.Table), strings.Join(colDefs, ",\n  "), options)

	stmts := []string{stmt}

	for _, idx := range t.Indexes {
		stmt, err := indexStmt(qualified(op.SchemaName, op.Table), idx)
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, stmt)
	}

	return stmts, nil
}

func generateDropTable(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("DROP TABLE IF EXISTS %s;", qualified(op.SchemaName, op.Table)),
	}, nil
}

func generateAddColumn(op schema.Operation) ([]string, error) {
	def, err := columnDef(op.Column)
	if err != nil {
		return nil, err
	}
	return []string{
		fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s;", qualified(op.SchemaName, op.Table), def),
	}, nil
}

func generateDropColumn(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;", qualified(op.SchemaName, op.Table), backtick(op.Column.Name)),
	}, nil
}

func generateAlterColumn(op schema.Operation) ([]string, error) {
	modify, err := modifyColumnDef(op)
	if err != nil {
		return nil, err
	}
	var stmts []string
	if modify != "" {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s;", qualified(op.SchemaName, op.Table), modify))
	}
	if add, drop := uniqueChange(op); add != "" {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD UNIQUE INDEX %s (%s);",
			qualified(op.SchemaName, op.Table), backtick(add), backtick(add)))
	} else if drop != "" {
		stmts = append(stmts, fmt.Sprintf("DROP INDEX %s ON %s;", backtick(drop), qualified(op.SchemaName, op.Table)))
	}
	return stmts, nil
}

// modifyColumnDef returns the column definition for MODIFY COLUMN, or "" when only the
// column's UNIQUE changes. UNIQUE is left out of it: in a MODIFY it adds another unique
// index every time, and leaving it out doesn't drop the existing one. The unique index
// is changed separately (see uniqueChange).
func modifyColumnDef(op schema.Operation) (string, error) {
	without := func(c *schema.Column) schema.Column {
		cp := *c
		cp.Unique = false
		return cp
	}
	o, n := without(op.OldColumn), without(op.NewColumn)
	if schema.ColumnsEqualIn(schema.DialectMySQL, &n, &o) {
		return "", nil
	}
	// MODIFY COLUMN replaces the whole definition, so keep what the column doesn't
	// declare, which cadabra leaves as it is.
	if n.OnUpdate == nil {
		n.OnUpdate = o.OnUpdate
	}
	if n.Charset == "" && n.Collation == "" && textType(n.Type) {
		// The collation names its character set too.
		switch t := op.OldTable; {
		case o.ActualCollation() != "":
			n.Collation = o.ActualCollation()
		case o.Charset != "":
			n.Charset = o.Charset
		case t == nil:
			// The table's default doesn't change in this plan, and a MODIFY without a
			// character set gives the column that default.
		case t.ActualCollation() != "":
			// The default changes in this plan, and the column, whose own isn't known
			// (as from a state file), has the old one: keep it, or MODIFY would
			// convert its values to the new one.
			n.Collation = t.ActualCollation()
		case t.Charset != "":
			n.Charset = t.Charset
		default:
			return "", fmt.Errorf("column %q: the table's default character set changes in this plan, and cadabra "+
				"doesn't know the column's own, as the state file doesn't record it, so changing the column could "+
				"convert its values. Plan against the database, without --state-file, or declare charset or "+
				"collation on the column", n.Name)
		}
	}
	return columnDef(&n)
}

// textTypeRe matches the MySQL types that have a character set.
var textTypeRe = regexp.MustCompile(`(?i)^\s*(char|varchar|tinytext|text|mediumtext|longtext|enum|set)\b`)

// textType reports whether a column type has a character set and collation.
func textType(ct schema.ColumnType) bool {
	if ct.Native != nil {
		return textTypeRe.MatchString(*ct.Native)
	}
	switch strings.ToLower(ct.Generic) {
	case "text", "varchar", "char":
		return true
	}
	return strings.HasPrefix(ct.Generic, "enum.")
}

// uniqueChange returns the unique index to add for a column that becomes unique, or to
// drop for one that no longer is. A column's unique index is named after the column.
func uniqueChange(op schema.Operation) (add, drop string) {
	oldCol, newCol := op.OldColumn, op.NewColumn
	switch {
	case newCol.Unique && !oldCol.Unique:
		return newCol.Name, ""
	case oldCol.Unique && !newCol.Unique:
		if oldCol.UniqueName != "" {
			return "", oldCol.UniqueName
		}
		return "", oldCol.Name
	}
	return "", ""
}

// isAutoIncrement reports whether a column is AUTO_INCREMENT on MySQL.
func isAutoIncrement(col *schema.Column) bool {
	return IsAutoIncrement(col.Type.Generic) || (col.Generated != nil && strings.EqualFold(*col.Generated, "by_default"))
}

// combinedTables returns the tables whose key and column changes go in one ALTER TABLE:
// those whose primary key changes, or that gain an AUTO_INCREMENT column. MySQL checks
// after each statement that an AUTO_INCREMENT column starts a key, so for example
// moving one from one key to another can't be done in separate statements.
func combinedTables(ops []schema.Operation) map[string]bool {
	tables := map[string]bool{}
	for _, op := range ops {
		switch {
		case op.Type == schema.OpAddPrimaryKey, op.Type == schema.OpDropPrimaryKey,
			op.Type == schema.OpAddColumn && isAutoIncrement(op.Column),
			op.Type == schema.OpAlterColumn && isAutoIncrement(op.NewColumn) && !isAutoIncrement(op.OldColumn):
			tables[tableKey(op.SchemaName, op.Table)] = true
		}
	}
	return tables
}

// combinable reports whether an operation can be a clause of a combined ALTER TABLE.
func combinable(op schema.Operation) bool {
	switch op.Type {
	case schema.OpAddColumn, schema.OpAlterColumn, schema.OpAddIndex, schema.OpDropIndex,
		schema.OpAddPrimaryKey, schema.OpDropPrimaryKey:
		return true
	}
	return false
}

// alterClauses returns op as ALTER TABLE clauses. omitted is set when op needs no
// clause because the plan drops all of its columns, which drops the index too.
func alterClauses(op schema.Operation, d *planDrops) (clauses []string, omitted bool, err error) {
	switch op.Type {
	case schema.OpAddColumn:
		def, err := columnDef(op.Column)
		if err != nil {
			return nil, false, err
		}
		return []string{"ADD COLUMN " + def}, false, nil
	case schema.OpAlterColumn:
		modify, err := modifyColumnDef(op)
		if err != nil {
			return nil, false, err
		}
		if modify != "" {
			clauses = append(clauses, "MODIFY COLUMN "+modify)
		}
		if add, drop := uniqueChange(op); add != "" {
			clauses = append(clauses, fmt.Sprintf("ADD UNIQUE INDEX %s (%s)", backtick(add), backtick(add)))
		} else if drop != "" {
			clauses = append(clauses, "DROP INDEX "+backtick(drop))
		}
		return clauses, false, nil
	case schema.OpAddIndex:
		if op.Index.Where != "" {
			return nil, false, fmt.Errorf("index %q: MySQL has no partial indexes, so where is not supported", op.Index.Name)
		}
		unique := ""
		if op.Index.Unique {
			unique = "UNIQUE "
		}
		return []string{fmt.Sprintf("ADD %sINDEX %s (%s)", unique, backtick(op.Index.Name), backtickCols(op.Index.Columns))}, false, nil
	case schema.OpDropIndex:
		if d.allColumnsDropped(tableKey(op.SchemaName, op.Table), op.Index.Columns) {
			return nil, true, nil
		}
		return []string{"DROP INDEX " + backtick(op.Index.Name)}, false, nil
	case schema.OpAddPrimaryKey:
		return []string{fmt.Sprintf("ADD PRIMARY KEY (%s)", backtickCols(op.PrimaryKey))}, false, nil
	case schema.OpDropPrimaryKey:
		if d.allColumnsDropped(tableKey(op.SchemaName, op.Table), op.PrimaryKey) {
			return nil, true, nil
		}
		return []string{"DROP PRIMARY KEY"}, false, nil
	}
	return nil, false, fmt.Errorf("unsupported operation: %s", op.Type)
}

func generateAddIndex(op schema.Operation) ([]string, error) {
	stmt, err := indexStmt(qualified(op.SchemaName, op.Table), op.Index)
	if err != nil {
		return nil, err
	}
	return []string{stmt}, nil
}

func generateDropIndex(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("DROP INDEX %s ON %s;", backtick(op.Index.Name), qualified(op.SchemaName, op.Table)),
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
		fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY %s;",
			qualified(op.SchemaName, op.Table), backtick(op.ForeignKey.Name)),
	}, nil
}

func generateAddCheck(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s);",
			qualified(op.SchemaName, op.Table), backtick(op.Check.Name), op.Check.Expr),
	}, nil
}

func generateDropCheck(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s DROP CHECK %s;",
			qualified(op.SchemaName, op.Table), backtick(op.Check.Name)),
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

	// Character set and collation belong to the type.
	if col.Charset != "" {
		parts = append(parts, "CHARACTER SET "+backtick(col.Charset))
	}
	if col.Collation != "" {
		parts = append(parts, "COLLATE "+backtick(col.Collation))
	}

	// Computed column: MySQL's own clause comes right after the type.
	if col.Computed != nil {
		storage := "VIRTUAL"
		if col.Stored {
			storage = "STORED"
		}
		parts = append(parts, "GENERATED ALWAYS AS ("+*col.Computed+") "+storage)
	}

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
	if col.OnUpdate != nil {
		// Written in the form validation accepts, never as declared.
		onUpdate, ok := schema.NormalizeOnUpdate(*col.OnUpdate)
		if !ok {
			return "", fmt.Errorf("column %q: on_update = %q is not CURRENT_TIMESTAMP", col.Name, *col.OnUpdate)
		}
		if onUpdate != schema.OnUpdateNone {
			parts = append(parts, "ON UPDATE "+onUpdate)
		}
	}
	if col.Comment != nil {
		parts = append(parts, "COMMENT "+quoteString(*col.Comment))
	}

	return strings.Join(parts, " "), nil
}

// tableOptions returns a table's declared default character set and collation as
// table options, or "" when it declares neither.
func tableOptions(t *schema.Table) string {
	var parts []string
	if t.Charset != "" {
		parts = append(parts, "DEFAULT CHARACTER SET "+backtick(t.Charset))
	}
	if t.Collation != "" {
		parts = append(parts, "DEFAULT COLLATE "+backtick(t.Collation))
	}
	return strings.Join(parts, " ")
}

// indexStmt creates idx on table, which is already quoted (see qualified).
func indexStmt(table string, idx *schema.Index) (string, error) {
	if idx.Where != "" {
		return "", fmt.Errorf("index %q: MySQL has no partial indexes, so where is not supported", idx.Name)
	}
	unique := ""
	if idx.Unique {
		unique = "UNIQUE "
	}
	return fmt.Sprintf("CREATE %sINDEX %s ON %s (%s);",
		unique, backtick(idx.Name), table, backtickCols(idx.Columns)), nil
}

func addFKStmt(schemaName, tableName string, fk *schema.ForeignKey) (string, error) {
	// ref_schema is another database on the same server; without it, the table's own.
	refSchema := fk.RefSchema
	if refSchema == "" {
		refSchema = schemaName
	}
	stmt := fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)",
		qualified(schemaName, tableName), backtick(fk.Name), backtickCols(fk.Columns),
		qualified(refSchema, fk.References), backtickCols(fk.RefColumns))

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

// qualified returns a table name for SQL. Tables in the "public" schema are those of the
// database the db block connects to, and are left unqualified; any other schema is
// another database on the same server.
func qualified(schemaName, table string) string {
	if schemaName == "" || schemaName == "public" {
		return backtick(table)
	}
	return backtick(schemaName) + "." + backtick(table)
}

// tableKey identifies a table across databases, for maps.
func tableKey(schemaName, table string) string {
	if schemaName == "" {
		schemaName = "public"
	}
	return schemaName + "\x00" + table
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

// planDrops records what a plan drops, by table: foreign keys, indexes, primary keys
// and columns.
type planDrops struct {
	foreignKeys map[string]bool // table + "\x00" + name
	indexes     map[string]bool // table + "\x00" + name
	primaryKeys map[string]bool // table
	columns     map[string]bool // table + "\x00" + name
	released    map[string]bool // foreign keys already dropped to release an index
}

// allColumnsDropped reports whether the plan drops every one of a table's columns in
// cols. MySQL drops an index along with the last of its columns.
func (d *planDrops) allColumnsDropped(table string, cols []string) bool {
	for _, c := range cols {
		if !d.columns[table+"\x00"+c] {
			return false
		}
	}
	return len(cols) > 0
}

func droppedObjects(ops []schema.Operation) *planDrops {
	d := &planDrops{
		foreignKeys: map[string]bool{},
		indexes:     map[string]bool{},
		primaryKeys: map[string]bool{},
		columns:     map[string]bool{},
		released:    map[string]bool{},
	}
	for _, op := range ops {
		switch op.Type {
		case schema.OpDropForeignKey:
			d.foreignKeys[tableKey(op.SchemaName, op.Table)+"\x00"+op.ForeignKey.Name] = true
		case schema.OpDropIndex:
			d.indexes[tableKey(op.SchemaName, op.Table)+"\x00"+op.Index.Name] = true
		case schema.OpDropPrimaryKey:
			d.primaryKeys[tableKey(op.SchemaName, op.Table)] = true
		case schema.OpDropColumn:
			d.columns[tableKey(op.SchemaName, op.Table)+"\x00"+op.Column.Name] = true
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
		key := tableKey(t.SchemaName, t.Name) + "\x00" + fk.Name
		if d.foreignKeys[key] || d.released[key] || !hasPrefix(dropped, fk.Columns) || coveredElsewhere(t, fk, op, d) {
			continue
		}
		stmt, err := addFKStmt(t.SchemaName, t.Name, fk)
		if err != nil {
			return nil, nil, err
		}
		d.released[key] = true
		before = append(before, fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY %s;", qualified(t.SchemaName, t.Name), backtick(fk.Name)))
		after = append(after, stmt)
	}
	return before, after, nil
}

// coveredElsewhere reports whether an index other than the one op drops, and not
// dropped by the plan either, starts with the foreign key's columns.
func coveredElsewhere(t *schema.Table, fk *schema.ForeignKey, op schema.Operation, d *planDrops) bool {
	if op.Type != schema.OpDropPrimaryKey && !d.primaryKeys[tableKey(t.SchemaName, t.Name)] && hasPrefix(t.PrimaryKey, fk.Columns) {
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
		if (op.Index != nil && idx.Name == op.Index.Name) || d.indexes[tableKey(t.SchemaName, t.Name)+"\x00"+idx.Name] {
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
