package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/abradb/cadabra/schema"
)

// Introspect reads the current database schema.
func (p *PostgresProvider) Introspect(schemaNames []string) (*schema.Schema, error) {
	ctx := context.Background()
	result := &schema.Schema{
		Database: schema.DatabaseConfig{Type: "postgres"},
	}

	for _, schemaName := range schemaNames {
		enums, err := p.introspectEnums(ctx, schemaName)
		if err != nil {
			return nil, fmt.Errorf("introspect enums in %q: %w", schemaName, err)
		}
		result.Enums = append(result.Enums, enums...)

		enumNames := make(map[string]bool, len(enums))
		for _, e := range enums {
			enumNames[e.Name] = true
		}

		tables, err := p.introspectTables(ctx, schemaName, enumNames)
		if err != nil {
			return nil, fmt.Errorf("introspect tables in %q: %w", schemaName, err)
		}
		result.Tables = append(result.Tables, tables...)
	}

	return result, nil
}

func (p *PostgresProvider) introspectEnums(ctx context.Context, schemaName string) ([]*schema.Enum, error) {
	rows, err := p.conn.Query(ctx,
		`SELECT t.typname, e.enumlabel
		 FROM pg_type t
		 JOIN pg_enum e ON e.enumtypid = t.oid
		 JOIN pg_namespace n ON n.oid = t.typnamespace
		 WHERE n.nspname = $1
		 ORDER BY t.typname, e.enumsortorder`, schemaName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var enums []*schema.Enum
	for rows.Next() {
		var name, label string
		if err := rows.Scan(&name, &label); err != nil {
			return nil, err
		}
		if len(enums) == 0 || enums[len(enums)-1].Name != name {
			enums = append(enums, &schema.Enum{Name: name, SchemaName: schemaName})
		}
		e := enums[len(enums)-1]
		e.Values = append(e.Values, label)
	}

	return enums, rows.Err()
}

func (p *PostgresProvider) introspectTables(ctx context.Context, schemaName string, enumNames map[string]bool) ([]*schema.Table, error) {
	rows, err := p.conn.Query(ctx,
		`SELECT table_name FROM information_schema.tables
		 WHERE table_schema = $1 AND table_type = 'BASE TABLE'
		 ORDER BY table_name`, schemaName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tables []*schema.Table
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables = append(tables, &schema.Table{
			Name:       name,
			SchemaName: schemaName,
		})
	}

	// Fill in columns, indexes, FKs, PKs and checks for each table
	for _, table := range tables {
		if err := p.introspectColumns(ctx, table, enumNames); err != nil {
			return nil, fmt.Errorf("columns for %s.%s: %w", schemaName, table.Name, err)
		}
		if err := p.introspectPrimaryKey(ctx, table); err != nil {
			return nil, fmt.Errorf("primary key for %s.%s: %w", schemaName, table.Name, err)
		}
		uniqueConstraints, err := p.introspectUniqueColumns(ctx, table)
		if err != nil {
			return nil, fmt.Errorf("unique constraints for %s.%s: %w", schemaName, table.Name, err)
		}
		if err := p.introspectIndexes(ctx, table, uniqueConstraints); err != nil {
			return nil, fmt.Errorf("indexes for %s.%s: %w", schemaName, table.Name, err)
		}
		if err := p.introspectForeignKeys(ctx, table); err != nil {
			return nil, fmt.Errorf("foreign keys for %s.%s: %w", schemaName, table.Name, err)
		}
		if err := p.introspectChecks(ctx, table); err != nil {
			return nil, fmt.Errorf("check constraints for %s.%s: %w", schemaName, table.Name, err)
		}
	}

	return tables, nil
}

func (p *PostgresProvider) introspectColumns(ctx context.Context, table *schema.Table, enumNames map[string]bool) error {
	rows, err := p.conn.Query(ctx,
		`SELECT column_name, data_type, character_maximum_length,
		        numeric_precision, numeric_scale, is_nullable,
		        column_default, udt_name, is_identity, identity_generation,
		        col_description(format('%I.%I', table_schema, table_name)::regclass, ordinal_position::int)
		 FROM information_schema.columns
		 WHERE table_schema = $1 AND table_name = $2
		 ORDER BY ordinal_position`, table.SchemaName, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			colName    string
			dataType   string
			charMaxLen *int64
			numPrec    *int64
			numScale   *int64
			isNullable string
			colDefault *string
			udtName    string
			isIdentity string
			identityGn *string
			comment    *string
		)

		if err := rows.Scan(&colName, &dataType, &charMaxLen, &numPrec, &numScale,
			&isNullable, &colDefault, &udtName, &isIdentity, &identityGn, &comment); err != nil {
			return err
		}

		col := &schema.Column{
			Name:    colName,
			NotNull: isNullable == "NO",
			Comment: comment,
		}

		if isIdentity == "YES" && identityGn != nil {
			generated := "always"
			if strings.EqualFold(*identityGn, "BY DEFAULT") {
				generated = "by_default"
			}
			col.Generated = &generated
		}

		// Defaults come back with casts, e.g. 'active'::user_status.
		if colDefault != nil && !IsSerialType(*colDefault) {
			normalized := schema.NormalizeDefault(*colDefault)
			colDefault = &normalized
		}

		// Detect serial types via default expression
		if colDefault != nil && IsSerialType(*colDefault) {
			if dataType == "integer" {
				col.Type = schema.ColumnType{Generic: "serial"}
			} else if dataType == "bigint" {
				col.Type = schema.ColumnType{Generic: "bigserial"}
			} else {
				col.Type = ReverseMapType(dataType, charMaxLen, numPrec, numScale, udtName)
			}
			col.Default = nil // serial columns don't need an explicit default
		} else if dataType == "USER-DEFINED" && enumNames[udtName] {
			col.Type = schema.ColumnType{Generic: "enum." + udtName}
			col.Default = colDefault
		} else {
			col.Type = ReverseMapType(dataType, charMaxLen, numPrec, numScale, udtName)
			col.Default = colDefault
		}

		table.Columns = append(table.Columns, col)
	}

	return rows.Err()
}

func (p *PostgresProvider) introspectPrimaryKey(ctx context.Context, table *schema.Table) error {
	rows, err := p.conn.Query(ctx,
		`SELECT con.conname, a.attname
		 FROM pg_constraint con
		 JOIN pg_class rel ON rel.oid = con.conrelid
		 JOIN pg_namespace n ON n.oid = rel.relnamespace
		 CROSS JOIN LATERAL unnest(con.conkey) WITH ORDINALITY AS k(attnum, ord)
		 JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.attnum
		 WHERE con.contype = 'p' AND n.nspname = $1 AND rel.relname = $2
		 ORDER BY k.ord`, table.SchemaName, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var conName, colName string
		if err := rows.Scan(&conName, &colName); err != nil {
			return err
		}
		table.PrimaryKeyName = conName
		table.PrimaryKey = append(table.PrimaryKey, colName)

		// Mark the column as primary key
		for _, col := range table.Columns {
			if col.Name == colName {
				col.PrimaryKey = true
			}
		}
	}

	return rows.Err()
}

// introspectUniqueColumns marks columns that have a single-column UNIQUE constraint
// (what `unique = true` creates) and returns the constraint names, so the index that
// backs each constraint is not also reported as a separate index.
func (p *PostgresProvider) introspectUniqueColumns(ctx context.Context, table *schema.Table) (map[string]bool, error) {
	rows, err := p.conn.Query(ctx,
		`SELECT con.conname, a.attname
		 FROM pg_constraint con
		 JOIN pg_class rel ON rel.oid = con.conrelid
		 JOIN pg_namespace n ON n.oid = rel.relnamespace
		 JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = con.conkey[1]
		 WHERE con.contype = 'u' AND cardinality(con.conkey) = 1
		   AND n.nspname = $1 AND rel.relname = $2`, table.SchemaName, table.Name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	names := make(map[string]bool)
	for rows.Next() {
		var conName, colName string
		if err := rows.Scan(&conName, &colName); err != nil {
			return nil, err
		}
		names[conName] = true
		for _, col := range table.Columns {
			if col.Name == colName {
				col.Unique = true
				col.UniqueName = conName
			}
		}
	}

	return names, rows.Err()
}

func (p *PostgresProvider) introspectChecks(ctx context.Context, table *schema.Table) error {
	rows, err := p.conn.Query(ctx,
		`SELECT con.conname, pg_get_constraintdef(con.oid)
		 FROM pg_constraint con
		 JOIN pg_class rel ON rel.oid = con.conrelid
		 JOIN pg_namespace n ON n.oid = rel.relnamespace
		 WHERE con.contype = 'c' AND n.nspname = $1 AND rel.relname = $2
		 ORDER BY con.conname`, table.SchemaName, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var name, def string
		if err := rows.Scan(&name, &def); err != nil {
			return err
		}
		// pg_get_constraintdef returns e.g. CHECK ((total >= (0)::numeric))
		table.Checks = append(table.Checks, &schema.Check{
			Name: name,
			Expr: schema.NormalizeCheckExpr(def),
		})
	}

	return rows.Err()
}

func (p *PostgresProvider) introspectIndexes(ctx context.Context, table *schema.Table, skip map[string]bool) error {
	// Column names come from the catalog rather than from parsing pg_get_indexdef, so
	// names that need quoting (embedded quotes, commas, parentheses) come back exactly.
	// Expression columns have attnum 0 and come back as NULL.
	rows, err := p.conn.Query(ctx,
		`SELECT ic.relname, ix.indisunique, ix.indisprimary, pg_get_indexdef(ix.indexrelid),
		        ARRAY(SELECT a.attname
		              FROM unnest(ix.indkey::int2[]) WITH ORDINALITY AS k(attnum, ord)
		              LEFT JOIN pg_attribute a ON a.attrelid = ix.indrelid AND a.attnum = k.attnum
		              WHERE k.ord <= ix.indnkeyatts
		              ORDER BY k.ord)
		 FROM pg_index ix
		 JOIN pg_class ic ON ic.oid = ix.indexrelid
		 JOIN pg_class tc ON tc.oid = ix.indrelid
		 JOIN pg_namespace n ON n.oid = tc.relnamespace
		 WHERE n.nspname = $1 AND tc.relname = $2`, table.SchemaName, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			indexName, indexDef string
			unique, primary     bool
			columns             []*string
		)
		if err := rows.Scan(&indexName, &unique, &primary, &indexDef, &columns); err != nil {
			return err
		}

		// Skip primary key indexes and indexes that back a column-level UNIQUE constraint
		if primary || skip[indexName] {
			continue
		}

		idx := &schema.Index{Name: indexName, Unique: unique}
		for _, col := range columns {
			if col == nil {
				// Expression index: fall back to the column list in the definition.
				idx = parseIndexDef(indexName, indexDef)
				break
			}
			idx.Columns = append(idx.Columns, *col)
		}
		if idx != nil {
			table.Indexes = append(table.Indexes, idx)
		}
	}

	return rows.Err()
}

// parseIndexDef parses a CREATE INDEX statement to extract columns and uniqueness.
func parseIndexDef(name, def string) *schema.Index {
	idx := &schema.Index{Name: name}

	idx.Unique = strings.Contains(strings.ToUpper(def), "UNIQUE")

	// Extract columns from between parentheses
	start := strings.LastIndex(def, "(")
	end := strings.LastIndex(def, ")")
	if start == -1 || end == -1 || start >= end {
		return nil
	}

	colStr := def[start+1 : end]
	parts := strings.Split(colStr, ",")
	for _, part := range parts {
		col := strings.TrimSpace(part)
		col = strings.Trim(col, "\"") // remove quoting
		if col != "" {
			idx.Columns = append(idx.Columns, col)
		}
	}

	return idx
}

func (p *PostgresProvider) introspectForeignKeys(ctx context.Context, table *schema.Table) error {
	rows, err := p.conn.Query(ctx,
		`SELECT
		   tc.constraint_name,
		   kcu.column_name,
		   ccu.table_name AS ref_table,
		   ccu.column_name AS ref_column,
		   rc.delete_rule,
		   rc.update_rule
		 FROM information_schema.table_constraints tc
		 JOIN information_schema.key_column_usage kcu
		   ON tc.constraint_name = kcu.constraint_name
		   AND tc.table_schema = kcu.table_schema
		 JOIN information_schema.constraint_column_usage ccu
		   ON ccu.constraint_name = tc.constraint_name
		   AND ccu.table_schema = tc.table_schema
		 JOIN information_schema.referential_constraints rc
		   ON rc.constraint_name = tc.constraint_name
		   AND rc.constraint_schema = tc.table_schema
		 WHERE tc.constraint_type = 'FOREIGN KEY'
		   AND tc.table_schema = $1 AND tc.table_name = $2
		 ORDER BY tc.constraint_name, kcu.ordinal_position`,
		table.SchemaName, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	fkMap := make(map[string]*schema.ForeignKey)
	var fkOrder []string

	for rows.Next() {
		var name, colName, refTable, refColumn, deleteRule, updateRule string
		if err := rows.Scan(&name, &colName, &refTable, &refColumn, &deleteRule, &updateRule); err != nil {
			return err
		}

		fk, exists := fkMap[name]
		if !exists {
			fk = &schema.ForeignKey{
				Name:       name,
				References: refTable,
				OnDelete:   normalizeAction(deleteRule),
				OnUpdate:   normalizeAction(updateRule),
			}
			fkMap[name] = fk
			fkOrder = append(fkOrder, name)
		}

		// Avoid duplicate columns (can happen with multi-column FKs and the join)
		if !containsStr(fk.Columns, colName) {
			fk.Columns = append(fk.Columns, colName)
		}
		if !containsStr(fk.RefColumns, refColumn) {
			fk.RefColumns = append(fk.RefColumns, refColumn)
		}
	}

	for _, name := range fkOrder {
		table.ForeignKeys = append(table.ForeignKeys, fkMap[name])
	}

	return rows.Err()
}

func normalizeAction(action string) string {
	switch strings.ToUpper(action) {
	case "CASCADE":
		return "cascade"
	case "SET NULL":
		return "set null"
	case "SET DEFAULT":
		return "set default"
	case "RESTRICT":
		return "restrict"
	case "NO ACTION":
		return ""
	default:
		return ""
	}
}

func containsStr(slice []string, s string) bool {
	for _, v := range slice {
		if v == s {
			return true
		}
	}
	return false
}

// Ensure PostgresProvider uses pgx. This is a compile-time check.
var _ interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
} = (*pgx.Conn)(nil)
