package mysql

import (
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// introspectTables reads all tables in database, labelling them with schemaLabel.
func (p *MySQLProvider) introspectTables(db *sql.DB, database, schemaLabel string, warnings *[]string) ([]*schema.Table, error) {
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
			SchemaName: schemaLabel,
		})
	}

	for _, table := range tables {
		if err := p.introspectColumns(db, database, table); err != nil {
			return nil, fmt.Errorf("columns for %s: %w", table.Name, err)
		}
		// Foreign keys first: introspectIndexes skips the indexes MySQL creates for them.
		if err := p.introspectForeignKeys(db, database, table); err != nil {
			return nil, fmt.Errorf("foreign keys for %s: %w", table.Name, err)
		}
		if err := p.introspectIndexes(db, database, table, warnings); err != nil {
			return nil, fmt.Errorf("indexes for %s: %w", table.Name, err)
		}
		if err := p.introspectChecks(db, database, table); err != nil {
			return nil, fmt.Errorf("check constraints for %s: %w", table.Name, err)
		}
	}

	return tables, nil
}

func (p *MySQLProvider) introspectColumns(db *sql.DB, database string, table *schema.Table) error {
	rows, err := db.Query(
		`SELECT COLUMN_NAME, DATA_TYPE, COLUMN_TYPE, IS_NULLABLE,
		        COLUMN_DEFAULT, EXTRA, COLUMN_COMMENT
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
			columnType string
			isNullable string
			colDefault *string
			extra      string
			comment    string
		)

		if err := rows.Scan(&colName, &dataType, &columnType,
			&isNullable, &colDefault, &extra, &comment); err != nil {
			return err
		}

		col := &schema.Column{
			Name:    colName,
			NotNull: isNullable == "NO",
			Default: mysqlDefault(colDefault, dataType, extra),
		}
		if comment != "" {
			col.Comment = &comment
		}

		// AUTO_INCREMENT on int and bigint is serial and bigserial. On any other type
		// (e.g. bigint unsigned) it is written as generated = "by_default".
		if strings.Contains(extra, "auto_increment") {
			switch strings.ToLower(columnType) {
			case "int":
				col.Type = schema.ColumnType{Generic: "serial"}
			case "bigint":
				col.Type = schema.ColumnType{Generic: "bigserial"}
			default:
				col.Type = ReverseMapType(columnType)
				byDefault := "by_default"
				col.Generated = &byDefault
			}
			col.Default = nil
		} else {
			col.Type = ReverseMapType(columnType)
		}

		// MySQL stores boolean defaults as 1 and 0. Write them as true and false, which
		// both databases accept.
		if col.Default != nil && col.Type.Generic == "boolean" {
			switch *col.Default {
			case "1":
				t := "true"
				col.Default = &t
			case "0":
				f := "false"
				col.Default = &f
			}
		}

		// The primary key is read in key order by introspectIndexes.
		table.Columns = append(table.Columns, col)
	}

	return rows.Err()
}

func (p *MySQLProvider) introspectIndexes(db *sql.DB, database string, table *schema.Table, warnings *[]string) error {
	rows, err := db.Query(
		`SELECT INDEX_NAME, COLUMN_NAME, NON_UNIQUE, INDEX_TYPE, SUB_PART, COLLATION
		 FROM information_schema.STATISTICS
		 WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
		 ORDER BY INDEX_NAME, SEQ_IN_INDEX`, database, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	idxMap := make(map[string]*schema.Index)
	skipped := make(map[string]string)
	var idxOrder []string

	for rows.Next() {
		var (
			indexName, indexType string
			colName, collation   sql.NullString
			subPart              sql.NullInt64
			nonUnique            int
		)
		if err := rows.Scan(&indexName, &colName, &nonUnique, &indexType, &subPart, &collation); err != nil {
			return err
		}

		// The PRIMARY index is the primary key, in key order.
		if indexName == "PRIMARY" {
			table.PrimaryKey = append(table.PrimaryKey, colName.String)
			if col := findColumn(table, colName.String); col != nil {
				col.PrimaryKey = true
			}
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
		idx.Columns = append(idx.Columns, colName.String)

		// Index features an index block can't declare.
		switch {
		case !colName.Valid:
			skipped[indexName] = "it indexes an expression"
		case indexType != "BTREE":
			skipped[indexName] = fmt.Sprintf("it is a %s index", indexType)
		case subPart.Valid:
			skipped[indexName] = fmt.Sprintf("it indexes a prefix of column %q", colName.String)
		case collation.String == "D":
			skipped[indexName] = "it has DESC columns"
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, name := range idxOrder {
		idx := idxMap[name]
		// Left alone: inspect leaves it out, and plan never drops or recreates it.
		if reason, ok := skipped[name]; ok {
			if table.SkippedIndexes == nil {
				table.SkippedIndexes = map[string]string{}
			}
			table.SkippedIndexes[name] = reason
			*warnings = append(*warnings, fmt.Sprintf(
				"index %q on table %q is left out because %s, which cadabra can't declare. cadabra will not change or drop it",
				name, table.Name, reason))
			continue
		}
		// A column declared UNIQUE gets a single-column unique index named after the
		// column. Report that as the column's `unique`, not as a separate index.
		if col := findColumn(table, name); col != nil && idx.Unique && len(idx.Columns) == 1 && idx.Columns[0] == name {
			col.Unique = true
			col.UniqueName = idx.Name
			continue
		}
		// MySQL requires an index on foreign key columns and, when none exists, creates
		// one named after the constraint. It isn't declared, so don't report it.
		if isForeignKeyIndex(table, idx) {
			continue
		}
		table.Indexes = append(table.Indexes, idx)
	}

	return nil
}

func (p *MySQLProvider) introspectForeignKeys(db *sql.DB, database string, table *schema.Table) error {
	rows, err := db.Query(
		`SELECT kcu.CONSTRAINT_NAME, kcu.COLUMN_NAME,
		        kcu.REFERENCED_TABLE_SCHEMA, kcu.REFERENCED_TABLE_NAME, kcu.REFERENCED_COLUMN_NAME,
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
		var name, colName, refSchema, refTable, refColumn, deleteRule, updateRule string
		if err := rows.Scan(&name, &colName, &refSchema, &refTable, &refColumn, &deleteRule, &updateRule); err != nil {
			return err
		}

		fk, exists := fkMap[name]
		if !exists {
			fk = &schema.ForeignKey{
				Name:       name,
				References: refTable,
				RefSchema:  refSchema,
				OnDelete:   normalizeAction(deleteRule),
				OnUpdate:   normalizeAction(updateRule),
			}
			if refSchema == database {
				fk.RefSchema = "" // the same database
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

func (p *MySQLProvider) introspectChecks(db *sql.DB, database string, table *schema.Table) error {
	rows, err := db.Query(
		`SELECT tc.CONSTRAINT_NAME, cc.CHECK_CLAUSE
		 FROM information_schema.TABLE_CONSTRAINTS tc
		 JOIN information_schema.CHECK_CONSTRAINTS cc
		   ON cc.CONSTRAINT_SCHEMA = tc.CONSTRAINT_SCHEMA
		   AND cc.CONSTRAINT_NAME = tc.CONSTRAINT_NAME
		 WHERE tc.TABLE_SCHEMA = ? AND tc.TABLE_NAME = ? AND tc.CONSTRAINT_TYPE = 'CHECK'
		 ORDER BY tc.CONSTRAINT_NAME`, database, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var name, clause string
		if err := rows.Scan(&name, &clause); err != nil {
			return err
		}
		table.Checks = append(table.Checks, &schema.Check{
			Name: name,
			Expr: schema.NormalizeCheckExpr(cleanCheckClause(clause)),
		})
	}

	return rows.Err()
}

// charsetIntroducerRe matches charset introducers MySQL adds to string literals, e.g. _utf8mb4'x'.
var charsetIntroducerRe = regexp.MustCompile(`_[a-z0-9]+'`)

// cleanCheckClause turns MySQL's rendering of a check clause back into plain SQL:
// it removes identifier backticks, unescapes quotes and drops charset introducers
// such as _utf8mb4.
func cleanCheckClause(clause string) string {
	s := strings.ReplaceAll(clause, "`", "")
	s = strings.ReplaceAll(s, `\'`, "'")
	return charsetIntroducerRe.ReplaceAllString(s, "'")
}

// mysqlDefault converts information_schema's COLUMN_DEFAULT to SQL. MySQL returns
// literal defaults unquoted (active, not 'active'). Expression defaults are marked
// DEFAULT_GENERATED in EXTRA and returned as-is.
func mysqlDefault(def *string, dataType, extra string) *string {
	if def == nil {
		return nil
	}
	var out string
	switch {
	case strings.Contains(extra, "DEFAULT_GENERATED"):
		out = schema.NormalizeDefault(*def)
	case isNumericType(dataType):
		out = *def
	default:
		out = quoteString(*def)
	}
	return &out
}

func isNumericType(dataType string) bool {
	switch strings.ToLower(dataType) {
	case "tinyint", "smallint", "mediumint", "int", "integer", "bigint",
		"decimal", "numeric", "float", "double", "real", "bit":
		return true
	}
	return false
}

func findColumn(table *schema.Table, name string) *schema.Column {
	for _, col := range table.Columns {
		if col.Name == name {
			return col
		}
	}
	return nil
}

func isForeignKeyIndex(table *schema.Table, idx *schema.Index) bool {
	for _, fk := range table.ForeignKeys {
		if fk.Name == idx.Name && !idx.Unique && slices.Equal(fk.Columns, idx.Columns) {
			return true
		}
	}
	return false
}
