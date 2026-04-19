package mysql

import (
	"database/sql"
	"fmt"

	"github.com/abradb/cadabra/schema"
)

// introspectTables reads all tables for the connected database.
func (p *MySQLProvider) introspectTables(db *sql.DB, database string) ([]*schema.Table, error) {
	rows, err := db.Query(
		`SELECT TABLE_NAME FROM information_schema.TABLES
		 WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'BASE TABLE'
		 ORDER BY TABLE_NAME`, database)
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
			SchemaName: database,
		})
	}

	for _, table := range tables {
		if err := p.introspectColumns(db, database, table); err != nil {
			return nil, fmt.Errorf("columns for %s: %w", table.Name, err)
		}
		if err := p.introspectIndexes(db, database, table); err != nil {
			return nil, fmt.Errorf("indexes for %s: %w", table.Name, err)
		}
		if err := p.introspectForeignKeys(db, database, table); err != nil {
			return nil, fmt.Errorf("foreign keys for %s: %w", table.Name, err)
		}
	}

	return tables, nil
}

func (p *MySQLProvider) introspectColumns(db *sql.DB, database string, table *schema.Table) error {
	rows, err := db.Query(
		`SELECT COLUMN_NAME, DATA_TYPE, CHARACTER_MAXIMUM_LENGTH,
		        NUMERIC_PRECISION, NUMERIC_SCALE, IS_NULLABLE,
		        COLUMN_DEFAULT, EXTRA, COLUMN_KEY
		 FROM information_schema.COLUMNS
		 WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
		 ORDER BY ORDINAL_POSITION`, database, table.Name)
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
			extra      string
			columnKey  string
		)

		if err := rows.Scan(&colName, &dataType, &charMaxLen, &numPrec, &numScale,
			&isNullable, &colDefault, &extra, &columnKey); err != nil {
			return err
		}

		col := &schema.Column{
			Name:    colName,
			NotNull: isNullable == "NO",
			Default: colDefault,
		}

		// Detect auto_increment -> serial
		if extra == "auto_increment" {
			if dataType == "bigint" {
				col.Type = schema.ColumnType{Generic: "bigserial"}
			} else {
				col.Type = schema.ColumnType{Generic: "serial"}
			}
			col.Default = nil
		} else {
			col.Type = ReverseMapType(dataType, charMaxLen, numPrec, numScale)
		}

		// Primary key
		if columnKey == "PRI" {
			col.PrimaryKey = true
			table.PrimaryKey = append(table.PrimaryKey, colName)
		}
		if columnKey == "UNI" {
			col.Unique = true
		}

		table.Columns = append(table.Columns, col)
	}

	return rows.Err()
}

func (p *MySQLProvider) introspectIndexes(db *sql.DB, database string, table *schema.Table) error {
	rows, err := db.Query(
		`SELECT INDEX_NAME, COLUMN_NAME, NON_UNIQUE
		 FROM information_schema.STATISTICS
		 WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
		 ORDER BY INDEX_NAME, SEQ_IN_INDEX`, database, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	idxMap := make(map[string]*schema.Index)
	var idxOrder []string

	for rows.Next() {
		var indexName, colName string
		var nonUnique int

		if err := rows.Scan(&indexName, &colName, &nonUnique); err != nil {
			return err
		}

		// Skip PRIMARY key index
		if indexName == "PRIMARY" {
			continue
		}

		idx, exists := idxMap[indexName]
		if !exists {
			idx = &schema.Index{
				Name:   indexName,
				Unique: nonUnique == 0,
			}
			idxMap[indexName] = idx
			idxOrder = append(idxOrder, indexName)
		}
		idx.Columns = append(idx.Columns, colName)
	}

	for _, name := range idxOrder {
		table.Indexes = append(table.Indexes, idxMap[name])
	}

	return rows.Err()
}

func (p *MySQLProvider) introspectForeignKeys(db *sql.DB, database string, table *schema.Table) error {
	rows, err := db.Query(
		`SELECT kcu.CONSTRAINT_NAME, kcu.COLUMN_NAME,
		        kcu.REFERENCED_TABLE_NAME, kcu.REFERENCED_COLUMN_NAME,
		        rc.DELETE_RULE, rc.UPDATE_RULE
		 FROM information_schema.KEY_COLUMN_USAGE kcu
		 JOIN information_schema.REFERENTIAL_CONSTRAINTS rc
		   ON kcu.CONSTRAINT_NAME = rc.CONSTRAINT_NAME
		   AND kcu.TABLE_SCHEMA = rc.CONSTRAINT_SCHEMA
		 WHERE kcu.TABLE_SCHEMA = ?
		   AND kcu.TABLE_NAME = ?
		   AND kcu.REFERENCED_TABLE_NAME IS NOT NULL
		 ORDER BY kcu.CONSTRAINT_NAME, kcu.ORDINAL_POSITION`,
		database, table.Name)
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

		fk.Columns = append(fk.Columns, colName)
		fk.RefColumns = append(fk.RefColumns, refColumn)
	}

	for _, name := range fkOrder {
		table.ForeignKeys = append(table.ForeignKeys, fkMap[name])
	}

	return rows.Err()
}

func normalizeAction(action string) string {
	switch action {
	case "CASCADE":
		return "cascade"
	case "SET NULL":
		return "set null"
	case "RESTRICT":
		return "restrict"
	case "NO ACTION":
		return ""
	default:
		return ""
	}
}
