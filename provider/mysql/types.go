package mysql

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// genericToMySQL maps generic type names to MySQL type strings.
var genericToMySQL = map[string]string{
	"integer":     "INT",
	"int":         "INT",
	"bigint":      "BIGINT",
	"smallint":    "SMALLINT",
	"serial":      "INT",    // AUTO_INCREMENT handled separately
	"bigserial":   "BIGINT", // AUTO_INCREMENT handled separately
	"boolean":     "TINYINT(1)",
	"bool":        "TINYINT(1)",
	"text":        "TEXT",
	"varchar":     "VARCHAR",
	"char":        "CHAR",
	"numeric":     "DECIMAL",
	"decimal":     "DECIMAL",
	"float":       "FLOAT",
	"double":      "DOUBLE",
	"timestamp":   "TIMESTAMP",
	"timestamptz": "TIMESTAMP", // MySQL TIMESTAMP is always UTC
	"date":        "DATE",
	"time":        "TIME",
	"uuid":        "CHAR(36)",
	"json":        "JSON",
	"jsonb":       "JSON", // MySQL has no binary JSON distinction
	"bytea":       "BLOB",
	"blob":        "BLOB",
}

// plainGeneric maps MySQL column types without parameters to generic types.
var plainGeneric = map[string]string{
	"int":        "integer",
	"bigint":     "bigint",
	"smallint":   "smallint",
	"tinyint(1)": "boolean",
	"text":       "text",
	"float":      "float",
	"double":     "double",
	"timestamp":  "timestamp",
	"date":       "date",
	"time":       "time",
	"json":       "json",
	"blob":       "blob",
}

// paramTypeRe matches the parameterized column types with a generic equivalent.
var paramTypeRe = regexp.MustCompile(`^(varchar|char|decimal)\((\d+)(?:,(\d+))?\)$`)

// IsAutoIncrement returns true if the generic type implies AUTO_INCREMENT in MySQL.
func IsAutoIncrement(generic string) bool {
	lower := strings.ToLower(generic)
	return lower == "serial" || lower == "bigserial"
}

// MapType converts a generic ColumnType to a MySQL SQL type string.
func MapType(ct schema.ColumnType) (string, error) {
	if ct.Native != nil {
		return *ct.Native, nil
	}

	myType, ok := genericToMySQL[strings.ToLower(ct.Generic)]
	if !ok {
		return "", fmt.Errorf("unsupported type for MySQL: %q", ct.Generic)
	}

	if len(ct.Parameters) > 0 {
		if err := schema.ValidateTypeParameters(ct.Parameters); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s(%s)", myType, strings.Join(ct.Parameters, ", ")), nil
	}

	return myType, nil
}

// ReverseMapType converts a MySQL COLUMN_TYPE (e.g. "varchar(255)", "int unsigned",
// "enum('a','b')") to a ColumnType. Types with a generic equivalent come back generic;
// anything else comes back as a native type, verbatim, so attributes such as unsigned
// or a display width are kept.
func ReverseMapType(columnType string) schema.ColumnType {
	lower := strings.ToLower(strings.TrimSpace(columnType))
	if generic, ok := plainGeneric[lower]; ok {
		return schema.ColumnType{Generic: generic}
	}
	if m := paramTypeRe.FindStringSubmatch(lower); m != nil {
		generic := map[string]string{"varchar": "varchar", "char": "char", "decimal": "numeric"}[m[1]]
		params := []string{m[2]}
		if m[3] != "" {
			params = append(params, m[3])
		}
		if m[1] != "decimal" && len(params) > 1 {
			return schema.ColumnType{Native: &columnType}
		}
		return schema.ColumnType{Generic: generic, Parameters: params}
	}
	return schema.ColumnType{Native: &columnType}
}

// storedAs maps generic types to the generic type MySQL reports them as.
var storedAs = map[string]schema.ColumnType{
	"uuid":        {Generic: "char", Parameters: []string{"36"}},
	"jsonb":       {Generic: "json"},
	"timestamptz": {Generic: "timestamp"},
	"bytea":       {Generic: "blob"},
}

// NormalizeSchema rewrites declarations into the form MySQL reports them in, so they
// compare equal after introspection. The generated SQL is the same.
//
//   - Types MySQL stores as another type: uuid as CHAR(36), jsonb as JSON, timestamptz
//     as TIMESTAMP, bytea as BLOB.
//   - An integer or bigint column with generated = "by_default" is AUTO_INCREMENT,
//     which is read back as serial or bigserial.
//   - A unique index named after its only column is what unique = true on the column
//     creates, and is read back as that.
//   - A schema named after the database of the db block is the "public" schema.
//   - The utf8 character set is utf8mb3, and on_update is written as MySQL reports it.
//   - MySQL has no enum types, only ENUM column types. A column of type enum.x gets the
//     type enum('a','b') with x's values, as MySQL reports it, and the enum blocks are
//     removed. A change to x's values changes the type of each column that uses it.
func NormalizeSchema(s *schema.Schema) {
	inlineEnums(s)

	// The database of the db block is the "public" schema, so a table that names it
	// is the same as one without a schema.
	dbName := s.Database.Config["name"]
	for _, t := range s.Tables {
		if dbName != "" && t.SchemaName == dbName {
			t.SchemaName = "public"
		}
	}
	for _, v := range s.Views {
		if dbName != "" && v.SchemaName == dbName {
			v.SchemaName = "public"
		}
	}
	// A foreign key's ref_schema names the database it references, as introspection
	// reports it: empty for the table's own database, and otherwise the database's real
	// name, since MySQL looks up an unqualified referenced table in the table's database.
	for _, t := range s.Tables {
		tableDB := t.SchemaName
		if tableDB == "public" {
			tableDB = dbName
		}
		for _, fk := range t.ForeignKeys {
			ref := fk.RefSchema
			if ref == "public" && dbName != "" {
				ref = dbName
			}
			if ref == tableDB {
				ref = ""
			}
			fk.RefSchema = ref
		}
	}
	for _, t := range s.Tables {
		foldColumnUniqueIndexes(t)
		t.Charset, t.Collation = canonicalCharset(t.Charset, t.Collation)
		for _, c := range t.Columns {
			c.Charset, c.Collation = canonicalCharset(c.Charset, c.Collation)
			if c.OnUpdate != nil {
				if v, ok := schema.NormalizeOnUpdate(*c.OnUpdate); ok {
					c.OnUpdate = &v
				}
			}
			if c.Type.Native != nil || len(c.Type.Parameters) > 0 {
				continue
			}
			if c.Generated != nil && strings.EqualFold(*c.Generated, "by_default") {
				switch strings.ToLower(c.Type.Generic) {
				case "integer", "int":
					c.Type, c.Generated = schema.ColumnType{Generic: "serial"}, nil
				case "bigint":
					c.Type, c.Generated = schema.ColumnType{Generic: "bigserial"}, nil
				}
			}
			if stored, ok := storedAs[strings.ToLower(c.Type.Generic)]; ok {
				c.Type = stored
			}
		}
	}
}

// foldColumnUniqueIndexes turns a unique index named after its only column into
// unique = true on the column, which creates the same index.
func foldColumnUniqueIndexes(t *schema.Table) {
	kept := t.Indexes[:0]
	for _, idx := range t.Indexes {
		if idx.Unique && idx.Where == "" && len(idx.Columns) == 1 && idx.Columns[0] == idx.Name {
			if col := findColumn(t, idx.Name); col != nil && !col.Unique {
				col.Unique = true
				continue
			}
		}
		kept = append(kept, idx)
	}
	t.Indexes = kept
}

// inlineEnums replaces each enum.x column type with x's values as a MySQL ENUM type, and
// removes the enum blocks, which have no MySQL object of their own.
func inlineEnums(s *schema.Schema) {
	if len(s.Enums) == 0 {
		return
	}
	values := map[string][]string{}
	for _, e := range s.Enums {
		values[schemaOrPublic(e.SchemaName)+"."+e.Name] = e.Values
	}
	for _, t := range s.Tables {
		for _, c := range t.Columns {
			name, ok := c.Type.EnumName()
			if !ok {
				continue
			}
			if v, ok := values[schemaOrPublic(c.Type.EnumSchema)+"."+name]; ok {
				native := schema.InlineEnumType(v)
				c.Type = schema.ColumnType{Native: &native}
			}
		}
	}
	s.Enums = nil
}

// LiftEnums turns MySQL ENUM column types back into enum blocks referenced as enum.x,
// for inspect. Columns with the same values share one enum, named after the first
// column that uses them, or table_column when another enum already has that name.
// NormalizeSchema turns the result back into the same column types, so it plans no
// changes.
func LiftEnums(s *schema.Schema) {
	byValues := map[string]*schema.Enum{}
	names := map[string]bool{}
	for _, e := range s.Enums {
		names[e.Name] = true
	}
	for _, t := range s.Tables {
		for _, c := range t.Columns {
			if c.Type.Native == nil {
				continue
			}
			values, ok := schema.ParseInlineEnumType(*c.Type.Native)
			if !ok || schema.InlineEnumType(values) != *c.Type.Native {
				continue // not in the exact form NormalizeSchema writes
			}
			key := strings.Join(values, "\x00")
			e := byValues[key]
			if e == nil {
				name := c.Name
				if names[name] {
					name = t.Name + "_" + c.Name
				}
				for i := 2; names[name]; i++ {
					name = fmt.Sprintf("%s_%s_%d", t.Name, c.Name, i)
				}
				names[name] = true
				e = &schema.Enum{Name: name, SchemaName: "public", Values: values}
				byValues[key] = e
				s.Enums = append(s.Enums, e)
			}
			c.Type = schema.ColumnType{Generic: "enum." + e.Name}
		}
	}
}

func schemaOrPublic(name string) string {
	if name == "" {
		return "public"
	}
	return name
}

// canonicalCharset returns a character set and collation by the names MySQL reports:
// utf8 is an alias of utf8mb3.
func canonicalCharset(charset, collation string) (string, string) {
	if strings.EqualFold(charset, "utf8") {
		charset = "utf8mb3"
	}
	if rest, ok := strings.CutPrefix(strings.ToLower(collation), "utf8_"); ok {
		collation = "utf8mb3_" + rest
	}
	return charset, collation
}
