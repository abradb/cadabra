package mysql

import (
	"fmt"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// GenerateSQL produces MySQL DDL statements for a list of operations.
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
			stmt, err := addFKStmt(op.Table, fk)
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
	case schema.OpCreateEnum, schema.OpDropEnum, schema.OpAlterEnum:
		// MySQL handles enums inline on column definitions, not as separate types
		return nil, nil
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
		stmts = append(stmts, indexStmt(op.Table, idx))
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
	// MySQL uses MODIFY COLUMN with the full new column definition
	def, err := columnDef(op.NewColumn)
	if err != nil {
		return nil, err
	}
	return []string{
		fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s;", backtick(op.Table), def),
	}, nil
}

func generateAddIndex(op schema.Operation) ([]string, error) {
	return []string{
		indexStmt(op.Table, op.Index),
	}, nil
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
	myType, err := MapType(col.Type)
	if err != nil {
		return "", err
	}

	parts := []string{backtick(col.Name), myType}

	// AUTO_INCREMENT for serial types
	if IsAutoIncrement(col.Type.Generic) {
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

func indexStmt(tableName string, idx *schema.Index) string {
	unique := ""
	if idx.Unique {
		unique = "UNIQUE "
	}
	return fmt.Sprintf("CREATE %sINDEX %s ON %s (%s);",
		unique, backtick(idx.Name), backtick(tableName), backtickCols(idx.Columns))
}

func addFKStmt(tableName string, fk *schema.ForeignKey) (string, error) {
	stmt := fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)",
		backtick(tableName), backtick(fk.Name), backtickCols(fk.Columns),
		backtick(fk.References), backtickCols(fk.RefColumns))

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
