package lang

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// ParseSQL parses SQL DDL statements and returns a Schema.
// Handles CREATE TABLE, CREATE INDEX, ALTER TABLE ADD CONSTRAINT (FK, CHECK).
func ParseSQL(sql string) (*schema.Schema, error) {
	result := &schema.Schema{}

	// Normalize whitespace
	sql = strings.ReplaceAll(sql, "\r\n", "\n")

	// Split into statements
	statements := splitStatements(sql)

	for _, stmt := range statements {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}

		upper := strings.ToUpper(stmt)

		switch {
		case strings.HasPrefix(upper, "CREATE TABLE"):
			table, err := parseCreateTable(stmt)
			if err != nil {
				return nil, err
			}
			result.Tables = append(result.Tables, table)

		case strings.HasPrefix(upper, "CREATE UNIQUE INDEX") || strings.HasPrefix(upper, "CREATE INDEX"):
			idx, tableName, err := parseCreateIndex(stmt)
			if err != nil {
				continue // skip unparseable indexes
			}
			// Find the table and add the index
			for _, t := range result.Tables {
				if strings.EqualFold(t.Name, tableName) {
					t.Indexes = append(t.Indexes, idx)
					break
				}
			}

		case strings.HasPrefix(upper, "CREATE TYPE") && strings.Contains(upper, "ENUM"):
			e, err := parseCreateEnum(stmt)
			if err != nil {
				continue
			}
			result.Enums = append(result.Enums, e)
		}
	}

	return result, nil
}

func splitStatements(sql string) []string {
	var stmts []string
	var current strings.Builder
	depth := 0

	for _, ch := range sql {
		switch ch {
		case '(':
			depth++
			current.WriteRune(ch)
		case ')':
			depth--
			current.WriteRune(ch)
		case ';':
			if depth == 0 {
				stmts = append(stmts, current.String())
				current.Reset()
			} else {
				current.WriteRune(ch)
			}
		default:
			current.WriteRune(ch)
		}
	}

	if s := strings.TrimSpace(current.String()); s != "" {
		stmts = append(stmts, s)
	}

	return stmts
}

func parseCreateTable(stmt string) (*schema.Table, error) {
	// Extract table name
	re := regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?["\x60]?(\w+)["\x60]?(?:\.["\x60]?(\w+)["\x60]?)?\s*\(`)
	match := re.FindStringSubmatch(stmt)
	if match == nil {
		return nil, fmt.Errorf("could not parse CREATE TABLE statement")
	}

	table := &schema.Table{
		SchemaName: "public",
	}

	if match[2] != "" {
		table.SchemaName = match[1]
		table.Name = match[2]
	} else {
		table.Name = match[1]
	}

	// Extract the content between outer parentheses
	start := strings.Index(stmt, "(")
	end := strings.LastIndex(stmt, ")")
	if start == -1 || end == -1 {
		return nil, fmt.Errorf("could not find column definitions in CREATE TABLE")
	}

	body := stmt[start+1 : end]
	parts := splitColumnDefs(body)

	for _, part := range parts {
		part = strings.TrimSpace(part)
		upper := strings.ToUpper(part)

		switch {
		case strings.HasPrefix(upper, "PRIMARY KEY"):
			cols := extractParenColumns(part)
			table.PrimaryKey = cols
		case strings.HasPrefix(upper, "CONSTRAINT") && strings.Contains(upper, "FOREIGN KEY"):
			fk := parseForeignKeyConstraint(part)
			if fk != nil {
				table.ForeignKeys = append(table.ForeignKeys, fk)
			}
		case strings.HasPrefix(upper, "CONSTRAINT") && strings.Contains(upper, "CHECK"):
			ck := parseCheckConstraint(part)
			if ck != nil {
				table.Checks = append(table.Checks, ck)
			}
		case strings.HasPrefix(upper, "UNIQUE"):
			// skip inline UNIQUE constraints for now
		default:
			col := parseColumnDef(part)
			if col != nil {
				table.Columns = append(table.Columns, col)
				if col.PrimaryKey {
					table.PrimaryKey = append(table.PrimaryKey, col.Name)
				}
			}
		}
	}

	return table, nil
}

func splitColumnDefs(body string) []string {
	var parts []string
	var current strings.Builder
	depth := 0

	for _, ch := range body {
		switch ch {
		case '(':
			depth++
			current.WriteRune(ch)
		case ')':
			depth--
			current.WriteRune(ch)
		case ',':
			if depth == 0 {
				parts = append(parts, current.String())
				current.Reset()
			} else {
				current.WriteRune(ch)
			}
		default:
			current.WriteRune(ch)
		}
	}

	if s := strings.TrimSpace(current.String()); s != "" {
		parts = append(parts, s)
	}

	return parts
}

func parseColumnDef(def string) *schema.Column {
	def = strings.TrimSpace(def)
	if def == "" {
		return nil
	}

	// Tokenize. respect quoted identifiers
	tokens := tokenize(def)
	if len(tokens) < 2 {
		return nil
	}

	col := &schema.Column{
		Name: unquote(tokens[0]),
	}

	// Parse type
	typeStr := tokens[1]
	// Handle parameterized types like VARCHAR(255)
	if len(tokens) > 2 && strings.HasPrefix(tokens[2], "(") {
		typeStr += tokens[2]
		tokens = append(tokens[:2], tokens[3:]...)
	}

	// Map SQL type to generic
	col.Type = sqlTypeToGeneric(typeStr)

	// Parse remaining tokens for constraints
	upper := strings.ToUpper(strings.Join(tokens[2:], " "))

	if strings.Contains(upper, "PRIMARY KEY") {
		col.PrimaryKey = true
		col.NotNull = true
	}
	if strings.Contains(upper, "NOT NULL") {
		col.NotNull = true
	}
	if strings.Contains(upper, "UNIQUE") {
		col.Unique = true
	}
	if strings.Contains(upper, "SERIAL") || strings.Contains(upper, "AUTO_INCREMENT") {
		col.Type = schema.ColumnType{Generic: "serial"}
	}

	// Extract DEFAULT
	if idx := strings.Index(upper, "DEFAULT "); idx != -1 {
		rest := strings.Join(tokens[2:], " ")
		defIdx := strings.Index(strings.ToUpper(rest), "DEFAULT ")
		if defIdx != -1 {
			defaultVal := strings.TrimSpace(rest[defIdx+8:])
			// Trim trailing constraints
			for _, kw := range []string{" NOT NULL", " NULL", " UNIQUE", " PRIMARY KEY", " CHECK", " REFERENCES"} {
				if i := strings.Index(strings.ToUpper(defaultVal), kw); i != -1 {
					defaultVal = strings.TrimSpace(defaultVal[:i])
				}
			}
			col.Default = &defaultVal
		}
	}

	return col
}

func sqlTypeToGeneric(sqlType string) schema.ColumnType {
	upper := strings.ToUpper(strings.TrimSpace(sqlType))

	// Handle parameterized types
	if idx := strings.Index(upper, "("); idx != -1 {
		baseName := upper[:idx]
		params := upper[idx+1 : len(upper)-1]
		generic := mapSQLTypeName(baseName)
		return schema.ColumnType{
			Generic:    generic,
			Parameters: parseParams(params),
		}
	}

	generic := mapSQLTypeName(upper)
	return schema.ColumnType{Generic: generic}
}

func mapSQLTypeName(name string) string {
	mapping := map[string]string{
		"INT":              "integer",
		"INTEGER":          "integer",
		"BIGINT":           "bigint",
		"SMALLINT":         "smallint",
		"SERIAL":           "serial",
		"BIGSERIAL":        "bigserial",
		"BOOLEAN":          "boolean",
		"BOOL":             "boolean",
		"TEXT":             "text",
		"VARCHAR":          "varchar",
		"CHARACTER VARYING": "varchar",
		"CHAR":             "char",
		"CHARACTER":        "char",
		"NUMERIC":          "numeric",
		"DECIMAL":          "numeric",
		"REAL":             "float",
		"FLOAT":            "float",
		"DOUBLE PRECISION": "double",
		"DOUBLE":           "double",
		"TIMESTAMP":        "timestamp",
		"TIMESTAMPTZ":      "timestamptz",
		"DATE":             "date",
		"TIME":             "time",
		"UUID":             "uuid",
		"JSON":             "json",
		"JSONB":            "jsonb",
		"BYTEA":            "bytea",
		"BLOB":             "blob",
		"TINYINT":          "boolean",
	}

	if g, ok := mapping[strings.ToUpper(name)]; ok {
		return g
	}
	return strings.ToLower(name)
}

func parseCreateIndex(stmt string) (*schema.Index, string, error) {
	re := regexp.MustCompile(`(?i)CREATE\s+(UNIQUE\s+)?INDEX\s+(?:IF\s+NOT\s+EXISTS\s+)?["\x60]?(\w+)["\x60]?\s+ON\s+["\x60]?(\w+)["\x60]?\s*\(([^)]+)\)`)
	match := re.FindStringSubmatch(stmt)
	if match == nil {
		return nil, "", fmt.Errorf("could not parse CREATE INDEX")
	}

	idx := &schema.Index{
		Name:   match[2],
		Unique: strings.TrimSpace(match[1]) != "",
	}

	cols := strings.Split(match[4], ",")
	for _, c := range cols {
		c = strings.TrimSpace(unquote(strings.TrimSpace(c)))
		if c != "" {
			idx.Columns = append(idx.Columns, c)
		}
	}

	return idx, match[3], nil
}

func parseCreateEnum(stmt string) (*schema.Enum, error) {
	re := regexp.MustCompile(`(?i)CREATE\s+TYPE\s+["\x60]?(\w+)["\x60]?\s+AS\s+ENUM\s*\(([^)]+)\)`)
	match := re.FindStringSubmatch(stmt)
	if match == nil {
		return nil, fmt.Errorf("could not parse CREATE TYPE ... AS ENUM")
	}

	e := &schema.Enum{
		Name:       match[1],
		SchemaName: "public",
	}

	vals := strings.Split(match[2], ",")
	for _, v := range vals {
		v = strings.TrimSpace(v)
		v = strings.Trim(v, "'\"")
		if v != "" {
			e.Values = append(e.Values, v)
		}
	}

	return e, nil
}

func parseForeignKeyConstraint(def string) *schema.ForeignKey {
	re := regexp.MustCompile(`(?i)CONSTRAINT\s+["\x60]?(\w+)["\x60]?\s+FOREIGN\s+KEY\s*\(([^)]+)\)\s+REFERENCES\s+["\x60]?(\w+)["\x60]?\s*\(([^)]+)\)`)
	match := re.FindStringSubmatch(def)
	if match == nil {
		return nil
	}

	fk := &schema.ForeignKey{
		Name:       match[1],
		Columns:    extractCols(match[2]),
		References: match[3],
		RefColumns: extractCols(match[4]),
	}

	upper := strings.ToUpper(def)
	if strings.Contains(upper, "ON DELETE CASCADE") {
		fk.OnDelete = "cascade"
	} else if strings.Contains(upper, "ON DELETE SET NULL") {
		fk.OnDelete = "set null"
	} else if strings.Contains(upper, "ON DELETE RESTRICT") {
		fk.OnDelete = "restrict"
	}

	if strings.Contains(upper, "ON UPDATE CASCADE") {
		fk.OnUpdate = "cascade"
	} else if strings.Contains(upper, "ON UPDATE SET NULL") {
		fk.OnUpdate = "set null"
	}

	return fk
}

func parseCheckConstraint(def string) *schema.Check {
	re := regexp.MustCompile(`(?i)CONSTRAINT\s+["\x60]?(\w+)["\x60]?\s+CHECK\s*\((.+)\)`)
	match := re.FindStringSubmatch(def)
	if match == nil {
		return nil
	}

	return &schema.Check{
		Name: match[1],
		Expr: strings.TrimSpace(match[2]),
	}
}

func extractCols(s string) []string {
	parts := strings.Split(s, ",")
	var cols []string
	for _, p := range parts {
		c := strings.TrimSpace(unquote(strings.TrimSpace(p)))
		if c != "" {
			cols = append(cols, c)
		}
	}
	return cols
}

func extractParenColumns(s string) []string {
	start := strings.Index(s, "(")
	end := strings.LastIndex(s, ")")
	if start == -1 || end == -1 {
		return nil
	}
	return extractCols(s[start+1 : end])
}

func tokenize(s string) []string {
	var tokens []string
	var current strings.Builder
	inQuote := false
	quoteChar := rune(0)
	inParen := 0

	for _, ch := range s {
		switch {
		case inQuote:
			current.WriteRune(ch)
			if ch == quoteChar {
				inQuote = false
			}
		case ch == '"' || ch == '`' || ch == '\'':
			inQuote = true
			quoteChar = ch
			current.WriteRune(ch)
		case ch == '(':
			inParen++
			current.WriteRune(ch)
		case ch == ')':
			inParen--
			current.WriteRune(ch)
		case ch == ' ' || ch == '\t' || ch == '\n':
			if inParen > 0 {
				current.WriteRune(ch)
			} else if current.Len() > 0 {
				tokens = append(tokens, current.String())
				current.Reset()
			}
		default:
			current.WriteRune(ch)
		}
	}

	if current.Len() > 0 {
		tokens = append(tokens, current.String())
	}

	return tokens
}

func unquote(s string) string {
	s = strings.Trim(s, "\"")
	s = strings.Trim(s, "`")
	return s
}
