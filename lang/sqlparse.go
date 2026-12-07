package lang

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// ParseSQL converts SQL DDL, such as the output of pg_dump --schema-only or mysqldump
// --no-data, into a Schema. It reads CREATE TABLE, CREATE INDEX, CREATE TYPE ... AS ENUM,
// CREATE VIEW, CREATE MATERIALIZED VIEW, CREATE FUNCTION, CREATE PROCEDURE, CREATE
// TRIGGER (as pg_dump and mysqldump write them, mysqldump's inside DELIMITER lines and
// versioned comments), COMMENT ON COLUMN, and the ALTER TABLE forms pg_dump writes: ADD
// CONSTRAINT (primary key, unique, foreign key, check), ADD COLUMN, and ALTER COLUMN ...
// SET DEFAULT, SET NOT NULL and ADD GENERATED ... AS IDENTITY. A column whose default is
// nextval of a sequence it owns becomes serial or bigserial, and the sequence is left
// out. Other sequences are read with CREATE SEQUENCE and ALTER SEQUENCE ... OWNED BY.
// Types without a generic equivalent are kept as native types. Anything else is
// skipped, and Warnings lists what was left out that a schema may need, such as
// constraint triggers and indexes on expressions.
func ParseSQL(sql string) (*schema.Schema, error) {
	c := &sqlConverter{
		s:      &schema.Schema{},
		mysql:  looksLikeMySQL(sql),
		tables: map[string]*schema.Table{},
		enums:  map[string]*schema.Enum{},

		sequences: map[string]*schema.Sequence{},
		serialSeq: map[string]bool{},
	}
	stmts := lexStatements(strings.ReplaceAll(sql, "\r\n", "\n"), c.mysql)

	// Enums first, so columns of an enum type can refer to them, and sequences with
	// their owners, to tell a serial column from a default reading another sequence.
	for _, st := range stmts {
		p := &sqlParser{st: st, mysql: c.mysql}
		switch {
		case p.accept("CREATE", "TYPE"):
			if err := c.createType(p); err != nil {
				return nil, err
			}
		case p.accept("CREATE", "SEQUENCE"):
			if err := c.createSequence(p); err != nil {
				return nil, err
			}
		case p.accept("ALTER", "SEQUENCE"):
			c.alterSequence(p)
		}
	}
	for _, st := range stmts {
		if err := c.statement(&sqlParser{st: st, mysql: c.mysql}); err != nil {
			return nil, err
		}
	}
	for _, key := range c.seqOrder {
		if !c.serialSeq[key] {
			c.s.Sequences = append(c.s.Sequences, c.sequences[key])
		}
	}
	return c.s, nil
}

// mysqlRe matches syntax only MySQL uses: backtick-quoted names, ENGINE=,
// AUTO_INCREMENT and the mysql client's DELIMITER command.
var mysqlRe = regexp.MustCompile("(?im)`|\\bENGINE\\s*=|\\bAUTO_INCREMENT\\b|^DELIMITER[ \\t]+[^\\sA-Za-z0-9_]+[ \\t]*$")

func looksLikeMySQL(sql string) bool {
	return mysqlRe.MatchString(sql)
}

type sqlConverter struct {
	s      *schema.Schema
	mysql  bool
	tables map[string]*schema.Table // by schema + "." + name
	enums  map[string]*schema.Enum  // by the names a column type may use

	// sequences are the sequences created, by schema + "." + name, read in the first
	// pass; those that turn out to be a serial column's are left out.
	sequences map[string]*schema.Sequence
	seqOrder  []string
	serialSeq map[string]bool
}

func (c *sqlConverter) warn(format string, args ...any) {
	c.s.Warnings = append(c.s.Warnings, fmt.Sprintf(format, args...))
}

// skippedObjects are statements for objects cadabra doesn't manage, which the schema
// may depend on. Others, such as SET, sequences and ownership, are skipped silently.
var skippedObjects = []struct {
	words []string
	what  string
}{
	{[]string{"CREATE", "RECURSIVE", "VIEW"}, "recursive view"},
	{[]string{"CREATE", "TEMP", "VIEW"}, "temporary view"},
	{[]string{"CREATE", "TEMPORARY", "VIEW"}, "temporary view"},
	{[]string{"CREATE", "CONSTRAINT", "TRIGGER"}, "constraint trigger"},
	{[]string{"CREATE", "DOMAIN"}, "domain"},
	{[]string{"CREATE", "POLICY"}, "policy"},
	{[]string{"CREATE", "RULE"}, "rule"},
}

func (c *sqlConverter) statement(p *sqlParser) error {
	switch {
	case p.peek("CREATE", "TYPE"):
		return nil // read in the first pass
	case p.accept("CREATE", "TABLE"),
		p.accept("CREATE", "UNLOGGED", "TABLE"):
		return c.createTable(p)
	case p.accept("CREATE", "INDEX"):
		return c.createIndex(p, false)
	case p.accept("CREATE", "UNIQUE", "INDEX"):
		return c.createIndex(p, true)
	case p.accept("ALTER", "TABLE"):
		return c.alterTable(p)
	case p.accept("COMMENT", "ON", "COLUMN"):
		return c.commentOnColumn(p)
	case acceptCreateView(p):
		return c.createView(p, false)
	case p.accept("CREATE", "MATERIALIZED", "VIEW"):
		return c.createView(p, true)
	case p.accept("CREATE", "EXTENSION"):
		c.createExtension(p)
		return nil
	case acceptCreateRoutine(p, "FUNCTION"):
		c.createRoutine(p, false)
		return nil
	case acceptCreateRoutine(p, "PROCEDURE"):
		c.createRoutine(p, true)
		return nil
	case acceptCreateRoutine(p, "TRIGGER"):
		c.createTrigger(p)
		return nil
	case p.accept("REFRESH", "MATERIALIZED", "VIEW"):
		c.refresh(p)
		return nil
	case p.peek("CREATE", "FULLTEXT", "INDEX"), p.peek("CREATE", "SPATIAL", "INDEX"):
		c.warn("skipped %s: cadabra can only manage B-tree indexes", p.summary())
		return nil
	}
	for _, obj := range skippedObjects {
		if p.peek(obj.words...) {
			c.warn("skipped %s: cadabra doesn't manage %ss", p.summary(), obj.what)
			return nil
		}
	}
	if p.st.versioned {
		// Part of a view statement that mysqldump splits over several comments, without
		// the rest of it.
		c.warn("skipped %s, read from a MySQL versioned comment (/*!...*/): it isn't a statement cadabra reads", p.summary())
	}
	return nil
}

func (c *sqlConverter) createType(p *sqlParser) error {
	schemaName, name, ok := p.qualifiedName()
	if !ok {
		return p.errorf("expected a type name")
	}
	if !p.accept("AS", "ENUM") {
		c.warn("skipped %s: only enum types are supported", p.summary())
		return nil
	}
	group, ok := p.group()
	if !ok {
		return p.errorf("expected the enum's values in parentheses")
	}
	e := &schema.Enum{Name: name, SchemaName: orPublic(schemaName)}
	for _, item := range splitTopLevel(group) {
		if len(item) != 1 || item[0].kind != tokString {
			return p.errorf("enum %q: expected a list of quoted values", name)
		}
		e.Values = append(e.Values, unquoteString(item[0].text, c.mysql))
	}
	c.s.Enums = append(c.s.Enums, e)
	if c.enums[name] == nil {
		c.enums[name] = e
	}
	c.enums[e.SchemaName+"."+name] = e
	return nil
}

// acceptCreateView consumes the start of a CREATE VIEW statement, up to and including
// VIEW: CREATE [OR REPLACE] and MySQL's ALGORITHM, DEFINER and SQL SECURITY options,
// which cadabra doesn't declare.
func acceptCreateView(p *sqlParser) bool {
	start := p.pos
	if !p.accept("CREATE") {
		return false
	}
	p.accept("OR", "REPLACE")
	for !p.done() {
		switch {
		case p.accept("VIEW"):
			return true
		case p.accept("ALGORITHM"):
			p.acceptPunct("=")
			p.next()
		case p.accept("DEFINER"):
			p.acceptPunct("=")
			p.next()
			if p.acceptPunct("@") {
				p.next()
			} else if p.acceptPunct("(") {
				p.acceptPunct(")") // CURRENT_USER()
			}
		case p.accept("SQL", "SECURITY"):
			p.next()
		default:
			p.pos = start
			return false
		}
	}
	p.pos = start
	return false
}

// createView reads a view or materialized view: its name and query, and whether a
// materialized view is created WITH NO DATA. A view with a column list, options or a
// check option is left out, as cadabra can't declare those. A view created again
// replaces the first, as mysqldump creates a placeholder view before the real one.
func (c *sqlConverter) createView(p *sqlParser, materialized bool) error {
	p.accept("IF", "NOT", "EXISTS")
	schemaName, name, ok := p.qualifiedName()
	if !ok {
		return p.errorf("expected a view name")
	}
	if p.peekPunct("(") || p.peek("WITH") {
		c.warn("skipped %s: cadabra can't declare a view's column list or options. Name the columns in the query instead", p.summary())
		return nil
	}
	for materialized && (p.accept("USING") || p.accept("TABLESPACE")) {
		p.next() // the table access method or tablespace, which cadabra leaves to the database
	}
	if !p.accept("AS") {
		return p.errorf("view %q: expected AS and a query", name)
	}
	// A materialized view's query runs to WITH [NO] DATA, if any.
	withNoData := false
	if n := len(p.st.toks); materialized && n-p.pos > 2 {
		last := func(i int) string { return strings.ToUpper(p.st.toks[n-i].text) }
		switch {
		case last(3) == "WITH" && last(2) == "NO" && last(1) == "DATA":
			withNoData = true
			p.st.toks = p.st.toks[:n-3]
		case last(2) == "WITH" && last(1) == "DATA":
			p.st.toks = p.st.toks[:n-2]
		}
	}
	// The query runs to the end, or to a WITH ... CHECK OPTION.
	end := len(p.st.toks)
	depth := 0
	for i := p.pos; i < len(p.st.toks); i++ {
		t := p.st.toks[i]
		switch {
		case t.kind == tokPunct && t.text == "(":
			depth++
		case t.kind == tokPunct && t.text == ")":
			depth--
		case depth == 0 && t.kind == tokWord && strings.EqualFold(t.text, "WITH") && i+1 < len(p.st.toks) &&
			(strings.EqualFold(p.st.toks[i+1].text, "CHECK") || strings.EqualFold(p.st.toks[i+1].text, "CASCADED") ||
				strings.EqualFold(p.st.toks[i+1].text, "LOCAL")):
			end = i
		}
		if end != len(p.st.toks) {
			break
		}
	}
	if end != len(p.st.toks) {
		c.warn("skipped %s: cadabra can't declare a view's check option", p.summary())
		return nil
	}
	query := strings.TrimSpace(p.text(p.st.toks[p.pos:end]))
	if query == "" {
		return p.errorf("view %q: expected a query after AS", name)
	}
	v := &schema.View{Name: name, SchemaName: orPublic(schemaName), Definition: query,
		Materialized: materialized, WithNoData: withNoData}
	for i, other := range c.s.Views {
		if other.SchemaName == v.SchemaName && other.Name == v.Name {
			c.s.Views[i] = v
			return nil
		}
	}
	c.s.Views = append(c.s.Views, v)
	return nil
}

// createExtension reads CREATE EXTENSION [IF NOT EXISTS] name [WITH] [SCHEMA s]
// [VERSION v]. plpgsql, which every database has, is left out.
func (c *sqlConverter) createExtension(p *sqlParser) {
	p.accept("IF", "NOT", "EXISTS")
	name, ok := p.name()
	if !ok || name == "plpgsql" {
		return
	}
	e := &schema.Extension{Name: name}
	p.accept("WITH")
	for !p.done() {
		switch {
		case p.accept("SCHEMA"):
			e.SchemaName, _ = p.name()
		case p.accept("VERSION"):
			v := p.next()
			if v.kind == tokString {
				e.Version = unquoteString(v.text, c.mysql)
			} else {
				e.Version = v.text
			}
		default:
			p.next() // CASCADE
		}
	}
	c.s.Extensions = append(c.s.Extensions, e)
}

// createSequence reads CREATE SEQUENCE and its options, as pg_dump writes them.
func (c *sqlConverter) createSequence(p *sqlParser) error {
	p.accept("IF", "NOT", "EXISTS")
	schemaName, name, ok := p.qualifiedName()
	if !ok {
		return p.errorf("expected a sequence name")
	}
	seq := &schema.Sequence{Name: name, SchemaName: orPublic(schemaName)}
	number := func() *int64 {
		text := p.next().text
		if text == "-" {
			text += p.next().text
		}
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return nil
		}
		return &n
	}
	for !p.done() {
		switch {
		case p.accept("AS"):
			seq.Type = strings.ToLower(p.next().text)
		case p.accept("START"):
			p.accept("WITH")
			seq.Start = number()
		case p.accept("INCREMENT"):
			p.accept("BY")
			seq.Increment = number()
		case p.accept("MINVALUE"):
			seq.MinValue = number()
		case p.accept("MAXVALUE"):
			seq.MaxValue = number()
		case p.accept("CACHE"):
			seq.Cache = number()
		case p.accept("NO", "CYCLE"), p.accept("NO", "MINVALUE"), p.accept("NO", "MAXVALUE"):
			// the defaults
		case p.accept("CYCLE"):
			seq.Cycle = true
		case p.accept("OWNED", "BY"):
			c.ownedBy(p, seq)
		default:
			p.next()
		}
	}
	key := seq.SchemaName + "." + seq.Name
	if c.sequences[key] == nil {
		c.seqOrder = append(c.seqOrder, key)
	}
	c.sequences[key] = seq
	return nil
}

// alterSequence reads ALTER SEQUENCE ... OWNED BY, which pg_dump writes after creating
// the sequence and its table.
func (c *sqlConverter) alterSequence(p *sqlParser) {
	p.accept("IF", "EXISTS")
	schemaName, name, ok := p.qualifiedName()
	seq := c.sequences[orPublic(schemaName)+"."+name]
	if !ok || seq == nil || !p.accept("OWNED", "BY") {
		return
	}
	c.ownedBy(p, seq)
}

// ownedBy reads the column of OWNED BY: [schema.]table.column, or NONE.
func (c *sqlConverter) ownedBy(p *sqlParser, seq *schema.Sequence) {
	if p.accept("NONE") {
		seq.OwnedBy = ""
		return
	}
	var parts []string
	for {
		n, ok := p.name()
		if !ok {
			return
		}
		parts = append(parts, n)
		if !p.acceptPunct(".") {
			break
		}
	}
	if len(parts) >= 2 {
		seq.OwnedBy = parts[len(parts)-2] + "." + parts[len(parts)-1]
	}
}

// refresh reads REFRESH MATERIALIZED VIEW, which pg_dump writes after creating a
// materialized view WITH NO DATA to fill it: the view is declared with data.
func (c *sqlConverter) refresh(p *sqlParser) {
	p.accept("CONCURRENTLY")
	schemaName, name, ok := p.qualifiedName()
	if !ok || p.accept("WITH", "NO", "DATA") {
		return
	}
	if v := c.materializedView(schemaName, name); v != nil {
		v.WithNoData = false
	}
}

// materializedView returns the materialized view of that name created so far, or nil.
func (c *sqlConverter) materializedView(schemaName, name string) *schema.View {
	for _, v := range c.s.Views {
		if v.Materialized && v.SchemaName == orPublic(schemaName) && v.Name == name {
			return v
		}
	}
	return nil
}

func (c *sqlConverter) createTable(p *sqlParser) error {
	p.accept("IF", "NOT", "EXISTS")
	schemaName, name, ok := p.qualifiedName()
	if !ok {
		return p.errorf("expected a table name")
	}
	if p.peek("AS") || p.peek("PARTITION") || p.peek("OF") {
		c.warn("skipped %s: only tables with column definitions are supported", p.summary())
		return nil
	}
	group, ok := p.group()
	if !ok {
		return p.errorf("table %q: expected column definitions in parentheses", name)
	}
	t := &schema.Table{Name: name, SchemaName: orPublic(schemaName)}
	key := t.SchemaName + "." + t.Name
	if c.tables[key] != nil {
		return p.errorf("table %q is created twice", name)
	}
	c.tables[key] = t
	c.s.Tables = append(c.s.Tables, t)

	for _, item := range splitTopLevel(group) {
		if len(item) == 0 {
			continue
		}
		ip := &sqlParser{st: statement{src: p.st.src, toks: item}, mysql: c.mysql}
		if err := c.tableElement(ip, t, false); err != nil {
			return err
		}
	}
	if c.mysql {
		dropForeignKeyIndexes(t)
		c.tableOptions(p, t)
	}
	return nil
}

// tableOptions reads the default character set and collation from a MySQL table's
// options, e.g. ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci. Other
// options are left out.
func (c *sqlConverter) tableOptions(p *sqlParser, t *schema.Table) {
	value := func() string {
		p.acceptPunct("=")
		if p.cur().kind == tokString {
			return unquoteString(p.next().text, c.mysql)
		}
		name, _ := p.name()
		return name
	}
	for !p.done() {
		switch {
		case p.accept("CHARACTER", "SET"), p.accept("CHARSET"):
			t.Charset = value()
		case p.accept("COLLATE"):
			t.Collation = value()
		default:
			p.next()
		}
	}
}

// dropForeignKeyIndexes removes the indexes mysqldump writes for foreign keys: MySQL
// creates an index named after a foreign key when no other index covers it, and the
// foreign key creates it again. Introspection doesn't report it either.
func dropForeignKeyIndexes(t *schema.Table) {
	kept := t.Indexes[:0]
	for _, idx := range t.Indexes {
		backs := false
		for _, fk := range t.ForeignKeys {
			if fk.Name == idx.Name && !idx.Unique && strings.Join(fk.Columns, "\x00") == strings.Join(idx.Columns, "\x00") {
				backs = true
			}
		}
		if !backs {
			kept = append(kept, idx)
		}
	}
	t.Indexes = kept
}

// expr returns a check or computed column expression as cadabra compares it. MySQL
// writes string literals with a character set introducer and a quote inside escaped
// with a backslash, _utf8mb4'it\'s', where introspection reports 'it”s'.
func (c *sqlConverter) expr(s string) string {
	if !c.mysql {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		switch ch := s[i]; {
		case ch == '\'':
			// Copy the literal, writing \' as ''. Other escapes stay as they are.
			b.WriteByte(ch)
			j := i + 1
			for j < len(s) {
				switch {
				case s[j] == '\\' && j+1 < len(s) && s[j+1] == '\'':
					b.WriteString("''")
					j += 2
					continue
				case s[j] == '\\' && j+1 < len(s):
					b.WriteString(s[j : j+2])
					j += 2
					continue
				case s[j] == '\'' && j+1 < len(s) && s[j+1] == '\'':
					b.WriteString("''")
					j += 2
					continue
				}
				b.WriteByte(s[j])
				j++
				if s[j-1] == '\'' {
					break
				}
			}
			i = j
		case ch == '`':
			end := strings.IndexByte(s[i+1:], '`')
			if end < 0 {
				b.WriteString(s[i:])
				return b.String()
			}
			b.WriteString(s[i : i+end+2])
			i += end + 2
		case ch == '_' && (i == 0 || !isIdentChar(s[i-1])):
			j := i + 1
			for j < len(s) && isIdentChar(s[j]) {
				j++
			}
			if j > i+1 && j < len(s) && s[j] == '\'' {
				i = j // an introducer: drop it
				continue
			}
			b.WriteString(s[i:j])
			i = j
		default:
			b.WriteByte(ch)
			i++
		}
	}
	return b.String()
}

func isIdentChar(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// tableElement reads a column definition or a table constraint, in CREATE TABLE or
// after ALTER TABLE ... ADD. In ALTER TABLE, a column definition must start with COLUMN
// unless it can't be a constraint.
func (c *sqlConverter) tableElement(p *sqlParser, t *schema.Table, alter bool) error {
	constraintName := ""
	if p.accept("CONSTRAINT") {
		n, ok := p.name()
		if !ok {
			return p.errorf("table %q: expected a constraint name", t.Name)
		}
		constraintName = n
	}
	switch {
	case p.accept("PRIMARY", "KEY"):
		cols, err := c.keyColumns(p, t)
		if err != nil {
			return err
		}
		t.PrimaryKey = cols
		for _, name := range cols {
			if col := findColumn(t, name); col != nil {
				col.PrimaryKey = true
				col.NotNull = true
			}
		}
	case p.accept("UNIQUE"):
		if p.accept("KEY") || p.accept("INDEX") {
			if !p.peekPunct("(") {
				constraintName, _ = p.name()
			}
		}
		cols, err := c.keyColumns(p, t)
		if err != nil {
			return err
		}
		c.addUnique(t, constraintName, cols)
	case p.accept("FOREIGN", "KEY"):
		if !p.peekPunct("(") {
			if n, ok := p.name(); ok && constraintName == "" {
				constraintName = n
			}
		}
		cols, err := c.keyColumns(p, t)
		if err != nil {
			return err
		}
		if !p.accept("REFERENCES") {
			return p.errorf("table %q: expected REFERENCES", t.Name)
		}
		if constraintName == "" {
			constraintName = t.Name + "_" + strings.Join(cols, "_") + "_fkey"
		}
		return c.references(p, t, constraintName, cols)
	case p.accept("CHECK"):
		expr, ok := p.groupText()
		if !ok {
			return p.errorf("table %q: expected the check expression in parentheses", t.Name)
		}
		if constraintName == "" {
			constraintName = c.uniqueCheckName(t, t.Name+"_check")
		}
		t.Checks = append(t.Checks, &schema.Check{Name: constraintName, Expr: c.expr(expr)})
	case constraintName != "":
		c.warn("skipped constraint %q of table %q: only primary key, unique, foreign key and check constraints are supported",
			constraintName, t.Name)
	case p.peek("KEY") || p.peek("INDEX"):
		p.next()
		name := ""
		if !p.peekPunct("(") {
			name, _ = p.name()
		}
		return c.inlineIndex(p, t, name)
	case p.peek("FULLTEXT") || p.peek("SPATIAL"):
		kind := strings.ToUpper(p.next().text)
		_ = p.accept("KEY") || p.accept("INDEX")
		name, _ := p.name()
		c.warn("skipped %s index %q of table %q: cadabra can only manage B-tree indexes", kind, name, t.Name)
	case p.peek("EXCLUDE") || p.peek("LIKE") || p.peek("PERIOD"):
		c.warn("skipped %s in table %q: it is not supported", strings.ToUpper(p.cur().text), t.Name)
	default:
		if alter {
			p.accept("COLUMN")
			p.accept("IF", "NOT", "EXISTS")
		}
		return c.column(p, t)
	}
	return nil
}

// keyColumns reads a parenthesized list of column names, as in PRIMARY KEY (a, b).
// Anything after a name, such as a MySQL prefix length, is ignored.
func (c *sqlConverter) keyColumns(p *sqlParser, t *schema.Table) ([]string, error) {
	group, ok := p.group()
	if !ok {
		return nil, p.errorf("table %q: expected column names in parentheses", t.Name)
	}
	var cols []string
	for _, item := range splitTopLevel(group) {
		if len(item) == 0 || (item[0].kind != tokWord && item[0].kind != tokIdent) {
			return nil, p.errorf("table %q: expected a column name", t.Name)
		}
		cols = append(cols, c.identName(item[0]))
	}
	return cols, nil
}

// addUnique records a unique constraint: as the column's unique when it covers one
// column and has the name the database would give it, otherwise as a unique index.
func (c *sqlConverter) addUnique(t *schema.Table, name string, cols []string) {
	if len(cols) == 1 {
		defaultName := t.Name + "_" + cols[0] + "_key"
		if c.mysql {
			defaultName = cols[0]
		}
		if col := findColumn(t, cols[0]); col != nil && (name == "" || name == defaultName) {
			col.Unique = true
			return
		}
	}
	if name == "" {
		name = t.Name + "_" + strings.Join(cols, "_") + "_key"
	}
	t.Indexes = append(t.Indexes, &schema.Index{Name: name, Columns: cols, Unique: true})
}

// references reads the rest of a foreign key after REFERENCES.
func (c *sqlConverter) references(p *sqlParser, t *schema.Table, name string, cols []string) error {
	refSchema, refTable, ok := p.qualifiedName()
	if !ok {
		return p.errorf("foreign key %q: expected the referenced table", name)
	}
	fk := &schema.ForeignKey{Name: name, Columns: cols, References: refTable}
	if refSchema != "" && refSchema != t.SchemaName {
		fk.RefSchema = refSchema
	}
	if p.peekPunct("(") {
		refCols, err := c.keyColumns(p, t)
		if err != nil {
			return err
		}
		fk.RefColumns = refCols
	} else {
		// The referenced table's primary key.
		if target := c.tables[orPublic(refSchema)+"."+refTable]; target != nil && len(target.PrimaryKey) > 0 {
			fk.RefColumns = append([]string(nil), target.PrimaryKey...)
		} else {
			c.warn("foreign key %q of table %q names no referenced columns; assuming %q", name, t.Name, "id")
			fk.RefColumns = []string{"id"}
		}
	}
	for !p.done() {
		switch {
		case p.accept("ON", "DELETE"):
			fk.OnDelete = normalizeAction(p.action())
		case p.accept("ON", "UPDATE"):
			fk.OnUpdate = normalizeAction(p.action())
		default:
			p.next() // MATCH, DEFERRABLE, NOT VALID, ...
		}
	}
	t.ForeignKeys = append(t.ForeignKeys, fk)
	return nil
}

// inlineIndex reads a MySQL index declared in CREATE TABLE: KEY name (cols).
func (c *sqlConverter) inlineIndex(p *sqlParser, t *schema.Table, name string) error {
	p.accept("USING", "BTREE")
	group, ok := p.group()
	if !ok {
		return p.errorf("table %q: expected the index columns in parentheses", t.Name)
	}
	cols, reason := c.indexColumns(group)
	if reason != "" {
		c.warn("skipped index %q on table %q: %s, which cadabra can't declare", name, t.Name, reason)
		return nil
	}
	if name == "" {
		name = cols[0]
	}
	t.Indexes = append(t.Indexes, &schema.Index{Name: name, Columns: cols})
	return nil
}

// indexColumns returns the column names of an index's column list, or why the index
// can't be declared: an expression, a prefix length, a sort order, an operator class.
func (c *sqlConverter) indexColumns(group []token) ([]string, string) {
	var cols []string
	for _, item := range splitTopLevel(group) {
		switch {
		case len(item) == 1 && (item[0].kind == tokWord || item[0].kind == tokIdent):
			cols = append(cols, c.identName(item[0]))
		case len(item) == 2 && strings.EqualFold(item[1].text, "ASC"):
			cols = append(cols, c.identName(item[0]))
		case len(item) > 1 && strings.EqualFold(item[len(item)-1].text, "DESC"):
			return nil, "it has DESC columns"
		case len(item) > 1 && item[1].text == "(" && (item[0].kind == tokWord || item[0].kind == tokIdent) && c.mysql:
			return nil, "it indexes a prefix of a column"
		default:
			return nil, "it indexes an expression or uses an operator class or collation"
		}
	}
	if len(cols) == 0 {
		return nil, "it has no columns"
	}
	return cols, ""
}

// columnStop are the words that end a column's type or default.
var columnStop = map[string]bool{
	"NOT": true, "NULL": true, "DEFAULT": true, "PRIMARY": true, "UNIQUE": true, "REFERENCES": true,
	"CHECK": true, "CONSTRAINT": true, "COLLATE": true, "GENERATED": true, "AUTO_INCREMENT": true,
	"COMMENT": true, "ON": true, "CHARSET": true, "VISIBLE": true, "INVISIBLE": true, "AS": true,
	"KEY": true, "STORAGE": true, "COMPRESSION": true, "SRID": true,
}

func (c *sqlConverter) column(p *sqlParser, t *schema.Table) error {
	name, ok := p.name()
	if !ok {
		return p.errorf("table %q: expected a column name, found %q", t.Name, p.cur().text)
	}
	col := &schema.Column{Name: name}
	typeText := p.textUntil(func(tok token, depth int) bool {
		if depth > 0 || tok.kind != tokWord {
			return false
		}
		w := strings.ToUpper(tok.text)
		if w == "CHARACTER" {
			return p.wordAfter(tok) == "SET"
		}
		return columnStop[w]
	})
	if typeText == "" {
		return p.errorf("table %q: column %q has no type", t.Name, name)
	}
	col.Type = c.columnType(typeText, t, name)

	autoIncrement := false
	constraintName := ""
	for !p.done() {
		switch {
		case p.accept("CONSTRAINT"):
			constraintName, _ = p.name()
			continue
		case p.accept("NOT", "NULL"):
			col.NotNull = true
		case p.accept("NULL"):
		case p.accept("DEFAULT"):
			if p.accept("NULL") {
				break
			}
			def := p.textUntil(func(tok token, depth int) bool {
				return depth == 0 && tok.kind == tokWord && columnStop[strings.ToUpper(tok.text)]
			})
			if def != "" {
				def = cleanDefault(def)
				col.Default = &def
			}
		case p.accept("PRIMARY", "KEY"):
			col.PrimaryKey = true
			col.NotNull = true
		case p.accept("UNIQUE"):
			p.accept("KEY")
			col.Unique = true
		case p.accept("KEY"): // MySQL: KEY alone means PRIMARY KEY
			col.PrimaryKey = true
			col.NotNull = true
		case p.accept("REFERENCES"):
			fkName := constraintName
			if fkName == "" {
				fkName = t.Name + "_" + name + "_fkey"
			}
			sub := p.rest(func(tok token, depth int) bool {
				if depth > 0 || tok.kind != tokWord {
					return false
				}
				// The words a foreign key shares with column constraints are the key's
				// only in ON DELETE / ON UPDATE <action>, SET NULL, SET DEFAULT and
				// NOT DEFERRABLE. Otherwise they start the column's next constraint,
				// e.g. NOT NULL after ON DELETE SET NULL.
				switch w := strings.ToUpper(tok.text); w {
				case "ON":
					return !referentialActionFollows(p, tok)
				case "NULL", "DEFAULT":
					return p.wordBefore(tok) != "SET"
				case "NOT":
					return p.wordAfter(tok) != "DEFERRABLE"
				default:
					return columnStop[w]
				}
			})
			if err := c.references(sub, t, fkName, []string{name}); err != nil {
				return err
			}
		case p.accept("CHECK"):
			expr, ok := p.groupText()
			if !ok {
				return p.errorf("column %q: expected the check expression in parentheses", name)
			}
			ckName := constraintName
			if ckName == "" {
				ckName = c.uniqueCheckName(t, t.Name+"_"+name+"_check")
			}
			t.Checks = append(t.Checks, &schema.Check{Name: ckName, Expr: c.expr(expr)})
		case p.accept("COLLATE"):
			_, collation, _ := p.qualifiedName()
			if c.mysql {
				col.Collation = collation
			} else {
				c.warn("column %q of table %q: COLLATE %s was left out, as cadabra doesn't manage column collations on PostgreSQL",
					name, t.Name, collation)
			}
		case p.accept("CHARACTER", "SET"), p.accept("CHARSET"):
			if p.cur().kind == tokString {
				col.Charset = unquoteString(p.next().text, c.mysql)
			} else if charset, ok := p.name(); ok {
				col.Charset = charset
			}
		case p.accept("GENERATED", "ALWAYS", "AS", "IDENTITY"):
			g := "always"
			col.Generated = &g
			col.NotNull = true
			p.group()
		case p.accept("GENERATED", "BY", "DEFAULT", "AS", "IDENTITY"):
			g := "by_default"
			col.Generated = &g
			col.NotNull = true
			p.group()
		case p.accept("GENERATED", "ALWAYS", "AS"), p.accept("AS"):
			expr, ok := p.groupText()
			if !ok {
				return p.errorf("column %q: expected the computed expression in parentheses", name)
			}
			expr = c.expr(expr)
			col.Computed = &expr
			col.Stored = p.accept("STORED")
			p.accept("VIRTUAL")
		case p.accept("AUTO_INCREMENT"):
			autoIncrement = true
		case p.accept("COMMENT"):
			if p.cur().kind == tokString {
				comment := unquoteString(p.next().text, c.mysql)
				col.Comment = &comment
			}
		case p.accept("ON", "UPDATE"):
			expr := p.textUntil(func(tok token, depth int) bool {
				return depth == 0 && tok.kind == tokWord && columnStop[strings.ToUpper(tok.text)]
			})
			if v, ok := schema.NormalizeOnUpdate(expr); ok && c.mysql {
				col.OnUpdate = &v
			} else {
				c.warn("column %q of table %q: ON UPDATE %s is not supported and was left out", name, t.Name, expr)
			}
		default:
			p.next()
		}
		constraintName = ""
	}

	if autoIncrement {
		c.makeAutoIncrement(col)
	}
	// mysqldump quotes numeric defaults, DEFAULT '0', which MySQL reports as 0.
	if c.mysql && col.Default != nil && quotedNumberRe.MatchString(*col.Default) && numericColumn(col.Type) {
		def := strings.Trim(*col.Default, "'")
		col.Default = &def
	}
	t.Columns = append(t.Columns, col)
	if col.PrimaryKey && !contains(t.PrimaryKey, col.Name) {
		t.PrimaryKey = append(t.PrimaryKey, col.Name)
	}
	return nil
}

var (
	quotedNumberRe  = regexp.MustCompile(`^'-?[0-9]+(?:\.[0-9]+)?'$`)
	numericNativeRe = regexp.MustCompile(`(?i)^(tinyint|smallint|mediumint|int|integer|bigint|decimal|numeric|float|double|real)\b`)
)

// numericColumn reports whether a MySQL column type is numeric.
func numericColumn(ct schema.ColumnType) bool {
	if ct.Native != nil {
		return numericNativeRe.MatchString(strings.TrimSpace(*ct.Native))
	}
	switch strings.ToLower(ct.Generic) {
	case "integer", "int", "bigint", "smallint", "numeric", "decimal", "float", "double", "boolean", "bool":
		return true
	}
	return false
}

// makeAutoIncrement turns an integer column filled by a sequence or AUTO_INCREMENT into
// serial or bigserial, or another type into an identity column.
func (c *sqlConverter) makeAutoIncrement(col *schema.Column) {
	col.Default = nil
	col.NotNull = true
	if col.Type.Native == nil {
		switch col.Type.Generic {
		case "integer", "serial":
			col.Type = schema.ColumnType{Generic: "serial"}
			return
		case "bigint", "bigserial":
			col.Type = schema.ColumnType{Generic: "bigserial"}
			return
		}
	}
	g := "by_default"
	col.Generated = &g
}

// uniqueCheckName returns name, or name with a number when the table already has a
// check of that name, as PostgreSQL names unnamed checks.
func (c *sqlConverter) uniqueCheckName(t *schema.Table, name string) string {
	taken := func(n string) bool {
		for _, ck := range t.Checks {
			if ck.Name == n {
				return true
			}
		}
		return false
	}
	candidate := name
	for i := 1; taken(candidate); i++ {
		candidate = fmt.Sprintf("%s%d", name, i)
	}
	return candidate
}

func (c *sqlConverter) createIndex(p *sqlParser, unique bool) error {
	p.accept("CONCURRENTLY")
	p.accept("IF", "NOT", "EXISTS")
	name := ""
	if !p.peek("ON") {
		name, _ = p.name()
	}
	if c.mysql && p.accept("USING") {
		p.next()
	}
	if !p.accept("ON") {
		return p.errorf("index %q: expected ON", name)
	}
	p.accept("ONLY")
	schemaName, tableName, ok := p.qualifiedName()
	if !ok {
		return p.errorf("index %q: expected a table name", name)
	}
	t := c.tables[orPublic(schemaName)+"."+tableName]
	var indexes *[]*schema.Index
	switch v := c.materializedView(schemaName, tableName); {
	case t != nil:
		indexes = &t.Indexes
	case v != nil:
		t, indexes = &schema.Table{Name: v.Name, SchemaName: v.SchemaName}, &v.Indexes
	default:
		c.warn("skipped index %q: table %q is not created in this SQL", name, tableName)
		return nil
	}
	method := ""
	if p.accept("USING") {
		method = strings.ToLower(p.next().text)
	}
	group, ok := p.group()
	if !ok {
		return p.errorf("index %q: expected the index columns in parentheses", name)
	}
	if c.mysql && p.accept("USING") {
		method = strings.ToLower(p.next().text)
	}
	if method != "" && method != "btree" {
		c.warn("skipped index %q on table %q: it is a %s index, which cadabra can't declare", name, t.Name, method)
		return nil
	}
	cols, reason := c.indexColumns(group)
	if reason != "" {
		c.warn("skipped index %q on table %q: %s, which cadabra can't declare", name, t.Name, reason)
		return nil
	}
	idx := &schema.Index{Name: name, Columns: cols, Unique: unique}
	if idx.Name == "" {
		idx.Name = t.Name + "_" + strings.Join(cols, "_") + "_idx"
	}
	for !p.done() {
		switch {
		case p.accept("WHERE"):
			idx.Where = p.textUntil(func(token, int) bool { return false })
		case p.accept("INCLUDE"):
			c.warn("skipped index %q on table %q: it has INCLUDE columns, which cadabra can't declare", name, t.Name)
			return nil
		default:
			p.next() // WITH (...), TABLESPACE, NULLS DISTINCT, ...
		}
	}
	*indexes = append(*indexes, idx)
	return nil
}

func (c *sqlConverter) alterTable(p *sqlParser) error {
	p.accept("IF", "EXISTS")
	p.accept("ONLY")
	schemaName, tableName, ok := p.qualifiedName()
	if !ok {
		return p.errorf("ALTER TABLE: expected a table name")
	}
	p.acceptPunct("*")
	t := c.tables[orPublic(schemaName)+"."+tableName]
	if t == nil {
		return nil // e.g. a table created elsewhere; nothing to add to
	}
	rest := p.st.toks[p.pos:]
	for _, action := range splitTopLevel(rest) {
		ap := &sqlParser{st: statement{src: p.st.src, toks: action}, mysql: c.mysql}
		switch {
		case ap.accept("ADD"):
			if err := c.tableElement(ap, t, true); err != nil {
				return err
			}
		case ap.accept("ALTER"):
			ap.accept("COLUMN")
			if err := c.alterColumn(ap, t); err != nil {
				return err
			}
		}
	}
	return nil
}

// nextvalRe matches a default reading from a sequence, nextval('name'::regclass), and
// gives the sequence's name.
var nextvalRe = regexp.MustCompile(`(?i)^nextval\('((?:[^']|'')+)'(?:::regclass)?\)$`)

func (c *sqlConverter) alterColumn(p *sqlParser, t *schema.Table) error {
	name, ok := p.name()
	if !ok {
		return p.errorf("table %q: ALTER COLUMN: expected a column name", t.Name)
	}
	col := findColumn(t, name)
	if col == nil {
		return nil
	}
	switch {
	case p.accept("SET", "DEFAULT"):
		def := cleanDefault(p.textUntil(func(token, int) bool { return false }))
		if m := nextvalRe.FindStringSubmatch(def); m != nil {
			seqSchema, seqName, _ := strings.Cut(m[1], ".")
			if seqName == "" {
				seqSchema, seqName = t.SchemaName, seqSchema
			}
			key := seqSchema + "." + seqName
			seq := c.sequences[key]
			if seq == nil || seq.OwnedBy == t.Name+"."+col.Name {
				// The default of a serial column: pg_dump writes serial as a column
				// filled from a sequence it owns.
				c.serialSeq[key] = true
				c.makeAutoIncrement(col)
				return nil
			}
			// A default reading from a sequence of its own, written as introspection
			// reads it: without the cast, and the schema only when it isn't public.
			ref := seqName
			if seqSchema != "public" {
				ref = seqSchema + "." + seqName
			}
			def = "nextval('" + strings.ReplaceAll(ref, "'", "''") + "')"
		}
		col.Default = &def
	case p.accept("SET", "NOT", "NULL"):
		col.NotNull = true
	case p.accept("ADD", "GENERATED", "ALWAYS", "AS", "IDENTITY"):
		g := "always"
		col.Generated, col.NotNull, col.Default = &g, true, nil
	case p.accept("ADD", "GENERATED", "BY", "DEFAULT", "AS", "IDENTITY"):
		g := "by_default"
		col.Generated, col.NotNull, col.Default = &g, true, nil
	}
	return nil
}

func (c *sqlConverter) commentOnColumn(p *sqlParser) error {
	var parts []string
	for {
		n, ok := p.name()
		if !ok {
			return p.errorf("COMMENT ON COLUMN: expected a column name")
		}
		parts = append(parts, n)
		if !p.acceptPunct(".") {
			break
		}
	}
	if len(parts) < 2 || !p.accept("IS") {
		return nil
	}
	schemaName := "public"
	if len(parts) > 2 {
		schemaName = parts[len(parts)-3]
	}
	t := c.tables[schemaName+"."+parts[len(parts)-2]]
	if t == nil {
		return nil
	}
	col := findColumn(t, parts[len(parts)-1])
	if col == nil || p.cur().kind != tokString {
		return nil
	}
	comment := unquoteString(p.next().text, c.mysql)
	col.Comment = &comment
	return nil
}

// stringCastRe matches a string literal with a cast, as pg_dump writes defaults:
// 'pending'::public.order_status or '{}'::jsonb.
var stringCastRe = regexp.MustCompile(`^('(?:[^']|'')*')::[A-Za-z0-9_."\s\[\]()]+$`)

// cleanDefault removes the cast pg_dump adds to a string default; the column's type
// gives the literal its type.
func cleanDefault(def string) string {
	def = strings.TrimSpace(def)
	if m := stringCastRe.FindStringSubmatch(def); m != nil {
		return m[1]
	}
	return def
}

var typeParamsRe = regexp.MustCompile(`\(([^()]*)\)`)

// columnType converts a SQL type, as written, to a ColumnType: a generic type when there
// is one, an enum declared in the same SQL, or else a native type kept as written.
func (c *sqlConverter) columnType(raw string, t *schema.Table, column string) schema.ColumnType {
	raw = strings.Join(strings.Fields(raw), " ")
	native := func() schema.ColumnType {
		n := raw
		return schema.ColumnType{Native: &n}
	}

	// Enums, by their name with or without a schema.
	enumName := strings.ReplaceAll(raw, `"`, "")
	enumType := func(e *schema.Enum) schema.ColumnType {
		ct := schema.ColumnType{Generic: "enum." + e.Name}
		if e.SchemaName != "public" {
			ct.EnumSchema = e.SchemaName
		}
		return ct
	}
	if e, ok := c.enums[enumName]; ok {
		return enumType(e)
	}
	if e, ok := c.enums[strings.ToLower(enumName)]; ok && !c.mysql && !strings.Contains(raw, `"`) {
		return enumType(e)
	}

	lower := strings.ToLower(raw)
	var params []string
	if m := typeParamsRe.FindStringSubmatchIndex(lower); m != nil {
		params = parseParams(lower[m[2]:m[3]])
		lower = strings.Join(strings.Fields(lower[:m[0]]+" "+lower[m[1]:]), " ")
	}
	if schema.ValidateTypeParameters(params) != nil {
		return native()
	}

	generic := map[string]string{
		"integer": "integer", "int": "integer", "int4": "integer",
		"bigint": "bigint", "int8": "bigint",
		"smallint": "smallint", "int2": "smallint",
		"serial": "serial", "serial4": "serial", "bigserial": "bigserial", "serial8": "bigserial",
		"boolean": "boolean", "bool": "boolean",
		"text":    "text",
		"varchar": "varchar", "character varying": "varchar",
		"char": "char", "character": "char", "bpchar": "char",
		"numeric": "numeric", "decimal": "numeric",
		"real": "float", "float4": "float",
		"double precision": "double", "double": "double", "float8": "double",
		"timestamp": "timestamp", "timestamp without time zone": "timestamp",
		"timestamptz": "timestamptz", "timestamp with time zone": "timestamptz",
		"date": "date",
		"time": "time", "time without time zone": "time",
		"uuid": "uuid", "json": "json", "jsonb": "jsonb", "bytea": "bytea", "blob": "blob",
	}[lower]

	switch {
	case lower == "float" && len(params) == 0:
		// PostgreSQL's float is double precision; MySQL's is single precision.
		if c.mysql {
			return schema.ColumnType{Generic: "float"}
		}
		return schema.ColumnType{Generic: "double"}
	case lower == "tinyint" && c.mysql && len(params) == 1 && params[0] == "1":
		return schema.ColumnType{Generic: "boolean"}
	case generic == "":
		return native()
	case generic == "varchar" || generic == "char" || generic == "numeric":
		return schema.ColumnType{Generic: generic, Parameters: params}
	case len(params) > 0 && c.mysql && (generic == "integer" || generic == "bigint" || generic == "smallint"):
		// MySQL's display width, e.g. int(11), doesn't change the type.
		return schema.ColumnType{Generic: generic}
	case len(params) > 0:
		return native()
	}
	return schema.ColumnType{Generic: generic}
}

func orPublic(schemaName string) string {
	if schemaName == "" {
		return "public"
	}
	return schemaName
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// sqlParser reads one statement's tokens.
type sqlParser struct {
	st    statement
	pos   int
	mysql bool
}

func (p *sqlParser) done() bool { return p.pos >= len(p.st.toks) }

func (p *sqlParser) cur() token {
	if p.done() {
		return token{kind: tokPunct}
	}
	return p.st.toks[p.pos]
}

func (p *sqlParser) next() token {
	t := p.cur()
	if !p.done() {
		p.pos++
	}
	return t
}

// peek reports whether the next tokens are the keywords words, ignoring case.
func (p *sqlParser) peek(words ...string) bool {
	for i, w := range words {
		j := p.pos + i
		if j >= len(p.st.toks) || p.st.toks[j].kind != tokWord || !strings.EqualFold(p.st.toks[j].text, w) {
			return false
		}
	}
	return true
}

// accept consumes the keywords words if they come next.
func (p *sqlParser) accept(words ...string) bool {
	if !p.peek(words...) {
		return false
	}
	p.pos += len(words)
	return true
}

func (p *sqlParser) peekPunct(s string) bool {
	return !p.done() && p.cur().kind == tokPunct && p.cur().text == s
}

func (p *sqlParser) acceptPunct(s string) bool {
	if !p.peekPunct(s) {
		return false
	}
	p.pos++
	return true
}

// wordAfter returns the word following tok, upper-cased, or "".
func (p *sqlParser) wordAfter(tok token) string {
	for i, t := range p.st.toks {
		if t.start == tok.start && i+1 < len(p.st.toks) && p.st.toks[i+1].kind == tokWord {
			return strings.ToUpper(p.st.toks[i+1].text)
		}
	}
	return ""
}

// wordBefore returns the word just before tok, upper-cased, or "" when tok is first or
// follows something else, such as a parenthesis.
func (p *sqlParser) wordBefore(tok token) string {
	for i, t := range p.st.toks {
		if t.start == tok.start && i > 0 && p.st.toks[i-1].kind == tokWord {
			return strings.ToUpper(p.st.toks[i-1].text)
		}
	}
	return ""
}

// referentialActionFollows reports whether the ON at tok starts a foreign key's
// ON DELETE or ON UPDATE action, rather than MySQL's ON UPDATE CURRENT_TIMESTAMP.
func referentialActionFollows(p *sqlParser, on token) bool {
	for i, t := range p.st.toks {
		if t.start != on.start || i+2 >= len(p.st.toks) {
			continue
		}
		event, action := strings.ToUpper(p.st.toks[i+1].text), strings.ToUpper(p.st.toks[i+2].text)
		switch {
		case event == "DELETE":
			return true
		case event == "UPDATE":
			return action == "CASCADE" || action == "RESTRICT" || action == "SET" || action == "NO"
		}
	}
	return false
}

// name reads a name: unquoted (folded to lower case, except on MySQL) or quoted.
func (p *sqlParser) name() (string, bool) {
	t := p.cur()
	if t.kind != tokWord && t.kind != tokIdent {
		return "", false
	}
	p.pos++
	return (&sqlConverter{mysql: p.mysql}).identName(t), true
}

// identName returns the name a word or quoted-name token stands for.
func (c *sqlConverter) identName(t token) string {
	if t.kind == tokIdent {
		q := t.text[:1]
		inner := t.text[1:]
		inner = strings.TrimSuffix(inner, q)
		return strings.ReplaceAll(inner, q+q, q)
	}
	if c.mysql {
		return t.text
	}
	return strings.ToLower(t.text)
}

// qualifiedName reads name or schema.name.
func (p *sqlParser) qualifiedName() (schemaName, name string, ok bool) {
	first, ok := p.name()
	if !ok {
		return "", "", false
	}
	if p.acceptPunct(".") {
		second, ok := p.name()
		if !ok {
			return "", "", false
		}
		return first, second, true
	}
	return "", first, true
}

// group reads a parenthesized group and returns the tokens inside it.
func (p *sqlParser) group() ([]token, bool) {
	if !p.peekPunct("(") {
		return nil, false
	}
	start := p.pos
	depth := 0
	for !p.done() {
		t := p.next()
		if t.kind != tokPunct {
			continue
		}
		switch t.text {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				return p.st.toks[start+1 : p.pos-1], true
			}
		}
	}
	return p.st.toks[start+1:], true
}

// groupText reads a parenthesized group and returns the source text inside it.
func (p *sqlParser) groupText() (string, bool) {
	toks, ok := p.group()
	if !ok {
		return "", false
	}
	return strings.TrimSpace(p.text(toks)), true
}

// textUntil consumes tokens until stop reports true for one (at its parenthesis depth)
// and returns their source text.
func (p *sqlParser) textUntil(stop func(tok token, depth int) bool) string {
	start := p.pos
	depth := 0
	for !p.done() {
		t := p.cur()
		if stop(t, depth) {
			break
		}
		if t.kind == tokPunct {
			switch t.text {
			case "(":
				depth++
			case ")":
				depth--
			}
		}
		p.pos++
	}
	return strings.TrimSpace(p.text(p.st.toks[start:p.pos]))
}

// rest consumes tokens until stop and returns a parser for them.
func (p *sqlParser) rest(stop func(tok token, depth int) bool) *sqlParser {
	start := p.pos
	p.textUntil(stop)
	return &sqlParser{st: statement{src: p.st.src, toks: p.st.toks[start:p.pos]}, mysql: p.mysql}
}

// action reads a referential action: CASCADE, SET NULL, SET DEFAULT, RESTRICT or NO ACTION.
func (p *sqlParser) action() string {
	switch {
	case p.accept("SET", "NULL"):
		return "set null"
	case p.accept("SET", "DEFAULT"):
		return "set default"
	case p.accept("NO", "ACTION"):
		return "no action"
	}
	return strings.ToLower(p.next().text)
}

// text returns the source text spanned by toks.
func (p *sqlParser) text(toks []token) string {
	if len(toks) == 0 {
		return ""
	}
	return p.st.src[toks[0].start:toks[len(toks)-1].end]
}

// summary is the start of the statement, up to the name of the object it is about,
// for messages, e.g. CREATE FUNCTION public.touch_updated_at.
func (p *sqlParser) summary() string {
	toks := p.st.toks
	end := 0
	for end < len(toks) && toks[end].kind == tokWord && isKeyword(toks[end].text) {
		end++
	}
	// The name: words or quoted names joined by dots.
	for end < len(toks) && (toks[end].kind == tokWord || toks[end].kind == tokIdent) {
		end++
		if end < len(toks) && toks[end].text == "." {
			end++
			continue
		}
		break
	}
	if end == 0 {
		end = min(len(toks), 3)
	}
	return p.text(toks[:end])
}

// summaryKeywords are the words summary skips to reach an object's name.
var summaryKeywords = map[string]bool{
	"CREATE": true, "OR": true, "REPLACE": true, "MATERIALIZED": true, "VIEW": true, "FUNCTION": true,
	"PROCEDURE": true, "TRIGGER": true, "DOMAIN": true, "EXTENSION": true, "POLICY": true, "RULE": true,
	"TYPE": true, "TABLE": true, "INDEX": true, "UNIQUE": true, "FULLTEXT": true, "SPATIAL": true,
	"IF": true, "NOT": true, "EXISTS": true, "CONSTRAINT": true, "UNLOGGED": true,
}

func isKeyword(w string) bool {
	return summaryKeywords[strings.ToUpper(w)]
}

func (p *sqlParser) errorf(format string, args ...any) error {
	s := strings.Join(strings.Fields(p.st.src), " ")
	if len(s) > 80 {
		s = s[:77] + "..."
	}
	return fmt.Errorf("%s, in: %s", fmt.Sprintf(format, args...), s)
}

// splitTopLevel splits tokens at commas outside parentheses.
func splitTopLevel(toks []token) [][]token {
	var out [][]token
	depth, start := 0, 0
	for i, t := range toks {
		if t.kind != tokPunct {
			continue
		}
		switch t.text {
		case "(":
			depth++
		case ")":
			depth--
		case ",":
			if depth == 0 {
				out = append(out, toks[start:i])
				start = i + 1
			}
		}
	}
	if start < len(toks) {
		out = append(out, toks[start:])
	}
	return out
}

// acceptCreateRoutine consumes the start of a CREATE FUNCTION, PROCEDURE or TRIGGER
// statement (kind), up to and including kind: CREATE [OR REPLACE] and MySQL's DEFINER,
// which cadabra doesn't declare.
func acceptCreateRoutine(p *sqlParser, kind string) bool {
	start := p.pos
	if !p.accept("CREATE") {
		return false
	}
	p.accept("OR", "REPLACE")
	if p.accept("DEFINER") {
		p.acceptPunct("=")
		p.next()
		if p.acceptPunct("@") {
			p.next()
		} else if p.acceptPunct("(") {
			p.acceptPunct(")") // CURRENT_USER()
		}
	}
	if p.accept(kind) {
		return true
	}
	p.pos = start
	return false
}

// pgRoutineAttrs are the words that end a PostgreSQL routine's result type.
var pgRoutineAttrs = map[string]bool{"LANGUAGE": true, "TRANSFORM": true, "WINDOW": true, "IMMUTABLE": true,
	"STABLE": true, "VOLATILE": true, "NOT": true, "LEAKPROOF": true, "CALLED": true, "RETURNS": true, "STRICT": true,
	"EXTERNAL": true, "SECURITY": true, "PARALLEL": true, "COST": true, "ROWS": true, "SUPPORT": true, "SET": true,
	"AS": true, "BEGIN": true, "RETURN": true}

// createRoutine reads a function or procedure: as pg_dump writes it, with its body in a
// dollar quote or string after AS, or as mysqldump writes it, with its body after its
// characteristics. Routines cadabra can't declare (SQL-standard bodies, C functions,
// window functions) are left out, with a warning.
func (c *sqlConverter) createRoutine(p *sqlParser, procedure bool) {
	if c.mysql {
		p.accept("IF", "NOT", "EXISTS")
	}
	start := p.pos
	schemaName, name, ok := p.qualifiedName()
	summary := "CREATE " + strings.ToUpper((&schema.Function{Procedure: procedure}).Kind()) + " " + p.text(p.st.toks[start:p.pos])
	if !ok {
		c.warn("skipped %s: expected a name", summary)
		return
	}
	f := &schema.Function{Name: name, SchemaName: orPublic(schemaName), Procedure: procedure}
	if c.mysql && schemaName != "" {
		f.SchemaName = "public" // mysqldump qualifies with the dumped database only when asked
	}
	group, ok := p.group()
	if !ok {
		c.warn("skipped %s: expected its arguments in parentheses", summary)
		return
	}
	for _, item := range splitTopLevel(group) {
		if len(item) == 0 {
			continue
		}
		a, err := c.routineArg(&sqlParser{st: statement{src: p.st.src, toks: item}, mysql: c.mysql})
		if err != "" {
			c.warn("skipped %s: %s", summary, err)
			return
		}
		f.Args = append(f.Args, a)
	}
	var skip string
	if c.mysql {
		skip = c.mysqlRoutine(p, f)
	} else {
		skip = c.pgRoutine(p, f)
	}
	if skip != "" {
		c.warn("skipped %s: %s", summary, skip)
		return
	}
	if !c.mysql && f.HasOutArgs() {
		f.Returns = "" // given by the OUT arguments, as inspect reads it
	}
	dbType := "postgres"
	if c.mysql {
		dbType = "mysql"
	}
	for i, other := range c.s.Functions {
		if schema.FunctionKey(dbType, other) == schema.FunctionKey(dbType, f) {
			c.s.Functions[i] = f
			return
		}
	}
	c.s.Functions = append(c.s.Functions, f)
}

// routineArg reads an argument: [mode] [name] type [DEFAULT expr | = expr]. On MySQL an
// argument always has a name.
func (c *sqlConverter) routineArg(p *sqlParser) (schema.FunctionArg, string) {
	var a schema.FunctionArg
	for _, mode := range []string{"IN", "OUT", "INOUT", "VARIADIC"} {
		if p.peek(mode) && p.pos+1 < len(p.st.toks) {
			p.next()
			if mode != "IN" {
				a.Mode = strings.ToLower(mode)
			}
			break
		}
	}
	toks := p.st.toks[p.pos:]
	end := len(toks)
	for i, t := range toks {
		if (t.kind == tokWord && strings.EqualFold(t.text, "DEFAULT")) || (t.kind == tokPunct && t.text == "=") {
			end = i
			def := strings.TrimSpace(p.text(toks[i+1:]))
			a.Default = &def
			break
		}
	}
	toks = toks[:end]
	if len(toks) == 0 {
		return a, "an argument has no type"
	}
	named := len(toks) >= 2 && (toks[0].kind == tokWord || toks[0].kind == tokIdent) &&
		!(toks[1].kind == tokPunct && (toks[1].text == "(" || toks[1].text == "[" || toks[1].text == ".")) &&
		!multiWordType(toks[0], toks[1])
	if c.mysql || named {
		a.Name = c.identName(toks[0])
		toks = toks[1:]
		if len(toks) == 0 {
			return a, fmt.Sprintf("argument %q has no type", a.Name)
		}
	}
	a.Type = strings.TrimSpace(p.text(toks))
	return a, ""
}

// multiWordType reports whether two words start a type of several words, such as double
// precision or timestamp with time zone, rather than an argument's name and type.
func multiWordType(a, b token) bool {
	if a.kind != tokWord || b.kind != tokWord {
		return false
	}
	switch strings.ToLower(a.text) + " " + strings.ToLower(b.text) {
	case "double precision", "character varying", "char varying", "bit varying", "national character",
		"timestamp with", "timestamp without", "time with", "time without":
		return true
	}
	return strings.EqualFold(a.text, "interval")
}

// pgRoutine reads the rest of a PostgreSQL routine: its result and attributes, and its
// body after AS. It returns why the routine is left out, or "".
func (c *sqlConverter) pgRoutine(p *sqlParser, f *schema.Function) string {
	for !p.done() {
		switch {
		case p.accept("RETURNS", "NULL", "ON", "NULL", "INPUT"), p.accept("STRICT"):
			f.Strict = true
		case p.accept("CALLED", "ON", "NULL", "INPUT"), p.accept("VOLATILE"), p.accept("NOT", "LEAKPROOF"),
			p.accept("EXTERNAL"), p.accept("PARALLEL", "UNSAFE"):
		case p.accept("RETURNS"):
			f.Returns = p.textUntil(func(t token, depth int) bool {
				return depth == 0 && t.kind == tokWord && pgRoutineAttrs[strings.ToUpper(t.text)]
			})
		case p.accept("LANGUAGE"):
			t := p.next()
			if t.kind == tokString {
				f.Language = strings.ToLower(unquoteString(t.text, false))
			} else {
				f.Language = strings.ToLower(c.identName(t))
			}
		case p.accept("IMMUTABLE"):
			f.Volatility = "immutable"
		case p.accept("STABLE"):
			f.Volatility = "stable"
		case p.accept("LEAKPROOF"):
			f.Leakproof = true
		case p.accept("SECURITY", "DEFINER"):
			f.Security = "definer"
		case p.accept("SECURITY", "INVOKER"):
			f.Security = "invoker"
		case p.accept("PARALLEL"):
			f.Parallel = strings.ToLower(p.next().text)
		case p.peek("COST"), p.peek("ROWS"), p.peek("SUPPORT"):
			c.warn("%s %q: %s is left out, as cadabra can't declare it", f.Kind(), f.Name, strings.ToUpper(p.next().text))
			p.next()
		case p.accept("TRANSFORM"):
			c.warn("%s %q: TRANSFORM is left out, as cadabra can't declare it", f.Kind(), f.Name)
			p.textUntil(func(t token, depth int) bool {
				return depth == 0 && t.kind == tokWord && pgRoutineAttrs[strings.ToUpper(t.text)] && !strings.EqualFold(t.text, "FOR")
			})
		case p.accept("WINDOW"):
			return "cadabra can't declare window functions"
		case p.accept("SET"):
			if why := c.routineSetting(p, f); why != "" {
				return why
			}
		case p.accept("AS"):
			t := p.next()
			switch t.kind {
			case tokDollar:
				tag := t.text[:strings.Index(t.text[1:], "$")+2]
				f.Body = t.text[len(tag) : len(t.text)-len(tag)]
			case tokString:
				f.Body = unquoteString(t.text, false)
			default:
				return "expected its body after AS"
			}
			if p.acceptPunct(",") {
				return "its body names compiled code (an object file and a symbol)"
			}
		case p.peek("BEGIN", "ATOMIC"), p.peek("RETURN"):
			return "it has an SQL-standard body (BEGIN ATOMIC or RETURN), which cadabra can't declare"
		default:
			return fmt.Sprintf("cadabra doesn't know %s here", p.next().text)
		}
	}
	switch {
	case f.Language == "c" || f.Language == "internal":
		return fmt.Sprintf("it is written in %s, whose body names compiled code", f.Language)
	case f.Body == "" && f.Language == "":
		return "expected its language and body"
	}
	if f.Parallel == "unsafe" {
		f.Parallel = ""
	}
	return ""
}

// routineSetting reads SET name {TO | =} value[, ...] of a PostgreSQL routine. A list
// setting such as search_path is written as PostgreSQL stores it: its names joined
// with ", ", each in double quotes unless it is a plain lower-case name.
func (c *sqlConverter) routineSetting(p *sqlParser, f *schema.Function) string {
	name, ok := p.name()
	if !ok {
		return "expected a setting's name after SET"
	}
	for p.acceptPunct(".") {
		part, _ := p.name()
		name += "." + part
	}
	if p.accept("FROM", "CURRENT") {
		return fmt.Sprintf("SET %s FROM CURRENT takes the value of the session that creates it, which cadabra can't declare", name)
	}
	if !p.accept("TO") && !p.acceptPunct("=") {
		return fmt.Sprintf("expected TO or = after SET %s", name)
	}
	var values []string
	for !p.done() {
		t := p.next()
		v := t.text
		if t.kind == tokString {
			v = unquoteString(t.text, false)
		}
		values = append(values, v)
		if !p.acceptPunct(",") {
			break
		}
	}
	if schema.IsListSetting(name) {
		for i, v := range values {
			if !plainNameRe.MatchString(v) {
				values[i] = `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
			}
		}
	}
	if f.Set == nil {
		f.Set = map[string]string{}
	}
	f.Set[name] = strings.Join(values, ", ")
	return ""
}

// plainNameRe matches a name PostgreSQL writes without quotes.
var plainNameRe = regexp.MustCompile(`^[a-z_][a-z0-9_$]*$`)

// mysqlRoutine reads the rest of a MySQL routine: a function's result, the
// characteristics, and the body, which runs to the end of the statement.
func (c *sqlConverter) mysqlRoutine(p *sqlParser, f *schema.Function) string {
	if !f.Procedure {
		if !p.accept("RETURNS") {
			return "expected RETURNS and the function's result type"
		}
		f.Returns = mysqlType(p)
	}
	for !p.done() {
		switch {
		case p.accept("DETERMINISTIC"):
			f.Deterministic = true
		case p.accept("NOT", "DETERMINISTIC"), p.accept("CONTAINS", "SQL"), p.accept("LANGUAGE", "SQL"),
			p.accept("SQL", "SECURITY", "DEFINER"):
		case p.accept("NO", "SQL"):
			f.DataAccess = "no sql"
		case p.accept("READS", "SQL", "DATA"):
			f.DataAccess = "reads sql data"
		case p.accept("MODIFIES", "SQL", "DATA"):
			f.DataAccess = "modifies sql data"
		case p.accept("SQL", "SECURITY", "INVOKER"):
			f.Security = "invoker"
		case p.accept("COMMENT"):
			p.next()
		default:
			f.Body = strings.TrimSpace(p.text(p.st.toks[p.pos:]))
			p.pos = len(p.st.toks)
			return ""
		}
	}
	return "expected its body"
}

// mysqlType reads a MySQL type and its options, e.g. decimal(10,2), int unsigned or
// varchar(10) CHARSET latin1, and returns it as written.
func mysqlType(p *sqlParser) string {
	start := p.pos
	p.next()
	for !p.done() {
		switch {
		case p.peekPunct("("):
			p.group()
		case p.accept("UNSIGNED"), p.accept("SIGNED"), p.accept("ZEROFILL"), p.accept("BINARY"), p.accept("PRECISION"),
			p.accept("VARYING"):
		case p.accept("CHARACTER", "SET"), p.accept("CHARSET"), p.accept("COLLATE"):
			p.next()
		default:
			return strings.TrimSpace(p.text(p.st.toks[start:p.pos]))
		}
	}
	return strings.TrimSpace(p.text(p.st.toks[start:p.pos]))
}

// createTrigger reads a trigger and adds it to its table, or on PostgreSQL its view:
// on PostgreSQL CREATE TRIGGER name timing events ON table [REFERENCING ...] [FOR [EACH]
// ROW | STATEMENT] [WHEN (cond)] EXECUTE FUNCTION f(args), and on MySQL CREATE TRIGGER
// name timing event ON table FOR EACH ROW body.
func (c *sqlConverter) createTrigger(p *sqlParser) {
	if c.mysql {
		p.accept("IF", "NOT", "EXISTS")
	}
	start := p.pos
	_, name, ok := p.qualifiedName()
	summary := "CREATE TRIGGER " + p.text(p.st.toks[start:p.pos])
	if !ok {
		c.warn("skipped %s: expected a name", summary)
		return
	}
	t := &schema.Trigger{Name: name, ForEach: "statement"}
	switch {
	case p.accept("BEFORE"):
		t.Timing = "before"
	case p.accept("AFTER"):
		t.Timing = "after"
	case p.accept("INSTEAD", "OF"):
		t.Timing = "instead of"
	default:
		c.warn("skipped %s: expected BEFORE, AFTER or INSTEAD OF", summary)
		return
	}
	for {
		e := strings.ToLower(p.next().text)
		t.Events = append(t.Events, e)
		if e == "update" && p.accept("OF") {
			for {
				col, _ := p.name()
				t.Columns = append(t.Columns, col)
				if !p.acceptPunct(",") {
					break
				}
			}
		}
		if !p.accept("OR") {
			break
		}
	}
	if !p.accept("ON") {
		c.warn("skipped %s: expected ON and its table", summary)
		return
	}
	tableSchema, table, _ := p.qualifiedName()
	if c.mysql {
		tableSchema = ""
		t.ForEach = "row"
		if !p.accept("FOR", "EACH", "ROW") {
			c.warn("skipped %s: expected FOR EACH ROW", summary)
			return
		}
		if p.accept("FOLLOWS") || p.accept("PRECEDES") {
			p.next()
		}
		t.Body = strings.TrimSpace(p.text(p.st.toks[p.pos:]))
		if t.Body == "" {
			c.warn("skipped %s: expected its body", summary)
			return
		}
	} else if why := c.pgTrigger(p, t); why != "" {
		c.warn("skipped %s: %s", summary, why)
		return
	}
	key := orPublic(tableSchema) + "." + table
	if tbl := c.tables[key]; tbl != nil {
		tbl.Triggers = append(tbl.Triggers, t)
		return
	}
	for _, v := range c.s.Views {
		if !c.mysql && !v.Materialized && v.SchemaName+"."+v.Name == key {
			v.Triggers = append(v.Triggers, t)
			return
		}
	}
	c.warn("skipped %s: its table %q isn't created in the SQL read", summary, key)
}

// pgTrigger reads the rest of a PostgreSQL trigger, after its table. It returns why the
// trigger is left out, or "".
func (c *sqlConverter) pgTrigger(p *sqlParser, t *schema.Trigger) string {
	for !p.done() {
		switch {
		case p.accept("REFERENCING"):
			for {
				var target *string
				switch {
				case p.accept("OLD", "TABLE"):
					target = &t.OldTable
				case p.accept("NEW", "TABLE"):
					target = &t.NewTable
				}
				if target == nil {
					break
				}
				p.accept("AS")
				*target, _ = p.name()
			}
		case p.accept("FOR", "EACH", "ROW"), p.accept("FOR", "ROW"):
			t.ForEach = "row"
		case p.accept("FOR", "EACH", "STATEMENT"), p.accept("FOR", "STATEMENT"):
			t.ForEach = "statement"
		case p.accept("WHEN"):
			t.When, _ = p.groupText()
		case p.accept("EXECUTE", "FUNCTION"), p.accept("EXECUTE", "PROCEDURE"):
			fnSchema, fn, ok := p.qualifiedName()
			if !ok {
				return "expected the function it executes"
			}
			t.FunctionSchema, t.FunctionName = fnSchema, fn
			args, _ := p.group()
			for _, item := range splitTopLevel(args) {
				if len(item) == 1 && item[0].kind == tokString {
					t.Args = append(t.Args, unquoteString(item[0].text, false))
				} else if len(item) > 0 {
					t.Args = append(t.Args, p.text(item))
				}
			}
		default:
			return fmt.Sprintf("cadabra doesn't know %s here", p.next().text)
		}
	}
	if t.FunctionName == "" {
		return "expected EXECUTE FUNCTION"
	}
	return ""
}
