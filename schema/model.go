package schema

import (
	"fmt"
	"regexp"
	"strings"
)

// Schema represents the complete declared database schema.
type Schema struct {
	Database   DatabaseConfig
	Tables     []*Table
	Enums      []*Enum
	Views      []*View      `json:",omitempty"`
	Sequences  []*Sequence  `json:",omitempty"`
	Extensions []*Extension `json:",omitempty"`
	Functions  []*Function  `json:",omitempty"` // functions and procedures

	// SkippedRoutines are the functions and procedures introspection found but cadabra
	// can't manage (e.g. with an SQL-standard body), by FunctionKey, with the reason.
	// They are left out of Functions, so they are never dropped or changed.
	SkippedRoutines map[string]string `json:"-"`

	// UnsafeFunctionsRefused is set by MySQL introspection when the server logs
	// changes in its binary log and log_bin_trust_function_creators is off: it then
	// refuses to create a function that isn't DETERMINISTIC, NO SQL or READS SQL DATA.
	UnsafeFunctionsRefused bool `json:"-"`

	// Schemas lists the database schemas (on MySQL, databases) that introspection found
	// to exist, of those it was asked to read. Diff creates a schema that declared
	// tables or enums use when it isn't listed here and holds no current table or enum.
	Schemas []string `json:"-"`

	// Warnings lists objects introspection found but could not represent fully, for
	// inspect to report.
	Warnings []string `json:"-"`

	// SQLMode is a MySQL server's sql_mode, set by introspection, for reading declared
	// expressions as the server does (see DialectOf).
	SQLMode string `json:"-"`

	// User is the MySQL account the connection uses, as user@host, or the PostgreSQL
	// role, set by introspection, to tell a view's or routine's definer or owner from it.
	User string `json:"-"`

	// Lint is the lint block of the schema files, nil when they have none.
	Lint *LintConfig `json:"-"`
}

// DatabaseConfig holds the database type and connection settings.
type DatabaseConfig struct {
	Type   string            // "postgres", "mysql", "sqlite"
	Config map[string]string // host, port, user, password, name, etc.
}

// Table represents a database table.
type Table struct {
	Name        string
	SchemaName  string // e.g. "public", "dbo". database schema, not to be confused with Schema struct
	Columns     []*Column
	Indexes     []*Index
	ForeignKeys []*ForeignKey
	Checks      []*Check
	PrimaryKey  []string // column names composing the primary key

	// PrimaryKeyName is the primary key constraint's name when it was read from a
	// database, or recorded in the state file after an apply. It is used to drop the
	// constraint and is not compared.
	PrimaryKeyName string `json:",omitempty"`

	// Source is where the table is declared, e.g. "schema.cadabra:12", for messages.
	Source string `json:"-"`

	// SkippedIndexes are indexes found in the database that cadabra can't represent
	// (e.g. on expressions), by name, with the reason. They are left out of Indexes,
	// so they are never dropped or changed.
	SkippedIndexes map[string]string `json:"-"`

	// Charset and Collation are a MySQL table's default character set and collation,
	// when declared: the ones its columns get when they declare none. A table that
	// declares neither keeps the database's.
	Charset   string `json:",omitempty"`
	Collation string `json:",omitempty"`

	// IntrospectedCollation is a MySQL table's default collation when read from a
	// database, or recorded in the state file after an apply. Declared Charset and
	// Collation are compared with it.
	IntrospectedCollation string `json:",omitempty"`

	// Triggers are the table's triggers.
	Triggers []*Trigger `json:",omitempty"`

	// LintIgnores are the table's lint_ignore blocks, which apply to everything in it.
	LintIgnores []LintIgnore `json:"-"`
}

// ActualCollation returns the default collation a table has when read from a database,
// or declares; "" when it declares only a character set, or neither.
func (t *Table) ActualCollation() string {
	if t.IntrospectedCollation != "" {
		return t.IntrospectedCollation
	}
	return t.Collation
}

// DeclaredCharset returns the default character set a table declares or, when it was
// read from a database, has; "" when it declares none.
func (t *Table) DeclaredCharset() string {
	if collation := t.ActualCollation(); collation != "" {
		return CollationCharset(collation)
	}
	return t.Charset
}

// TableCharsetsEqual reports whether declared table a has the default character set
// and collation of current table b. A table that declares neither keeps the
// database's, so it matches any. A declared collation must be b's collation, and a
// declared character set alone b's character set.
func TableCharsetsEqual(a, b *Table) bool {
	return optionsMatch(a.Charset, a.Collation, b.ActualCollation(), b.DeclaredCharset())
}

// Column represents a table column.
type Column struct {
	Name       string
	Type       ColumnType
	NotNull    bool
	Unique     bool
	PrimaryKey bool
	Default    *string // nil means no default
	Comment    *string // nil means no comment
	Generated  *string // nil = not identity, "always" or "by_default"

	// Computed is the SQL expression of a generated (computed) column, whose value the
	// database computes from other columns; nil for any other column. Stored keeps the
	// computed values in the table; otherwise they are computed when read (virtual,
	// MySQL only).
	Computed *string `json:",omitempty"`
	Stored   bool    `json:",omitempty"`

	// OnUpdate is MySQL's ON UPDATE CURRENT_TIMESTAMP for timestamp and datetime
	// columns, as CURRENT_TIMESTAMP or CURRENT_TIMESTAMP(n) (see NormalizeOnUpdate), or
	// OnUpdateNone for none. nil leaves the database's as it is.
	OnUpdate *string `json:",omitempty"`

	// Charset and Collation are a MySQL column's character set and collation, when
	// declared. A column that declares neither keeps the database's.
	Charset   string `json:",omitempty"`
	Collation string `json:",omitempty"`

	// IntrospectedCollation is a MySQL column's collation when read from a database,
	// or recorded in the state file after an apply. Declared Charset and Collation are
	// compared with it (see charsetsEqual).
	IntrospectedCollation string `json:",omitempty"`

	// UniqueName is the name of the constraint (PostgreSQL) or index (MySQL) behind
	// Unique, when it was read from a database, or recorded in the state file after an
	// apply. It is used to drop that constraint and is not compared.
	UniqueName string `json:",omitempty"`

	// LintIgnores are the column's lint_ignore blocks. They are not compared.
	LintIgnores []LintIgnore `json:"-"`
}

// ColumnType represents a column's data type, either generic (portable) or native (provider-specific).
type ColumnType struct {
	Generic    string   // e.g. "integer", "varchar", "serial", "text"
	Parameters []string // e.g. ["255"] for varchar(255), ["10","2"] for numeric(10,2)
	Native     *string  // if set, use this raw type string verbatim (from native("..."))

	// EnumSchema is the schema of the enum an enum.<name> type refers to, set by
	// ResolveEnumTypes and by introspection. Generic then holds enum.<name> without
	// the schema. "" means public.
	EnumSchema string `json:",omitempty"`
}

// EnumName returns the name of the enum an enum.<name> type refers to, and whether the
// type is an enum reference.
func (ct ColumnType) EnumName() (string, bool) {
	if ct.Native != nil {
		return "", false
	}
	return strings.CutPrefix(ct.Generic, "enum.")
}

// enumSchema returns the schema of an enum reference, "public" when it is not set.
func (ct ColumnType) enumSchema() string {
	if ct.EnumSchema == "" {
		return "public"
	}
	return ct.EnumSchema
}

// ResolveEnum finds the enum that a column type enum.<ref> refers to, for a column of a
// table in tableSchema. enum.<schema>.<name> names the enum's schema. enum.<name> is the
// enum of that name in the table's schema, else in public, else the only enum of that
// name in any schema.
func (s *Schema) ResolveEnum(ref, tableSchema string) (*Enum, error) {
	find := func(schemaName, name string) *Enum {
		for _, e := range s.Enums {
			if e.Name == name && orPublic(e.SchemaName) == orPublic(schemaName) {
				return e
			}
		}
		return nil
	}
	if schemaName, name, ok := strings.Cut(ref, "."); ok {
		if e := find(schemaName, name); e != nil {
			return e, nil
		}
	}
	if e := find(tableSchema, ref); e != nil {
		return e, nil
	}
	if e := find("public", ref); e != nil {
		return e, nil
	}
	var found []*Enum
	var schemas []string
	for _, e := range s.Enums {
		if e.Name == ref {
			found = append(found, e)
			schemas = append(schemas, orPublic(e.SchemaName))
		}
	}
	switch len(found) {
	case 0:
		if schemaName, name, ok := strings.Cut(ref, "."); ok {
			return nil, fmt.Errorf("type = \"enum.%s\" refers to enum %q of schema %q, which is not declared. "+
				"Add an enum %q block with schema = %q", ref, name, schemaName, name, schemaName)
		}
		return nil, fmt.Errorf("type = \"enum.%s\" refers to an enum that is not declared. Add an enum %q block", ref, ref)
	case 1:
		return found[0], nil
	}
	return nil, fmt.Errorf("type = \"enum.%s\" could be the enum %q of schema %s. Name the schema, e.g. type = \"enum.%s.%s\"",
		ref, ref, strings.Join(quoteEach(schemas), " or "), schemas[0], ref)
}

// ResolveEnumTypes sets the schema of every enum.<name> column type whose enum can be
// found (see ResolveEnum), and removes the schema from Generic. Validate reports the
// ones that can't be.
func ResolveEnumTypes(s *Schema) {
	for _, t := range s.Tables {
		for _, c := range t.Columns {
			ref, ok := c.Type.EnumName()
			if !ok || c.Type.EnumSchema != "" {
				continue
			}
			if e, err := s.ResolveEnum(ref, t.SchemaName); err == nil {
				c.Type.Generic = "enum." + e.Name
				if e.SchemaName != "public" {
					c.Type.EnumSchema = e.SchemaName
				}
			}
		}
	}
}

// EnumRef returns how a column of a table in tableSchema writes type ct, which refers to
// an enum of s: enum.<name> when that finds the enum, and enum.<schema>.<name> when it
// doesn't.
func (s *Schema) EnumRef(ct ColumnType, tableSchema string) string {
	name, _ := ct.EnumName()
	if e, err := s.ResolveEnum(name, tableSchema); err == nil && e.Name == name && orPublic(e.SchemaName) == ct.enumSchema() {
		return "enum." + name
	}
	return "enum." + ct.enumSchema() + "." + name
}

func orPublic(schemaName string) string {
	if schemaName == "" {
		return "public"
	}
	return schemaName
}

func quoteEach(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = fmt.Sprintf("%q", v)
	}
	return out
}

// Equal compares two ColumnTypes with normalization.
func (ct ColumnType) Equal(other ColumnType) bool {
	// Native types are compared as text, ignoring case and spacing, so
	// native("GEOMETRY(Point, 4326)") matches the database's geometry(Point,4326). A
	// native type that spells out a generic one, e.g. native("jsonb"), matches it too.
	if ct.Native != nil || other.Native != nil {
		if ct.Native == nil {
			return other.nativeIsEnum(ct)
		}
		if other.Native == nil {
			return ct.nativeIsEnum(other)
		}
		return normalizeNative(ct.String()) == normalizeNative(other.String())
	}

	// Normalize generic type names
	a := normalizeTypeName(ct.Generic)
	b := normalizeTypeName(other.Generic)
	if a != b {
		return false
	}
	if _, ok := ct.EnumName(); ok && ct.enumSchema() != other.enumSchema() {
		return false
	}

	// Compare parameters
	pa, pb := defaultParameters(a, ct.Parameters), defaultParameters(b, other.Parameters)
	if len(pa) != len(pb) {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return false
		}
	}
	return true
}

// nativeIsEnum reports whether native type ct names the enum that enum refers to, as
// earlier versions of cadabra inspect wrote an enum of another schema: native("app.level").
func (ct ColumnType) nativeIsEnum(enum ColumnType) bool {
	name, ok := enum.EnumName()
	if !ok {
		return normalizeNative(*ct.Native) == normalizeNative(enum.String())
	}
	native := normalizeNative(strings.ReplaceAll(*ct.Native, `"`, ""))
	qualified := strings.ToLower(enum.enumSchema() + "." + name)
	return native == qualified || (enum.enumSchema() == "public" && native == strings.ToLower(name))
}

// defaultParameters fills in parameters the databases add when they are left out:
// numeric(10) is numeric(10,0) and char is char(1).
func defaultParameters(generic string, params []string) []string {
	switch {
	case generic == "numeric" && len(params) == 1:
		return []string{params[0], "0"}
	case generic == "char" && len(params) == 0:
		return []string{"1"}
	}
	return params
}

var (
	nativeSpaceRe = regexp.MustCompile(`\s+`)
	// nativePunctSpaceRe matches spaces next to punctuation, where they don't matter.
	nativePunctSpaceRe = regexp.MustCompile(` ?([(),\[\]]) ?`)
)

// normalizeNative puts a native type in a form for comparison: lower case, with spacing
// collapsed, except inside quoted literals such as MySQL's enum('Active'), where case and
// spacing are part of the value.
func normalizeNative(s string) string {
	return mapOutsideQuotes(strings.TrimSpace(s), func(part string) string {
		part = nativeSpaceRe.ReplaceAllString(strings.ToLower(part), " ")
		return nativePunctSpaceRe.ReplaceAllString(part, "$1")
	})
}

// InlineEnumType returns the MySQL column type for an enum with values, as MySQL
// reports it: enum('a','b'), with quotes and backslashes in values doubled.
func InlineEnumType(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		v = strings.ReplaceAll(v, `\`, `\\`)
		quoted[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
	}
	return "enum(" + strings.Join(quoted, ",") + ")"
}

// ParseInlineEnumType returns the values of a MySQL enum column type such as
// enum('a','it”s'), and whether the type is one.
func ParseInlineEnumType(t string) ([]string, bool) {
	t = strings.TrimSpace(t)
	if len(t) < 6 || !strings.EqualFold(t[:5], "enum(") || t[len(t)-1] != ')' {
		return nil, false
	}
	body := t[5 : len(t)-1]
	var values []string
	for i := 0; i < len(body); {
		if body[i] != '\'' {
			return nil, false
		}
		var b strings.Builder
		j := i + 1
		closed := false
		for j < len(body) {
			c := body[j]
			switch {
			case c == '\\' && j+1 < len(body):
				b.WriteByte(body[j+1])
				j += 2
				continue
			case c == '\'' && j+1 < len(body) && body[j+1] == '\'':
				b.WriteByte('\'')
				j += 2
				continue
			case c == '\'':
				closed = true
			default:
				b.WriteByte(c)
				j++
				continue
			}
			break
		}
		if !closed {
			return nil, false
		}
		values = append(values, b.String())
		i = j + 1
		if i < len(body) {
			if body[i] != ',' {
				return nil, false
			}
			i++
		}
	}
	return values, len(values) > 0
}

// String returns a human-readable representation of the column type.
func (ct ColumnType) String() string {
	if ct.Native != nil {
		return *ct.Native
	}
	if name, ok := ct.EnumName(); ok && ct.enumSchema() != "public" {
		return "enum." + ct.EnumSchema + "." + name
	}
	if len(ct.Parameters) > 0 {
		return ct.Generic + "(" + strings.Join(ct.Parameters, ",") + ")"
	}
	return ct.Generic
}

// ValidateTypeParameters checks that type parameters such as the 255 in varchar(255)
// are plain non-negative integers. They are written into generated SQL, so anything
// else is rejected. Use native("...") for types that need other parameters.
func ValidateTypeParameters(params []string) error {
	for _, p := range params {
		if p == "" {
			return fmt.Errorf("empty type parameter")
		}
		for _, r := range p {
			if r < '0' || r > '9' {
				return fmt.Errorf("invalid type parameter %q: must be a non-negative integer", p)
			}
		}
	}
	return nil
}

// normalizeTypeName maps type aliases to a canonical form for comparison.
func normalizeTypeName(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "int":
		return "integer"
	case "bool":
		return "boolean"
	case "decimal":
		return "numeric"
	default:
		return n
	}
}

// Index represents a table index.
type Index struct {
	Name    string
	Columns []string
	Unique  bool
	Where   string // predicate of a partial index (PostgreSQL); "" for none

	// Constraint is set when introspection found the index backs a UNIQUE constraint,
	// which must be dropped as a constraint rather than as an index. The state file
	// records it after an apply.
	Constraint bool `json:",omitempty"`

	// LintIgnores are the index's lint_ignore blocks. They are not compared.
	LintIgnores []LintIgnore `json:"-"`

	// Invalid is set by PostgreSQL introspection for an INVALID index, which a failed
	// CREATE INDEX CONCURRENTLY or REINDEX CONCURRENTLY leaves behind: PostgreSQL doesn't
	// use it for queries or to enforce uniqueness, so plan builds it again.
	Invalid bool `json:"-"`
}

// ForeignKey represents a foreign key constraint.
type ForeignKey struct {
	Name       string
	Columns    []string
	References string // target table name
	RefSchema  string // target table's schema; "" means the same schema as the table
	RefColumns []string
	OnDelete   string // "cascade", "set null", "restrict", "no action"
	OnUpdate   string

	// LintIgnores are the foreign key's lint_ignore blocks. They are not compared.
	LintIgnores []LintIgnore `json:"-"`
}

// Check represents a CHECK constraint on a table.
type Check struct {
	Name string
	Expr string

	// LintIgnores are the check's lint_ignore blocks. They are not compared.
	LintIgnores []LintIgnore `json:"-"`
}

// Enum represents a user-defined enum type.
type Enum struct {
	Name       string
	SchemaName string
	Values     []string

	// Source is where the enum is declared, e.g. "schema.cadabra:3", for messages.
	Source string `json:"-"`
}

// onUpdateRe matches the ON UPDATE values MySQL accepts: CURRENT_TIMESTAMP and its
// synonyms, with an optional fractional seconds precision.
var onUpdateRe = regexp.MustCompile(`(?i)^\s*(current_timestamp|now|localtime|localtimestamp)\s*(?:\(\s*([0-6]?)\s*\))?\s*$`)

// OnUpdateNone is the on_update value that removes a column's ON UPDATE.
const OnUpdateNone = "none"

// NormalizeOnUpdate returns an ON UPDATE value in the form MySQL reports it,
// CURRENT_TIMESTAMP or CURRENT_TIMESTAMP(n), or OnUpdateNone, and whether it is one
// cadabra accepts.
func NormalizeOnUpdate(v string) (string, bool) {
	if strings.EqualFold(strings.TrimSpace(v), OnUpdateNone) {
		return OnUpdateNone, true
	}
	m := onUpdateRe.FindStringSubmatch(v)
	if m == nil {
		return "", false
	}
	// now and current_timestamp take parentheses only with a precision of 1 or more.
	if strings.EqualFold(m[1], "now") && !strings.Contains(v, "(") {
		return "", false
	}
	if m[2] == "" || m[2] == "0" {
		return "CURRENT_TIMESTAMP", true
	}
	return "CURRENT_TIMESTAMP(" + m[2] + ")", true
}

// CollationCharset returns the character set of a MySQL collation, whose name starts
// with it: utf8mb4 for utf8mb4_bin.
func CollationCharset(collation string) string {
	if i := strings.Index(collation, "_"); i > 0 {
		return collation[:i]
	}
	return collation // binary
}

// CharsetsEqual reports whether declared column a has the character set and collation
// of current column b (see charsetsEqual).
func CharsetsEqual(a, b *Column) bool {
	return charsetsEqual(a, b)
}

// DeclaredCharset returns the character set a column declares or, when it was read from
// a database, has; "" when it declares none.
func (c *Column) DeclaredCharset() string {
	if collation := c.ActualCollation(); collation != "" {
		return CollationCharset(collation)
	}
	return c.Charset
}

// ActualCollation returns the collation a column has when read from a database, or
// declares; "" when it declares only a character set, or neither.
func (c *Column) ActualCollation() string {
	if c.IntrospectedCollation != "" {
		return c.IntrospectedCollation
	}
	return c.Collation
}

// charsetsEqual reports whether declared column a has the character set and collation
// of current column b. A column that declares neither keeps the database's, so it
// matches any. A declared collation must be b's collation, and a declared character set
// alone b's character set.
func charsetsEqual(a, b *Column) bool {
	return optionsMatch(a.Charset, a.Collation, b.ActualCollation(), b.DeclaredCharset())
}

// optionsMatch reports whether a declared character set and collation match the
// current ones. Declaring neither matches any, and so does a current table or column
// whose character set isn't known, as in a state file written before cadabra recorded
// them: the next apply records them.
func optionsMatch(charset, collation, currentCollation, currentCharset string) bool {
	switch {
	case charset == "" && collation == "":
		return true
	case currentCollation == "" && currentCharset == "":
		return true
	case collation != "":
		return strings.EqualFold(collation, currentCollation)
	}
	return strings.EqualFold(charset, currentCharset)
}

// CopyConstraintNames copies the names of primary keys and unique constraints, which
// indexes back a constraint, and MySQL's table and column collations, from schema from
// (read from a database) to the same tables, columns and indexes of s, for the state
// file.
func CopyConstraintNames(s, from *Schema) {
	tables := tableMap(from.Tables)
	for _, t := range s.Tables {
		ft := tables[tableKey(t)]
		if ft == nil {
			continue
		}
		if len(t.PrimaryKey) > 0 && stringsEqual(t.PrimaryKey, ft.PrimaryKey) {
			t.PrimaryKeyName = ft.PrimaryKeyName
		}
		t.IntrospectedCollation = ft.IntrospectedCollation
		for _, c := range t.Columns {
			for _, fc := range ft.Columns {
				if fc.Name != c.Name {
					continue
				}
				if c.Unique && fc.Unique {
					c.UniqueName = fc.UniqueName
				}
				c.IntrospectedCollation = fc.IntrospectedCollation
			}
		}
		for _, idx := range t.Indexes {
			for _, fi := range ft.Indexes {
				if fi.Name == idx.Name {
					idx.Constraint = fi.Constraint
				}
			}
		}
		copyTriggerDefiners(t.Triggers, ft.Triggers)
	}
	// MySQL views' definers, which a later replace keeps.
	for _, v := range s.Views {
		for _, fv := range from.Views {
			if viewKey(fv) == viewKey(v) {
				v.Definer = fv.Definer
				copyTriggerDefiners(v.Triggers, fv.Triggers)
			}
		}
	}
	// MySQL routines' definers and comments, which a later replace keeps, and their
	// sql_mode.
	for _, f := range s.Functions {
		for _, ff := range from.Functions {
			if FunctionKey(s.Database.Type, ff) == FunctionKey(s.Database.Type, f) {
				f.Definer, f.Comment, f.SQLMode = ff.Definer, ff.Comment, ff.SQLMode
			}
		}
	}
}

// copyTriggerDefiners records the definers and sql_modes of current MySQL triggers in
// the declared ones of the same name, for the state file.
func copyTriggerDefiners(triggers, from []*Trigger) {
	for _, t := range triggers {
		for _, ft := range from {
			if ft.Name == t.Name {
				t.Definer, t.SQLMode = ft.Definer, ft.SQLMode
			}
		}
	}
}
