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
			return nil, fmt.Errorf("generating SQL for %s on %s: %w", op.Type, op.Table, err)
		}
		stmts = append(stmts, sql...)
	}

	// Foreign keys of new tables go last, once every table they may reference exists.
	// Emitting them with their CREATE TABLE fails whenever the referenced table is
	// created later in the same plan.
	for _, op := range ops {
		if op.Type != schema.OpCreateTable {
			continue
		}
		for _, fk := range op.TableDef.ForeignKeys {
			stmt, err := addFKStmt(qualifyTable(op.SchemaName, op.Table), fk)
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
	return []string{
		fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s;",
			qualifyTable(op.SchemaName, op.Table), def),
	}, nil
}

func generateDropColumn(op schema.Operation) ([]string, error) {
	return []string{
		fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;",
			qualifyTable(op.SchemaName, op.Table), quoteIdent(op.Column.Name)),
	}, nil
}

func generateAlterColumn(op schema.Operation) ([]string, error) {
	var stmts []string
	tableName := qualifyTable(op.SchemaName, op.Table)
	colName := quoteIdent(op.NewColumn.Name)

	// Type change
	if !op.OldColumn.Type.Equal(op.NewColumn.Type) {
		newType, err := MapType(op.NewColumn.Type)
		if err != nil {
			return nil, err
		}
		stmts = append(stmts,
			fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s TYPE %s;",
				tableName, colName, newType))
	}

	// Nullability change
	if op.OldColumn.NotNull != op.NewColumn.NotNull {
		if op.NewColumn.NotNull {
			stmts = append(stmts,
				fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s SET NOT NULL;",
					tableName, colName))
		} else {
			stmts = append(stmts,
				fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s DROP NOT NULL;",
					tableName, colName))
		}
	}

	// Default change
	oldDefault := ptrStr(op.OldColumn.Default)
	newDefault := ptrStr(op.NewColumn.Default)
	if oldDefault != newDefault {
		if op.NewColumn.Default != nil {
			stmts = append(stmts,
				fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s SET DEFAULT %s;",
					tableName, colName, *op.NewColumn.Default))
		} else {
			stmts = append(stmts,
				fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s DROP DEFAULT;",
					tableName, colName))
		}
	}

	// Comment change
	if ptrStr(op.OldColumn.Comment) != ptrStr(op.NewColumn.Comment) {
		if op.NewColumn.Comment != nil {
			stmts = append(stmts,
				fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s;",
					tableName, colName, quoteLiteral(*op.NewColumn.Comment)))
		} else {
			stmts = append(stmts,
				fmt.Sprintf("COMMENT ON COLUMN %s.%s IS NULL;",
					tableName, colName))
		}
	}

	return stmts, nil
}

func generateAddIndex(op schema.Operation) ([]string, error) {
	return []string{
		indexStmt(qualifyTable(op.SchemaName, op.Table), op.Index),
	}, nil
}

func generateDropIndex(op schema.Operation) ([]string, error) {
	// Quote schema and index separately: "public"."idx", not "public.idx".
	return []string{
		fmt.Sprintf("DROP INDEX IF EXISTS %s;", qualifyTable(op.SchemaName, op.Index.Name)),
	}, nil
}

func generateAddFK(op schema.Operation) ([]string, error) {
	stmt, err := addFKStmt(qualifyTable(op.SchemaName, op.Table), op.ForeignKey)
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
	if col.Generated != nil {
		switch strings.ToLower(*col.Generated) {
		case "always":
			parts = append(parts, "GENERATED ALWAYS AS IDENTITY")
		case "by_default":
			parts = append(parts, "GENERATED BY DEFAULT AS IDENTITY")
		}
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
	return fmt.Sprintf("CREATE %sINDEX %s ON %s (%s);",
		unique, quoteIdent(idx.Name), tableName, quoteCols(idx.Columns))
}

func addFKStmt(tableName string, fk *schema.ForeignKey) (string, error) {
	stmt := fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)",
		tableName, quoteIdent(fk.Name), quoteCols(fk.Columns),
		quoteIdent(fk.References), quoteCols(fk.RefColumns))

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
	var stmts []string
	typeName := quoteIdent(op.Enum.Name)
	if op.SchemaName != "" && op.SchemaName != "public" {
		typeName = quoteIdent(op.SchemaName) + "." + typeName
	}

	// Find new values to add (PostgreSQL can only ADD values, not remove)
	oldSet := make(map[string]bool)
	for _, v := range op.OldEnum.Values {
		oldSet[v] = true
	}
	for _, v := range op.Enum.Values {
		if !oldSet[v] {
			stmts = append(stmts,
				fmt.Sprintf("ALTER TYPE %s ADD VALUE %s;", typeName, quoteLiteral(v)))
		}
	}

	return stmts, nil
}

func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
