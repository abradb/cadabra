package mysql

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// introspectTables reads all tables in database, labelling them with schemaLabel.
func (p *MySQLProvider) introspectTables(db *sql.DB, database, schemaLabel string, warnings *[]string) ([]*schema.Table, error) {
	var dbCollation sql.NullString
	if err := db.QueryRow(`SELECT DEFAULT_COLLATION_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = ?`,
		database).Scan(&dbCollation); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("reading the database's collation: %w", err)
	}

	rows, err := db.Query(
		`SELECT TABLE_NAME, TABLE_COLLATION FROM information_schema.TABLES
		 WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'BASE TABLE'
		 ORDER BY TABLE_NAME`, database)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tables []*schema.Table
	for rows.Next() {
		var name string
		var collation sql.NullString
		if err := rows.Scan(&name, &collation); err != nil {
			return nil, err
		}
		table := &schema.Table{
			Name:                  name,
			SchemaName:            schemaLabel,
			IntrospectedCollation: collation.String,
		}
		// Written when it isn't the database's default, so that applying the output to
		// an empty database gives the table the same one.
		if collation.Valid && !strings.EqualFold(collation.String, dbCollation.String) {
			table.Collation = collation.String
		}
		tables = append(tables, table)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, table := range tables {
		// A column's collation is written when it isn't its table's default, which the
		// column gets when it declares none.
		tableCollation := table.IntrospectedCollation
		if tableCollation == "" {
			tableCollation = dbCollation.String
		}
		if err := p.introspectColumns(db, database, tableCollation, table); err != nil {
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

// onUpdateExtraRe finds ON UPDATE CURRENT_TIMESTAMP in information_schema's EXTRA.
var onUpdateExtraRe = regexp.MustCompile(`(?i)\bon update (current_timestamp(?:\(\d\))?)`)

// introspectColumns reads table's columns. tableCollation is the table's default
// collation: a column's collation is written when it differs, so that applying the
// output to an empty database gives the column the same one.
func (p *MySQLProvider) introspectColumns(db *sql.DB, database, tableCollation string, table *schema.Table) error {
	rows, err := db.Query(
		`SELECT COLUMN_NAME, DATA_TYPE, COLUMN_TYPE, IS_NULLABLE,
		        COLUMN_DEFAULT, EXTRA, COLUMN_COMMENT, GENERATION_EXPRESSION, COLLATION_NAME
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
			generation sql.NullString
			collation  sql.NullString
		)

		if err := rows.Scan(&colName, &dataType, &columnType,
			&isNullable, &colDefault, &extra, &comment, &generation, &collation); err != nil {
			return err
		}

		col := &schema.Column{
			Name:    colName,
			NotNull: isNullable == "NO",
			Default: mysqlDefault(colDefault, dataType, extra, p.noBackslashEscapes),
		}
		if comment != "" {
			col.Comment = &comment
		}

		if m := onUpdateExtraRe.FindStringSubmatch(extra); m != nil {
			if v, ok := schema.NormalizeOnUpdate(m[1]); ok {
				col.OnUpdate = &v
			}
		}
		if collation.Valid {
			col.IntrospectedCollation = collation.String
			if !strings.EqualFold(collation.String, tableCollation) {
				col.Collation = collation.String
			}
		}

		// A computed column: EXTRA says VIRTUAL GENERATED or STORED GENERATED, and the
		// expression is escaped like a check clause.
		if strings.Contains(extra, "VIRTUAL GENERATED") || strings.Contains(extra, "STORED GENERATED") {
			expr := p.expression(generation.String)
			col.Computed = &expr
			col.Stored = strings.Contains(extra, "STORED GENERATED")
			col.Default = nil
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
				fk.RefSchema = "" // the same database as the table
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
			Expr: p.expression(clause),
		})
	}

	return rows.Err()
}

// expression returns a check clause or computed column expression as introspection
// reports it (see cleanCheckClause). With NO_BACKSLASH_ESCAPES its string literals are
// written as the connection reads them (see rawLiterals).
func (p *MySQLProvider) expression(clause string) string {
	expr := schema.NormalizeCheckExprIn(schema.DialectMySQL, cleanCheckClause(clause, p.reserved))
	if p.noBackslashEscapes {
		expr = rawLiterals(expr)
	}
	return expr
}

// rawLiterals rewrites the backslash escapes in an expression's string literals as the
// characters they stand for, for a connection with NO_BACKSLASH_ESCAPES, where a
// backslash is a backslash: 'a\\b' becomes 'a\b' and 'x\ny' has a newline. A quote
// stays doubled. \% and \_ keep their backslash, as MySQL does.
func rawLiterals(expr string) string {
	var b strings.Builder
	for i := 0; i < len(expr); {
		c := expr[i]
		switch c {
		case '`':
			end := i + 1
			for end < len(expr) && expr[end] != '`' {
				end++
			}
			end = min(end+1, len(expr))
			b.WriteString(expr[i:end])
			i = end
		case '\'':
			b.WriteByte(c)
			i++
			for i < len(expr) {
				ch := expr[i]
				if ch == '\'' {
					if i+1 < len(expr) && expr[i+1] == '\'' {
						b.WriteString("''")
						i += 2
						continue
					}
					b.WriteByte(ch)
					i++
					break
				}
				if ch == '\\' && i+1 < len(expr) {
					b.WriteString(unescapeMySQL(expr[i+1]))
					i += 2
					continue
				}
				b.WriteByte(ch)
				i++
			}
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// unescapeMySQL returns what a backslash followed by c stands for in a MySQL string.
func unescapeMySQL(c byte) string {
	switch c {
	case '0':
		return "\x00"
	case 'b':
		return "\b"
	case 'n':
		return "\n"
	case 'r':
		return "\r"
	case 't':
		return "\t"
	case 'Z':
		return "\x1a"
	case '\'':
		return "''"
	case '%', '_':
		return "\\" + string(c)
	}
	return string(c)
}

// cleanCheckClause turns MySQL's rendering of a check clause (information_schema's
// CHECK_CLAUSE) back into the SQL it stands for:
//
//   - CHECK_CLAUSE escapes the expression once more: every ' is written \' and every \
//     is written \\. That is undone first.
//   - Charset introducers before string literals, such as _utf8mb4'x', are dropped.
//   - A quote inside a literal, which MySQL writes as \', is written as two quotes, as
//     in standard SQL. Other backslash escapes are kept.
//   - Backticks are removed from a name only when it doesn't need them: a plain name that
//     is not a reserved word. `order` and `my col` keep theirs, so the expression stays
//     valid SQL.
//
// reserved reports whether a name is a reserved word; nil means unknown, and then every
// name keeps its backticks.
func cleanCheckClause(clause string, reserved map[string]bool) string {
	s := unescapeClause(clause)
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\'':
			end := literalEnd(s, i)
			b.WriteString(standardQuotes(s[i:end]))
			i = end
		case c == '`':
			end := i + 1
			for end < len(s) {
				if s[end] == '`' {
					if end+1 < len(s) && s[end+1] == '`' {
						end += 2
						continue
					}
					break
				}
				end++
			}
			name := s[i+1 : min(end, len(s))]
			if reserved != nil && plainNameRe.MatchString(name) && !reserved[strings.ToUpper(name)] {
				b.WriteString(name)
			} else {
				b.WriteString(s[i:min(end+1, len(s))])
			}
			i = end + 1
		case c == '_' && (i == 0 || !isNameChar(s[i-1])):
			// A charset introducer: _ and a charset name directly before a literal.
			j := i + 1
			for j < len(s) && isNameChar(s[j]) {
				j++
			}
			if j > i+1 && j < len(s) && s[j] == '\'' {
				i = j
				continue
			}
			b.WriteString(s[i:j])
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// plainNameRe matches names that are valid SQL without backticks, unless reserved.
var plainNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]*$`)

func isNameChar(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// unescapeClause undoes the escaping CHECK_CLAUSE adds: \' is ' and \\ is \.
func unescapeClause(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '\'' || s[i+1] == '\\') {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// literalEnd returns the index just past the string literal starting at s[start],
// allowing for doubled quotes and backslash escapes inside it.
func literalEnd(s string, start int) int {
	for i := start + 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\'':
			if i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(s)
}

// standardQuotes rewrites a MySQL string literal's \' escapes as doubled quotes.
func standardQuotes(lit string) string {
	if !strings.Contains(lit, `\'`) {
		return lit
	}
	var b strings.Builder
	for i := 0; i < len(lit); i++ {
		if lit[i] == '\\' && i+1 < len(lit) {
			if lit[i+1] == '\'' {
				b.WriteString("''")
			} else {
				b.WriteByte(lit[i])
				b.WriteByte(lit[i+1])
			}
			i++
			continue
		}
		b.WriteByte(lit[i])
	}
	return b.String()
}

// reservedWords returns MySQL's reserved words, upper-cased, or nil if the server
// doesn't list them.
func reservedWords(db *sql.DB) map[string]bool {
	rows, err := db.Query(`SELECT WORD FROM information_schema.KEYWORDS WHERE RESERVED = 1`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	words := map[string]bool{}
	for rows.Next() {
		var w string
		if err := rows.Scan(&w); err != nil {
			return nil
		}
		words[strings.ToUpper(w)] = true
	}
	if rows.Err() != nil || len(words) == 0 {
		return nil
	}
	return words
}

// mysqlDefault converts information_schema's COLUMN_DEFAULT to SQL. MySQL returns
// literal defaults unquoted (active, not 'active'). Expression defaults are marked
// DEFAULT_GENERATED in EXTRA and returned as-is. With noBackslashEscapes (sql_mode
// NO_BACKSLASH_ESCAPES), a backslash in a literal is written as one, as the connection
// reads it.
func mysqlDefault(def *string, dataType, extra string, noBackslashEscapes bool) *string {
	if def == nil {
		return nil
	}
	var out string
	switch {
	case strings.Contains(extra, "DEFAULT_GENERATED"):
		out = schema.NormalizeDefaultIn(schema.DialectMySQL, *def)
		if noBackslashEscapes {
			out = rawLiterals(out)
		}
	case isNumericType(dataType):
		out = *def
	case noBackslashEscapes:
		out = "'" + strings.ReplaceAll(*def, "'", "''") + "'"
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

// ColumnViews returns the views that use a column. information_schema has the tables a
// view uses (VIEW_TABLE_USAGE) but not the columns, so a view counts when its
// definition, in which MySQL quotes every name, has the column's quoted name. A view
// whose definition the user can't read counts too.
func (p *MySQLProvider) ColumnViews(schemaName, table, column string) ([]string, error) {
	return p.dependentViews(schemaName, table, column)
}

// TableViews returns the views that use a table (VIEW_TABLE_USAGE).
func (p *MySQLProvider) TableViews(schemaName, table string) ([]string, error) {
	return p.dependentViews(schemaName, table, "")
}

// dependentViews returns the views that use a column of a table, or with column "",
// the table.
func (p *MySQLProvider) dependentViews(schemaName, table, column string) ([]string, error) {
	database := schemaName
	if database == "" || database == "public" {
		database = p.database
	}
	rows, err := p.db.Query(
		`SELECT u.VIEW_SCHEMA, u.VIEW_NAME, COALESCE(v.VIEW_DEFINITION, '')
		 FROM information_schema.VIEW_TABLE_USAGE u
		 LEFT JOIN information_schema.VIEWS v ON v.TABLE_SCHEMA = u.VIEW_SCHEMA AND v.TABLE_NAME = u.VIEW_NAME
		 WHERE u.TABLE_SCHEMA = ? AND u.TABLE_NAME = ?
		 ORDER BY u.VIEW_SCHEMA, u.VIEW_NAME`, database, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var views []string
	quoted := strings.ToLower(backtick(column)) // names are case-insensitive
	for rows.Next() {
		var viewSchema, view, definition string
		if err := rows.Scan(&viewSchema, &view, &definition); err != nil {
			return nil, err
		}
		if column != "" && definition != "" && !strings.Contains(strings.ToLower(definition), quoted) {
			continue
		}
		if viewSchema != database {
			view = viewSchema + "." + view
		}
		views = append(views, view)
	}
	return views, rows.Err()
}

// ViewsBlockColumnChanges is false: MySQL drops a table or column a view uses, and the
// view fails when it is read until a table or column of that name exists again.
func (p *MySQLProvider) ViewsBlockColumnChanges() bool { return false }

// introspectViews reads the views of database, labelling them with schemaLabel. A
// view's query is written as cleanViewDefinition makes it.
func (p *MySQLProvider) introspectViews(db *sql.DB, database, schemaLabel string, warnings *[]string) ([]*schema.View, error) {
	rows, err := db.Query(
		`SELECT TABLE_NAME, COALESCE(VIEW_DEFINITION, ''), CHECK_OPTION, SECURITY_TYPE, DEFINER
		 FROM information_schema.VIEWS
		 WHERE TABLE_SCHEMA = ?
		 ORDER BY TABLE_NAME`, database)
	if err != nil {
		return nil, err
	}
	var views []*schema.View
	raw := map[*schema.View]string{} // each view's query as MySQL reports it
	for rows.Next() {
		var name, def, checkOption, security, definer string
		if err := rows.Scan(&name, &def, &checkOption, &security, &definer); err != nil {
			rows.Close()
			return nil, err
		}
		v := &schema.View{Name: name, SchemaName: schemaLabel, SQLSecurity: strings.ToLower(security), Definer: definer}
		switch {
		case def == "":
			*warnings = append(*warnings, fmt.Sprintf("the query of view %q can't be read (it needs the SHOW VIEW "+
				"privilege), so it is written empty", v.Label()))
		default:
			v.Definition = p.viewDefinition(def)
		}
		raw[v] = def
		if checkOption != "NONE" {
			*warnings = append(*warnings, fmt.Sprintf("view %q has WITH %s CHECK OPTION, which cadabra can't declare, so "+
				"it is left out. A plan that replaces the view drops it", v.Label(), checkOption))
		}
		views = append(views, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// MySQL writes every column of a view's query with an alias (AS `x`). A view created
	// with a column list, CREATE VIEW v (a, b) AS ..., keeps the query's aliases, so a
	// column without one was renamed by a list, which cadabra can't declare.
	for _, v := range views {
		cols, err := db.Query(`SELECT COLUMN_NAME FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
			ORDER BY ORDINAL_POSITION`, database, v.Name)
		if err != nil {
			return nil, err
		}
		renamed := false
		for cols.Next() {
			var name string
			if err := cols.Scan(&name); err != nil {
				cols.Close()
				return nil, err
			}
			if raw[v] != "" && !strings.Contains(raw[v], " AS "+backtick(name)) {
				renamed = true
			}
		}
		cols.Close()
		if err := cols.Err(); err != nil {
			return nil, err
		}
		if renamed {
			*warnings = append(*warnings, fmt.Sprintf("view %q names its columns with a column list, which cadabra can't "+
				"declare, so it is written without it and its columns get the names its query gives them. "+
				"Name them in the query instead (AS name)", v.Label()))
		}
	}

	// The tables and views each view uses. MySQL records no columns.
	for _, v := range views {
		uses, err := db.Query(`SELECT TABLE_SCHEMA, TABLE_NAME FROM information_schema.VIEW_TABLE_USAGE
			WHERE VIEW_SCHEMA = ? AND VIEW_NAME = ? ORDER BY TABLE_SCHEMA, TABLE_NAME`, database, v.Name)
		if err != nil {
			return nil, err
		}
		v.Uses = []schema.ViewDependency{}
		for uses.Next() {
			var dep schema.ViewDependency
			if err := uses.Scan(&dep.SchemaName, &dep.Name); err != nil {
				uses.Close()
				return nil, err
			}
			if dep.SchemaName == p.database {
				dep.SchemaName = "public"
			}
			v.Uses = append(v.Uses, dep)
		}
		uses.Close()
		if err := uses.Err(); err != nil {
			return nil, err
		}
	}
	return views, nil
}

// viewDefinition returns a view's query (information_schema's VIEW_DEFINITION) as
// introspection reports it (see cleanViewDefinition). With NO_BACKSLASH_ESCAPES its
// string literals are written as the connection reads them (see rawLiterals).
func (p *MySQLProvider) viewDefinition(def string) string {
	def = cleanViewDefinition(def, p.database, p.reserved)
	if p.noBackslashEscapes {
		def = rawLiterals(def)
	}
	return schema.CleanViewDefinition(schema.DialectMySQL, def)
}

// cleanViewDefinition turns MySQL's rendering of a view's query back into SQL that
// reads like what was declared, and that is the same on another database:
//
//   - MySQL qualifies every table and column with its database. The qualifier naming
//     the database of the db block (database) is removed: an unqualified name in a
//     view's query is read in that database, so the query means the same, and applying
//     it to a database of another name gives the same query.
//   - Backticks are removed from a name that doesn't need them, as in cleanCheckClause.
//   - Charset introducers before string literals, such as _utf8mb4'x', are dropped.
//   - A quote inside a literal, which MySQL writes as \', is written as two quotes.
func cleanViewDefinition(def, database string, reserved map[string]bool) string {
	var b strings.Builder
	for i := 0; i < len(def); {
		c := def[i]
		switch {
		case c == '\'':
			end := literalEnd(def, i)
			b.WriteString(standardQuotes(def[i:end]))
			i = end
		case c == '`':
			end := i + 1
			for end < len(def) {
				if def[end] == '`' {
					if end+1 < len(def) && def[end+1] == '`' {
						end += 2
						continue
					}
					break
				}
				end++
			}
			raw := def[i+1 : min(end, len(def))]
			name := strings.ReplaceAll(raw, "``", "`")
			next := min(end+1, len(def))
			qualifier := next < len(def) && def[next] == '.' && (i == 0 || def[i-1] != '.')
			switch {
			case qualifier && database != "" && name == database:
				i = next + 1 // the name and its dot
				continue
			case reserved != nil && plainNameRe.MatchString(name) && !reserved[strings.ToUpper(name)]:
				b.WriteString(name)
			default:
				b.WriteString(def[i:next])
			}
			i = next
		case c == '_' && (i == 0 || !isNameChar(def[i-1])):
			j := i + 1
			for j < len(def) && isNameChar(def[j]) {
				j++
			}
			if j > i+1 && j < len(def) && def[j] == '\'' {
				i = j
				continue
			}
			b.WriteString(def[i:j])
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}
